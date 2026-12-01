package main

import (
	tea "charm.land/bubbletea/v2"
	friendsv1 "github.com/tobib-dev/frnkstn-proto/friends/v1"
)

func acceptFriendNotification(
	userID string, accessToken bearerToken, apiAddress string, index int, item notificationItem,
) tea.Cmd {
	return func() tea.Msg {
		request := &friendsv1.GetFriendsItem{
			FriendshipId: item.friend.GetFriendshipId(),
			UserId:       item.friend.GetFriendId(), FriendId: userID,
		}
		if err := resolveFriendRequest(userID, accessToken, apiAddress, request, acceptFriendRequest); err != nil {
			return notificationUpdateFailedMsg{err: err, message: "Could not accept friend request."}
		}
		result := updateNotification(accessToken, apiAddress, index, item, false)()
		if failed, ok := result.(notificationUpdateFailedMsg); ok {
			failed.message = "Friend request accepted, but could not clear the notification."
			return failed
		}
		if updated, ok := result.(notificationUpdatedMsg); ok {
			updated.openFriends = true
			return updated
		}
		return result
	}
}
