package main

import (
	"context"
	"net"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	friendsv1 "github.com/tobib-dev/frnkstn-proto/friends/v1"
	notificationsv1 "github.com/tobib-dev/frnkstn-proto/notifications/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type acceptingFriendNotificationServer struct {
	notificationTestServer
	friendsv1.UnimplementedFriendServiceServer
	request *friendsv1.AcceptFriendRequest
	fail    bool
}

func (s *acceptingFriendNotificationServer) AcceptFriend(_ context.Context, req *friendsv1.AcceptFriendRequest) (*friendsv1.AcceptFriendResponse, error) {
	s.request = req
	if s.fail {
		return nil, status.Error(codes.PermissionDenied, "not allowed")
	}
	return &friendsv1.AcceptFriendResponse{Status: "accepted"}, nil
}

func TestAcceptFriendRequestFromNotification(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "failure"
		}
		t.Run(name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			server := grpc.NewServer()
			service := &acceptingFriendNotificationServer{fail: fail}
			item := &notificationsv1.FriendN10NItem{Id: "notification", FriendshipId: "friendship", FriendId: "sender", RecipientId: "recipient", FriendName: "Alice", Status: "pending"}
			service.friends = []*notificationsv1.FriendN10NItem{item}
			notificationsv1.RegisterN10NServiceServer(server, service)
			friendsv1.RegisterFriendServiceServer(server, service)
			t.Cleanup(server.Stop)
			go server.Serve(listener)
			_, port, _ := net.SplitHostPort(listener.Addr().String())
			m := newNotificationsModel("recipient", bearerToken{}, port)
			m.loading = false
			m.items = []notificationItem{{kind: friendNotification, friend: item}}
			enter := tea.KeyPressMsg{Code: tea.KeyEnter}
			m, _ = m.Update(enter)
			if !strings.Contains(m.View(), "Accept friend request") {
				t.Fatal("pending request has no accept action")
			}
			m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
			m, cmd := m.Update(enter)
			if cmd == nil || !m.updating {
				t.Fatal("accept action did not start")
			}
			m, _ = m.Update(cmd())
			if service.request == nil || service.request.GetFriendshipId() != "friendship" || service.request.GetFriendId() != "sender" {
				t.Fatalf("wrong friend accepted: %v", service.request)
			}
			if fail {
				if len(m.items) != 1 || len(service.updated) != 0 || !strings.Contains(m.View(), "Could not accept") {
					t.Fatal("failed acceptance dismissed the notification")
				}
			} else if len(m.items) != 0 || len(service.updated) != 1 || service.updated[0] != "notification" {
				t.Fatal("accepted notification was not marked seen")
			}
		})
	}
}

func TestAcceptedFriendNotificationHasNoAcceptAction(t *testing.T) {
	m := newNotificationsModel("recipient", bearerToken{}, "")
	m.items = []notificationItem{{kind: friendNotification, friend: &notificationsv1.FriendN10NItem{Status: "accepted"}}}
	m.selected = 0
	if strings.Contains(m.View(), "Accept friend request") {
		t.Fatal("accepted request offered acceptance")
	}
}
