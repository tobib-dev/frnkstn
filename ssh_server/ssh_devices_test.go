package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"testing"
	"time"

	"charm.land/wish/v2"
	"github.com/charmbracelet/ssh"
	sessionsV1 "github.com/tobib-dev/frnkstn-proto/sessions/v1"
	usersV1 "github.com/tobib-dev/frnkstn-proto/users/v1"
	"github.com/tobib-dev/frnkstn/internal/sshdevice"
	gossh "golang.org/x/crypto/ssh"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type mismatchedSigner struct {
	gossh.Signer
	public gossh.PublicKey
}

func (s mismatchedSigner) PublicKey() gossh.PublicKey { return s.public }

func TestSSHAuthenticationVerifiesPossession(t *testing.T) {
	signer := func() gossh.Signer {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		s, err := gossh.NewSignerFromKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	host, client, other := signer(), signer(), signer()
	verified := make(chan ssh.PublicKey, 2)
	server, err := wish.NewServer(sshAuthentication, func(s *ssh.Server) error {
		s.AddHostKey(host)
		s.Handler = func(session ssh.Session) { verified <- session.PublicKey(); session.Exit(0) }
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	go server.Serve(listener)
	for _, tt := range []struct {
		name    string
		auth    gossh.AuthMethod
		wantKey string
		fail    bool
	}{
		{name: "verified key", auth: gossh.PublicKeys(client), wantKey: gossh.FingerprintSHA256(client.PublicKey())},
		{name: "forged signature", auth: gossh.PublicKeys(mismatchedSigner{Signer: other, public: client.PublicKey()}), fail: true},
		{name: "keyless OAuth", auth: gossh.KeyboardInteractive(func(string, string, []string, []bool) ([]string, error) { return nil, nil })},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conn, err := gossh.Dial("tcp", listener.Addr().String(), &gossh.ClientConfig{User: "arbitrary-name", Auth: []gossh.AuthMethod{tt.auth}, HostKeyCallback: gossh.FixedHostKey(host.PublicKey()), Timeout: 3 * time.Second})
			if tt.fail {
				if err == nil {
					conn.Close()
					t.Fatal("forged signature accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			session, err := conn.NewSession()
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			if err := session.Run("ignored"); err != nil {
				t.Fatal(err)
			}
			select {
			case key := <-verified:
				got := ""
				if key != nil {
					got = gossh.FingerprintSHA256(key)
				}
				if got != tt.wantKey {
					t.Fatalf("got identity %q, want %q", got, tt.wantKey)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no verified session")
			}
		})
	}
}

type rememberedLoginServer struct {
	sessionsV1.UnimplementedSessionServiceServer
	usersV1.UnimplementedUserServiceServer
	unknown bool
}

func (s *rememberedLoginServer) CreateSession(ctx context.Context, req *sessionsV1.CreateSessionRequest) (*sessionsV1.CreateSessionResponse, error) {
	key, err := sshdevice.VerifiedKey(ctx, apiDeviceSecret)
	if err != nil {
		return nil, err
	}
	if key != deviceFingerprint || req.GithubAccessToken != "" {
		return nil, status.Error(codes.InvalidArgument, "bad device request")
	}
	if s.unknown {
		return nil, status.Error(codes.Unauthenticated, "unknown")
	}
	return &sessionsV1.CreateSessionResponse{SessionId: "session", UserId: "user", InternalAccessToken: "access", InternalRefreshToken: "refresh", InternalAccessTokenExpiresAt: time.Now().Add(time.Hour).Format(time.RFC3339Nano)}, nil
}
func (s *rememberedLoginServer) GetUser(ctx context.Context, _ *usersV1.GetUserRequest) (*usersV1.GetUserResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	if fmt.Sprint(md.Get("authorization")) != "[Bearer access]" {
		return nil, status.Error(codes.Unauthenticated, "missing token")
	}
	return &usersV1.GetUserResponse{UserId: "user", Name: "Alice", Username: "alice"}, nil
}

const apiDeviceSecret = "01234567890123456789012345678901"
const deviceFingerprint = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func TestRememberedLogin(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(fmt.Sprint(unknown), func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			service := &rememberedLoginServer{unknown: unknown}
			server := grpc.NewServer()
			sessionsV1.RegisterSessionServiceServer(server, service)
			usersV1.RegisterUserServiceServer(server, service)
			t.Cleanup(server.Stop)
			go server.Serve(listener)
			_, port, _ := net.SplitHostPort(listener.Addr().String())
			m := newSignInModel(80, 24, "client", port)
			if m.resumeDevice() != nil {
				t.Fatal("keyless session attempted auto login")
			}
			m.sshFingerprint, m.sshDeviceSecret = deviceFingerprint, apiDeviceSecret
			m.state = signInLoadingSession
			msg := m.resumeDevice()()
			m, cmd := m.Update(msg)
			if unknown {
				if m.state != signInWithGH || cmd != nil {
					t.Fatalf("did not fall back to OAuth: %T", msg)
				}
				return
			}
			if m.user.username != "alice" || m.session.sessionID != "session" || cmd == nil {
				t.Fatalf("could not restore account: %T", msg)
			}
			if _, ok := cmd().(SwitchToHomeMsg); !ok {
				t.Fatal("did not open home")
			}
		})
	}
}
