package main

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	dmsv1 "github.com/tobib-dev/frnkstn-proto/dms/v1"
	friendsv1 "github.com/tobib-dev/frnkstn-proto/friends/v1"
	notificationsv1 "github.com/tobib-dev/frnkstn-proto/notifications/v1"
	sessionsV1 "github.com/tobib-dev/frnkstn-proto/sessions/v1"
	usersV1 "github.com/tobib-dev/frnkstn-proto/users/v1"
	"google.golang.org/grpc"
)

type signInTestSessionServer struct {
	sessionsV1.UnimplementedSessionServiceServer
	usersV1.UnimplementedUserServiceServer
	dmsv1.UnimplementedDMServiceServer
	friendsv1.UnimplementedFriendServiceServer
	notificationsv1.UnimplementedN10NServiceServer
	requestedMessages bool
	subscribed        bool
}

func (*signInTestSessionServer) GetUserByGHID(
	context.Context,
	*usersV1.GetUserByGHIDRequest,
) (*usersV1.GetUserByGHIDResponse, error) {
	return &usersV1.GetUserByGHIDResponse{UserId: "test-user", Username: "alice"}, nil
}

func (*signInTestSessionServer) GetUser(context.Context, *usersV1.GetUserRequest) (*usersV1.GetUserResponse, error) {
	return &usersV1.GetUserResponse{UserId: "test-user", Username: "alice", Timezone: "America/Chicago", Location: "Chicago"}, nil
}

func TestHomeUsesSavedTimezone(t *testing.T) {
	home := newHomeModel(80, 24)
	home.setTimezone()
	if home.location != time.UTC {
		t.Fatalf("missing timezone should display UTC: %v", home.location)
	}
	home.user.timezone = "America/Chicago"
	home.setTimezone()
	if home.location.String() != "America/Chicago" || home.messages.location != home.location {
		t.Fatalf("saved timezone was not applied: %v", home.location)
	}
}

func (*signInTestSessionServer) GetSession(
	context.Context,
	*sessionsV1.GetSessionRequest,
) (*sessionsV1.GetSessionResponse, error) {
	return &sessionsV1.GetSessionResponse{SessionId: "test-session", UserId: "test-user"}, nil
}

func (*signInTestSessionServer) CreateSession(
	context.Context,
	*sessionsV1.CreateSessionRequest,
) (*sessionsV1.CreateSessionResponse, error) {
	return &sessionsV1.CreateSessionResponse{
		SessionId:            "test-session",
		UserId:               "test-user",
		InternalAccessToken:  "access",
		InternalRefreshToken: "refresh",
		InternalAccessTokenExpiresAt: time.Now().Add(
			time.Hour,
		).Format(
			time.RFC3339Nano,
		),
	}, nil
}

func (s *signInTestSessionServer) GetMessagesByUser(
	_ context.Context,
	req *dmsv1.GetMessagesByUserRequest,
) (*dmsv1.GetMessagesByUserResponse, error) {
	s.requestedMessages = true
	return &dmsv1.GetMessagesByUserResponse{Items: []*dmsv1.DirectMessageMetadata{{DmId: "friendship"}}}, nil
}

func (*signInTestSessionServer) GetFriends(
	context.Context,
	*friendsv1.GetFriendsRequest,
) (*friendsv1.GetFriendsResponse, error) {
	return &friendsv1.GetFriendsResponse{Items: []*friendsv1.GetFriendsItem{{
		FriendshipId: "friendship", FriendUsername: "bob", Status: "accepted",
	}}}, nil
}

func (s *signInTestSessionServer) Subscribe(
	req *notificationsv1.SubscribeRequest,
	_ grpc.ServerStreamingServer[notificationsv1.SubscribeResponse],
) error {
	s.subscribed = true
	return nil
}

func TestSuccessfulSignInOpensHome(t *testing.T) {
	mockGitHubUser(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	service := &signInTestSessionServer{}
	sessionsV1.RegisterSessionServiceServer(server, service)
	usersV1.RegisterUserServiceServer(server, service)
	dmsv1.RegisterDMServiceServer(server, service)
	friendsv1.RegisterFriendServiceServer(server, service)
	notificationsv1.RegisterN10NServiceServer(server, service)
	t.Cleanup(server.Stop)
	go server.Serve(listener)
	apiAddress := listener.Addr().String()

	m := mainModel{
		state: signInView, width: 80, height: 24,
		signIn: newSignInModel(80, 24, "test-client", apiAddress),
		home:   newHomeModel(80, 24),
	}
	updated, cmd := m.Update(signInSuccessMsg{token: githubTokenInfo{AccessToken: "test-token"}})
	if cmd == nil {
		t.Fatal("expected home navigation command")
	}
	updated, cmd = updated.Update(cmd())
	updated, cmd = updated.Update(cmd())
	updated, cmd = updated.Update(cmd())
	updated, cmd = updated.Update(cmd())
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 5 {
		t.Fatal("sign-in did not schedule home data fetches")
	}
	updated, _ = updated.Update(batch[1]())
	updated, _ = updated.Update(batch[2]())
	updated, _ = updated.Update(batch[3]())
	home := updated.(mainModel)
	if home.state != homeView ||
		home.signIn.token.AccessToken != "test-token" ||
		home.signIn.session.sessionID != "test-session" {
		t.Fatal("successful sign-in did not open home with the token retained")
	}
	view := home.View().Content
	for _, label := range []string{
		"Sign in successful",
		"Messages",
		"Servers",
		"Friends",
		"Notifications",
		"Profile",
		"Sign out",
		"Exit",
	} {
		if !strings.Contains(view, label) {
			t.Errorf("home view is missing %q", label)
		}
	}
	if len(home.home.list.Items()) != 7 {
		t.Fatal("expected exactly seven home options")
	}
	if !service.requestedMessages || home.home.messages.loading {
		t.Fatal("messages were not fetched during sign-in")
	}
	if !service.subscribed {
		t.Fatal("notifications were not polled during sign-in")
	}
	messagesView := home.home.messages.View()
	if !strings.Contains(messagesView, "bob") || strings.Contains(messagesView, "friendship") {
		t.Fatalf("message list did not use the friend's name: %q", messagesView)
	}
}

func TestHomeExitQuits(t *testing.T) {
	m := newHomeModel(80, 24)
	m.list.Select(6)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected exit command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("exit did not quit")
	}
}

func TestHomeCountersCountDistinctConversationsAndNotifications(t *testing.T) {
	m := newHomeModel(80, 24)
	m, _ = m.Update(notificationsPolledMsg{items: []notificationItem{
		{kind: messageNotification, message: &notificationsv1.MsgN10NItem{Id: "message-1", AuthorId: "friend-1"}},
		{kind: messageNotification, message: &notificationsv1.MsgN10NItem{Id: "message-2", AuthorId: "friend-1"}},
		{kind: messageNotification, message: &notificationsv1.MsgN10NItem{Id: "message-3", AuthorId: "friend-2"}},
		{kind: friendNotification, friend: &notificationsv1.FriendN10NItem{Id: "friend"}},
	}})

	if got := m.list.Items()[0].(homeItem).Title(); got != "Messages (2)" {
		t.Fatalf("unexpected message counter: %q", got)
	}
	if got := m.list.Items()[3].(homeItem).Title(); got != "Notifications (4)" {
		t.Fatalf("unexpected notification counter: %q", got)
	}
}
