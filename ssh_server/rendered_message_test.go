package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestRenderedMessageIndentsContinuationLines(t *testing.T) {
	for _, prefix := range []string{"You: ", "> Alice: ", "用户: "} {
		message := renderedMessage(prefix, "This is a long message that should wrap.\nAnother line.", 32)
		lines := strings.Split(message, "\n")
		if len(lines) < 3 || !strings.HasPrefix(lines[0], prefix) {
			t.Fatalf("message did not wrap: %q", message)
		}
		for _, line := range lines[1:] {
			if !strings.HasPrefix(line, strings.Repeat(" ", ansi.StringWidth(prefix))) || ansi.StringWidth(line) > 28 {
				t.Fatalf("continuation is not aligned within the viewport: %q", line)
			}
		}
	}
}

func TestRenderedMessageFitsNarrowViewport(t *testing.T) {
	for _, width := range []int{5, 12, 24} {
		message := renderedMessage("Long author name: ", "Message content", width)
		for _, line := range strings.Split(message, "\n") {
			if ansi.StringWidth(line) > width-conversationMargin {
				t.Fatalf("message exceeds viewport: %q", line)
			}
		}
	}
}
