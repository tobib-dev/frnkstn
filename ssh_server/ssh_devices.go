package main

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/ssh"
	usersV1 "github.com/tobib-dev/frnkstn-proto/users/v1"
	gossh "golang.org/x/crypto/ssh"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type deviceSignInMsg struct {
	session sessionInfo
	user    userInfo
}
type deviceUnknownMsg struct{}

func (m signInModel) resumeDevice() tea.Cmd {
	if m.sshFingerprint == "" {
		return nil
	}
	return func() tea.Msg {
		session, err := createSession(githubTokenInfo{}, "", m.grpcPort, m.sshFingerprint, m.sshDeviceSecret)
		if status.Code(err) == codes.Unauthenticated || status.Code(err) == codes.NotFound {
			return deviceUnknownMsg{}
		}
		if err != nil {
			return signInFailureMsg{error: err}
		}
		conn, err := newGRPCClient("localhost:" + m.grpcPort)
		if err != nil {
			return signInFailureMsg{error: err}
		}
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
		defer cancel()
		response, err := usersV1.NewUserServiceClient(conn).GetUser(bearerContext(ctx, session.internalAccessToken), &usersV1.GetUserRequest{})
		if err != nil {
			return signInFailureMsg{error: err}
		}
		if response.UserId != session.userID {
			return signInFailureMsg{error: fmt.Errorf("invalid remembered user response")}
		}
		return deviceSignInMsg{session: session, user: userInfo{userID: response.UserId, name: response.Name, username: response.Username}}
	}
}

// Accept unknown keys for onboarding; SSH verifies possession before a session is opened.
func sshAuthentication(server *ssh.Server) error {
	server.PublicKeyHandler = func(_ ssh.Context, _ ssh.PublicKey) bool { return true }
	server.KeyboardInteractiveHandler = func(_ ssh.Context, _ gossh.KeyboardInteractiveChallenge) bool { return true }
	return nil
}
