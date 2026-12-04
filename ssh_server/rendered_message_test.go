package main

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestMessageHistoryGroupsLocalDates(t *testing.T) {
	history := messageHistory{width: 44}
	first := time.Date(2026, time.November, 28, 13, 29, 0, 0, time.Local)
	history.add("Alice", "First message", first, false)
	history.add("You", "Second message", first.Add(time.Minute), false)
	history.add("You", "Next day", first.AddDate(0, 0, 1), true)
	view := ansi.Strip(history.String())
	if !strings.Contains(view, "First message\n\nYou") {
		t.Fatal("messages on the same date need a blank line between them")
	}
	for _, day := range []string{"November 28, 2026", "November 29, 2026"} {
		if strings.Count(view, day) != 1 {
			t.Fatalf("date should appear once per day: %q", view)
		}
	}
	if !strings.Contains(view, "Alice 11/28/2026, 1:29 PM\nFirst message") ||
		!strings.Contains(view, "> You 11/29/2026, 1:29 PM\nNext day") {
		t.Fatalf("sender/time and body are not on separate lines: %q", view)
	}
	if strings.ContainsAny(view, "─│") {
		t.Fatal("date separators must not use lines")
	}
}

func TestMessageHistoryUsesClientTimezone(t *testing.T) {
	history := messageHistory{width: 60, location: time.FixedZone("client", -6*60*60)}
	history.add("Alice", "Before midnight", time.Date(2026, 11, 29, 5, 30, 0, 0, time.UTC), false)
	history.add("Bob", "After midnight", time.Date(2026, 11, 29, 6, 30, 0, 0, time.UTC), false)
	view := ansi.Strip(history.String())
	if !strings.Contains(view, "November 28, 2026\nAlice 11/28/2026, 11:30 PM") ||
		!strings.Contains(view, "November 29, 2026\nBob 11/29/2026, 12:30 AM") {
		t.Fatalf("message dates should use the client timezone: %q", view)
	}
}

func TestMessageHistoryWrapsWithoutIndent(t *testing.T) {
	history := messageHistory{width: 32}
	history.add("You", "This is a long message that should wrap.\nAnother line.", time.Time{}, false)
	lines := strings.Split(strings.TrimSuffix(ansi.Strip(history.String()), "\n"), "\n")
	if lines[0] != "You" || len(lines) < 4 {
		t.Fatalf("unexpected message: %q", lines)
	}
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, " ") || ansi.StringWidth(line) > 28 {
			t.Fatalf("body is indented or too wide: %q", line)
		}
	}
}

func TestMessageHistoryFitsNarrowViewport(t *testing.T) {
	for _, width := range []int{5, 12, 24} {
		history := messageHistory{width: width}
		history.add("Long author name", "Message content", time.Date(2026, 11, 28, 10, 0, 0, 0, time.Local), false)
		for _, line := range strings.Split(history.String(), "\n") {
			if ansi.StringWidth(line) > width-conversationMargin {
				t.Fatalf("message exceeds viewport: %q", line)
			}
		}
	}
}
