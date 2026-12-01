package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/gocql/gocql"
	sessionsV1 "github.com/tobib-dev/frnkstn-proto/sessions/v1"
	"github.com/tobib-dev/frnkstn/api/internal/auth"
	"github.com/tobib-dev/frnkstn/api/internal/db"
	githubauth "github.com/tobib-dev/frnkstn/internal/github"
	"github.com/tobib-dev/frnkstn/internal/sshdevice"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const deviceTestKey = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

type deviceTestStore struct {
	user gocql.UUID
	err  error
}

func (s *deviceTestStore) GetSSHDevice(context.Context, string) (gocql.UUID, error) {
	if s.err != nil {
		return gocql.UUID{}, s.err
	}
	if s.user == (gocql.UUID{}) {
		return s.user, gocql.ErrNotFound
	}
	return s.user, nil
}
func (s *deviceTestStore) RememberSSHDevice(_ context.Context, _ string, user gocql.UUID) (bool, error) {
	if s.err != nil {
		return false, s.err
	}
	if s.user != (gocql.UUID{}) && s.user != user {
		return false, nil
	}
	s.user = user
	return true, nil
}
func (s *deviceTestStore) RevokeSSHDevice(_ context.Context, _ string, user gocql.UUID) error {
	if s.err != nil {
		return s.err
	}
	if s.user == user {
		s.user = gocql.UUID{}
	}
	return nil
}

type deviceSessionStore struct {
	testSessionStore
	session db.Session
}

func (s *deviceSessionStore) GetSession(_ context.Context, p db.GetSessionParams) (db.Session, error) {
	if s.session.ID != p.ID {
		return db.Session{}, gocql.ErrNotFound
	}
	return s.session, nil
}
func (s *deviceSessionStore) UpdateSession(_ context.Context, p db.UpdateSessionParams) (db.Session, error) {
	s.session.SignedOutAt = p.SignedOutAt
	return s.session, nil
}

func deviceContext(secret string) context.Context {
	ctx := sshdevice.Context(context.Background(), deviceTestKey, secret)
	md, _ := metadata.FromOutgoingContext(ctx)
	return metadata.NewIncomingContext(context.Background(), md)
}

func TestSSHDeviceLifecycle(t *testing.T) {
	user := db.User{ID: gocql.TimeUUID(), GitHubID: 123}
	devices := &deviceTestStore{}
	store := &deviceSessionStore{}
	secret := strings.Repeat("s", 32)
	service := &SessionService{cfg: &Config{logger: slog.Default(), signingKey: apiTestSigningKey, sshDeviceSecret: secret}, devices: devices, store: store, tokens: &testInternalRefreshTokenStore{}, users: &testUserStore{user: user}, verifyGitHubToken: func(context.Context, string) (githubauth.User, error) { return githubauth.User{ID: 123}, nil }}
	request := &sessionsV1.CreateSessionRequest{}
	ctx := deviceContext(secret)
	if _, err := service.CreateSession(ctx, request); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("unknown key: %v", err)
	}
	request.GithubAccessToken = "oauth"
	request.GithubAccessTokenExpiresAt, request.GithubRefreshTokenExpiresAt = "0", "0"
	response, err := service.CreateSession(ctx, request)
	if err != nil || devices.user != user.ID || store.params.SSHFingerprint != deviceTestKey {
		t.Fatalf("remember failed: %v", err)
	}
	request.GithubAccessToken = ""
	response, err = service.CreateSession(ctx, request)
	if err != nil || response.UserId != user.ID.String() {
		t.Fatalf("reconnect failed: %v", err)
	}
	claims, err := auth.VerifyToken(response.InternalAccessToken, apiTestSigningKey)
	if err != nil || claims.Subject != user.ID.String() {
		t.Fatalf("wrong token: %v", err)
	}
	store.session = db.Session{ID: gocql.TimeUUID(), UserID: user.ID, SSHFingerprint: deviceTestKey}
	quitCtx := metadata.AppendToOutgoingContext(context.Background(), sshdevice.KeepDevice, "true")
	md, _ := metadata.FromOutgoingContext(quitCtx)
	quitCtx = metadata.NewIncomingContext(authenticatedTestContext(user.ID), metadata.Join(md, metadata.Pairs("authorization", "Bearer "+response.InternalAccessToken)))
	update := &sessionsV1.UpdateSessionRequest{SessionId: store.session.ID.String()}
	if _, err := service.UpdateSession(quitCtx, update); err != nil || devices.user != user.ID {
		t.Fatalf("quit forgot key: %v", err)
	}
	if _, err := service.UpdateSession(authenticatedTestContext(user.ID), update); err != nil || devices.user != (gocql.UUID{}) {
		t.Fatalf("sign out retained key: %v", err)
	}
	if _, err := service.CreateSession(ctx, request); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("revoked key logged in: %v", err)
	}
}

func TestSSHDeviceFailures(t *testing.T) {
	for _, name := range []string{"forged", "disabled", "deleted account", "storage failure", "different account", "wrong session owner", "revocation failure"} {
		t.Run(name, func(t *testing.T) {
			user := db.User{ID: gocql.TimeUUID(), GitHubID: 123}
			secret := strings.Repeat("s", 32)
			devices := &deviceTestStore{user: user.ID}
			store := &deviceSessionStore{session: db.Session{ID: gocql.TimeUUID(), UserID: user.ID, SSHFingerprint: deviceTestKey}}
			users := &testUserStore{user: user}
			service := &SessionService{cfg: &Config{logger: slog.Default(), signingKey: apiTestSigningKey, sshDeviceSecret: secret}, devices: devices, store: store, tokens: &testInternalRefreshTokenStore{}, users: users, verifyGitHubToken: func(context.Context, string) (githubauth.User, error) { return githubauth.User{ID: 123}, nil }}
			req := &sessionsV1.CreateSessionRequest{}
			ctx := deviceContext(secret)
			want := codes.Unauthenticated
			switch name {
			case "forged":
				ctx = deviceContext("bad")
			case "disabled":
				service.cfg.sshDeviceSecret = ""
			case "deleted account":
				users.user = db.User{}
				want = codes.NotFound
			case "storage failure":
				devices.err = errors.New("offline")
				want = codes.Internal
			case "different account":
				devices.user = gocql.TimeUUID()
				users.users = map[gocql.UUID]db.User{devices.user: {ID: devices.user}}
				req.GithubAccessToken = "oauth"
				req.GithubAccessTokenExpiresAt, req.GithubRefreshTokenExpiresAt = "0", "0"
				want = codes.AlreadyExists
			case "wrong session owner", "revocation failure":
				ctx = authenticatedTestContext(user.ID)
				if name == "wrong session owner" {
					store.session.UserID = gocql.TimeUUID()
					want = codes.PermissionDenied
				} else {
					devices.err = errors.New("offline")
					want = codes.Internal
				}
				_, err := service.UpdateSession(ctx, &sessionsV1.UpdateSessionRequest{SessionId: store.session.ID.String()})
				if status.Code(err) != want || devices.user != user.ID || !store.session.SignedOutAt.IsZero() {
					t.Fatalf("unsafe sign out: %v", err)
				}
				return
			}
			if _, err := service.CreateSession(ctx, req); status.Code(err) != want {
				t.Fatalf("wanted %v, got %v", want, err)
			}
		})
	}
}

func TestSSHDeviceRefreshAfterSevenDays(t *testing.T) {
	// Device recognition issues a fresh session even after the old refresh token expires.
	user := db.User{ID: gocql.TimeUUID(), GitHubID: 123}
	service := &SessionService{cfg: &Config{logger: slog.Default(), signingKey: apiTestSigningKey, sshDeviceSecret: apiTestSigningKey}, devices: &deviceTestStore{user: user.ID}, store: &testSessionStore{}, tokens: &testInternalRefreshTokenStore{token: db.InternalRefreshToken{UserID: user.ID, Token: "expired", Expiration: time.Now().Add(-time.Hour)}}, users: &testUserStore{user: user}}
	response, err := service.CreateSession(deviceContext(apiTestSigningKey), &sessionsV1.CreateSessionRequest{})
	if err != nil || response.InternalRefreshToken == "expired" {
		t.Fatalf("remembered key could not renew expired credentials: %v", err)
	}
}

func TestSSHKeyCanBeReusedAfterAccountDeletion(t *testing.T) {
	user := db.User{ID: gocql.TimeUUID(), GitHubID: 123}
	devices := &deviceTestStore{user: gocql.TimeUUID()}
	service := &SessionService{devices: devices, users: &testUserStore{user: user}}
	remembered, err := service.rememberSSHDevice(context.Background(), deviceTestKey, user.ID)
	if err != nil || !remembered || devices.user != user.ID {
		t.Fatalf("deleted account kept key: %v", err)
	}
}
