package main

import (
	"context"
	"errors"
	sessionsV1 "github.com/tobib-dev/frnkstn-proto/sessions/v1"
	github "github.com/tobib-dev/frnkstn/internal/github"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	usersV1 "github.com/tobib-dev/frnkstn-proto/users/v1"
	"google.golang.org/grpc"
)

type usernameTestServer struct {
	usersV1.UnimplementedUserServiceServer
	sessionsV1.UnimplementedSessionServiceServer
	calls    []string
	username string
	name     string
	timezone string
	location string
}

func (s *usernameTestServer) CreateUser(
	_ context.Context,
	req *usersV1.CreateUserRequest,
) (*usersV1.CreateUserResponse, error) {
	s.calls = append(s.calls, "create user")
	s.username = req.Username
	s.name = req.Name
	s.timezone = req.Timezone
	s.location = req.Location
	if req.GithubUserId != "123" {
		return nil, status.Error(codes.Unauthenticated, "missing token")
	}
	return &usersV1.CreateUserResponse{UserId: "new-user"}, nil
}

func (s *usernameTestServer) GetUser(context.Context, *usersV1.GetUserRequest) (*usersV1.GetUserResponse, error) {
	s.calls = append(s.calls, "get profile")
	return &usersV1.GetUserResponse{UserId: "new-user", Name: s.name, Username: s.username, Timezone: s.timezone, Location: s.location}, nil
}

func (s *usernameTestServer) GetUserByGHID(
	_ context.Context,
	req *usersV1.GetUserByGHIDRequest,
) (*usersV1.GetUserByGHIDResponse, error) {
	s.calls = append(s.calls, "get user")
	if req.GithubUserId != "123" {
		return nil, status.Error(codes.Unauthenticated, "missing token")
	}
	return nil, status.Error(codes.NotFound, "user not found")
}
func (s *usernameTestServer) CreateSession(
	_ context.Context,
	req *sessionsV1.CreateSessionRequest,
) (*sessionsV1.CreateSessionResponse, error) {
	s.calls = append(s.calls, "create session")
	if req.GithubAccessToken != "test-token" {
		return nil, status.Error(codes.InvalidArgument, "wrong token")
	}
	return &sessionsV1.CreateSessionResponse{
		SessionId:            "session",
		UserId:               "new-user",
		InternalAccessToken:  "access",
		InternalRefreshToken: "refresh",
		InternalAccessTokenExpiresAt: time.Now().Add(
			time.Hour,
		).Format(
			time.RFC3339Nano,
		),
	}, nil
}

func TestNewUserCreatesAccountBeforeHome(t *testing.T) {
	mockGitHubUser(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	users := &usernameTestServer{}
	usersV1.RegisterUserServiceServer(server, users)
	sessionsV1.RegisterSessionServiceServer(server, users)
	t.Cleanup(server.Stop)
	go server.Serve(listener)
	apiAddress := listener.Addr().String()
	m := newSignInModel(80, 24, "client", apiAddress)
	m, cmd := m.Update(signInSuccessMsg{token: githubTokenInfo{AccessToken: "test-token"}})
	m, _ = m.Update(cmd())
	if !reflect.DeepEqual(users.calls, []string{"get user"}) {
		t.Fatalf("session created before account: %v", users.calls)
	}
	if m.state != signInUsername ||
		!m.username.nameInput.Focused() ||
		!strings.Contains(
			m.View().Content,
			"enter username",
		) {
		t.Fatal("new user did not get a focused username prompt")
	}
	m.username.nameInput.SetValue("  Alice Example  ")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.username.input.Focused() || m.username.nameInput.Focused() {
		t.Fatal("Enter did not move to username")
	}
	m.username.input.SetValue("  alice  ")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.username.timezoneInput.Focused() {
		t.Fatal("Enter did not move to timezone")
	}
	m.username.timezoneInput.SetValue(" America/Chicago ")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.username.locationInput.Focused() {
		t.Fatal("Enter did not move to location")
	}
	m.username.locationInput.SetValue(" Chicago, IL ")
	m, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || !m.username.submitting {
		t.Fatal("expected account creation command")
	}
	_, duplicate := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if duplicate != nil {
		t.Fatal("submitted account twice")
	}
	m, cmd = m.Update(cmd())
	if m.user.userID != "new-user" ||
		users.username != "alice" ||
		users.name != "Alice Example" ||
		users.timezone != "America/Chicago" ||
		users.location != "Chicago, IL" ||
		m.user.name != "Alice Example" {
		t.Fatal("account creation did not retain user or submit trimmed username")
	}
	if cmd == nil {
		t.Fatal("expected home navigation")
	}
	m, cmd = m.Update(cmd())
	m, cmd = m.Update(cmd())
	if m.session.userID != "new-user" ||
		!reflect.DeepEqual(
			users.calls,
			[]string{
				"get user",
				"create user",
				"create session",
				"get profile",
			},
		) {
		t.Fatalf("wrong session or call order: %v", users.calls)
	}
	if _, ok := cmd().(SwitchToHomeMsg); !ok {
		t.Fatal("account creation did not navigate home")
	}
}

func TestUsernameValidationAndRetry(t *testing.T) {
	m := newUsernameModel("7789", github.User{ID: 123})
	m, _ = m.focus(1)
	m.nameInput.SetValue("Alice Example")
	m.input.SetValue("   ")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.submitting || !strings.Contains(m.View(), "Username is required") {
		t.Fatal("blank username was accepted")
	}
	m.input.SetValue("alice")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.timezoneInput.SetValue("invalid/timezone")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.locationInput.SetValue("Chicago")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.submitting || !strings.Contains(m.View(), "valid IANA timezone") {
		t.Fatal("invalid timezone was accepted")
	}
	m.timezoneInput.SetValue("America/Chicago")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.locationInput.SetValue("   ")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.submitting || !strings.Contains(m.View(), "Location is required") {
		t.Fatal("blank location was accepted")
	}
	m.locationInput.SetValue("Chicago")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m, _ = m.Update(usernameFailedMsg{err: errors.New("private backend detail")})
	if m.submitting ||
		!m.input.Focused() ||
		m.input.Value() != "alice" ||
		m.nameInput.Value() != "Alice Example" {
		t.Fatal("failed submission cannot be edited and retried")
	}
	if !strings.Contains(m.View(), "Please try again") || strings.Contains(m.View(), "private backend detail") {
		t.Fatal("unexpected error message")
	}
}

func TestAccountNameRequiredAndFieldNavigation(t *testing.T) {
	m := newUsernameModel("7789", github.User{ID: 123, Name: "GitHub Name"})
	m.nameInput.Focus()
	m.nameInput.SetValue("  ")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.submitting || !strings.Contains(m.View(), "Name is required") || !m.nameInput.Focused() {
		t.Fatal("blank name was accepted")
	}
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !m.input.Focused() || m.nameInput.Focused() {
		t.Fatal("Tab did not focus username")
	}
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if !m.nameInput.Focused() || m.input.Focused() {
		t.Fatal("Shift+Tab did not focus name")
	}
}
