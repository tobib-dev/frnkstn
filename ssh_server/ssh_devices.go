package main

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/ssh"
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
		session, err := createSession(githubTokenInfo{}, "", m.apiAddress, m.sshFingerprint, m.sshDeviceSecret)
		if status.Code(err) == codes.Unauthenticated || status.Code(err) == codes.NotFound {
			return deviceUnknownMsg{}
		}
		if err != nil {
			return signInFailureMsg{error: err}
		}
		user, err := currentUser(session.internalAccessToken, m.apiAddress)
		if err != nil {
			return signInFailureMsg{error: err}
		}
		if user.userID != session.userID {
			return signInFailureMsg{error: fmt.Errorf("invalid remembered user response")}
		}
		return deviceSignInMsg{session: session, user: user}
	}
}

// Accept unknown keys for onboarding; SSH verifies possession before a session is opened.
func sshAuthentication(server *ssh.Server) error {
	server.PublicKeyHandler = func(_ ssh.Context, _ ssh.PublicKey) bool { return true }
	server.KeyboardInteractiveHandler = func(_ ssh.Context, _ gossh.KeyboardInteractiveChallenge) bool { return true }
	return nil
}
