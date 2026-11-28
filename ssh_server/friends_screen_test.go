package main

import (
	"strings"
	"testing"

	friendsv1 "github.com/tobib-dev/frnkstn-proto/friends/v1"
)

func TestFriendsScreenListsFriendsAndPendingRequests(t *testing.T) {
	m := newFriendsModel(80, 32, "recipient", bearerToken{}, "")
	incoming := &friendsv1.GetFriendsItem{UserId: "sender", FriendId: "recipient", FriendUsername: "Alice", Status: "pending"}
	m, _ = m.Update(pendingFriendRequestsLoadedMsg{items: []*friendsv1.GetFriendsItem{
		{FriendUsername: "Bob", Status: "accepted"}, incoming,
		{UserId: "recipient", FriendUsername: "Carol", Status: "pending"},
	}})
	for _, label := range []string{"Bob", "Alice", "Carol", "Pending · incoming request", "Pending · sent request"} {
		if !strings.Contains(m.View(), label) {
			t.Fatalf("friends screen is missing %q", label)
		}
	}
	m.selected = incoming
	if !strings.Contains(m.View(), "Accept") {
		t.Fatal("incoming request cannot be accepted")
	}
}

func TestAcceptedNotificationOpensFriends(t *testing.T) {
	m := newHomeModel(80, 24)
	m.state = homeViewingNotifications
	m.notifications = newNotificationsModel("recipient", bearerToken{}, "")
	m.notifications.items = []notificationItem{{kind: friendNotification}}
	m, cmd := m.Update(notificationUpdatedMsg{index: 0, openFriends: true})
	if cmd == nil {
		t.Fatal("acceptance did not schedule navigation")
	}
	m, cmd = m.Update(cmd())
	if m.state != homeAddingFriend || cmd == nil || !strings.Contains(m.View().Content, "Friends") {
		t.Fatal("acceptance did not open and refresh Friends")
	}
}
