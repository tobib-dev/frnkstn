package main

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type messageHistory struct {
	strings.Builder
	width    int
	day      string
	location *time.Location
}

func (h *messageHistory) add(sender, content string, sentAt time.Time, selected bool) {
	width := h.width
	if width <= 0 {
		width = 80
	}
	width = max(1, width-conversationMargin)
	if h.Len() > 0 {
		h.WriteByte('\n')
	}
	secondary := lipgloss.NewStyle().Faint(true)
	if !sentAt.IsZero() {
		if h.location != nil {
			sentAt = sentAt.In(h.location)
		} else {
			sentAt = sentAt.Local()
		}
		day := sentAt.Format("January 2, 2006")
		if day != h.day {
			label := ansi.Wrap(day, width, "")
			for _, line := range strings.Split(label, "\n") {
				h.WriteString(strings.Repeat(" ", max(0, (width-ansi.StringWidth(line))/2)) + secondary.Render(line) + "\n")
			}
			h.day = day
		}
	}
	if sender == "" {
		sender = "Unknown user"
	}
	if selected {
		sender = "> " + sender
	}
	header := lipgloss.NewStyle().Bold(true).Render(sender)
	if !sentAt.IsZero() {
		header += " " + secondary.Render(sentAt.Format("1/2/2006, 3:04 PM"))
	}
	h.WriteString(ansi.Wrap(header, width, "") + "\n" + ansi.Wrap(content, width, "") + "\n")
}
