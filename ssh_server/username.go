package main

import (
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	github "github.com/tobib-dev/frnkstn/internal/github"
)

type usernameCreatedMsg struct{ userID string }
type usernameFailedMsg struct{ err error }

type usernameModel struct {
	input         textinput.Model
	nameInput     textinput.Model
	timezoneInput textinput.Model
	locationInput textinput.Model
	apiAddress    string
	identity      github.User
	submitting    bool
	errorText     string
}

func newUsernameModel(apiAddress string, identity github.User) usernameModel {
	input := textinput.New()
	input.Prompt = "enter username: "
	input.SetVirtualCursor(true)
	nameInput := textinput.New()
	nameInput.Prompt = "enter name: "
	nameInput.SetVirtualCursor(true)
	timezoneInput := textinput.New()
	timezoneInput.Prompt = "timezone (e.g. America/Chicago): "
	timezoneInput.SetVirtualCursor(true)
	locationInput := textinput.New()
	locationInput.Prompt = "location (city, country): "
	locationInput.SetVirtualCursor(true)
	return usernameModel{nameInput: nameInput, input: input, timezoneInput: timezoneInput, locationInput: locationInput, apiAddress: apiAddress, identity: identity}
}

func (m usernameModel) focus(index int) (usernameModel, tea.Cmd) {
	m.nameInput.Blur()
	m.input.Blur()
	m.timezoneInput.Blur()
	m.locationInput.Blur()
	switch index {
	case 0:
		return m, m.nameInput.Focus()
	case 1:
		return m, m.input.Focus()
	case 2:
		return m, m.timezoneInput.Focus()
	default:
		return m, m.locationInput.Focus()
	}
}

func (m usernameModel) focusedIndex() int {
	switch {
	case m.nameInput.Focused():
		return 0
	case m.input.Focused():
		return 1
	case m.timezoneInput.Focused():
		return 2
	default:
		return 3
	}
}

func (m usernameModel) Update(msg tea.Msg) (usernameModel, tea.Cmd) {
	if _, ok := msg.(usernameFailedMsg); ok {
		m.submitting = false
		m.errorText = "Could not create account. Please try again."
		return m.focus(1)
	}
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "tab", "shift+tab":
			if m.submitting {
				return m, nil
			}
			delta := 1
			if key.String() == "shift+tab" {
				delta = 3
			}
			return m.focus((m.focusedIndex() + delta) % 4)
		case "enter":
			if m.submitting {
				return m, nil
			}
			name := strings.TrimSpace(m.nameInput.Value())
			if name == "" {
				m.errorText = "Name is required."
				return m.focus(0)
			}
			username := strings.TrimSpace(m.input.Value())
			if m.focusedIndex() > 0 && username == "" {
				m.errorText = "Username is required."
				return m.focus(1)
			}
			if m.focusedIndex() < 3 {
				m.errorText = ""
				return m.focus(m.focusedIndex() + 1)
			}
			timezone := strings.TrimSpace(m.timezoneInput.Value())
			if timezone == "" || timezone == "Local" {
				m.errorText = "Enter a valid IANA timezone."
				return m.focus(2)
			}
			if _, err := time.LoadLocation(timezone); err != nil {
				m.errorText = "Enter a valid IANA timezone."
				return m.focus(2)
			}
			location := strings.TrimSpace(m.locationInput.Value())
			if location == "" {
				m.errorText = "Location is required."
				return m.focus(3)
			}
			m.submitting = true
			m.errorText = ""
			m.nameInput.Blur()
			m.input.Blur()
			m.timezoneInput.Blur()
			m.locationInput.Blur()
			return m, func() tea.Msg {
				userID, err := createUser(name, username, timezone, location, m.identity, m.apiAddress)
				if err != nil {
					return usernameFailedMsg{err: err}
				}
				return usernameCreatedMsg{userID: userID}
			}
		}
	}
	if m.submitting {
		return m, nil
	}
	var cmd tea.Cmd
	if m.nameInput.Focused() {
		m.nameInput, cmd = m.nameInput.Update(msg)
	} else if m.input.Focused() {
		m.input, cmd = m.input.Update(msg)
	} else if m.timezoneInput.Focused() {
		m.timezoneInput, cmd = m.timezoneInput.Update(msg)
	} else {
		m.locationInput, cmd = m.locationInput.Update(msg)
	}
	return m, cmd
}

func (m usernameModel) View() string {
	view := "Create account\n\n" + m.nameInput.View() + "\n" + m.input.View() + "\n" + m.timezoneInput.View() + "\n" + m.locationInput.View()
	if m.submitting {
		return view + "\n\nCreating account…"
	}
	if m.errorText != "" {
		view += "\n\n" + m.errorText
	}
	return view + "\n\nTab to switch fields • Enter to continue • Ctrl+C to quit"
}
