// Package e2e tests the interactive client against a real MTProto server:
// teled (github.com/gotd/teled), in memory, never real Telegram.
//
// It is a separate module so that teled's dependencies stay out of the
// CLI's go.mod.
package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest"
	"golang.org/x/sync/errgroup"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
	"github.com/gotd/teled/teledtest"

	"github.com/gotd/cli/internal/client"
)

const (
	bibaPhone = "+15550003333"
	bobaPhone = "+15550004444"
	timeout   = 10 * time.Second
)

// account is a running client of a test account.
type account struct {
	*client.Session
	api  *tg.Client
	user *tg.User
}

// start signs up an account and runs its client with updates until the
// test ends.
func start(t *testing.T, srv *teledtest.Server, phone, name string) *account {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	storage := &session.StorageMemory{}
	user, err := srv.SignUp(ctx, storage, phone, name)
	require.NoError(t, err)

	upd := &client.Updates{}
	opts := srv.ClientOptions(storage)
	upd.Install(&opts)
	tgc := telegram.NewClient(telegram.TestAppID, telegram.TestAppHash, opts)

	ready := make(chan *account, 1)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		return tgc.Run(gctx, func(ctx context.Context) error {
			api := tgc.API()
			pm := peers.Options{}.Build(api)
			sess, err := upd.Start(ctx, api, pm, zaptest.NewLogger(t, zaptest.Level(zap.WarnLevel)).Named(name))
			if err != nil {
				return err
			}
			ready <- &account{Session: sess, api: api, user: user}
			return sess.Run(ctx)
		})
	})
	t.Cleanup(func() {
		cancel()
		_ = g.Wait()
	})
	select {
	case a := <-ready:
		return a
	case <-time.After(timeout):
		cancel()
		require.NoError(t, g.Wait())
		t.Fatal("client did not start")
		return nil
	}
}

func (a *account) ctx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	return ctx
}

// know makes peer known to a, as a contact by phone.
func (a *account) know(t *testing.T, phone, name string) client.PeerID {
	t.Helper()
	r, err := a.api.ContactsImportContacts(a.ctx(t), []tg.InputPhoneContact{{Phone: phone, FirstName: name}})
	require.NoError(t, err)
	require.NotEmpty(t, r.Users)
	a.State().ApplyEntities(r.Users, nil)
	u := r.Users[0].(*tg.User)
	return client.User(u.ID)
}

// eventually waits until cond holds, re-checking on every change.
func (a *account) eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(timeout)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for !cond() {
		select {
		case <-a.Notify():
			a.TakeChanges()
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting: %s", what)
		}
	}
}

func lastText(h client.History) string {
	if len(h.Messages) == 0 {
		return ""
	}
	return h.Messages[len(h.Messages)-1].Text
}

func TestConversation(t *testing.T) {
	srv := teledtest.NewMemory(t)
	biba := start(t, srv, bibaPhone, "Биба")
	boba := start(t, srv, bobaPhone, "Боба")
	bobaID := biba.know(t, bobaPhone, "Боба")
	bibaID := boba.know(t, bibaPhone, "Биба")

	// Boba writes first: Biba gets a new dialog with an unread message.
	require.NoError(t, boba.Send(boba.ctx(t), bibaID, "привет, Биба", 0))
	biba.eventually(t, "new dialog", func() bool {
		d, ok := biba.State().Dialog(bobaID)
		return ok && d.Top != nil && d.Top.Text == "привет, Биба" && d.UnreadCount == 1
	})

	// Biba opens the dialog and reads it: Boba sees the read tick.
	require.NoError(t, biba.LoadHistory(biba.ctx(t), bobaID, client.Around, 0))
	h := biba.State().History(bobaID)
	require.True(t, h.AtStart)
	require.True(t, h.AtEnd)
	require.Equal(t, "привет, Биба", lastText(h))
	require.NoError(t, biba.ReadHistory(biba.ctx(t), bobaID, h.Messages[len(h.Messages)-1].ID))
	d, _ := biba.State().Dialog(bobaID)
	require.Zero(t, d.UnreadCount)

	require.NoError(t, boba.LoadDialogs(boba.ctx(t), 0))
	require.NoError(t, boba.LoadHistory(boba.ctx(t), bibaID, client.Around, 0))
	sent := boba.State().History(bibaID).Messages[0].ID
	boba.eventually(t, "read outbox", func() bool {
		d, ok := boba.State().Dialog(bibaID)
		return ok && d.ReadOutboxMaxID >= sent
	})

	// Biba types and answers.
	require.NoError(t, biba.SetTyping(biba.ctx(t), bobaID))
	boba.eventually(t, "typing", func() bool {
		return len(boba.State().TypingNames(bibaID, time.Now())) == 1
	})
	require.NoError(t, biba.Send(biba.ctx(t), bobaID, "привет, Боба", 0))
	require.Equal(t, "привет, Боба", lastText(biba.State().History(bobaID)), "own message is in the history at once")
	boba.eventually(t, "answer", func() bool {
		return lastText(boba.State().History(bibaID)) == "привет, Боба"
	})
	require.Empty(t, boba.State().TypingNames(bibaID, time.Now()), "a message ends typing")

	// Biba edits it.
	answer := biba.State().History(bobaID).Messages
	answerID := answer[len(answer)-1].ID
	require.NoError(t, biba.Edit(biba.ctx(t), bobaID, answerID, "привет, Боба!"))
	boba.eventually(t, "edit", func() bool {
		h := boba.State().History(bibaID)
		return lastText(h) == "привет, Боба!" && !h.Messages[len(h.Messages)-1].EditDate.IsZero()
	})

	// And deletes it for both.
	require.NoError(t, biba.Delete(biba.ctx(t), bobaID, []int{answerID}, true))
	require.Equal(t, "привет, Биба", lastText(biba.State().History(bobaID)))
	boba.eventually(t, "delete", func() bool {
		return lastText(boba.State().History(bibaID)) == "привет, Биба"
	})
	boba.eventually(t, "top after delete", func() bool {
		d, ok := boba.State().Dialog(bibaID)
		return ok && d.Top != nil && d.Top.Text == "привет, Биба"
	})
}

func TestHistoryPaging(t *testing.T) {
	srv := teledtest.NewMemory(t)
	biba := start(t, srv, bibaPhone, "Биба")
	boba := start(t, srv, bobaPhone, "Боба")
	bobaID := biba.know(t, bobaPhone, "Боба")
	bibaID := boba.know(t, bibaPhone, "Биба")

	const total = 120
	for i := 1; i <= total; i++ {
		require.NoError(t, boba.Send(boba.ctx(t), bibaID, fmt.Sprintf("m%d", i), 0))
	}

	require.NoError(t, biba.LoadDialogs(biba.ctx(t), 0))
	d, ok := biba.State().Dialog(bobaID)
	require.True(t, ok)
	require.Equal(t, total, d.UnreadCount)

	// From the end back to the start.
	require.NoError(t, biba.LoadHistory(biba.ctx(t), bobaID, client.Around, 0))
	for !biba.State().History(bobaID).AtStart {
		require.NoError(t, biba.LoadHistory(biba.ctx(t), bobaID, client.Older, 0))
	}
	h := biba.State().History(bobaID)
	require.Len(t, h.Messages, total)
	require.Equal(t, "m1", h.Messages[0].Text)
	require.Equal(t, "m120", h.Messages[total-1].Text)

	// A jump to the middle, then forward to the end.
	mid := h.Messages[60]
	require.NoError(t, biba.LoadHistory(biba.ctx(t), bobaID, client.Around, mid.ID))
	h = biba.State().History(bobaID)
	require.False(t, h.AtEnd)
	require.False(t, h.AtStart)
	_, ok = biba.State().Message(bobaID, mid.ID)
	require.True(t, ok)
	for !biba.State().History(bobaID).AtEnd {
		require.NoError(t, biba.LoadHistory(biba.ctx(t), bobaID, client.Newer, 0))
	}
	h = biba.State().History(bobaID)
	require.Equal(t, "m120", lastText(h))
	for i := 1; i < len(h.Messages); i++ {
		require.Less(t, h.Messages[i-1].ID, h.Messages[i].ID)
	}

	// Search finds a message.
	res, err := biba.Search(biba.ctx(t), bobaID, "m77")
	require.NoError(t, err)
	require.NotEmpty(t, res)
	require.Equal(t, "m77", res[0].Message.Text)
}

func TestDraft(t *testing.T) {
	srv := teledtest.NewMemory(t)
	biba := start(t, srv, bibaPhone, "Биба")
	boba := start(t, srv, bobaPhone, "Боба")
	bobaID := biba.know(t, bobaPhone, "Боба")
	bibaID := boba.know(t, bibaPhone, "Биба")
	require.NoError(t, boba.Send(boba.ctx(t), bibaID, "hi", 0))

	require.NoError(t, biba.LoadDialogs(biba.ctx(t), 0))
	require.NoError(t, biba.SaveDraft(biba.ctx(t), bobaID, "черновик", 0))

	// A fresh client sees it.
	fresh := client.New(context.Background(), biba.api, client.NewState(), nil)
	require.NoError(t, fresh.Init(biba.ctx(t)))
	require.NoError(t, fresh.LoadDialogs(biba.ctx(t), 0))
	d, ok := fresh.State().Dialog(bobaID)
	require.True(t, ok)
	require.Equal(t, "черновик", d.Draft.Text)
}

func TestReplyForwardEntities(t *testing.T) {
	srv := teledtest.NewMemory(t)
	biba := start(t, srv, bibaPhone, "Биба")
	boba := start(t, srv, bobaPhone, "Боба")
	bobaID := biba.know(t, bobaPhone, "Боба")
	bibaID := boba.know(t, bibaPhone, "Биба")

	// Boba writes in bold, through the raw API: the client sends plain text.
	bold := []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 0, Length: 6}}
	_, err := boba.api.MessagesSendMessage(boba.ctx(t), &tg.MessagesSendMessageRequest{
		Peer:     &tg.InputPeerUser{UserID: biba.user.ID, AccessHash: biba.user.AccessHash},
		Message:  "важное",
		Entities: bold,
		RandomID: 1,
	})
	require.NoError(t, err)

	var orig client.Message
	biba.eventually(t, "bold message", func() bool {
		d, ok := biba.State().Dialog(bobaID)
		if !ok || d.Top == nil {
			return false
		}
		orig = *d.Top
		return orig.Text == "важное"
	})
	require.Equal(t, bold, orig.Entities)

	// Biba answers it: Boba sees the reply to his own message.
	require.NoError(t, biba.Send(biba.ctx(t), bobaID, "понял", orig.ID))
	require.NoError(t, boba.LoadHistory(boba.ctx(t), bibaID, client.Around, 0))
	boba.eventually(t, "reply", func() bool {
		h := boba.State().History(bibaID)
		return lastText(h) == "понял"
	})
	h := boba.State().History(bibaID)
	answer := h.Messages[len(h.Messages)-1]
	require.Equal(t, h.Messages[0].ID, answer.ReplyTo, "the reply points at Boba's copy")

	// Biba forwards Boba's message to Saved Messages, keeping the author and
	// the formatting.
	self := client.User(biba.State().Self().ID)
	require.NoError(t, biba.Forward(biba.ctx(t), bobaID, []int{orig.ID}, self))
	require.NoError(t, biba.LoadHistory(biba.ctx(t), self, client.Around, 0))
	saved := biba.State().History(self)
	require.NotEmpty(t, saved.Messages)
	fwd := saved.Messages[len(saved.Messages)-1]
	require.Equal(t, "важное", fwd.Text)
	require.Equal(t, "Боба", fwd.FwdFrom)
	require.Equal(t, bold, fwd.Entities)
}
