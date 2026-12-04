package main

import (
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type profileUpdatedMsg struct{ user userInfo }
type profileFailedMsg struct{ err error }
type accountDeletedMsg struct{}
type accountDeleteFailedMsg struct{ err error }

type profileModel struct {
	name, username     textinput.Model
	timezone, location textinput.Model
	userID, apiAddress string
	accessToken        bearerToken
	saving             bool
	confirmDelete      bool
	deleting           bool
	errorText          string
}

func (m profileModel) focusName() (profileModel, tea.Cmd) {
	m.username.Blur()
	m.timezone.Blur()
	m.location.Blur()
	cmd := m.name.Focus()
	return m, cmd
}

func (m profileModel) focusUsername() (profileModel, tea.Cmd) {
	m.name.Blur()
	m.timezone.Blur()
	m.location.Blur()
	cmd := m.username.Focus()
	return m, cmd
}

func (m profileModel) focusTimezone() (profileModel, tea.Cmd) {
	m.name.Blur()
	m.username.Blur()
	m.location.Blur()
	return m, m.timezone.Focus()
}

func (m profileModel) focusLocation() (profileModel, tea.Cmd) {
	m.name.Blur()
	m.username.Blur()
	m.timezone.Blur()
	return m, m.location.Focus()
}

func newProfileModel(user userInfo, accessToken bearerToken, apiAddress string) profileModel {
	name, username := textinput.New(), textinput.New()
	timezone, location := textinput.New(), textinput.New()
	name.Prompt, username.Prompt = "Name: ", "Username: "
	timezone.Prompt, location.Prompt = "Timezone (e.g. America/Chicago): ", "Location (city, country): "
	name.SetVirtualCursor(true)
	username.SetVirtualCursor(true)
	timezone.SetVirtualCursor(true)
	location.SetVirtualCursor(true)
	name.SetValue(user.name)
	username.SetValue(user.username)
	timezone.SetValue(user.timezone)
	location.SetValue(user.location)
	return profileModel{
		name:        name,
		username:    username,
		timezone:    timezone,
		location:    location,
		userID:      user.userID,
		accessToken: accessToken,
		apiAddress:  apiAddress,
	}
}

func (m profileModel) Update(msg tea.Msg) (profileModel, tea.Cmd) {
	if failure, ok := msg.(profileFailedMsg); ok {
		m.saving = false
		m.errorText = "Could not update profile. Please try again."
		if status.Code(failure.err) == codes.AlreadyExists {
			m.errorText = "Username already exists. Choose a different one."
		}
		return m.focusUsername()
	}
	if failure, ok := msg.(accountDeleteFailedMsg); ok {
		m.deleting = false
		m.confirmDelete = false
		m.errorText = "Could not delete account. Please try again."
		if status.Code(failure.err) == codes.NotFound {
			m.errorText = "Account no longer exists."
		}
		return m, nil
	}
	if m.saving || m.deleting {
		return m, nil
	}
	if key, ok := msg.(tea.KeyPressMsg); ok {
		if m.confirmDelete {
			switch key.String() {
			case "y":
				m.confirmDelete = false
				m.deleting = true
				return m, func() tea.Msg {
					if err := deleteUser(m.accessToken, m.apiAddress); err != nil {
						return accountDeleteFailedMsg{err: err}
					}
					return accountDeletedMsg{}
				}
			case "n", "esc":
				m.confirmDelete = false
				return m, nil
			}
			return m, nil
		}
		switch key.String() {
		case "ctrl+d":
			m.errorText = ""
			m.confirmDelete = true
			m.name.Blur()
			m.username.Blur()
			m.timezone.Blur()
			m.location.Blur()
			return m, nil
		case "tab":
			if m.name.Focused() {
				return m.focusUsername()
			}
			if m.username.Focused() {
				return m.focusTimezone()
			}
			if m.timezone.Focused() {
				return m.focusLocation()
			}
			return m.focusName()
		case "shift+tab":
			if m.name.Focused() {
				return m.focusLocation()
			}
			if m.location.Focused() {
				return m.focusTimezone()
			}
			if m.timezone.Focused() {
				return m.focusUsername()
			}
			if m.username.Focused() {
				return m.focusName()
			}
		case "enter":
			name, username := strings.TrimSpace(m.name.Value()), strings.TrimSpace(m.username.Value())
			timezone, location := strings.TrimSpace(m.timezone.Value()), strings.TrimSpace(m.location.Value())
			if name == "" {
				m.errorText = "Name is required."
				return m.focusName()
			}
			if username == "" {
				m.errorText = "Username is required."
				return m.focusUsername()
			}
			if timezone == "" || timezone == "Local" {
				m.errorText = "Enter a valid IANA timezone."
				return m.focusTimezone()
			}
			if _, err := time.LoadLocation(timezone); err != nil {
				m.errorText = "Enter a valid IANA timezone."
				return m.focusTimezone()
			}
			if location == "" {
				m.errorText = "Location is required."
				return m.focusLocation()
			}
			m.errorText = ""
			m.saving = true
			m.name.Blur()
			m.username.Blur()
			m.timezone.Blur()
			m.location.Blur()
			return m, func() tea.Msg {
				user, err := updateUser(
					userInfo{
						userID:   m.userID,
						name:     name,
						username: username,
						timezone: timezone,
						location: location,
					},
					m.accessToken,
					m.apiAddress,
				)
				if err != nil {
					return profileFailedMsg{err: err}
				}
				return profileUpdatedMsg{user: user}
			}
		}
	}
	var cmd tea.Cmd
	if m.name.Focused() {
		m.name, cmd = m.name.Update(msg)
	} else if m.username.Focused() {
		m.username, cmd = m.username.Update(msg)
	} else if m.timezone.Focused() {
		m.timezone, cmd = m.timezone.Update(msg)
	} else {
		m.location, cmd = m.location.Update(msg)
	}
	return m, cmd
}

func (m profileModel) View() string {
	view := "Edit profile\n\n" + m.name.View() + "\n" + m.username.View() + "\n" + m.timezone.View() + "\n" + m.location.View()
	if m.confirmDelete {
		return view + "\n\nDelete this account? This cannot be undone. Press y to delete or n to cancel."
	}
	if m.deleting {
		return view + "\n\nDeleting account…"
	}
	if m.saving {
		return view + "\n\nSaving…"
	}
	if m.errorText != "" {
		view += "\n\n" + m.errorText
	}
	return view +
		"\n\nTab to switch fields • Enter to save • " +
		"Ctrl+D to delete account • Esc to cancel • Ctrl+C to quit"
}
