package e2e

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"
	"github.com/gotd/teled/teledtest"

	"github.com/gotd/cli/internal/client"
)

// createChannel creates a channel as a and returns it.
func (a *account) createChannel(t *testing.T, title string, megagroup bool, members ...*tg.User) *tg.Channel {
	t.Helper()
	res, err := a.api.ChannelsCreateChannel(a.ctx(t), &tg.ChannelsCreateChannelRequest{
		Title: title, Megagroup: megagroup, Broadcast: !megagroup,
	})
	require.NoError(t, err)
	u := res.(*tg.Updates)
	a.State().ApplyEntities(u.Users, u.Chats)
	ch := u.Chats[0].(*tg.Channel)

	if len(members) > 0 {
		in := make([]tg.InputUserClass, 0, len(members))
		for _, m := range members {
			in = append(in, &tg.InputUser{UserID: m.ID, AccessHash: m.AccessHash})
		}
		_, err := a.api.ChannelsInviteToChannel(a.ctx(t), &tg.ChannelsInviteToChannelRequest{
			Channel: &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}, Users: in,
		})
		require.NoError(t, err)
	}
	return ch
}

func TestSupergroup(t *testing.T) {
	srv := teledtest.NewMemory(t)
	biba := start(t, srv, bibaPhone, "Биба")
	boba := start(t, srv, bobaPhone, "Боба")
	biba.know(t, bobaPhone, "Боба")

	ch := biba.createChannel(t, "Чат", true, boba.user)
	group := client.Channel(ch.ID)

	// Boba gets the supergroup as a new dialog.
	boba.eventually(t, "new supergroup", func() bool {
		d, ok := boba.State().Dialog(group)
		return ok && d.Top != nil && d.Top.Service != ""
	})
	require.Equal(t, "Чат", boba.State().Name(group))

	// Messages flow both ways through the channel's pts.
	require.NoError(t, boba.LoadHistory(boba.ctx(t), group, client.Around, 0))
	require.NoError(t, biba.LoadHistory(biba.ctx(t), group, client.Around, 0))
	require.NoError(t, biba.Send(biba.ctx(t), group, "привет, чат", 0))
	boba.follow(t, group, "Biba's message", "привет, чат")
	require.NoError(t, boba.Send(boba.ctx(t), group, "привет, Биба", 0))
	biba.follow(t, group, "Boba's message", "привет, Биба")

	h := biba.State().History(group)
	last := h.Messages[len(h.Messages)-1]
	require.Equal(t, client.User(boba.user.ID), last.From)
	require.False(t, last.Out)

	// Biba reads it: Boba sees the read tick.
	require.NoError(t, biba.ReadHistory(biba.ctx(t), group, last.ID))
	boba.eventually(t, "read outbox", func() bool {
		d, ok := boba.State().Dialog(group)
		return ok && d.ReadOutboxMaxID >= last.ID
	})

	// Boba edits and deletes his message.
	require.NoError(t, boba.Edit(boba.ctx(t), group, last.ID, "привет, Биба!"))
	biba.eventually(t, "edit", func() bool {
		return lastText(biba.State().History(group)) == "привет, Биба!"
	})
	require.NoError(t, boba.Delete(boba.ctx(t), group, []int{last.ID}, true))
	biba.eventually(t, "delete", func() bool {
		return lastText(biba.State().History(group)) == "привет, чат"
	})
}

func TestBroadcastChannel(t *testing.T) {
	srv := teledtest.NewMemory(t)
	biba := start(t, srv, bibaPhone, "Биба")
	boba := start(t, srv, bobaPhone, "Боба")
	biba.know(t, bobaPhone, "Боба")

	ch := biba.createChannel(t, "Новости", false, boba.user)
	news := client.Channel(ch.ID)

	boba.eventually(t, "new channel", func() bool {
		_, ok := boba.State().Dialog(news)
		return ok
	})
	require.NoError(t, boba.LoadHistory(boba.ctx(t), news, client.Around, 0))
	require.NoError(t, biba.Send(biba.ctx(t), news, "первый пост", 0))
	boba.follow(t, news, "the post", "первый пост")

	h := boba.State().History(news)
	post := h.Messages[len(h.Messages)-1]
	require.True(t, post.Post)
	require.True(t, post.From.IsZero(), "a post is signed by the channel")

	// Subscribers do not post.
	require.Error(t, boba.Send(boba.ctx(t), news, "можно?", 0))
}
