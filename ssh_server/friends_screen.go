package main

import (
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	friendsv1 "github.com/tobib-dev/frnkstn-proto/friends/v1"
	"strings"
)

type enterFriendsMsg struct{}

type friendsListItem struct {
	friend *friendsv1.GetFriendsItem
	userID string
}

func (i friendsListItem) Title() string       { return i.friend.GetFriendUsername() }
func (i friendsListItem) FilterValue() string { return i.Title() }
func (i friendsListItem) Description() string {
	if i.friend.GetStatus() == pendingFriendStatus {
		if i.friend.GetUserId() == i.userID {
			return "Pending · sent request"
		}
		return "Pending · incoming request"
	}
	return "Friend"
}

type friendsModel struct {
	list                    list.Model
	add                     addFriendModel
	adding, loading, acting bool
	selected                *friendsv1.GetFriendsItem
	actionCursor            int
	notice, errorText       string
}

func newFriendsModel(width, height int, userID string, token bearerToken, port string) friendsModel {
	l := list.New(nil, list.NewDefaultDelegate(), max(1, width-4), max(1, height-6))
	l.Title = "Friends"
	return friendsModel{list: l, add: newAddFriendModel(userID, token, port), loading: true}
}
func (m friendsModel) options() []friendRequestOption {
	options := friendRequestOptions(m.selected, m.add.userID)
	for i := range options {
		if options[i].label == "Home" {
			options[i].label = "Back"
		}
	}
	return options
}
func (m friendsModel) Update(msg tea.Msg) (friendsModel, tea.Cmd) {
	switch result := msg.(type) {
	case pendingFriendRequestsLoadedMsg:
		m.loading, m.errorText = false, ""
		var items []list.Item
		for _, friend := range result.items {
			if friend.GetStatus() == "accepted" || friend.GetStatus() == pendingFriendStatus {
				items = append(items, friendsListItem{friend: friend, userID: m.add.userID})
			}
		}
		return m, m.list.SetItems(items)
	case pendingFriendRequestsFailedMsg:
		m.loading, m.errorText = false, "Could not load friends."
		return m, nil
	case friendAddedMsg:
		m.adding, m.add.adding, m.loading = false, false, true
		m.notice = "Friend request sent to " + result.username
		return m, fetchPendingFriendRequests(m.add.accessToken, m.add.apiAddress)
	case friendRequestResolvedMsg:
		m.acting, m.loading, m.selected = false, true, nil
		m.notice = result.message
		return m, fetchPendingFriendRequests(m.add.accessToken, m.add.apiAddress)
	case friendRequestFailedMsg:
		m.acting, m.errorText = false, "Could not update friend request."
		return m, nil
	}
	if m.acting || m.add.adding {
		if m.adding {
			var cmd tea.Cmd
			m.add, cmd = m.add.Update(msg)
			return m, cmd
		}
		return m, nil
	}
	key, ok := msg.(tea.KeyPressMsg)
	if m.adding {
		if ok && key.String() == "esc" {
			m.adding = false
			return m, nil
		}
		var cmd tea.Cmd
		m.add, cmd = m.add.Update(msg)
		return m, cmd
	}
	if m.selected != nil {
		if ok {
			switch key.String() {
			case "esc":
				m.selected = nil
			case "up":
				m.actionCursor = max(0, m.actionCursor-1)
			case "down":
				m.actionCursor = min(len(m.options())-1, m.actionCursor+1)
			case "enter":
				option := m.options()[m.actionCursor]
				if option.label == "Back" {
					m.selected = nil
					return m, nil
				}
				m.acting, m.errorText = true, ""
				request := m.selected
				return m, func() tea.Msg {
					if err := resolveFriendRequest(
						m.add.userID, m.add.accessToken, m.add.apiAddress, request, option.action,
					); err != nil {
						return friendRequestFailedMsg{err: err}
					}
					return friendRequestResolvedMsg{message: option.message}
				}
			}
		}
		return m, nil
	}
	if ok && m.list.FilterState() != list.Filtering {
		switch key.String() {
		case "n":
			m.adding = true
			m.add.input.Reset()
			m.add.errorText = ""
			return m, m.add.input.Focus()
		case "r":
			m.loading = true
			return m, fetchPendingFriendRequests(m.add.accessToken, m.add.apiAddress)
		case "enter":
			if item, ok := m.list.SelectedItem().(friendsListItem); ok && item.friend.GetStatus() == pendingFriendStatus {
				m.selected, m.actionCursor = item.friend, 0
			}
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}
func (m friendsModel) View() string {
	if m.adding {
		return m.add.View()
	}
	if m.selected != nil {
		view := "Friend request · " + m.selected.GetFriendUsername() + "\n\n"
		for i, option := range m.options() {
			prefix := "  "
			if i == m.actionCursor {
				prefix = "> "
			}
			view += prefix + option.label + "\n"
		}
		if m.acting {
			view += "\nUpdating request…"
		}
		return view + "\n" + m.errorText + "\n↑/↓ select · Enter confirm · Esc back"
	}
	var status []string
	if m.loading {
		status = append(status, "Loading friends…")
	}
	if m.notice != "" {
		status = append(status, m.notice)
	}
	if m.errorText != "" {
		status = append(status, m.errorText)
	}
	return m.list.View() + "\n" + strings.Join(status, "\n") + "\nn add friend · r refresh · Enter pending request · Esc home"
}
