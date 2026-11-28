package main

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestMessageComposerLimitAndWrappedCursor(t *testing.T) {
	input := newMessageComposer()
	input.resize(30, 24)
	input.SetValue(strings.Repeat("x", maxMessageCharacters+100))
	if len([]rune(input.Value())) != maxMessageCharacters {
		t.Fatal("message length was not limited")
	}
	input.InsertString("extra")
	if len([]rune(input.Value())) > maxMessageCharacters {
		t.Fatal("typing bypassed limit")
	}
	input.SetValue("start " + strings.Repeat("long words ", 100) + " end")
	if !strings.Contains(input.View(), "end") || lipgloss.Width(input.View()) > 26 {
		t.Fatalf("wrapped composer end missing or too wide (%d): %q", lipgloss.Width(input.View()), input.View())
	}
	input.SetCursor(0)
	if input.Position() != 0 || !strings.Contains(ansi.Strip(input.View()), "start") {
		t.Fatal("cannot navigate back to the start of a long message")
	}
	input.SetValue("first line\nsecond line")
	input.SetCursor(14)
	if input.Position() != 14 {
		t.Fatalf("multiline cursor position=%d, want 14", input.Position())
	}
}

func TestMessageComposerShowsLabelOnce(t *testing.T) {
	input := newMessageComposer()
	input.resize(30, 24)
	for _, value := range []string{"", "first line\nsecond line", strings.Repeat("wrapped text ", 30)} {
		input.SetValue(value)
		if strings.Count(ansi.Strip(input.View()), "Message:") != 1 {
			t.Fatal("composer must show one label, including when scrolled")
		}
		if input.Value() != value {
			t.Fatal("rendering changed the message")
		}
	}
}
