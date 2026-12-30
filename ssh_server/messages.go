package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	"charm.land/lipgloss/v2"

	tea "charm.land/bubbletea/v2"
	"charm.land/log/v2"
	"github.com/gocql/gocql"
	dmsv1 "github.com/tobib-dev/frnkstn-proto/dms/v1"
	friendsv1 "github.com/tobib-dev/frnkstn-proto/friends/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type messagesState int

const (
	messagesBrowsing messagesState = iota
	messagesChoosingFriend
	messagesComposing
	messagesSending
	messagesViewingConversation
)

type messagesLoadedMsg struct {
	items []*dmsv1.DirectMessageMetadata
}
type messagesLoadFailedMsg struct{ err error }
type messageFriendsLoadedMsg struct{ items []*friendsv1.GetFriendsItem }
type messageFriendsLoadFailedMsg struct{ err error }
type messageSentMsg struct {
	item    *dmsv1.DirectMessageItem
	ongoing bool
}
type messageSendFailedMsg struct {
	dmID    string
	err     error
	ongoing bool
}
type conversationLoadedMsg struct {
	dmID   string
	items  []*dmsv1.DirectMessageItem
	cursor time.Time
}
type conversationLoadFailedMsg struct {
	dmID string
	err  error
}
type messageStreamStartedMsg struct {
	dmID         string
	subscription *messageSubscription
}
type messageStreamReceivedMsg struct {
	dmID         string
	item         *dmsv1.DirectMessageItem
	subscription *messageSubscription
}
type messageStreamClosedMsg struct {
	dmID         string
	subscription *messageSubscription
}
type messageStreamFailedMsg struct {
	dmID         string
	err          error
	subscription *messageSubscription
}
type messagesReadMsg struct{}

type messageSubscription struct {
	conn                *grpc.ClientConn
	stream              grpc.ServerStreamingClient[dmsv1.DirectMessageItem]
	cancel              context.CancelFunc
	startedAt           time.Time
	firstResponseLogged bool
}

func (s *messageSubscription) close() {
	if s == nil {
		return
	}
	s.cancel()
	s.conn.Close()
}

type newMessageItem struct{}

func (newMessageItem) FilterValue() string { return "New Message" }
func (newMessageItem) Title() string       { return "New Message" }
func (newMessageItem) Description() string { return "Start a conversation with a friend" }

type directMessageListItem struct {
	metadata *dmsv1.DirectMessageMetadata
	name     string
	location *time.Location
}

func (i directMessageListItem) FilterValue() string { return i.Title() + " " + i.metadata.GetDmId() }
func (i directMessageListItem) Title() string {
	if i.name != "" {
		return i.name
	}
	return i.metadata.GetDmId()
}
func (i directMessageListItem) Description() string {
	if i.metadata.GetLastMessageTime() == nil {
		return ""
	}
	location := i.location
	if location == nil {
		location = time.UTC
	}
	return "Last message " + i.metadata.GetLastMessageTime().AsTime().In(location).Format("Jan 2, 2006 3:04 PM")
}

type messageFriendItem struct {
	friend *friendsv1.GetFriendsItem
	userID string
}

func (i messageFriendItem) FilterValue() string { return i.Title() }
func (i messageFriendItem) Title() string {
	if username := i.friend.GetFriendUsername(); username != "" {
		return username
	}
	return i.receiverID()
}
func (i messageFriendItem) Description() string { return "" }
func (i messageFriendItem) receiverID() string {
	if i.friend.GetUserId() == i.userID {
		return i.friend.GetFriendId()
	}
	return i.friend.GetUserId()
}

type messagesModel struct {
	width, height, historyScroll int
	location                     *time.Location

	list, friends      list.Model
	input              messageComposer
	state              messagesState
	userID, apiAddress string
	accessToken        bearerToken
	loading            bool
	loadingFriends     bool
	selectedFriend     *friendsv1.GetFriendsItem
	selectedDM         *dmsv1.DirectMessageMetadata
	conversation       []*dmsv1.DirectMessageItem
	subscription       *messageSubscription
	metadata           []*dmsv1.DirectMessageMetadata
	friendNames        map[string]string
	friendsByDM        map[string]*friendsv1.GetFriendsItem
	sending            bool
	errorText          string
}

func newMessagesModel(
	width, height int,
	userID string,
	accessToken bearerToken,
	apiAddress string,
) messagesModel {
	delegate := list.NewDefaultDelegate()
	messages := list.New([]list.Item{newMessageItem{}}, delegate, width, height)
	messages.Title = "Messages"
	friends := list.New(nil, delegate, width, height)
	friends.Title = "New Message"
	input := newMessageComposer()
	input.resize(width, height)
	return messagesModel{
		width: width, height: height,
		list:        messages,
		friends:     friends,
		input:       input,
		userID:      userID,
		accessToken: accessToken,
		apiAddress:  apiAddress,
		loading:     true,
		friendNames: make(
			map[string]string,
		),
		friendsByDM: make(
			map[string]*friendsv1.GetFriendsItem,
		),
	}
}

func (m *messagesModel) setSize(width, height int) {
	m.width, m.height = width, height
	m.input.resize(width, height)
	m.list.SetSize(width, height)
	m.friends.SetSize(width, height)
}

func (m messagesModel) Update(msg tea.Msg) (messagesModel, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok && m.state == messagesViewingConversation {
		switch key.String() {
		case "pgup":
			m.historyScroll += max(1, m.height/2)
			return m, nil
		case "pgdown":
			m.historyScroll = max(0, m.historyScroll-max(1, m.height/2))
			return m, nil
		case "enter":
			m.historyScroll = 0
		}
	}
	switch msg := msg.(type) {
	case messagesLoadedMsg:
		if m.state != messagesViewingConversation {
			m.loading = false
		}
		if m.state == messagesBrowsing {
			m.errorText = ""
		}
		m.metadata = msg.items
		return m, m.setMessageItems()
	case messagesLoadFailedMsg:
		if m.state != messagesViewingConversation {
			m.loading = false
		}
		if m.state == messagesBrowsing {
			m.errorText = "Could not load messages."
		}
		return m, nil
	case messageFriendsLoadedMsg:
		m.loadingFriends = false
		m.friendNames = make(map[string]string)
		m.friendsByDM = make(map[string]*friendsv1.GetFriendsItem)
		items := make([]list.Item, 0, len(msg.items))
		for _, item := range msg.items {
			if item.GetStatus() == "accepted" {
				friend := messageFriendItem{friend: item, userID: m.userID}
				items = append(items, friend)
				m.friendNames[item.GetFriendshipId()] = friend.Title()
				m.friendsByDM[item.GetFriendshipId()] = item
			}
		}
		m.friends.SetItems(items)
		return m, m.setMessageItems()
	case messageFriendsLoadFailedMsg:
		m.loadingFriends = false
		if m.state == messagesBrowsing || m.state == messagesChoosingFriend {
			m.errorText = "Could not load friends."
		}
		return m, nil
	case messageSentMsg:
		if msg.ongoing {
			if m.isViewing(msg.item.GetDmId()) {
				m.sending = false
				m.errorText = ""
				m.input.Reset()
				m.conversation = appendMessage(m.conversation, msg.item)
				if cursor, ok := messageTime(msg.item); ok {
					m.setLastMessageTime(msg.item.GetDmId(), cursor)
				}
				return m, m.input.Focus()
			}
			return m, nil
		}
		m.state = messagesBrowsing
		m.selectedFriend = nil
		m.input.Reset()
		m.loading = true
		m.errorText = "Message sent."
		return m, fetchMessagesByUser(m.accessToken, m.apiAddress)
	case messageSendFailedMsg:
		if msg.ongoing {
			if m.isViewing(msg.dmID) {
				m.sending = false
				m.errorText = "Could not send message. Please try again."
				return m, m.input.Focus()
			}
			return m, nil
		}
		m.state = messagesComposing
		m.errorText = "Could not send message. Please try again."
		return m, m.input.Focus()
	case conversationLoadedMsg:
		if !m.isViewing(msg.dmID) {
			return m, nil
		}
		m.loading = false
		m.conversation = mergeMessages(nil, msg.items)
		m.setLastMessageTime(msg.dmID, msg.cursor)
		return m, markMessagesRead(
			m.userID,
			m.accessToken,
			m.apiAddress,
			msg.dmID,
			msg.items,
			startMessageStream(
				m.accessToken,
				m.apiAddress,
				m.selectedDM,
			),
		)
	case conversationLoadFailedMsg:
		if m.isViewing(msg.dmID) {
			m.loading = false
			m.errorText = "Could not load this conversation."
		}
		return m, nil
	case messageStreamStartedMsg:
		if !m.isViewing(msg.dmID) {
			msg.subscription.close()
			return m, nil
		}
		m.stopSubscription()
		m.subscription = msg.subscription
		return m, receiveMessage(msg.dmID, msg.subscription)
	case messageStreamReceivedMsg:
		if !m.isViewing(msg.dmID) || m.subscription != msg.subscription {
			msg.subscription.close()
			return m, nil
		}
		m.conversation = appendMessage(m.conversation, msg.item)
		if cursor, ok := messageTime(msg.item); ok {
			m.setLastMessageTime(msg.dmID, cursor)
		}
		return m, markMessagesRead(
			m.userID,
			m.accessToken,
			m.apiAddress,
			msg.dmID,
			[]*dmsv1.DirectMessageItem{
				msg.item,
			},
			receiveMessage(
				msg.dmID,
				msg.subscription,
			),
		)
	case messagesReadMsg:
		return m, nil
	case messageStreamClosedMsg:
		if m.isViewing(msg.dmID) && m.subscription == msg.subscription {
			m.stopSubscription()
		}
		return m, nil
	case messageStreamFailedMsg:
		if m.isViewing(msg.dmID) && (msg.subscription == nil || m.subscription == msg.subscription) {
			log.Error("message subscription failed", "dm_id", msg.dmID, "error", msg.err)
			m.stopSubscription()
			m.errorText = "Live message updates stopped."
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.setSize(msg.Width, msg.Height)
	}

	switch m.state {
	case messagesBrowsing:
		if key, ok := msg.(tea.KeyPressMsg); ok && key.String() == "enter" && !m.loading {
			if _, ok := m.list.SelectedItem().(newMessageItem); ok {
				m.state = messagesChoosingFriend
				m.loadingFriends = true
				m.errorText = ""
				return m, fetchMessageFriends(m.accessToken, m.apiAddress)
			}
			if item, ok := m.list.SelectedItem().(directMessageListItem); ok {
				return m.openConversation(item.metadata)
			}
		}
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		return m, cmd
	case messagesChoosingFriend:
		if key, ok := msg.(tea.KeyPressMsg); ok {
			switch key.String() {
			case "esc":
				m.state = messagesBrowsing
				m.errorText = ""
				return m, nil
			case "enter":
				if item, ok := m.friends.SelectedItem().(messageFriendItem); ok && !m.loadingFriends {
					if metadata := m.metadataForDM(item.friend.GetFriendshipId()); metadata != nil {
						return m.openConversation(metadata)
					}
					m.selectedFriend = item.friend
					m.state = messagesComposing
					m.errorText = ""
					return m, m.input.Focus()
				}
			}
		}
		var cmd tea.Cmd
		m.friends, cmd = m.friends.Update(msg)
		return m, cmd
	case messagesComposing:
		if key, ok := msg.(tea.KeyPressMsg); ok {
			switch key.String() {
			case "esc":
				m.input.Blur()
				m.state = messagesChoosingFriend
				m.errorText = ""
				return m, nil
			case "enter":
				content := strings.TrimSpace(m.input.Value())
				if content == "" {
					m.errorText = "Message is required."
					return m, nil
				}
				friend := m.selectedFriend
				m.state = messagesSending
				m.errorText = ""
				m.input.Blur()
				return m, sendDirectMessage(m.userID, m.accessToken, m.apiAddress, friend, content, false)
			}
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	case messagesViewingConversation:
		if key, ok := msg.(tea.KeyPressMsg); ok {
			switch key.String() {
			case "esc":
				if m.sending {
					return m, nil
				}
				m.stopSubscription()
				m.input.Blur()
				m.input.Reset()
				m.state = messagesBrowsing
				m.selectedDM = nil
				m.conversation = nil
				m.loading = false
				m.errorText = ""
				return m, nil
			case "enter":
				if m.loading || m.sending {
					return m, nil
				}
				content := strings.TrimSpace(m.input.Value())
				if content == "" {
					m.errorText = "Message is required."
					return m, nil
				}
				friend := m.friendsByDM[m.selectedDM.GetDmId()]
				if friend == nil {
					m.errorText = "Could not find this friend."
					return m, nil
				}
				m.sending = true
				m.errorText = ""
				m.input.Blur()
				return m, sendDirectMessage(m.userID, m.accessToken, m.apiAddress, friend, content, true)
			}
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m messagesModel) View() string {
	switch m.state {
	case messagesChoosingFriend:
		view := m.friends.View()
		if m.loadingFriends {
			view += "\nLoading friends…"
		} else if len(m.friends.Items()) == 0 {
			view += "\nNo accepted friends."
		}
		if m.errorText != "" {
			view += "\n" + m.errorText
		}
		return view + "\n\nEnter to choose • Esc to go back"
	case messagesComposing, messagesSending:
		name := "friend"
		if m.selectedFriend != nil {
			name = messageFriendItem{friend: m.selectedFriend, userID: m.userID}.Title()
		}
		view := "New message to " + name + "\n\n" + m.input.View()
		if m.state == messagesSending {
			view += "\n\nSending…"
		} else if m.errorText != "" {
			view += "\n\n" + m.errorText
		}
		return view + "\n\nEnter send • Shift+Enter newline • Esc back"
	case messagesViewingConversation:
		friendName := m.friendNames[m.selectedDM.GetDmId()]
		if friendName == "" {
			friendName = "Them"
		}
		history := messageHistory{width: m.width, location: m.location}
		if m.loading {
			history.WriteString("Loading messages…")
		} else if len(m.conversation) == 0 {
			history.WriteString("No messages yet.")
		} else {
			for _, item := range m.conversation {
				author := friendName
				if item.GetAuthorId() == m.userID {
					author = "You"
				}
				sentAt, _ := messageTime(item)
				history.add(author, item.GetContent(), sentAt, false)
			}
		}

		footer := m.errorText
		if m.sending {
			footer = "Sending…"
		}
		title := lipgloss.NewStyle().Bold(true).Render(friendName)
		friend := m.friendsByDM[m.selectedDM.GetDmId()]
		if friend != nil {
			presence := "Offline"
			if friend.GetFriendOnline() {
				presence = "Online"
			}
			location := friend.GetFriendLocation()
			if location == "" {
				location = "Location not set"
			}
			title += "\n" + presence + " · " + location
		}
		return conversationView(title, history.String(), m.input.View(),
			footer, "Enter send · Shift+Enter newline · PgUp/PgDn scroll · Esc messages", m.width, m.height, m.historyScroll)

	default:
		view := m.list.View()
		if m.loading {
			view += "\nLoading messages…"
		}
		if m.errorText != "" {
			view += "\n" + m.errorText
		}
		return view + "\n\nEsc to return home"
	}
}

func (m messagesModel) metadataForDM(dmID string) *dmsv1.DirectMessageMetadata {
	for _, metadata := range m.metadata {
		if metadata.GetDmId() == dmID {
			return metadata
		}
	}
	return nil
}

func (m messagesModel) metadataForAuthor(authorID string) *dmsv1.DirectMessageMetadata {
	for dmID, friend := range m.friendsByDM {
		if (messageFriendItem{friend: friend, userID: m.userID}).receiverID() == authorID {
			if metadata := m.metadataForDM(dmID); metadata != nil {
				return metadata
			}
			return &dmsv1.DirectMessageMetadata{DmId: dmID}
		}
	}
	return nil
}

func (m messagesModel) openConversation(metadata *dmsv1.DirectMessageMetadata) (messagesModel, tea.Cmd) {
	m.state = messagesViewingConversation
	m.selectedDM = metadata
	m.conversation = nil
	m.historyScroll = 0
	m.loading = true
	m.sending = false
	m.errorText = ""
	m.input.Reset()
	m.input.Focus()
	return m, fetchConversation(metadata.GetDmId(), m.accessToken, m.apiAddress)
}

func (m *messagesModel) setMessageItems() tea.Cmd {
	selected, _ := m.list.SelectedItem().(directMessageListItem)
	selectedIndex := 0
	items := []list.Item{newMessageItem{}}
	for _, item := range m.metadata {
		items = append(items, directMessageListItem{metadata: item, name: m.friendNames[item.GetDmId()], location: m.location})
		if selected.metadata != nil && item.GetDmId() == selected.metadata.GetDmId() {
			selectedIndex = len(items) - 1
		}
	}
	cmd := m.list.SetItems(items)
	if m.list.FilterState() == list.Unfiltered {
		m.list.Select(selectedIndex)
	}
	return cmd
}

func (m messagesModel) isViewing(dmID string) bool {
	return m.state == messagesViewingConversation && m.selectedDM != nil && m.selectedDM.GetDmId() == dmID
}

func (m *messagesModel) stopSubscription() {
	m.subscription.close()
	m.subscription = nil
}

func (m *messagesModel) setLastMessageTime(dmID string, cursor time.Time) {
	if m.selectedDM != nil && m.selectedDM.GetDmId() == dmID {
		if current := m.selectedDM.GetLastMessageTime(); current != nil && !cursor.After(current.AsTime()) {
			return
		}
		m.selectedDM.LastMessageTime = timestamppb.New(cursor)
	}
}

func fetchMessagesByUser(accessToken bearerToken, apiAddress string) tea.Cmd {
	return func() tea.Msg {
		conn, err := newGRPCClient(apiAddress)
		if err != nil {
			return messagesLoadFailedMsg{err: err}
		}
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
		defer cancel()
		ctx = bearerContext(ctx, accessToken)
		response, err := dmsv1.NewDMServiceClient(conn).GetMessagesByUser(ctx, &dmsv1.GetMessagesByUserRequest{})
		if err != nil {
			return messagesLoadFailedMsg{err: err}
		}
		return messagesLoadedMsg{items: response.GetItems()}
	}
}

func fetchMessageFriends(accessToken bearerToken, apiAddress string) tea.Cmd {
	return func() tea.Msg {
		conn, err := newGRPCClient(apiAddress)
		if err != nil {
			return messageFriendsLoadFailedMsg{err: err}
		}
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
		defer cancel()
		ctx = bearerContext(ctx, accessToken)
		response, err := friendsv1.NewFriendServiceClient(conn).GetFriends(ctx, &friendsv1.GetFriendsRequest{})
		if err != nil {
			return messageFriendsLoadFailedMsg{err: err}
		}
		return messageFriendsLoadedMsg{items: response.GetItems()}
	}
}

func sendDirectMessage(
	userID string,
	accessToken bearerToken,
	apiAddress string,
	friend *friendsv1.GetFriendsItem,
	content string,
	ongoing bool,
) tea.Cmd {
	return func() tea.Msg {
		if friend == nil {
			return messageSendFailedMsg{err: fmt.Errorf("friend is required"), ongoing: ongoing}
		}
		receiverID := friend.GetFriendId()
		if friend.GetUserId() != userID {
			receiverID = friend.GetUserId()
		}
		conn, err := newGRPCClient(apiAddress)
		if err != nil {
			return messageSendFailedMsg{dmID: friend.GetFriendshipId(), err: err, ongoing: ongoing}
		}
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
		defer cancel()
		ctx = bearerContext(ctx, accessToken)
		response, err := dmsv1.NewDMServiceClient(
			conn,
		).SendMessages(
			ctx,
			&dmsv1.SendMessagesRequest{
				Item: &dmsv1.DirectMessageItem{
					DmId:       friend.GetFriendshipId(),
					AuthorId:   userID,
					ReceiverId: receiverID,
					Content:    content,
				},
			},
		)
		if err != nil {
			return messageSendFailedMsg{dmID: friend.GetFriendshipId(), err: err, ongoing: ongoing}
		}
		if response.GetItem() == nil {
			return messageSendFailedMsg{
				dmID: friend.GetFriendshipId(),
				err: fmt.Errorf(
					"sent message is missing",
				),
				ongoing: ongoing,
			}
		}
		return messageSentMsg{item: response.GetItem(), ongoing: ongoing}
	}
}

func fetchConversation(dmID string, accessToken bearerToken, apiAddress string) tea.Cmd {
	return func() tea.Msg {
		cursor := time.Now()
		conn, err := newGRPCClient(apiAddress)
		if err != nil {
			return conversationLoadFailedMsg{dmID: dmID, err: err}
		}
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
		defer cancel()
		ctx = bearerContext(ctx, accessToken)
		response, err := dmsv1.NewDMServiceClient(conn).GetMessages(ctx, &dmsv1.GetMessagesRequest{
			Item: &dmsv1.DirectMessageItem{DmId: dmID},
		})
		if err != nil {
			return conversationLoadFailedMsg{dmID: dmID, err: err}
		}
		for _, item := range response.GetItems() {
			if sentAt, ok := messageTime(item); ok && sentAt.After(cursor) {
				cursor = sentAt
			}
		}
		return conversationLoadedMsg{dmID: dmID, items: response.GetItems(), cursor: cursor}
	}
}

func markMessagesRead(
	userID string,
	accessToken bearerToken,
	apiAddress, dmID string,
	items []*dmsv1.DirectMessageItem,
	next tea.Cmd,
) tea.Cmd {
	messageIDs := make([]string, 0, len(items))
	for _, item := range items {
		if item.GetReceiverId() == userID && !item.GetRead() && item.GetMessageId() != "" {
			messageIDs = append(messageIDs, item.GetMessageId())
		}
	}
	if len(messageIDs) == 0 {
		return next
	}
	return func() tea.Msg {
		conn, err := newGRPCClient(apiAddress)
		if err != nil {
			log.Error("failed to mark displayed messages read", "error", err)
			return runNextMessage(next)
		}
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
		defer cancel()
		ctx = bearerContext(ctx, accessToken)
		_, err = dmsv1.NewDMServiceClient(conn).MarkMessagesRead(ctx, &dmsv1.MarkMessagesReadRequest{
			DmId: dmID, MessageIds: messageIDs,
		})
		if err != nil {
			log.Error("failed to mark displayed messages read", "error", err)
		}
		return runNextMessage(next)
	}
}

func runNextMessage(next tea.Cmd) tea.Msg {
	if next == nil {
		return messagesReadMsg{}
	}
	return next()
}

func startMessageStream(
	accessToken bearerToken,
	apiAddress string,
	metadata *dmsv1.DirectMessageMetadata,
) tea.Cmd {
	return func() tea.Msg {
		if metadata == nil {
			return messageStreamFailedMsg{err: fmt.Errorf("message metadata is required")}
		}
		dmID := metadata.GetDmId()
		if metadata.GetLastMessageTime() == nil {
			return messageStreamFailedMsg{dmID: dmID, err: fmt.Errorf("last message time is required")}
		}
		msgTime := metadata.GetLastMessageTime()
		if err := msgTime.CheckValid(); err != nil {
			return messageStreamFailedMsg{dmID: dmID, err: fmt.Errorf("invalid last message time: %w", err)}
		}
		conn, err := newGRPCClient(apiAddress)
		if err != nil {
			return messageStreamFailedMsg{dmID: dmID, err: err}
		}
		ctx, cancel := context.WithCancel(context.Background())
		ctx = bearerContext(ctx, accessToken)
		startedAt := time.Now()
		stream, err := dmsv1.NewDMServiceClient(conn).SubscribeMessages(ctx, &dmsv1.SubscribeMessagesRequest{
			DmId: dmID, LastMsgTime: msgTime,
		})
		if err != nil {
			cancel()
			conn.Close()
			return messageStreamFailedMsg{dmID: dmID, err: err}
		}
		return messageStreamStartedMsg{
			dmID: dmID,
			subscription: &messageSubscription{
				conn:      conn,
				stream:    stream,
				cancel:    cancel,
				startedAt: startedAt,
			},
		}
	}
}

func messageTime(item *dmsv1.DirectMessageItem) (time.Time, bool) {
	if item == nil {
		return time.Time{}, false
	}
	id, err := gocql.ParseUUID(item.GetMessageId())
	if err != nil || id.Version() != 1 {
		return time.Time{}, false
	}
	return id.Time(), true
}

func receiveMessage(dmID string, subscription *messageSubscription) tea.Cmd {
	return func() tea.Msg {
		item, err := subscription.stream.Recv()
		if err == io.EOF {
			return messageStreamClosedMsg{dmID: dmID, subscription: subscription}
		}
		if err != nil {
			return messageStreamFailedMsg{dmID: dmID, err: err, subscription: subscription}
		}
		if !subscription.firstResponseLogged {
			log.Info(
				"subscription first response received",
				"method",
				dmsv1.DMService_SubscribeMessages_FullMethodName,
				"dm_id",
				dmID,
				"time_to_first_response_ms",
				time.Since(
					subscription.startedAt,
				).Seconds()*1000,
			)
			subscription.firstResponseLogged = true
		}
		return messageStreamReceivedMsg{dmID: dmID, item: item, subscription: subscription}
	}
}

func mergeMessages(current, loaded []*dmsv1.DirectMessageItem) []*dmsv1.DirectMessageItem {
	messages := make([]*dmsv1.DirectMessageItem, 0, len(current)+len(loaded))
	for i := len(loaded) - 1; i >= 0; i-- {
		messages = appendMessage(messages, loaded[i])
	}
	for _, item := range current {
		messages = appendMessage(messages, item)
	}
	return messages
}

func appendMessage(
	messages []*dmsv1.DirectMessageItem,
	item *dmsv1.DirectMessageItem,
) []*dmsv1.DirectMessageItem {
	if item == nil {
		return messages
	}
	for _, existing := range messages {
		if existing.GetMessageId() == item.GetMessageId() {
			return messages
		}
	}
	return append(messages, item)
}
