package main

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/gocql/gocql"
	dmsv1 "github.com/tobib-dev/frnkstn-proto/dms/v1"
	friendsv1 "github.com/tobib-dev/frnkstn-proto/friends/v1"
	notificationsv1 "github.com/tobib-dev/frnkstn-proto/notifications/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type messagesTestServer struct {
	dmsv1.UnimplementedDMServiceServer
	friendsv1.UnimplementedFriendServiceServer
	requestedMessages bool
	requestedDM       string
	subscribedDM      string
	subscribedAt      time.Time
	incomingID        string
	sent              *dmsv1.DirectMessageItem
	readMessageIDs    []string
}

func (s *messagesTestServer) GetMessagesByUser(
	_ context.Context,
	req *dmsv1.GetMessagesByUserRequest,
) (*dmsv1.GetMessagesByUserResponse, error) {
	s.requestedMessages = true
	return &dmsv1.GetMessagesByUserResponse{Items: []*dmsv1.DirectMessageMetadata{{
		DmId: "existing-friendship", LastMessageTime: timestamppb.New(time.Unix(1, 0)),
	}}}, nil
}

func (s *messagesTestServer) GetFriends(
	_ context.Context,
	req *friendsv1.GetFriendsRequest,
) (*friendsv1.GetFriendsResponse, error) {
	return &friendsv1.GetFriendsResponse{Items: []*friendsv1.GetFriendsItem{
		{
			UserId:         "user",
			FriendshipId:   "new-friendship",
			FriendId:       "friend",
			FriendUsername: "bob",
			Status:         "accepted",
		},
		{
			UserId:         "user",
			FriendshipId:   "existing-friendship",
			FriendId:       "existing-friend",
			FriendUsername: "alice",
			Status:         "accepted",
		},
	}}, nil
}

func (s *messagesTestServer) SendMessages(
	_ context.Context,
	req *dmsv1.SendMessagesRequest,
) (*dmsv1.SendMessagesResponse, error) {
	s.sent = req.GetItem()
	return &dmsv1.SendMessagesResponse{Item: &dmsv1.DirectMessageItem{
		DmId:       s.sent.GetDmId(),
		MessageId:  gocql.TimeUUID().String(),
		AuthorId:   "user",
		ReceiverId: s.sent.GetReceiverId(),
		Content:    s.sent.GetContent(),
	}}, nil
}

func (s *messagesTestServer) GetMessages(
	_ context.Context,
	req *dmsv1.GetMessagesRequest,
) (*dmsv1.GetMessagesResponse, error) {
	s.requestedDM = req.GetItem().GetDmId()
	return &dmsv1.GetMessagesResponse{Items: []*dmsv1.DirectMessageItem{
		{
			DmId:       s.requestedDM,
			MessageId:  gocql.TimeUUID().String(),
			AuthorId:   "friend",
			ReceiverId: "user",
			Content:    "hello from them",
		},
		{
			DmId: s.requestedDM,
			MessageId: gocql.UUIDFromTime(
				time.Unix(
					2,
					0,
				),
			).String(),
			AuthorId:   "user",
			ReceiverId: "friend",
			Content:    "hello from me",
		},
	}}, nil
}

func (s *messagesTestServer) MarkMessagesRead(
	_ context.Context,
	req *dmsv1.MarkMessagesReadRequest,
) (*dmsv1.MarkMessagesReadResponse, error) {
	s.readMessageIDs = append(s.readMessageIDs, req.GetMessageIds()...)
	return &dmsv1.MarkMessagesReadResponse{}, nil
}

func (s *messagesTestServer) SubscribeMessages(
	req *dmsv1.SubscribeMessagesRequest,
	stream grpc.ServerStreamingServer[dmsv1.DirectMessageItem],
) error {
	s.subscribedDM = req.GetDmId()
	s.subscribedAt = req.GetLastMsgTime().AsTime()
	s.incomingID = gocql.UUIDFromTime(s.subscribedAt.Add(time.Second)).String()
	return stream.Send(
		&dmsv1.DirectMessageItem{
			DmId:       req.GetDmId(),
			MessageId:  s.incomingID,
			AuthorId:   "friend",
			ReceiverId: "user",
			Content:    "live message",
		},
	)
}

func TestMessagesListRefreshesWhileBrowsing(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	service := &messagesTestServer{}
	server := grpc.NewServer()
	dmsv1.RegisterDMServiceServer(server, service)
	friendsv1.RegisterFriendServiceServer(server, service)
	t.Cleanup(server.Stop)
	go server.Serve(listener)

	home := newHomeModel(80, 24)
	home.user = userInfo{userID: "user"}
	home.apiAddress = listener.Addr().String()
	home.state = homeViewingMessages
	home.messages = newMessagesModel(80, 24, "user", bearerToken{}, home.apiAddress)
	home.messages, _ = home.messages.Update(messagesLoadedMsg{})
	for range 2 {
		updated, cmd := home.Update(notificationsPollTickMsg{})
		home = updated
		batch, ok := cmd().(tea.BatchMsg)
		if !ok || len(batch) != 3 {
			t.Fatal("notification poll did not schedule conversation and friend refreshes")
		}
		home, _ = home.Update(batch[1]())
		home, _ = home.Update(batch[2]())
		if home.state != homeViewingMessages || home.messages.state != messagesBrowsing {
			t.Fatal("refresh navigated away from the messages list")
		}
		if !service.requestedMessages || len(home.messages.list.Items()) != 2 ||
			!strings.Contains(home.View().Content, "alice") {
			t.Fatal("incoming conversation was not displayed with its friend's name")
		}
	}

	for _, state := range []messagesState{
		messagesChoosingFriend, messagesComposing, messagesSending,
	} {
		home.messages.state = state
		home.messages.input.SetValue("draft")
		home, cmd := home.Update(notificationsPollTickMsg{})
		if _, batched := cmd().(tea.BatchMsg); batched {
			t.Fatalf("poll refreshed messages in state %v", state)
		}
		if home.messages.state != state || home.messages.input.Value() != "draft" {
			t.Fatalf("poll disturbed the message editor in state %v", state)
		}
	}
	home.messages.state = messagesViewingConversation
	home.messages.input.SetValue("draft")
	home, cmd := home.Update(notificationsPollTickMsg{})
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatal("open conversation did not schedule a friend presence refresh")
	}
	home, _ = home.Update(batch[1]())
	if home.messages.state != messagesViewingConversation || home.messages.input.Value() != "draft" {
		t.Fatal("presence refresh disturbed the open conversation")
	}
}

func TestMessagesRefreshPreservesSelectionAndConversation(t *testing.T) {
	model := newMessagesModel(80, 24, "user", bearerToken{}, "")
	previous := &dmsv1.DirectMessageMetadata{DmId: "previous"}
	model, _ = model.Update(messagesLoadedMsg{items: []*dmsv1.DirectMessageMetadata{previous}})
	model.list.Select(1)
	refreshed := messagesLoadedMsg{items: []*dmsv1.DirectMessageMetadata{
		{DmId: "incoming"}, previous,
	}}
	model, _ = model.Update(refreshed)
	if selected := model.list.SelectedItem().(directMessageListItem); selected.metadata.GetDmId() != "previous" {
		t.Fatal("background refresh changed the selected conversation")
	}

	model, _ = model.openConversation(previous)
	model.input.SetValue("draft")
	model.errorText = "conversation status"
	for _, msg := range []tea.Msg{refreshed, messagesLoadFailedMsg{}, messageFriendsLoadFailedMsg{}} {
		model, _ = model.Update(msg)
		if !model.loading || model.state != messagesViewingConversation ||
			model.selectedDM != previous || model.input.Value() != "draft" ||
			model.errorText != "conversation status" {
			t.Fatal("list refresh disturbed a conversation opened while the refresh was in flight")
		}
	}
}

func TestMessagesOptionLoadsMetadataAndStartsMessage(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	service := &messagesTestServer{}
	server := grpc.NewServer()
	dmsv1.RegisterDMServiceServer(server, service)
	friendsv1.RegisterFriendServiceServer(server, service)
	t.Cleanup(server.Stop)
	go server.Serve(listener)
	apiAddress := listener.Addr().String()

	home := newHomeModel(80, 24)
	home.user = userInfo{userID: "user"}
	home.apiAddress = apiAddress
	home.list.Select(0)
	home, cmd := home.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || home.state != homeViewingMessages {
		t.Fatal("Messages did not start loading")
	}
	home, _ = home.Update(cmd())
	view := home.View().Content
	if !service.requestedMessages ||
		!strings.Contains(
			view,
			"New Message",
		) ||
		!strings.Contains(
			view,
			"existing-friendship",
		) {
		t.Fatalf("messages were not loaded: requested=%v view=%q", service.requestedMessages, view)
	}

	home, cmd = home.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || home.messages.state != messagesChoosingFriend {
		t.Fatal("New Message did not load friends")
	}
	home, _ = home.Update(cmd())
	if !strings.Contains(home.View().Content, "bob") {
		t.Fatal("accepted friend was not listed")
	}
	home, _ = home.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	home.messages.input.SetValue("hello")
	home, cmd = home.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || home.messages.state != messagesSending {
		t.Fatal("message was not submitted")
	}
	home, cmd = home.Update(cmd())
	if service.sent == nil ||
		service.sent.GetDmId() != "new-friendship" ||
		service.sent.GetAuthorId() != "user" ||
		service.sent.GetReceiverId() != "friend" ||
		service.sent.GetContent() != "hello" {
		t.Fatalf("unexpected sent message: %+v", service.sent)
	}
	home, _ = home.Update(cmd())
	home.messages.list.Select(0)
	home, cmd = home.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	home, _ = home.Update(cmd())
	home.messages.friends.Select(1)
	home, _ = home.Update(notificationsPolledMsg{items: []notificationItem{{
		kind: messageNotification,
		message: &notificationsv1.MsgN10NItem{
			Id:       "notification",
			AuthorId: "existing-friend",
		},
	}}})
	if got := home.messageCounter.Load(); got != 1 {
		t.Fatalf("incoming conversation was not counted: %d", got)
	}
	home, cmd = home.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil ||
		home.messages.state != messagesViewingConversation ||
		home.messages.selectedDM.GetDmId() != "existing-friendship" {
		t.Fatal("selecting an existing friend did not open the previous conversation")
	}
	if got := home.messageCounter.Load(); got != 0 {
		t.Fatalf("opening a conversation did not clear its message count: %d", got)
	}
}

func TestOpeningConversationDisplaysHistoryAndIncomingMessage(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	service := &messagesTestServer{}
	server := grpc.NewServer()
	dmsv1.RegisterDMServiceServer(server, service)
	t.Cleanup(server.Stop)
	go server.Serve(listener)
	apiAddress := listener.Addr().String()

	model := newMessagesModel(80, 24, "user", bearerToken{}, apiAddress)
	model, _ = model.Update(messageFriendsLoadedMsg{items: []*friendsv1.GetFriendsItem{{
		UserId: "user", FriendshipId: "friendship", FriendId: "friend", FriendUsername: "bob", Status: "accepted",
		FriendLocation: "Chicago, IL", FriendOnline: true,
	}}})
	model, _ = model.Update(messagesLoadedMsg{items: []*dmsv1.DirectMessageMetadata{{
		DmId: "friendship", LastMessageTime: timestamppb.New(time.Unix(1, 0)),
	}}})
	model.list.Select(1)
	model, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || model.state != messagesViewingConversation {
		t.Fatal("conversation did not start loading")
	}

	model, cmd = model.Update(cmd())
	if cmd == nil || service.requestedDM != "friendship" {
		t.Fatal("conversation history was not loaded")
	}
	model, cmd = model.Update(cmd())
	if cmd == nil || model.subscription == nil {
		t.Fatal("message subscription was not started")
	}
	if len(service.readMessageIDs) != 1 {
		t.Fatalf("displayed incoming history was not marked read: %v", service.readMessageIDs)
	}
	model, cmd = model.Update(cmd())
	if cmd == nil || service.subscribedDM != "friendship" {
		t.Fatal("next stream receive was not scheduled")
	}
	if !model.subscription.firstResponseLogged {
		t.Fatal("message subscription did not record its first response")
	}
	if !service.subscribedAt.After(time.Unix(1, 0)) {
		t.Fatalf("subscription used stale cursor: %v", service.subscribedAt)
	}
	incomingTime, _ := messageTime(&dmsv1.DirectMessageItem{MessageId: service.incomingID})
	if !model.selectedDM.GetLastMessageTime().AsTime().Equal(incomingTime) {
		t.Fatalf(
			"cursor was not advanced to incoming message: got %v want %v",
			model.selectedDM.GetLastMessageTime().AsTime(),
			incomingTime,
		)
	}
	view := model.View()
	for _, text := range []string{
		"bob",
		"Online · Chicago, IL",
		"hello from me",
		"hello from them",
		"live message",
	} {
		if !strings.Contains(view, text) {
			t.Fatalf("conversation view missing %q: %q", text, view)
		}
	}
	if strings.Contains(view, "Conversation with") {
		t.Fatal("conversation heading still contains the old prefix")
	}
	model.friendsByDM["friendship"].FriendOnline = false
	if !strings.Contains(model.View(), "Offline · Chicago, IL") {
		t.Fatal("conversation heading did not reflect the friend's offline status")
	}
	if !strings.Contains(view, "Message:\n") {
		t.Fatalf("conversation is missing the reply input: %q", view)
	}
	model, _ = model.Update(cmd())
	if len(service.readMessageIDs) != 2 || service.readMessageIDs[1] != service.incomingID {
		t.Fatalf("displayed live message was not marked read: %v", service.readMessageIDs)
	}

	model.input.SetValue("reply from conversation")
	model, cmd = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || !model.sending || model.state != messagesViewingConversation {
		t.Fatal("conversation reply was not submitted")
	}
	model, _ = model.Update(cmd())
	if model.sending ||
		model.state != messagesViewingConversation ||
		model.input.Value() != "" ||
		service.sent.GetDmId() != "friendship" {
		t.Fatal("conversation reply did not complete in the open thread")
	}
	if !strings.Contains(model.View(), "reply from conversation") {
		t.Fatal("sent conversation reply was not displayed")
	}
	model, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if model.state != messagesBrowsing || model.subscription != nil {
		t.Fatal("leaving conversation did not close the subscription")
	}
}
