package client

import (
	"context"
	"errors"
	"sync/atomic"

	"go.uber.org/zap"

	"github.com/gotd/log/logzap"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/telegram/updates/hook"
	"github.com/gotd/td/tg"
)

// Updates routes a telegram.Client's updates through gotd's updates
// manager, which fills gaps and hands them to the Client. The manager
// exists only once logged in, while the telegram client delivers updates
// and runs hooks from the start, so it is set later by Start.
type Updates struct {
	p atomic.Pointer[updates.Manager]
}

// Install wires opts: updates and the results of our own calls (sends,
// edits; the pts of reads and deletes) go to the manager, so its state
// follows them. other handlers get the updates too (e.g. a dispatcher for
// the QR login token).
func (u *Updates) Install(opts *telegram.Options, other ...telegram.UpdateHandler) {
	opts.NoUpdates = false
	opts.UpdateHandler = fanout(append(other, u))
	opts.Middlewares = append(opts.Middlewares,
		hook.UpdateHook(u.Handle),
		hook.AffectedHook(u),
	)
}

// Handle implements telegram.UpdateHandler.
func (u *Updates) Handle(ctx context.Context, upd tg.UpdatesClass) error {
	if m := u.p.Load(); m != nil {
		return m.Handle(ctx, upd)
	}
	return nil
}

// HandleAffected implements hook.AffectedHandler.
func (u *Updates) HandleAffected(ctx context.Context, channelID int64, pts, ptsCount int) error {
	if m := u.p.Load(); m != nil {
		return m.HandleAffected(ctx, channelID, pts, ptsCount)
	}
	return nil
}

type fanout []telegram.UpdateHandler

func (f fanout) Handle(ctx context.Context, u tg.UpdatesClass) error {
	var errs []error
	for _, h := range f {
		if err := h.Handle(ctx, u); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Session is a logged-in client with its updates manager.
type Session struct {
	*Client
	api *tg.Client
	mgr *updates.Manager
}

// Start loads the account and creates the client and the updates manager,
// after login. pm keeps access hashes (it should be the one the rest of
// the program uses). Run the session to receive updates.
func (u *Updates) Start(ctx context.Context, api *tg.Client, pm *peers.Manager, lg *zap.Logger) (*Session, error) {
	if lg == nil {
		lg = zap.NewNop()
	}
	if err := pm.Init(ctx); err != nil {
		return nil, err
	}
	cl := New(ctx, api, NewState(), lg.Named("client"))
	if err := cl.Init(ctx); err != nil {
		return nil, err
	}
	m := updates.New(updates.Config{
		Handler:      pm.UpdateHook(cl),
		AccessHasher: pm,
		Logger:       logzap.New(lg.Named("updates")),
	})
	u.p.Store(m)
	return &Session{Client: cl, api: api, mgr: m}, nil
}

// Run receives updates until ctx is done. Nothing is stored locally, so
// there is nothing to catch up: it starts from the server's state.
func (s *Session) Run(ctx context.Context) error {
	return s.mgr.Run(ctx, s.api, s.state.Self().ID, updates.AuthOptions{Forget: true})
}
