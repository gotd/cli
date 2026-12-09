package e2e

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"
	"github.com/gotd/teled/teledtest"

	"github.com/gotd/cli/internal/client"
)

func TestBasicGroup(t *testing.T) {
	srv := teledtest.NewMemory(t)
	biba := start(t, srv, bibaPhone, "Биба")
	boba := start(t, srv, bobaPhone, "Боба")
	biba.know(t, bobaPhone, "Боба")

	// Biba creates a group with Boba.
	bobaUser := boba.user
	res, err := biba.api.MessagesCreateChat(biba.ctx(t), &tg.MessagesCreateChatRequest{
		Users: []tg.InputUserClass{&tg.InputUser{UserID: bobaUser.ID, AccessHash: bobaUser.AccessHash}},
		Title: "Друзья",
	})
	require.NoError(t, err)
	chats := res.Updates.(*tg.Updates).Chats
	require.Len(t, chats, 1)
	biba.State().ApplyEntities(nil, chats)
	group := client.Chat(chats[0].GetID())

	// Boba gets the group as a new dialog, opened by a service message.
	boba.eventually(t, "new group", func() bool {
		d, ok := boba.State().Dialog(group)
		return ok && d.Top != nil && d.Top.Service != ""
	})
	require.Equal(t, "Друзья", boba.State().Name(group))
	require.NoError(t, boba.LoadHistory(boba.ctx(t), group, client.Around, 0))
	h := boba.State().History(group)
	require.Len(t, h.Messages, 1)
	require.Contains(t, h.Messages[0].Service, "Друзья")

	// Boba writes; Biba sees who wrote.
	require.NoError(t, biba.LoadHistory(biba.ctx(t), group, client.Around, 0))
	require.NoError(t, boba.Send(boba.ctx(t), group, "всем привет", 0))
	biba.follow(t, group, "Boba's message", "всем привет")
	h = biba.State().History(group)
	last := h.Messages[len(h.Messages)-1]
	require.Equal(t, client.User(bobaUser.ID), last.From)
	require.False(t, last.Out)

	// Biba reads it: Boba sees the read tick.
	require.NoError(t, biba.ReadHistory(biba.ctx(t), group, last.ID))
	boba.eventually(t, "read outbox", func() bool {
		d, ok := boba.State().Dialog(group)
		h := boba.State().History(group)
		return ok && len(h.Messages) > 0 && d.ReadOutboxMaxID >= h.Messages[len(h.Messages)-1].ID
	})

	// Biba types and renames the group.
	require.NoError(t, biba.SetTyping(biba.ctx(t), group))
	boba.eventually(t, "typing", func() bool {
		names := boba.State().TypingNames(group, time.Now())
		return len(names) == 1 && names[0] == "Биба is typing"
	})
	_, err = biba.api.MessagesEditChatTitle(biba.ctx(t), &tg.MessagesEditChatTitleRequest{
		ChatID: group.ID, Title: "Трое",
	})
	require.NoError(t, err)
	boba.eventually(t, "new title", func() bool {
		return boba.State().Name(group) == "Трое"
	})
}
