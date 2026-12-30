package main

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"charm.land/log/v2"
	"github.com/charmbracelet/x/ansi"
)

type homeItemKind int

const (
	messagesHomeItem homeItemKind = iota
	serversHomeItem
	addFriendHomeItem
	notificationsHomeItem
	profileHomeItem
	signOutHomeItem
	exitHomeItem
)

type homeItem struct {
	kind    homeItemKind
	counter *atomic.Int64
}

func (i homeItem) FilterValue() string {
	switch i.kind {
	case messagesHomeItem:
		return "Messages"
	case serversHomeItem:
		return "Servers"
	case addFriendHomeItem:
		return "Friends"
	case notificationsHomeItem:
		return "Notifications"
	case profileHomeItem:
		return "Profile"
	case signOutHomeItem:
		return "Sign out"
	default:
		return "Exit"
	}
}
func (i homeItem) Title() string {
	label := i.FilterValue()
	if i.counter != nil {
		return fmt.Sprintf("%s (%d)", label, i.counter.Load())
	}
	return label
}
func (i homeItem) Description() string { return "" }

type homeState int

const (
	homeReady homeState = iota
	homeSigningOut
	homeEditingProfile
	homeAddingFriend
	homeViewingMessages
	homeViewingNotifications
	homeViewingServers
)

type homeModel struct {
	list                list.Model
	location            *time.Location
	state               homeState
	session             sessionInfo
	apiAddress          string
	user                userInfo
	profile             profileModel
	friends             friendsModel
	messages            messagesModel
	notifications       notificationsModel
	servers             serversModel
	notificationItems   []notificationItem
	notificationPolling bool
	messageCounter      *atomic.Int64
	notificationCounter *atomic.Int64
	unreadAuthors       map[string]struct{}
}
type SwitchToHomeMsg struct{}
type signOutSuccessMsg struct{ quit bool }
type signOutFailureMsg struct{ err error }

func newHomeModel(width, height int) homeModel {
	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = false
	messageCounter, notificationCounter := &atomic.Int64{}, &atomic.Int64{}
	l := list.New([]list.Item{
		homeItem{kind: messagesHomeItem, counter: messageCounter},
		homeItem{kind: serversHomeItem},
		homeItem{kind: addFriendHomeItem},
		homeItem{kind: notificationsHomeItem, counter: notificationCounter},
		homeItem{kind: profileHomeItem},
		homeItem{kind: signOutHomeItem},
		homeItem{kind: exitHomeItem},
	}, delegate, width, height)
	l.Title = "Home"
	l.StatusMessageLifetime = 4 * time.Second
	return homeModel{
		list:                l,
		messageCounter:      messageCounter,
		notificationCounter: notificationCounter,
		unreadAuthors: make(
			map[string]struct{},
		),
	}
}

func (m *homeModel) setTimezone() {
	m.location, _ = time.LoadLocation(m.user.timezone)
	if m.location == nil {
		m.location = time.UTC
	}
	m.servers.location = m.location
	m.messages.location = m.location
}

func (m homeModel) Update(msg tea.Msg) (homeModel, tea.Cmd) {
	switch msg := msg.(type) {
	case notificationsPolledMsg:
		items := make([]notificationItem, 0, len(msg.items))
		for _, item := range msg.items {
			if item.id() != "" {
				items = append(items, item)
			}
		}
		msg.items = items
		hasNew := hasNewNotification(msg.items, m.notificationItems)
		m.notificationItems = msg.items
		m.setNotificationCounters(msg.items)
		if m.state == homeViewingNotifications && !m.notifications.updating && m.notifications.selected < 0 {
			m.notifications.items = msg.items
			m.notifications.normalizeCursor()
			m.notifications.loading = false
			m.notifications.errorText = ""
		}
		poll := scheduleNotificationPoll()
		if hasNew {
			return m, tea.Batch(
				poll,
				m.list.NewStatusMessage(
					fmt.Sprintf(
						"You have %d new notification(s)",
						len(
							msg.items,
						),
					),
				),
			)
		}
		return m, poll
	case notificationsPollFailedMsg:
		if m.state == homeViewingNotifications {
			m.notifications.loading = false
			m.notifications.errorText = "Could not load notifications."
		}
		return m, scheduleNotificationPoll()
	case notificationsPollTickMsg:
		if m.state == homeViewingMessages && m.messages.state == messagesBrowsing {
			return m, tea.Batch(
				pollNotifications(m.session.internalAccessToken, m.apiAddress),
				fetchMessagesByUser(m.session.internalAccessToken, m.apiAddress),
				fetchMessageFriends(m.session.internalAccessToken, m.apiAddress),
			)
		}
		if m.state == homeViewingMessages && m.messages.state == messagesViewingConversation {
			return m, tea.Batch(
				pollNotifications(m.session.internalAccessToken, m.apiAddress),
				fetchMessageFriends(m.session.internalAccessToken, m.apiAddress),
			)
		}
		return m, pollNotifications(m.session.internalAccessToken, m.apiAddress)
	case enterFriendsMsg:
		m.state = homeAddingFriend
		m.friends = newFriendsModel(
			m.list.Width(), m.list.Height(), m.user.userID, m.session.internalAccessToken, m.apiAddress,
		)
		return m, fetchPendingFriendRequests(m.session.internalAccessToken, m.apiAddress)
	case enterNotificationInviteMsg:
		m.state = homeViewingServers
		m.servers = newServersModel(m.user.userID, m.session.internalAccessToken, m.apiAddress)
		m.servers.location = m.location
		m.servers.setSize(m.list.Width(), m.list.Height())
		m.servers.page = serverJoin
		m.servers.input.Prompt = "Share code: "
		m.servers.input.SetValue(msg.shareCode)
		return m, m.servers.request(previewServer, nil)
	case enterNotificationConversationMsg:
		metadata := m.messages.metadataForAuthor(msg.authorID)
		if metadata == nil {
			m.notifications.errorText = "Could not open conversation."
			return m, nil
		}
		m.state = homeViewingMessages
		var cmd tea.Cmd
		m.messages, cmd = m.messages.openConversation(metadata)
		m.markDMRead(metadata.GetDmId())
		return m, cmd
	}
	if started, ok := msg.(messageStreamStartedMsg); ok && m.state != homeViewingMessages {
		started.subscription.close()
		return m, nil
	}
	if _, ok := msg.(signOutFailureMsg); ok {
		m.state = homeReady
		return m, m.list.NewStatusMessage("Sign out failed. Please try again.")
	}
	if m.state != homeViewingMessages {
		switch msg.(type) {
		case messagesLoadedMsg, messagesLoadFailedMsg, messageFriendsLoadedMsg, messageFriendsLoadFailedMsg:
			var cmd tea.Cmd
			m.messages, cmd = m.messages.Update(msg)
			return m, cmd
		}
	}
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		m.list.SetSize(size.Width, size.Height)
		m.servers.setSize(size.Width, size.Height)
		if m.state == homeAddingFriend {
			m.friends.list.SetSize(max(1, size.Width-4), max(1, size.Height-6))
		}
		if m.state == homeViewingMessages {
			m.messages.setSize(size.Width, size.Height)
		}
		return m, nil
	}
	if m.state == homeSigningOut {
		return m, nil
	}
	if m.state == homeViewingServers {
		if key, ok := msg.(tea.KeyPressMsg); ok {
			if key.String() == "ctrl+c" {
				return m.signOut(true)
			}
			if key.String() == "esc" && m.servers.page == serversList && !m.servers.busy {
				m.state = homeReady
				return m, nil
			}
		}
		var cmd tea.Cmd
		m.servers, cmd = m.servers.Update(msg)
		if result, ok := msg.(serverResultMsg); ok && result.operation == joinServer &&
			result.err == nil && result.item != nil {
			items := make([]notificationItem, 0, len(m.notificationItems))
			for _, item := range m.notificationItems {
				if item.kind == inviteNotification &&
					item.invite.GetShareCode() == strings.TrimSpace(m.servers.input.Value()) {
					continue
				}
				items = append(items, item)
			}
			m.notificationItems = items
			m.setNotificationCounters(items)
		}
		return m, cmd
	}
	if updated, ok := msg.(profileUpdatedMsg); ok && m.state == homeEditingProfile {
		log.Info("updating profile",
			"old_user", profileLogUser(m.user),
			"new_user", profileLogUser(updated.user),
		)
		m.user = updated.user
		m.setTimezone()
		m.messages.setMessageItems()
		m.state = homeReady
		return m, m.list.NewStatusMessage("Profile updated")
	}
	if _, ok := msg.(accountDeletedMsg); ok && m.state == homeEditingProfile {
		log.Info("deleted user account", "user", profileLogUser(m.user))
		return m, func() tea.Msg { return signOutSuccessMsg{} }
	}

	if m.state == homeAddingFriend {
		if key, ok := msg.(tea.KeyPressMsg); ok {
			if key.String() == "ctrl+c" {
				return m.signOut(true)
			}
			if key.String() == "esc" && !m.friends.adding && !m.friends.acting && m.friends.selected == nil && m.friends.list.FilterState() == list.Unfiltered {
				m.state = homeReady
				return m, nil
			}
		}
		var cmd tea.Cmd
		m.friends, cmd = m.friends.Update(msg)
		return m, cmd
	}

	if m.state == homeViewingMessages {
		if key, ok := msg.(tea.KeyPressMsg); ok {
			switch key.String() {
			case "esc":
				if m.messages.state == messagesBrowsing {
					m.state = homeReady
					return m, nil
				}
			case "ctrl+c":
				m.messages.stopSubscription()
				return m.signOut(true)
			}
		}
		var cmd tea.Cmd
		previousState := m.messages.state
		m.messages, cmd = m.messages.Update(msg)
		if previousState != messagesViewingConversation &&
			m.messages.state == messagesViewingConversation &&
			m.messages.selectedDM != nil {
			m.markDMRead(m.messages.selectedDM.GetDmId())
		}
		return m, cmd
	}
	if m.state == homeViewingNotifications {
		if key, ok := msg.(tea.KeyPressMsg); ok && !m.notifications.updating {
			switch key.String() {
			case "esc":
				if m.notifications.selected < 0 {
					m.state = homeReady
					return m, nil
				}
			case "ctrl+c":
				return m.signOut(true)
			}
		}
		var cmd tea.Cmd
		m.notifications, cmd = m.notifications.Update(msg)
		m.notificationItems = m.notifications.items
		m.setNotificationCounters(m.notificationItems)
		return m, cmd
	}
	if m.state == homeEditingProfile {
		if key, ok := msg.(tea.KeyPressMsg); ok && !m.profile.saving && !m.profile.deleting {
			switch key.String() {
			case "esc":
				m.state = homeReady
				return m, nil
			case "ctrl+c":
				return m.signOut(true)
			}
		}
		var cmd tea.Cmd
		m.profile, cmd = m.profile.Update(msg)
		return m, cmd
	}
	if msg, ok := msg.(tea.KeyPressMsg); ok {
		if key.Matches(msg, m.list.KeyMap.ForceQuit) ||
			(m.list.FilterState() != list.Filtering &&
				!key.Matches(
					msg,
					m.list.KeyMap.ClearFilter,
				) &&
				key.Matches(
					msg,
					m.list.KeyMap.Quit,
				)) {
			return m.signOut(true)
		}
	}
	if key, ok := msg.(tea.KeyPressMsg); ok && key.String() == "enter" {
		switch m.list.SelectedItem().(homeItem).kind {
		case serversHomeItem:
			m.state = homeViewingServers
			m.servers = newServersModel(m.user.userID, m.session.internalAccessToken, m.apiAddress)
			m.servers.location = m.location
			m.servers.setSize(m.list.Width(), m.list.Height())
			return m, m.servers.request(listServers, nil)
		case messagesHomeItem:
			m.state = homeViewingMessages
			if m.messages.userID == "" {
				m.messages = newMessagesModel(
					m.list.Width(),
					m.list.Height(),
					m.user.userID,
					m.session.internalAccessToken,
					m.apiAddress,
				)
				m.messages.location = m.location
				return m, fetchMessagesByUser(m.session.internalAccessToken, m.apiAddress)
			}
			m.messages.setSize(m.list.Width(), m.list.Height())
			return m, nil
		case addFriendHomeItem:
			m.state = homeAddingFriend
			m.friends = newFriendsModel(
				m.list.Width(), m.list.Height(), m.user.userID, m.session.internalAccessToken, m.apiAddress,
			)
			return m, fetchPendingFriendRequests(m.session.internalAccessToken, m.apiAddress)
		case notificationsHomeItem:
			m.state = homeViewingNotifications
			m.notifications = newNotificationsModel(m.user.userID, m.session.internalAccessToken, m.apiAddress)
			if m.notificationPolling {
				m.notifications.items = m.notificationItems
				m.notifications.loading = false
				return m, nil
			}
			m.notificationPolling = true
			return m, pollNotifications(m.session.internalAccessToken, m.apiAddress)
		case profileHomeItem:
			m.state = homeEditingProfile
			m.profile = newProfileModel(m.user, m.session.internalAccessToken, m.apiAddress)
			var cmd tea.Cmd
			m.profile, cmd = m.profile.focusName()
			return m, cmd
		case signOutHomeItem:
			return m.signOut(false)
		case exitHomeItem:
			return m.signOut(true)
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m *homeModel) markDMRead(dmID string) {
	friend := m.messages.friendsByDM[dmID]
	if friend == nil {
		return
	}
	authorID := (messageFriendItem{friend: friend, userID: m.user.userID}).receiverID()
	if _, unread := m.unreadAuthors[authorID]; !unread {
		return
	}
	delete(m.unreadAuthors, authorID)
	m.messageCounter.Add(-1)
}

func (m *homeModel) setNotificationCounters(items []notificationItem) {
	m.unreadAuthors = make(map[string]struct{})
	for _, item := range items {
		if item.kind == messageNotification && item.message.GetAuthorId() != "" {
			m.unreadAuthors[item.message.GetAuthorId()] = struct{}{}
		}
	}
	m.messageCounter.Store(int64(len(m.unreadAuthors)))
	m.notificationCounter.Store(int64(len(items)))
}

func hasNewNotification(items, previous []notificationItem) bool {
	for _, item := range items {
		found := false
		for _, old := range previous {
			if item.kind == old.kind && item.id() == old.id() {
				found = true
				break
			}
		}
		if !found {
			return true
		}
	}
	return false
}

func profileLogUser(user userInfo) map[string]string {
	return map[string]string{
		"user_id":  user.userID,
		"name":     user.name,
		"username": user.username,
	}
}

func (m homeModel) signOut(quit bool) (homeModel, tea.Cmd) {
	if quit && m.session.sessionID == "" && m.session.userID == "" {
		return m, tea.Quit
	}
	m.state = homeSigningOut
	return m, func() tea.Msg {
		_, err := updateSession(m.session.sessionID, m.session.internalAccessToken, m.apiAddress, quit)
		if err != nil {
			return signOutFailureMsg{err: err}
		}
		return signOutSuccessMsg{quit: quit}
	}
}

func (m homeModel) View() tea.View {
	if m.state == homeEditingProfile {
		return m.renderContent(m.profile.View())
	}
	if m.state == homeAddingFriend {
		return m.renderContent(m.friends.View())
	}
	if m.state == homeViewingMessages {
		return m.renderContent(m.messages.View())
	}
	if m.state == homeViewingNotifications {
		return m.renderContent(m.notifications.View())
	}
	if m.state == homeViewingServers {
		return m.renderContent(m.servers.View())
	}
	if m.state == homeSigningOut {
		return m.renderContent("Signing out…")
	}
	return m.renderContent(m.list.View())
}

func (m homeModel) renderContent(content string) tea.View {
	width := m.list.Width()
	if width <= 0 {
		width = 80
	}
	width = max(1, width-conversationMargin)
	return tea.NewView(lipgloss.NewStyle().Margin(2).Render(ansi.Wrap(content, width, "")))
}
