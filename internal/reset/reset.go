// Package reset holds all server-reset logic. Its Watcher notices a reset
// (from a status refresh or a refused agent token), saves the old reset's
// totals, clears the per-reset data, registers again with the stored account
// token and restarts the engine. A refused token without a reset stills the
// fleet and asks for a new token instead.
package reset

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/engine"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/game"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
)

// EventReset is the bus event published after a reset; its payload is the
// old reset's Summary.
const EventReset = "reset"

// RegisterLimit is the longest one registration attempt may take. It runs
// detached from the Watcher's context, so a shutdown must wait this long for
// the new agent token to be saved.
const RegisterLimit = 60 * time.Second

// StopLimit is the longest a reset waits for the engine to stop before it
// goes on without it.
const StopLimit = 30 * time.Second

const (
	checkEvery = 60 * time.Second
	firstRetry = time.Minute
	maxRetry   = 30 * time.Minute
	subBuffer  = 64
)

// Summary is the totals of one finished reset, as stored in reset_history.
type Summary struct {
	Callsign, Faction, ResetDate string
	StartedAt, EndedAt           time.Time
	FinalCredits, PeakCredits    int64
	Ships, ContractsFulfilled    int64
	APICalls                     int64
}

// Options configure a Watcher.
type Options struct {
	Store     *store.Store
	Client    *stapi.ClientWithResponses
	Tokens    *tokens.Store
	Onboarder *game.Onboarder
	State     *fleet.State
	Engine    engine.Engine
	Control   *control.Control
	History   *history.History
	Notifier  notify.Notifier
	Bus       *bus.Bus
	Clock     clock.Clock
	Logger    *slog.Logger
}

// Watcher detects server resets and refused agent tokens. One goroutine (Run)
// owns all its state; signals reach it through channels.
type Watcher struct {
	o    Options
	kick chan struct{}

	stopLimit time.Duration // StopLimit; shorter in tests

	lastCheck time.Time        // owned by Run
	events    <-chan bus.Event // the State subscription, owned by Run

	handled atomic.Int64 // signals fully handled, for tests
}

// New returns a Watcher. Start it with Run.
func New(o Options) *Watcher {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Watcher{o: o, kick: make(chan struct{}, 1), stopLimit: StopLimit}
}

// Unauthorized reports a 401 on a call made with the stored agent token. It
// never blocks: a signal already waiting absorbs this one.
func (w *Watcher) Unauthorized() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// Refused reports whether the stored agent token was refused. A setting that
// cannot be read counts as refused.
func (w *Watcher) Refused(ctx context.Context) bool {
	_, err := w.o.Store.Q.GetSetting(ctx, game.SettingRefusedFlag)
	return !errors.Is(err, sql.ErrNoRows)
}

// Run resumes a registration a restart interrupted, then serves signals until
// ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	events, unsub := w.o.State.Subscribe(subBuffer)
	defer unsub()
	w.events = events

	if w.pending(ctx) {
		w.finish(ctx, w.lastSummary(ctx))
		w.handled.Add(1)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.kick:
			w.check(ctx)
		case ev, ok := <-events:
			if !ok {
				return
			}
			st, isStatus := ev.Payload.(fleet.Status)
			if ev.Type != fleet.EventStatus || !isStatus {
				continue
			}
			w.compare(ctx, st.ResetDate)
		}
		w.handled.Add(1)
	}
}

// pending reports whether a reset cleared the data but its registration
// never finished, and did not fail for good.
func (w *Watcher) pending(ctx context.Context) bool {
	q := w.o.Store.Q
	if v, err := q.GetSetting(ctx, game.SettingResetPending); err != nil || v != "1" {
		return false
	}
	if _, err := q.GetSetting(ctx, game.SettingResetFailed); !errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if _, err := w.o.Tokens.Get(ctx, tokens.Account); err != nil {
		return false
	}
	_, err := w.o.Tokens.Get(ctx, tokens.Agent)
	return errors.Is(err, tokens.ErrNotFound)
}

// lastSummary is the newest reset_history row, for a resumed registration.
func (w *Watcher) lastSummary(ctx context.Context) Summary {
	rows, err := w.o.Store.Q.ListResetHistory(ctx)
	if err != nil || len(rows) == 0 {
		return Summary{}
	}
	r := rows[0]
	return Summary{
		Callsign: r.Callsign, Faction: r.Faction, ResetDate: r.ResetDate,
		StartedAt: r.StartedAt, EndedAt: r.EndedAt,
		FinalCredits: r.FinalCredits, PeakCredits: r.PeakCredits,
		Ships: r.Ships, ContractsFulfilled: r.ContractsFulfilled, APICalls: r.ApiCalls,
	}
}

// agent returns the stored agent row; ok is false when there is none (not
// onboarded) or it cannot be read.
func (w *Watcher) agent(ctx context.Context) (db.GetAgentRow, bool) {
	row, err := w.o.Store.Q.GetAgent(ctx)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			w.o.Logger.Error("reset watcher: read agent", "err", err)
		}
		return db.GetAgentRow{}, false
	}
	return row, true
}

// compare handles a status refresh: a non-empty reset date that differs from
// the agent row's confirms a reset.
func (w *Watcher) compare(ctx context.Context, resetDate string) {
	if resetDate == "" {
		return
	}
	row, ok := w.agent(ctx)
	if !ok || row.ResetDate == resetDate {
		return
	}
	w.reset(ctx, row, resetDate)
}

// check handles a 401: at most one GET / per minute decides between a reset
// and a refused token.
func (w *Watcher) check(ctx context.Context) {
	row, ok := w.agent(ctx)
	if !ok {
		return
	}
	now := w.o.Clock.Now()
	if !w.lastCheck.IsZero() && now.Sub(w.lastCheck) < checkEvery {
		return
	}
	w.lastCheck = now

	resp, err := w.o.Client.GetStatusWithResponse(dispatch.WithPriority(ctx, dispatch.Automation))
	if err != nil {
		w.o.Logger.Warn("reset watcher: server status unreachable", "err", err)
		return
	}
	if resp.JSON200 == nil {
		w.o.Logger.Warn("reset watcher: server status unavailable", "status", resp.StatusCode())
		return
	}
	switch date := resp.JSON200.ResetDate; {
	case date == "":
		w.o.Logger.Warn("reset watcher: server status has no reset date")
	case date != row.ResetDate:
		w.reset(ctx, row, date)
	default:
		w.refused(ctx)
	}
}

// refused stills the fleet and asks for a new agent token. It never clears
// data or registers.
func (w *Watcher) refused(ctx context.Context) {
	w.o.Logger.Warn("SpaceTraders refused the stored agent token; the fleet is stilled")
	if err := w.o.Control.SetPaused(ctx, true); err != nil {
		w.o.Logger.Error("reset watcher: still the fleet", "err", err)
	}
	if w.Refused(ctx) {
		return
	}
	if _, err := w.o.History.Record(ctx, "error", "", "SpaceTraders refused the agent token. The fleet is stilled."); err != nil {
		w.o.Logger.Error("reset watcher: record refused token", "err", err)
	}
	if err := w.o.Store.Q.PutSetting(ctx, db.PutSettingParams{Key: game.SettingRefusedFlag, Value: "1"}); err != nil {
		w.o.Logger.Error("reset watcher: flag refused token", "err", err)
	}
}

// reset runs the reset procedure for the agent row of the old reset.
func (w *Watcher) reset(ctx context.Context, row db.GetAgentRow, newDate string) {
	log := w.o.Logger
	log.Info("server reset detected", "old_reset", row.ResetDate, "new_reset", newDate)
	// The clearing must not stop halfway because Run's context ends.
	work := context.WithoutCancel(ctx)

	stopCtx, cancel := context.WithTimeout(work, w.stopLimit)
	err := w.o.Engine.Stop(stopCtx)
	cancel()
	if err != nil {
		// A part that will not stop in time must not hold the reset up.
		log.Error("reset: stop engine", "err", err)
	}
	sum, err := w.summary(work, row)
	if err == nil {
		err = w.o.Store.Tx(work, func(q *db.Queries) error {
			if err := q.InsertResetHistory(work, db.InsertResetHistoryParams{
				Callsign: sum.Callsign, Faction: sum.Faction, ResetDate: sum.ResetDate,
				StartedAt: sum.StartedAt, EndedAt: sum.EndedAt,
				FinalCredits: sum.FinalCredits, PeakCredits: sum.PeakCredits,
				Ships: sum.Ships, ContractsFulfilled: sum.ContractsFulfilled, ApiCalls: sum.APICalls,
			}); err != nil {
				return fmt.Errorf("insert reset history: %w", err)
			}
			if err := w.o.Store.ClearPerReset(work, q); err != nil {
				return err
			}
			if err := q.PutSetting(work, db.PutSettingParams{Key: game.SettingResetPending, Value: "1"}); err != nil {
				return fmt.Errorf("set reset pending: %w", err)
			}
			return nil
		})
	}
	if err != nil {
		// Nothing was cleared: carry on with the old reset until the next signal.
		log.Error("reset: save and clear failed", "err", err)
		w.start(work)
		return
	}
	w.o.State.Reset()
	w.finish(ctx, sum)
}

// summary builds the old reset's totals from the cache, before any clearing.
func (w *Watcher) summary(ctx context.Context, row db.GetAgentRow) (Summary, error) {
	q := w.o.Store.Q
	s := Summary{
		Callsign: row.Symbol, Faction: row.Faction, ResetDate: row.ResetDate,
		StartedAt: row.RegisteredAt, EndedAt: w.o.Clock.Now().UTC(),
		Ships: int64(len(w.o.State.Ships())),
	}
	if a, ok := w.o.State.Agent(); ok {
		s.FinalCredits = a.Credits
	} else if last, err := q.LatestCreditSample(ctx); err == nil {
		s.FinalCredits = last.Credits
	} else if !errors.Is(err, sql.ErrNoRows) {
		return Summary{}, fmt.Errorf("latest credit sample: %w", err)
	}
	peak, err := q.PeakCreditSample(ctx)
	if err != nil {
		return Summary{}, fmt.Errorf("peak credit sample: %w", err)
	}
	s.PeakCredits = max(peak, s.FinalCredits)
	for _, c := range w.o.State.Contracts() {
		if c.Fulfilled {
			s.ContractsFulfilled++
		}
	}
	calls, err := q.GetAPICalls(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Summary{}, fmt.Errorf("api calls: %w", err)
	}
	s.APICalls = calls
	return s, nil
}

// finish registers again, restarts the engine and announces the reset. A
// permanent registration failure leaves the engine stopped and asks JP.
func (w *Watcher) finish(ctx context.Context, sum Summary) {
	info, ok := w.register(ctx, sum.Callsign)
	if !ok {
		return
	}
	work := context.WithoutCancel(ctx)
	for _, key := range []string{game.SettingResetPending, game.SettingRefusedFlag} {
		if err := w.o.Store.Q.DeleteSetting(work, key); err != nil {
			w.o.Logger.Error("reset: clear setting", "key", key, "err", err)
		}
	}
	w.drain()
	// A 401 the old token still had in flight would now check the new agent
	// and take its token for refused: no check for a minute.
	w.lastCheck = w.o.Clock.Now()
	w.start(work)
	if w.o.Bus != nil {
		w.o.Bus.Publish(bus.Event{Type: EventReset, Payload: sum})
	}
	if _, err := w.o.History.Record(work, "reset", "", "The universe is remade. "+info.Symbol+" rises again."); err != nil {
		w.o.Logger.Error("reset: record", "err", err)
	}
	w.o.Notifier.Notify(work, notify.Event{
		Kind:    notify.KindReset,
		Message: resetMessage(sum),
		At:      w.o.Clock.Now(),
	})
	w.o.Logger.Info("registered again after the server reset", "agent", info.Symbol)
}

// resetMessage is the notifier text for a finished reset.
func resetMessage(sum Summary) string {
	return fmt.Sprintf("The universe was remade. Last reset: %s, %s, %s sealed.",
		format.Count(sum.FinalCredits, "credit", "credits"), format.Count(sum.Ships, "vessel", "vessels"),
		format.Count(sum.ContractsFulfilled, "pact", "pacts"))
}

// register calls Reregister until it succeeds, fails permanently, finds an
// agent already set up on /setup or ctx ends. Transient failures wait 1 min,
// doubling, capped at 30 min.
func (w *Watcher) register(ctx context.Context, fallback string) (game.AgentInfo, bool) {
	wait := firstRetry
	for {
		info, err := w.attempt(ctx, fallback)
		if err == nil {
			return info, true
		}
		if errors.Is(err, game.ErrAlreadyOnboarded) {
			// JP finished /setup while a retry waited; setup restarts the engine.
			w.o.Logger.Info("reset: an agent was set up on /setup; not registering again")
			return game.AgentInfo{}, false
		}
		var fe *game.FormError
		if errors.As(err, &fe) {
			w.failed(context.WithoutCancel(ctx), fe.Message)
			return game.AgentInfo{}, false
		}
		w.o.Logger.Warn("reset: registering again failed, retrying", "err", err, "retry_in", wait)
		select {
		case <-ctx.Done():
			return game.AgentInfo{}, false
		case <-w.o.Clock.After(wait):
		}
		wait = min(wait*2, maxRetry)
	}
}

// attempt makes one registration that a stopping Run cannot cut short once
// started: a new agent token exists nowhere else until it is stored.
func (w *Watcher) attempt(ctx context.Context, fallback string) (game.AgentInfo, error) {
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), RegisterLimit)
	defer cancel()
	return w.o.Onboarder.Reregister(actx, fallback)
}

// failed records a permanent registration failure for /setup to explain.
func (w *Watcher) failed(ctx context.Context, msg string) {
	w.o.Logger.Error("reset: registering again failed", "reason", msg)
	if err := w.o.Store.Q.PutSetting(ctx, db.PutSettingParams{Key: game.SettingResetFailed, Value: msg}); err != nil {
		w.o.Logger.Error("reset: save failure", "err", err)
	}
	if _, err := w.o.History.Record(ctx, "error", "", "Re-registering after the reset failed: "+msg); err != nil {
		w.o.Logger.Error("reset: record failure", "err", err)
	}
}

// start starts the engine group.
func (w *Watcher) start(ctx context.Context) {
	if err := w.o.Engine.Start(ctx); err != nil {
		w.o.Logger.Error("reset: start engine", "err", err)
	}
}

// drain drops the signals that arrived before the engine restarts: a 401 came
// from the old agent token, and a status event may still carry the old reset
// date, which would now look like another reset.
func (w *Watcher) drain() {
	select {
	case <-w.kick:
	default:
	}
	for {
		select {
		case _, ok := <-w.events:
			if !ok {
				return
			}
		default:
			return
		}
	}
}
