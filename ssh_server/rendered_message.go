package main

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

func renderedMessage(prefix, content string, terminalWidth int) string {
	if terminalWidth <= 0 {
		terminalWidth = 80
	}
	width := max(1, terminalWidth-conversationMargin)
	indent := ansi.StringWidth(prefix)
	if indent >= width {
		// Keep long author labels readable without squeezing the message to one column.
		indent = min(2, width-1)
		prefix = ansi.Wrap(prefix, width, "") + "\n" + strings.Repeat(" ", indent)
	}
	content = ansi.Wrap(content, width-indent, "")
	return prefix + strings.ReplaceAll(content, "\n", "\n"+strings.Repeat(" ", indent))
}
