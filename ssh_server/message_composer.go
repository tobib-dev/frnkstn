package main

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
)

const maxMessageCharacters = 4000

type messageComposer struct{ textarea.Model }

func newMessageComposer() messageComposer {
	input := textarea.New()
	input.Prompt = ""
	input.ShowLineNumbers = false
	input.CharLimit = maxMessageCharacters
	input.MaxHeight = 0
	input.MaxWidth = 0
	input.MaxContentHeight = maxMessageCharacters
	input.KeyMap.InsertNewline.SetKeys("shift+enter", "ctrl+j")
	input.SetHeight(3)
	input.SetWidth(70)
	return messageComposer{input}
}

func (m messageComposer) View() string {
	return "Message:\n" + m.Model.View() + fmt.Sprintf("\n%d/%d characters", len([]rune(m.Value())), maxMessageCharacters)
}

func (m messageComposer) Update(msg tea.Msg) (messageComposer, tea.Cmd) {
	var cmd tea.Cmd
	m.Model, cmd = m.Model.Update(msg)
	if value := []rune(m.Value()); len(value) > maxMessageCharacters {
		position := m.Position()
		m.SetValue(string(value[:maxMessageCharacters]))
		m.SetCursor(min(position, maxMessageCharacters))
	}
	return m, cmd
}

func (m *messageComposer) SetValue(value string) {
	if runes := []rune(value); len(runes) > maxMessageCharacters {
		value = string(runes[:maxMessageCharacters])
	}
	m.Model.SetValue(value)
	m.revealCursor()
}

// Programmatic edits need an update to scroll the textarea to its cursor.
func (m *messageComposer) revealCursor() {
	focused := m.Focused()
	m.Model.Focus()
	m.Model, _ = m.Model.Update(nil)
	if !focused {
		m.Model.Blur()
	}
}

func (m messageComposer) Position() int {
	lines := strings.Split(m.Value(), "\n")
	pos := m.LineInfo().StartColumn + m.LineInfo().ColumnOffset
	for i := 0; i < m.Line(); i++ {
		pos += len([]rune(lines[i])) + 1
	}
	return pos
}

func (m *messageComposer) SetCursor(pos int) {
	value := []rune(m.Value())
	prefix := string(value[:min(max(0, pos), len(value))])
	lines := strings.Split(prefix, "\n")
	for m.Line() > len(lines)-1 {
		m.CursorUp()
	}
	for m.Line() < len(lines)-1 {
		m.CursorDown()
	}
	m.SetCursorColumn(len([]rune(lines[len(lines)-1])))
	m.revealCursor()
}

func (m *messageComposer) resize(width, height int) {
	if m.Width() == 0 {
		*m = newMessageComposer()
	}
	m.SetWidth(max(1, width-conversationMargin))
	m.SetHeight(max(1, min(5, (height-conversationMargin)/3)))
}
