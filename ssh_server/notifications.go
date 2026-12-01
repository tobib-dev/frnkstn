package main

import (
	"context"
	"fmt"
	"io"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/log/v2"
	notificationsv1 "github.com/tobib-dev/frnkstn-proto/notifications/v1"
)

type notificationKind int

const (
	messageNotification notificationKind = iota
	friendNotification
	inviteNotification
	serverMessageNotification
)

type notificationItem struct {
	kind          notificationKind
	message       *notificationsv1.MsgN10NItem
	friend        *notificationsv1.FriendN10NItem
	invite        *notificationsv1.InviteN10NItem
	serverMessage *notificationsv1.ServerMessageN10NItem
}

func (n notificationItem) label() string {
	if n.kind == inviteNotification {
		return "Server invitation: " + n.invite.GetServerName()
	}
	if n.kind == messageNotification {
		return fmt.Sprintf("Message from %s: %s", n.message.GetAuthorName(), n.message.GetContent())
	}
	if n.kind == serverMessageNotification {
		return "You were tagged in a server message."
	}
	return fmt.Sprintf("Friend request from %s (%s)", n.friend.GetFriendName(), n.friend.GetStatus())
}

func (n notificationItem) id() string {
	if n.kind == inviteNotification {
		return n.invite.GetId()
	}
	if n.kind == messageNotification {
		return n.message.GetId()
	}
	if n.kind == serverMessageNotification {
		return n.serverMessage.GetId()
	}
	return n.friend.GetId()
}

type notificationsPolledMsg struct{ items []notificationItem }
type notificationsPollFailedMsg struct{ err error }
type notificationsPollTickMsg struct{}
type notificationUpdatedMsg struct {
	index             int
	replacement       *notificationItem
	enterConversation bool
	authorID          string
	openFriends       bool
}
type notificationUpdateFailedMsg struct {
	err     error
	message string
}
type enterNotificationConversationMsg struct{ authorID string }
type enterNotificationInviteMsg struct{ shareCode string }

type notificationAction int

const (
	markNotificationSeen notificationAction = iota
	enterNotificationConversation
	openNotificationInvite
	acceptNotificationFriend
)

type notificationsModel struct {
	userID, apiAddress string
	accessToken        bearerToken
	items              []notificationItem
	cursor             int
	selected           int
	actionCursor       int
	loading            bool
	updating           bool
	invitesOnly        bool
	errorText          string
}

func newNotificationsModel(userID string, accessToken bearerToken, apiAddress string) notificationsModel {
	return notificationsModel{
		userID:      userID,
		accessToken: accessToken,
		apiAddress:  apiAddress,
		selected:    -1,
		loading:     true,
	}
}

func (m notificationsModel) Update(msg tea.Msg) (notificationsModel, tea.Cmd) {
	switch msg := msg.(type) {
	case notificationUpdatedMsg:
		m.updating = false
		if msg.replacement == nil {
			m.items = append(m.items[:msg.index], m.items[msg.index+1:]...)
			if m.cursor >= len(m.items) && m.cursor > 0 {
				m.cursor--
			}
		} else {
			m.items[msg.index] = *msg.replacement
		}
		m.normalizeCursor()
		m.selected = -1
		m.errorText = ""
		if msg.openFriends {
			return m, func() tea.Msg { return enterFriendsMsg{} }
		}
		if msg.enterConversation {
			return m, func() tea.Msg { return enterNotificationConversationMsg{authorID: msg.authorID} }
		}
		return m, nil
	case notificationUpdateFailedMsg:
		m.updating = false
		m.errorText = "Could not mark notification as seen."
		if msg.message != "" {
			m.errorText = msg.message
		}
		return m, nil
	}
	if m.loading || m.updating {
		return m, nil
	}
	if m.selected >= 0 {
		return m.updateSelected(msg)
	}
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "i", "a":
			m.invitesOnly = key.String() == "i"
			m.cursor = 0
			m.normalizeCursor()
		case "up":
			for i := m.cursor - 1; i >= 0; i-- {
				if m.visible(m.items[i]) {
					m.cursor = i
					break
				}
			}
		case "down":
			for i := m.cursor + 1; i < len(m.items); i++ {
				if m.visible(m.items[i]) {
					m.cursor = i
					break
				}
			}
		case "enter":
			if len(m.items) == 0 || !m.visible(m.items[m.cursor]) {
				return m, nil
			}
			m.selected, m.actionCursor, m.errorText = m.cursor, 0, ""
		}
	}
	return m, nil
}

func (m notificationsModel) updateSelected(msg tea.Msg) (notificationsModel, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	actions := m.actions()
	switch key.String() {
	case "up":
		if m.actionCursor > 0 {
			m.actionCursor--
		}
	case "down":
		if m.actionCursor < len(actions)-1 {
			m.actionCursor++
		}
	case "esc":
		m.selected = -1
		m.errorText = ""
	case "enter":
		action := actions[m.actionCursor]
		if action == openNotificationInvite {
			code := m.items[m.selected].invite.GetShareCode()
			m.selected = -1
			return m, func() tea.Msg { return enterNotificationInviteMsg{shareCode: code} }
		}
		m.updating, m.errorText = true, ""
		if action == acceptNotificationFriend {
			return m, acceptFriendNotification(m.userID, m.accessToken, m.apiAddress, m.selected, m.items[m.selected])
		}
		return m, updateNotification(
			m.accessToken,
			m.apiAddress,
			m.selected,
			m.items[m.selected],
			action == enterNotificationConversation,
		)
	}
	return m, nil
}

func (m notificationsModel) actions() []notificationAction {
	actions := []notificationAction{markNotificationSeen}
	if m.items[m.selected].kind == messageNotification {
		actions = append(actions, enterNotificationConversation)
	}
	if m.items[m.selected].kind == inviteNotification {
		actions = append(actions, openNotificationInvite)
	}
	if item := m.items[m.selected]; item.kind == friendNotification && item.friend.GetStatus() == pendingFriendStatus {
		actions = append(actions, acceptNotificationFriend)
	}
	return actions
}

func (a notificationAction) label() string {
	switch a {
	case markNotificationSeen:
		return "Mark as seen"
	case openNotificationInvite:
		return "Open invitation"
	case acceptNotificationFriend:
		return "Accept friend request"
	default:
		return "Enter conversation"
	}
}

func (m notificationsModel) View() string {
	if m.selected >= 0 {
		view := m.items[m.selected].label() + "\n\n"
		for i, action := range m.actions() {
			cursor := "  "
			if i == m.actionCursor {
				cursor = "> "
			}
			view += cursor + action.label() + "\n"
		}
		if m.updating {
			view += "\nUpdating notification…"
		} else if m.errorText != "" {
			view += "\n" + m.errorText
		}
		return view + "\n\n↑/↓ to select • Enter to confirm • Esc to go back • Ctrl+C to quit"
	}
	view := "Notifications\n"
	if m.invitesOnly {
		view = "Notifications · Invites\n"
	}
	switch {
	case m.loading:
		view += "\nLoading…"
	case len(m.items) == 0 || (m.invitesOnly && !m.visible(m.items[m.cursor])):
		view += "\nNo new notifications."
	default:
		for i, item := range m.items {
			if !m.visible(item) {
				continue
			}
			cursor := "  "
			if i == m.cursor {
				cursor = "> "
			}
			view += "\n" + cursor + item.label()
		}
	}
	if m.updating {
		view += "\n\nUpdating notification…"
	} else if m.errorText != "" {
		view += "\n\n" + m.errorText
	}
	return view + "\n\ni Invites • a All • ↑/↓ to select • Enter for options • Esc for home • Ctrl+C to quit"
}

const notificationPollInterval = 5 * time.Second

func pollNotifications(accessToken bearerToken, apiAddress string) tea.Cmd {
	return func() tea.Msg {
		conn, err := newGRPCClient(apiAddress)
		if err != nil {
			return notificationsPollFailedMsg{err: err}
		}
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
		defer cancel()
		ctx = bearerContext(ctx, accessToken)
		client := notificationsv1.NewN10NServiceClient(conn)
		startedAt := time.Now()
		stream, err := client.Subscribe(ctx, &notificationsv1.SubscribeRequest{})
		if err != nil {
			return notificationsPollFailedMsg{err: err}
		}
		items := make([]notificationItem, 0, 2)
		firstResponseLogged := false
		for {
			response, err := stream.Recv()
			if err == io.EOF {
				break
			}
			if err != nil {
				return notificationsPollFailedMsg{err: err}
			}
			if !firstResponseLogged {
				log.Info(
					"subscription first response received",
					"method",
					notificationsv1.N10NService_Subscribe_FullMethodName,
					"time_to_first_response_ms",
					time.Since(
						startedAt,
					).Seconds()*1000,
				)
				firstResponseLogged = true
			}
			if message := response.GetMessage(); message != nil {
				items = append(items, notificationItem{kind: messageNotification, message: message})
			} else if invite := response.GetInvite(); invite != nil {
				items = append(items, notificationItem{kind: inviteNotification, invite: invite})
			} else if friend := response.GetFriend(); friend != nil {
				items = append(items, notificationItem{kind: friendNotification, friend: friend})
			} else if message := response.GetServerMessage(); message != nil {
				items = append(items, notificationItem{kind: serverMessageNotification, serverMessage: message})
			}
		}
		return notificationsPolledMsg{items: items}
	}
}

func scheduleNotificationPoll() tea.Cmd {
	return tea.Tick(notificationPollInterval, func(time.Time) tea.Msg { return notificationsPollTickMsg{} })
}

func updateNotification(
	accessToken bearerToken,
	apiAddress string,
	index int,
	item notificationItem,
	enterConversation bool,
) tea.Cmd {
	return func() tea.Msg {
		conn, err := newGRPCClient(apiAddress)
		if err != nil {
			return notificationUpdateFailedMsg{err: err}
		}
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
		defer cancel()
		ctx = bearerContext(ctx, accessToken)
		client := notificationsv1.NewN10NServiceClient(conn)
		if item.kind == messageNotification {
			_, err = client.UpdateMsgN10N(
				ctx,
				&notificationsv1.UpdateMsgN10NRequest{
					Item: &notificationsv1.MsgN10NItem{
						Id: item.message.GetId(),
					},
				},
			)
			if err != nil {
				return notificationUpdateFailedMsg{err: err}
			}
		} else if item.kind == inviteNotification {
			_, err = client.UpdateInviteN10N(ctx, &notificationsv1.UpdateInviteN10NRequest{
				Id: item.invite.GetId(),
			})
			if err != nil {
				return notificationUpdateFailedMsg{err: err}
			}
		} else if item.kind == serverMessageNotification {
			_, err = client.UpdateServerMessageN10N(ctx, &notificationsv1.UpdateServerMessageN10NRequest{
				Item: &notificationsv1.ServerMessageN10NItem{Id: item.serverMessage.GetId()},
			})
			if err != nil {
				return notificationUpdateFailedMsg{err: err}
			}
		} else {
			_, err = client.UpdateFriendN10N(
				ctx,
				&notificationsv1.UpdateFriendN10NRequest{
					Item: &notificationsv1.FriendN10NItem{
						Id: item.friend.GetId(),
					},
				},
			)
			if err != nil {
				return notificationUpdateFailedMsg{err: err}
			}
		}
		return notificationUpdatedMsg{
			index:             index,
			enterConversation: enterConversation,
			authorID:          item.message.GetAuthorId(),
		}
	}
}

func (m notificationsModel) visible(item notificationItem) bool {
	return !m.invitesOnly || item.kind == inviteNotification
}

func (m *notificationsModel) normalizeCursor() {
	if m.cursor >= 0 && m.cursor < len(m.items) && m.visible(m.items[m.cursor]) {
		return
	}
	m.cursor = 0
	for i, item := range m.items {
		if m.visible(item) {
			m.cursor = i
			return
		}
	}
}
