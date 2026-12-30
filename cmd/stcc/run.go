package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/automation"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/config"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/departures"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/engine"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/game"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/refresher"
	"github.com/dragonginger10/spacetraders-command-center/internal/reset"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/vault"
	"github.com/dragonginger10/spacetraders-command-center/internal/web"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const shutdownTimeout = 10 * time.Second

// watcherTimeout is how long shutdown waits for the reset Watcher. A
// registration in flight may run for reset.RegisterLimit and must finish, or
// the new agent token is lost when the store closes; the margin covers the
// writes around it.
const watcherTimeout = reset.RegisterLimit + 5*time.Second

// onListen, when set (by tests), receives the bound address once the server listens.
var onListen func(addr string)

// configError marks a bad flag, environment value or log level. main exits 2 for it.
type configError struct{ err error }

func (e *configError) Error() string { return e.err.Error() }
func (e *configError) Unwrap() error { return e.err }

func isConfigError(err error) bool {
	var ce *configError
	return errors.As(err, &ce)
}

// run starts the server and blocks until ctx is cancelled and shutdown is done.
func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	cfg, err := config.Load(args, getenv)
	if err != nil {
		var help *config.HelpError
		if errors.As(err, &help) {
			_, _ = fmt.Fprint(stdout, help.Usage)
			return nil
		}
		return &configError{err}
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		return &configError{fmt.Errorf("invalid log level %q", cfg.LogLevel)}
	}
	log := slog.New(slog.NewJSONHandler(stdout, &slog.HandlerOptions{Level: level}))
	if cfg.AuthDisabled {
		log.Warn("AUTH DISABLED: every request is trusted. Never use this in production.")
	}

	for _, dir := range []string{cfg.DataDir, filepath.Dir(cfg.DBPath), filepath.Dir(cfg.KeyFile)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create directory: %w", err)
		}
	}
	st, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer func() { _ = st.Close() }()

	v, err := vault.LoadOrCreate(cfg.KeyFile)
	switch {
	case errors.Is(err, vault.ErrKeyUnreadable):
		log.Error("token key unreadable", "path", cfg.KeyFile)
		v = nil
	case err != nil:
		return fmt.Errorf("load key: %w", err)
	}
	tok := tokens.New(st, v)
	if tok.Undecryptable(ctx) {
		log.Error("stored tokens cannot be decrypted with the current key", "path", cfg.KeyFile)
	}

	// The dispatcher outlives the HTTP server so in-flight handlers can finish their calls.
	// Teardown is deferred so it runs on every return path, in reverse order of startup:
	// reset watcher stop, engine stop, dispatcher stop (waited for), then store close.
	//
	// The reset Watcher is built after the dispatcher it listens to, so the hook reads
	// it through a pointer set once it exists. A 401 before then is ignored.
	var watcher atomic.Pointer[reset.Watcher]
	dispCtx, stopDisp := context.WithCancel(context.WithoutCancel(ctx))
	disp := dispatch.New(dispatch.Options{
		HTTP: &http.Client{Timeout: 30 * time.Second}, BaseURL: cfg.APIBase, Tokens: tok, Counter: st.Q, Clock: clock.Real{},
		Rate: cfg.Rate, Burst: cfg.Burst, Logger: log,
		OnUnauthorized: func() {
			if w := watcher.Load(); w != nil {
				w.Unauthorized()
			}
		},
	})
	dispDone := make(chan struct{})
	go func() { defer close(dispDone); disp.Run(dispCtx) }()
	defer func() {
		stopDisp()
		<-dispDone
	}()

	client, err := stapi.NewClientWithResponses(cfg.APIBase, stapi.WithHTTPClient(disp))
	if err != nil {
		return fmt.Errorf("api client: %w", err)
	}
	events := bus.New(log)
	state := fleet.NewState(events)
	hist := history.New(st, events, clock.Real{})
	wld := world.New(world.Options{Client: client, Store: st, State: state, Clock: clock.Real{}, Logger: log, Bus: events})
	ctl := control.New(st, events, hist)
	acts := actions.New(actions.Options{
		Client: client, State: state, World: wld, Control: ctl, History: hist, Clock: clock.Real{}, Logger: log,
	})
	ref := refresher.New(refresher.Options{
		Client: client, State: state, History: hist, Clock: clock.Real{}, Logger: log,
	})
	tune := tunables.New(st)
	herald := notify.NewHerald(tok, log)
	// Registered before the engine stop, so it runs after it: pushes in flight
	// (each bounded at 20 s) finish once no more events can start.
	defer herald.Wait()
	notifier := herald
	auto := automation.New(automation.Options{
		Actions: acts, State: state, World: wld, Control: ctl, History: hist, Tunables: tune,
		Store: st, Bus: events, Notifier: notifier, Clock: clock.Real{}, Logger: log,
	})
	eng := engine.Group(ref, auto, world.NewGalaxyLoader(wld))
	// Stop on every return path, including when onboarding started the engine after boot.
	defer func() { stopEngine(ctx, eng, log) }()
	ready, err := tok.Ready(ctx)
	if err != nil {
		return fmt.Errorf("check setup: %w", err)
	}
	onb := game.NewOnboarder(client, tok, st, log)
	// The Watcher stops and starts the whole group, refresher included. It runs
	// beside the group and is stopped before it (defers run in reverse). Ready
	// is read before the Watcher starts: a registration a restart interrupted
	// leaves no agent token, so the group is not started here and the Watcher
	// starts it once it has registered.
	rw := reset.New(reset.Options{
		Store: st, Client: client, Tokens: tok, Onboarder: onb, State: state, Engine: eng,
		Control: ctl, History: hist, Notifier: notifier, Bus: events, Clock: clock.Real{}, Logger: log,
	})
	watcher.Store(rw)
	watchCtx, stopWatch := context.WithCancel(context.WithoutCancel(ctx))
	watchDone := make(chan struct{})
	go func() { defer close(watchDone); rw.Run(watchCtx) }()
	defer func() { stopWatcher(stopWatch, watchDone, log) }()
	if ready {
		if err := eng.Start(ctx); err != nil {
			return fmt.Errorf("start engine: %w", err)
		}
	}
	closing := make(chan struct{})
	handler := web.New(web.Deps{
		Closing: closing,
		Config:  cfg, Onboarder: onb,
		Tokens: tok, Store: st, Engine: eng, Logger: log,
		State: state, Bus: events, History: hist,
		Actions: acts, World: wld, Control: ctl,
		Departures: &departures.Feed{BaseURL: cfg.APIBase, Dispatcher: disp, Logger: log},
		Automation: auto, Tunables: tune, Reset: rw, Herald: herald,
	})

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	log.Info("starting", "listen", ln.Addr().String())
	if onListen != nil {
		onListen(ln.Addr().String())
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	srv.RegisterOnShutdown(func() { close(closing) })
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	var result error
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		result = fmt.Errorf("serve: %w", err)
	}

	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		log.Error("http shutdown", "err", err)
		// Handlers still running past the timeout are cut off so teardown can proceed.
		if err := srv.Close(); err != nil {
			log.Error("http close", "err", err)
		}
	}
	log.Info("stopped")
	return result
}

func stopEngine(ctx context.Context, eng engine.Engine, log *slog.Logger) {
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := eng.Stop(sctx); err != nil {
		log.Error("engine stop", "err", err)
	}
}

// stopWatcher ends the reset Watcher and waits for it, so it cannot start the
// engine group again after that is stopped. A registration in flight is let
// finish, up to watcherTimeout.
func stopWatcher(stop context.CancelFunc, done <-chan struct{}, log *slog.Logger) {
	stop()
	t := time.NewTimer(watcherTimeout)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
		log.Error("reset watcher did not stop in time")
	}
}
