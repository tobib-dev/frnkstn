package main

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	serversv1 "github.com/tobib-dev/frnkstn-proto/servers/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type threadLookupClient struct {
	serversv1.ServerServiceClient
}

func (threadLookupClient) GetThreads(context.Context, *serversv1.GetThreadsRequest, ...grpc.CallOption) (*serversv1.GetThreadsResponse, error) {
	return &serversv1.GetThreadsResponse{Items: []*serversv1.ThreadItem{{ThreadId: "thread"}}}, nil
}

func (threadLookupClient) GetThread(context.Context, *serversv1.GetThreadRequest, ...grpc.CallOption) (*serversv1.GetThreadResponse, error) {
	return &serversv1.GetThreadResponse{Items: []*serversv1.ThreadItem{
		{ThreadId: "thread", MessageId: "reply"},
		{ThreadId: "thread", MessageId: "root"},
	}}, nil
}

func TestFindMessageThread(t *testing.T) {
	for _, messageID := range []string{"root", "reply", "unrelated"} {
		t.Run(messageID, func(t *testing.T) {
			id, items, err := findMessageThread(context.Background(), threadLookupClient{}, "server", "channel", messageID)
			if messageID == "unrelated" {
				if status.Code(err) != codes.NotFound {
					t.Fatalf("expected NotFound, got %v", err)
				}
				return
			}
			if err != nil || id != "thread" || len(items) != 2 {
				t.Fatalf("unexpected thread: id=%q items=%v error=%v", id, items, err)
			}
		})
	}
}

func TestChannelMessageArrowsFollowDisplayOrder(t *testing.T) {
	m := newServersModel("user", bearerToken{}, "")
	m.page, m.busy = serverChannelMessages, false
	m.messages = []*serversv1.MessageItem{{MessageId: "newest"}, {MessageId: "middle"}, {MessageId: "oldest"}}
	for _, key := range []rune{tea.KeyUp, tea.KeyUp, tea.KeyUp, tea.KeyDown, tea.KeyDown, tea.KeyDown} {
		previous := m.messageSelected
		m, _ = m.Update(tea.KeyPressMsg{Code: key})
		expected := min(previous+1, len(m.messages)-1)
		if key == tea.KeyDown {
			expected = max(0, previous-1)
		}
		if m.messageSelected != expected {
			t.Fatalf("key=%v selected=%d, want=%d", key, m.messageSelected, expected)
		}
	}
}

type threadReplyClient struct {
	serversv1.ServerServiceClient
	item *serversv1.ThreadItem
}

func (c threadReplyClient) CreateReply(context.Context, *serversv1.CreateReplyRequest, ...grpc.CallOption) (*serversv1.CreateReplyResponse, error) {
	return &serversv1.CreateReplyResponse{Item: c.item}, nil
}

func (c threadReplyClient) ReplyThread(context.Context, *serversv1.ReplyThreadRequest, ...grpc.CallOption) (*serversv1.ReplyThreadResponse, error) {
	return &serversv1.ReplyThreadResponse{Item: c.item}, nil
}

func TestThreadReplyImmediatelyUpdatesThreadAndChannel(t *testing.T) {
	for _, operation := range []serverOperation{createThread, replyThread} {
		t.Run(map[serverOperation]string{createThread: "create", replyThread: "reply"}[operation], func(t *testing.T) {
			m := newServersModel("author", bearerToken{}, "")
			m.item = &serversv1.ServerItem{ServerId: "server", ServerName: "Server"}
			m.channels = []*serversv1.ChannelItem{{ChannelId: "channel", ChannelName: "general"}}
			m.messages = []*serversv1.MessageItem{{MessageId: "root", Content: "Original message", AuthorUsername: "root author"}}
			m.threadMessages = []*serversv1.ThreadItem{{MessageId: "root", ThreadId: "root", Content: "Original message"}}
			m.page, m.composeThreadID, m.busy = serverComposeMessage, "root", true
			m.messageInput.SetValue("A new reply")
			item := &serversv1.ThreadItem{ServerId: "server", ChannelId: "channel", ThreadId: "root", MessageId: "reply", AuthorId: "author", AuthorName: "Alice", Content: "A new reply"}
			result := serverResultMsg{operation: operation}
			m.threadWriteRequest(context.Background(), threadReplyClient{item: item}, &result)
			m, _ = m.Update(result)
			if m.busy || m.page != serverComposeMessage || m.messageInput.Value() != "" || len(m.threadMessages) != 2 || m.threadMessages[0].GetMessageId() != "reply" {
				t.Fatalf("thread not immediately updated: %+v", m)
			}
			if !strings.Contains(m.View(), "A new reply") {
				t.Fatal("author cannot see the reply in the thread")
			}
			m.page = serverChannelMessages
			if len(m.messages) != 2 || m.messages[0].GetMessageId() != "reply" || !strings.Contains(m.View(), "A new reply") {
				t.Fatal("channel history requires a reload to see the reply")
			}
		})
	}
}
