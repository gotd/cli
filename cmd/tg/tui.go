package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/go-faster/errors"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
	"golang.org/x/term"

	"github.com/gotd/td/telegram"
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

	upd := &client.Updates{}
	// The dispatcher only serves the QR login token before the UI starts.
	d := tg.NewUpdateDispatcher()
	opts := a.optionsFor(st, runParams{auth: authUser, updates: true}, d)
	upd.Install(&opts, d)
	if err := applyServer(&opts, st.acc); err != nil {
		return err
	}
	tgc := telegram.NewClient(appID, appHash, opts)

	return a.waiter.Run(ctx, func(ctx context.Context) error {
		return tgc.Run(ctx, func(ctx context.Context) error {
			if err := a.tuiAuth(ctx, tgc, d); err != nil {
				return err
			}
			if err := a.tuiSession(ctx, tgc.API(), upd, lg); err != nil {
				return errors.Wrapf(err, "log: %s", logPath)
			}
			return nil
		})
	})
}

// tuiSession runs the updates manager and the UI until the UI quits.
func (a *app) tuiSession(ctx context.Context, api *tg.Client, upd *client.Updates, lg *zap.Logger) error {
	st := a.active
	pm, err := a.managerFor(api, st)
	if err != nil {
		return err
	}
	sess, err := upd.Start(ctx, api, pm.Manager, lg)
	if err != nil {
		return err
	}
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		if err := sess.Run(gctx); err != nil && gctx.Err() == nil {
			lg.Error("Updates stopped", zap.Error(err))
		}
		return nil
	})
	g.Go(func() error {
		if err := tui.Run(gctx, sess.Client, tui.Options{Account: st.label}); err != nil {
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
