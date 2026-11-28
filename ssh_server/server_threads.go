package main

import (
	"context"
	"strings"

	serversv1 "github.com/tobib-dev/frnkstn-proto/servers/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func findMessageThread(
	ctx context.Context, client serversv1.ServerServiceClient,
	serverID, channelID, messageID string,
) (string, []*serversv1.ThreadItem, error) {
	threads, err := client.GetThreads(ctx, &serversv1.GetThreadsRequest{
		ServerId: serverID, ChannelId: channelID,
	})
	if err != nil {
		return "", nil, err
	}
	// shortcut: message responses lack thread IDs; add them if lookup cost grows with thread count.
	seen := make(map[string]bool)
	for _, thread := range threads.GetItems() {
		threadID := thread.GetThreadId()
		if seen[threadID] {
			continue
		}
		seen[threadID] = true
		response, err := client.GetThread(ctx, &serversv1.GetThreadRequest{
			ServerId: serverID, ChannelId: channelID, ThreadId: threadID,
		})
		if err != nil {
			return "", nil, err
		}
		for _, item := range response.GetItems() {
			if item.GetMessageId() == messageID {
				return threadID, response.GetItems(), nil
			}
		}
	}
	return "", nil, status.Error(codes.NotFound, "message thread not found")
}

func (m serversModel) threadWriteRequest(
	ctx context.Context, client serversv1.ServerServiceClient, result *serverResultMsg,
) {
	tags, err := resolveMentionedUsers(ctx, client, m.item.GetServerId(), m.messageInput.Value())
	if err != nil {
		result.err = err
		return
	}
	channelID := m.channels[m.channelSelected].GetChannelId()
	content := strings.TrimSpace(m.messageInput.Value())
	if result.operation == createThread {
		response, err := client.CreateReply(ctx, &serversv1.CreateReplyRequest{
			ServerId: m.item.GetServerId(), ChannelId: channelID,
			OriginalMessageId: m.messages[m.messageSelected].GetMessageId(),
			AuthorId:          m.userID, Content: content, TaggedUserIds: tags,
		})
		result.threadMessage, result.err = response.GetItem(), err
	} else {
		response, err := client.ReplyThread(ctx, &serversv1.ReplyThreadRequest{
			ServerId: m.item.GetServerId(), ChannelId: channelID, ThreadId: m.composeThreadID,
			AuthorId: m.userID, Content: content, TaggedUserIds: tags,
		})
		result.threadMessage, result.err = response.GetItem(), err
	}
	if result.err == nil && result.threadMessage == nil {
		result.err = status.Error(codes.Internal, "thread response is missing its item")
	}
}

func (m *serversModel) applyThreadReply(item *serversv1.ThreadItem, created bool) {
	if item == nil {
		return
	}
	if created {
		m.threadMessages = nil
		for _, message := range m.messages {
			if message.GetMessageId() == item.GetThreadId() {
				m.threadMessages = []*serversv1.ThreadItem{{
					ServerId: message.GetServerId(), ChannelId: message.GetChannelId(), ThreadId: item.GetThreadId(),
					MessageId: message.GetMessageId(), AuthorId: message.GetAuthorId(),
					AuthorName: message.GetAuthorUsername(), Content: message.GetContent(), Edited: message.GetEdited(),
				}}
				break
			}
		}
	}
	m.threadMessages = append([]*serversv1.ThreadItem{item}, m.threadMessages...)
	message := &serversv1.MessageItem{
		ServerId: item.GetServerId(), ChannelId: item.GetChannelId(), MessageId: item.GetMessageId(),
		AuthorId: item.GetAuthorId(), AuthorUsername: item.GetAuthorName(), Content: item.GetContent(), Edited: item.GetEdited(),
	}
	for _, id := range item.GetTaggedUserIds() {
		message.TaggedUsers = append(message.TaggedUsers, &serversv1.TaggedUser{Id: id})
	}
	m.messages = append([]*serversv1.MessageItem{message}, m.messages...)
	m.threadID, m.composeThreadID = item.GetThreadId(), item.GetThreadId()
	m.creatingThread, m.historyScroll, m.messageSelected = false, 0, 0
	m.page, m.notice = serverComposeMessage, "Reply sent."
	m.messageInput.Reset()
}
