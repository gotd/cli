package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/go-faster/errors"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
	"golang.org/x/term"

	"github.com/gotd/log/logzap"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/telegram/updates/hook"
	"github.com/gotd/td/tg"

	"github.com/gotd/cli/internal/client"
	"github.com/gotd/cli/internal/output"
	"github.com/gotd/cli/internal/tui"
)

// interactive reports whether bare `tg` should open the client: both stdin
// and stdout are terminals and the output is not JSON, so scripts, pipes and
// agents keep getting help.
func (a *app) interactive() bool {
	if a.outputFormat == string(output.JSON) {
		return false
	}
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) //nolint:gosec // fd fits int
}

func (a *app) newTUICmd() *cobra.Command {
	return &cobra.Command{
		Use:    "tui",
		Short:  "Open the interactive client (also what bare `tg` does in a terminal)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.runTUI(cmd.Context())
		},
	}
}

// tuiLogger writes logs to a file: the terminal belongs to the UI.
func (a *app) tuiLogger() (*zap.Logger, string, error) {
	path := filepath.Join(filepath.Dir(a.configPath), "tui.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, "", errors.Wrap(err, "log dir")
	}
	cfg := zap.NewProductionConfig()
	cfg.OutputPaths = []string{path}
	cfg.ErrorOutputPaths = []string{path}
	cfg.Level.SetLevel(zap.InfoLevel)
	if a.debug || os.Getenv("TG_DEBUG") != "" {
		cfg.Level.SetLevel(zap.DebugLevel)
	}
	lg, err := cfg.Build()
	if err != nil {
		return nil, "", errors.Wrap(err, "logger")
	}
	return lg, path, nil
}

// lazyManager is the updates manager, set once logged in: the client
// delivers updates and runs hooks before that.
type lazyManager struct {
	p atomic.Pointer[updates.Manager]
}

// Handle implements telegram.UpdateHandler.
func (l *lazyManager) Handle(ctx context.Context, u tg.UpdatesClass) error {
	if m := l.p.Load(); m != nil {
		return m.Handle(ctx, u)
	}
	return nil
}

// HandleAffected implements hook.AffectedHandler.
func (l *lazyManager) HandleAffected(ctx context.Context, channelID int64, pts, ptsCount int) error {
	if m := l.p.Load(); m != nil {
		return m.HandleAffected(ctx, channelID, pts, ptsCount)
	}
	return nil
}

// fanout passes updates to several handlers.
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

func (a *app) runTUI(ctx context.Context) error {
	if err := a.ensureActive(); err != nil {
		return err
	}
	st := a.active
	lg, logPath, err := a.tuiLogger()
	if err != nil {
		return err
	}
	defer func() { _ = lg.Sync() }()
	a.log = lg

	appID, appHash, err := effectiveCreds(st.acc)
	if err != nil {
		return err
	}

	mgr := &lazyManager{}
	// The dispatcher only serves the QR login token before the UI starts.
	d := tg.NewUpdateDispatcher()
	opts := a.optionsFor(st, runParams{auth: authUser, updates: true}, d)
	opts.UpdateHandler = fanout{d, mgr}
	opts.Middlewares = append(opts.Middlewares,
		// Updates of our own calls (sends, edits) and the pts of reads and
		// deletes go through the manager, so its state follows them.
		hook.UpdateHook(mgr.Handle),
		hook.AffectedHook(mgr),
	)
	if err := applyServer(&opts, st.acc); err != nil {
		return err
	}
	tgc := telegram.NewClient(appID, appHash, opts)

	return a.waiter.Run(ctx, func(ctx context.Context) error {
		return tgc.Run(ctx, func(ctx context.Context) error {
			if err := a.tuiAuth(ctx, tgc, d); err != nil {
				return err
			}
			if err := a.tuiSession(ctx, tgc.API(), mgr, lg); err != nil {
				return errors.Wrapf(err, "log: %s", logPath)
			}
			return nil
		})
	})
}

// tuiSession runs the updates manager and the UI until the UI quits.
func (a *app) tuiSession(ctx context.Context, api *tg.Client, mgr *lazyManager, lg *zap.Logger) error {
	st := a.active
	pm, err := a.managerFor(api, st)
	if err != nil {
		return err
	}
	if err := pm.Init(ctx); err != nil {
		return err
	}
	state := client.NewState()
	cl := client.New(ctx, api, state, lg.Named("client"))
	if err := cl.Init(ctx); err != nil {
		return err
	}
	m := updates.New(updates.Config{
		Handler:      pm.UpdateHook(cl),
		AccessHasher: pm.Manager,
		Logger:       logzap.New(lg.Named("updates")),
	})
	mgr.p.Store(m)

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		// Nothing is stored locally yet, so there is nothing to catch up:
		// start from the server's state.
		err := m.Run(gctx, api, state.Self().ID, updates.AuthOptions{Forget: true})
		if err != nil && gctx.Err() == nil {
			lg.Error("Updates stopped", zap.Error(err))
		}
		return nil
	})
	g.Go(func() error {
		if err := tui.Run(gctx, cl, tui.Options{Account: st.label}); err != nil {
			return errors.Wrap(err, "ui")
		}
		return errUIQuit
	})
	if err := g.Wait(); err != nil && !errors.Is(err, errUIQuit) {
		return err
	}
	return nil
}

// errUIQuit stops the updates manager when the UI quits.
var errUIQuit = errors.New("ui quit")

// tuiAuth logs in before the UI starts, in the plain terminal: by QR for
// Telegram, by phone code for a custom server (where no other device can
// scan a QR).
func (a *app) tuiAuth(ctx context.Context, c *telegram.Client, d tg.UpdateDispatcher) error {
	status, err := c.Auth().Status(ctx)
	if err != nil {
		return errors.Wrap(err, "auth status")
	}
	if status.Authorized {
		return nil
	}
	password := os.Getenv("TG_PASSWORD")
	fmt.Fprintln(os.Stderr, "Not logged in.")
	if a.active.acc.Server != "" {
		return a.loginPhone(ctx, c, "", password)
	}
	return a.loginQR(ctx, c, d, password)
}
