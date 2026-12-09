package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/teled/teledtest"

	"github.com/gotd/cli/internal/client"
)

// startBot runs a bot on srv until the test ends: /start answers with an
// inline keyboard and a single-use reply keyboard, a reply keyboard button
// is acknowledged with the keyboard hidden, and callback queries are
// answered with an alert.
func startBot(t *testing.T, srv *teledtest.Server) *tg.User {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())

	d := tg.NewUpdateDispatcher()
	opts := srv.ClientOptions(&session.StorageMemory{})
	opts.NoUpdates = false
	opts.UpdateHandler = d
	tgc := telegram.NewClient(telegram.TestAppID, telegram.TestAppHash, opts)

	send := func(ctx context.Context, e tg.Entities, from int64, text string, markup tg.ReplyMarkupClass) error {
		u, ok := e.Users[from]
		if !ok {
			return nil
		}
		req := &tg.MessagesSendMessageRequest{
			Peer:     &tg.InputPeerUser{UserID: u.ID, AccessHash: u.AccessHash},
			Message:  text,
			RandomID: time.Now().UnixNano(),
		}
		if markup != nil {
			req.SetReplyMarkup(markup)
		}
		_, err := tgc.API().MessagesSendMessage(ctx, req)
		return err
	}
	d.OnNewMessage(func(ctx context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
		m, ok := u.Message.(*tg.Message)
		if !ok || m.Out {
			return nil
		}
		from, ok := m.FromID.(*tg.PeerUser)
		if !ok {
			return nil
		}
		switch m.Message {
		case "/start":
			if err := send(ctx, e, from.UserID, "Menu", &tg.ReplyInlineMarkup{Rows: []tg.KeyboardInlineButtonRow{{
				Buttons: []tg.KeyboardInlineButton{
					{Text: "Press", Type: &tg.InlineButtonTypeCallback{Data: []byte("ok")}},
					{Text: "Site", Type: &tg.InlineButtonTypeURL{URL: "https://example.com"}},
				},
			}}}); err != nil {
				return err
			}
			return send(ctx, e, from.UserID, "Sure?", &tg.ReplyKeyboardMarkup{
				SingleUse: true,
				Rows:      []tg.KeyboardButtonRow{{Buttons: []tg.KeyboardButton{{Text: "Yes", Type: &tg.ButtonTypeDefault{}}, {Text: "No", Type: &tg.ButtonTypeDefault{}}}}},
			})
		case "Yes", "No":
			return send(ctx, e, from.UserID, "Got "+m.Message, &tg.ReplyKeyboardHide{})
		}
		return nil
	})
	d.OnBotCallbackQuery(func(ctx context.Context, _ tg.Entities, u *tg.UpdateBotCallbackQuery) error {
		_, err := tgc.API().MessagesSetBotCallbackAnswer(ctx, &tg.MessagesSetBotCallbackAnswerRequest{
			QueryID: u.QueryID, Message: "Pressed " + string(u.Data), Alert: true,
		})
		return err
	})

	ready := make(chan *tg.User, 1)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		return tgc.Run(gctx, func(ctx context.Context) error {
			api := tgc.API()
			auth, err := api.AuthImportBotAuthorization(ctx, &tg.AuthImportBotAuthorizationRequest{
				APIID: telegram.TestAppID, APIHash: telegram.TestAppHash, BotAuthToken: "777:secret",
			})
			if err != nil {
				return err
			}
			// Also registers the session for pushed updates.
			if _, err := api.BotsSetBotCommands(ctx, &tg.BotsSetBotCommandsRequest{
				Scope: &tg.BotCommandScopeDefault{},
				Commands: []tg.BotCommand{
					{Command: "start", Description: "Start"},
					{Command: "menu", Description: "Show the menu"},
				},
			}); err != nil {
				return err
			}
			ready <- auth.(*tg.AuthAuthorization).User.(*tg.User)
			<-ctx.Done()
			return ctx.Err()
		})
	})
	t.Cleanup(func() {
		cancel()
		_ = g.Wait()
	})
	select {
	case u := <-ready:
		return u
	case <-time.After(timeout):
		cancel()
		require.NoError(t, g.Wait())
		t.Fatal("bot did not start")
		return nil
	}
}

// follow waits for the last message of a dialog to be want. Like the TUI
// at the bottom of a chat, it loads newer messages when the loaded range no
// longer reaches the end: a refresh of a new dialog may come before the
// updates of its messages.
func (a *account) follow(t *testing.T, peer client.PeerID, what, want string) {
	t.Helper()
	a.eventually(t, what, func() bool {
		h := a.State().History(peer)
		if !h.AtEnd {
			require.NoError(t, a.LoadHistory(a.ctx(t), peer, client.Newer, 0))
			h = a.State().History(peer)
		}
		return lastText(h) == want
	})
}

func TestBot(t *testing.T) {
	srv := teledtest.NewMemory(t)
	bot := startBot(t, srv)
	biba := start(t, srv, bibaPhone, "Биба")

	botUser := *bot
	botUser.Self = false
	biba.State().ApplyEntities([]tg.UserClass{&botUser}, nil)
	botID := client.User(bot.ID)

	require.NoError(t, biba.LoadBotInfo(biba.ctx(t), botID))
	info, ok := biba.State().BotInfo(botID)
	require.True(t, ok)
	require.Equal(t, []client.BotCommand{
		{Command: "start", Description: "Start"},
		{Command: "menu", Description: "Show the menu"},
	}, info.Commands)

	require.NoError(t, biba.LoadHistory(biba.ctx(t), botID, client.Around, 0))
	require.NoError(t, biba.Send(biba.ctx(t), botID, "/start", 0))
	biba.follow(t, botID, "the menu", "Sure?")

	h := biba.State().History(botID)
	menu := h.Messages[len(h.Messages)-2]
	require.Equal(t, "Menu", menu.Text)
	require.Equal(t, [][]client.Button{{
		{Text: "Press", Kind: client.ButtonCallback, Data: []byte("ok")},
		{Text: "Site", Kind: client.ButtonURL, URL: "https://example.com"},
	}}, menu.Buttons)

	answer, err := biba.PressButton(biba.ctx(t), botID, menu.ID, []byte("ok"))
	require.NoError(t, err)
	require.Equal(t, client.CallbackAnswer{Message: "Pressed ok", Alert: true}, answer)

	kb := biba.State().Keyboard(botID)
	require.NotNil(t, kb)
	require.True(t, kb.SingleUse)
	require.Equal(t, "No", kb.Rows[0][1].Text)

	require.NoError(t, biba.Send(biba.ctx(t), botID, "No", 0))
	biba.State().UseKeyboard(botID, kb.MsgID)
	biba.follow(t, botID, "the bot's reply", "Got No")
	require.Nil(t, biba.State().Keyboard(botID))
}
