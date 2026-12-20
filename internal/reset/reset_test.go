package reset

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/game"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
	"github.com/dragonginger10/spacetraders-command-center/internal/vault"
)

const (
	callsign = "WATCHER"
	newDate  = "2027-01-03"
)

var t0 = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// instant is the dispatcher's clock: real time, but every wait (rate limit,
// retry backoff) ends at once, so tests drive only the Watcher's fake clock.
type instant struct{}

func (instant) Now() time.Time { return time.Now() }
func (instant) After(time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	ch <- time.Now()
	return ch
}

type tripFunc func(*http.Request) (*http.Response, error)

func (f tripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// recEngine records Start and Stop.
type recEngine struct {
	mu     sync.Mutex
	log    []string
	onStop func() // runs inside Stop when set
	// stopWait, when set, is how Stop waits for the engine to wind down.
	stopWait func(context.Context) error
}

func (r *recEngine) Start(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, "start")
	return nil
}

func (r *recEngine) Stop(ctx context.Context) error {
	r.mu.Lock()
	r.log = append(r.log, "stop")
	hook, wait := r.onStop, r.stopWait
	r.mu.Unlock()
	if hook != nil {
		hook()
	}
	if wait != nil {
		return wait(ctx)
	}
	return nil
}

func (r *recEngine) calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.log...)
}

// notes records notifier events.
type notes struct {
	mu     sync.Mutex
	events []notify.Event
}

func (n *notes) Notify(_ context.Context, e notify.Event) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.events = append(n.events, e)
}

func (n *notes) list() []notify.Event {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]notify.Event(nil), n.events...)
}

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type env struct {
	t      *testing.T
	ctx    context.Context
	srv    *fakest.Server
	clk    *clock.Fake
	st     *store.Store
	tok    *tokens.Store
	client *stapi.ClientWithResponses
	bus    *bus.Bus
	state  *fleet.State
	hist   *history.History
	ctl    *control.Control
	notes  *notes
	eng    *recEngine
	logs   *syncBuf
	onb    *game.Onboarder
	w      *Watcher

	regFail  atomic.Int32 // /register POSTs answered 503 without reaching the fake
	mu       sync.Mutex
	regTimes []time.Time // fake-clock time of every /register attempt
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()

	clk := clock.NewFake(t0)
	srv := fakest.New(t)
	srv.Now = clk.Now

	st, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	v, err := vault.LoadOrCreate(filepath.Join(dir, "secret.key"))
	require.NoError(t, err)
	tok := tokens.New(st, v)

	e := &env{t: t, ctx: ctx, srv: srv, clk: clk, st: st, tok: tok, notes: &notes{}, eng: &recEngine{}, logs: &syncBuf{}}
	log := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	var watcher atomic.Pointer[Watcher]
	transport := tripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && r.URL.Path == "/register" {
			e.mu.Lock()
			e.regTimes = append(e.regTimes, clk.Now())
			e.mu.Unlock()
			if e.regFail.Load() > 0 {
				e.regFail.Add(-1)
				body := `{"error":{"code":503,"message":"The server is under maintenance."}}`
				return &http.Response{StatusCode: http.StatusServiceUnavailable,
					Header: http.Header{"Content-Type": {"application/json"}},
					Body:   io.NopCloser(strings.NewReader(body)), Request: r}, nil
			}
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	disp := dispatch.New(dispatch.Options{
		HTTP: &http.Client{Transport: transport}, Tokens: tok, Counter: st.Q,
		Clock: instant{}, Rate: 1000, Burst: 1000, Logger: log,
		OnUnauthorized: func() {
			if w := watcher.Load(); w != nil {
				w.Unauthorized()
			}
		},
	})
	dispCtx, stopDisp := context.WithCancel(ctx)
	dispDone := make(chan struct{})
	go func() { defer close(dispDone); disp.Run(dispCtx) }()
	t.Cleanup(func() { stopDisp(); <-dispDone })

	e.client, err = stapi.NewClientWithResponses(srv.URL(), stapi.WithHTTPClient(disp))
	require.NoError(t, err)
	e.bus = bus.New(log)
	e.state = fleet.NewState(e.bus)
	e.hist = history.New(st, e.bus, clk)
	e.ctl = control.New(st, e.bus, e.hist)
	e.onb = game.NewOnboarder(e.client, tok, st, log)
	e.w = New(Options{
		Store: st, Client: e.client, Tokens: tok, Onboarder: e.onb, State: e.state, Engine: e.eng,
		Control: e.ctl, History: e.hist, Notifier: e.notes, Bus: e.bus, Clock: clk, Logger: log,
	})
	watcher.Store(e.w)
	return e
}

// onboard registers WATCHER and loads State from the fake, as the
// refresher would.
func (e *env) onboard() {
	t := e.t
	_, err := e.onb.Onboard(e.ctx, game.OnboardInput{AccountToken: e.srv.AccountToken, Callsign: callsign, Faction: "VOID"})
	require.NoError(t, err)
	ctx := dispatch.WithPriority(e.ctx, dispatch.Background)
	limit := 20
	ships, err := e.client.GetMyShipsWithResponse(ctx, &stapi.GetMyShipsParams{Limit: &limit})
	require.NoError(t, err)
	list, _, err := fleet.DecodeShipPage(ships.Body)
	require.NoError(t, err)
	e.state.SetShips(list, e.clk.Now())
	ag, err := e.client.GetMyAgentWithResponse(ctx)
	require.NoError(t, err)
	a, err := fleet.DecodeAgent(ag.Body)
	require.NoError(t, err)
	e.state.SetAgent(a, e.clk.Now())
	cs, err := e.client.GetContractsWithResponse(ctx, &stapi.GetContractsParams{Limit: &limit})
	require.NoError(t, err)
	contracts, _, err := fleet.DecodeContractPage(cs.Body)
	require.NoError(t, err)
	e.state.SetContracts(contracts, e.clk.Now())
	e.state.PutContract(fleet.Contract{ID: "sealed-1", Fulfilled: true, Deadline: t0}, e.clk.Now())
	require.True(t, e.state.Loaded())
}

// start runs the Watcher until the test ends, returning once it listens
// for status events.
func (e *env) start() {
	subs := e.bus.Subscribers()
	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { defer close(done); e.w.Run(ctx) }()
	e.t.Cleanup(func() { cancel(); <-done })
	e.waitFor("the Watcher to subscribe", func() bool { return e.bus.Subscribers() > subs })
}

func (e *env) waitFor(what string, cond func() bool) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			e.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(200 * time.Microsecond)
	}
}

// signal sends one 401 signal and waits until the Watcher has handled it.
func (e *env) signal() {
	e.t.Helper()
	before := e.w.handled.Load()
	e.w.Unauthorized()
	e.waitFor("the signal to be handled", func() bool { return e.w.handled.Load() > before })
}

// waitHandled waits until the Watcher has handled more signals than before
// (a reset counts once its whole procedure is done).
func (e *env) waitHandled(before int64) {
	e.t.Helper()
	e.waitFor("the Watcher to finish", func() bool { return e.w.handled.Load() > before })
}

// publish publishes a server status with resetDate, as the refresher would,
// and returns the handled count from before it.
func (e *env) publish(resetDate string) int64 {
	before := e.w.handled.Load()
	e.state.SetStatus(fleet.Status{Status: "online", ResetDate: resetDate})
	return before
}

// status publishes a server status and waits until the Watcher has handled it.
func (e *env) status(resetDate string) {
	e.t.Helper()
	e.waitHandled(e.publish(resetDate))
}

func (e *env) count(method, path string) int {
	n := 0
	for _, c := range e.srv.Calls() {
		if c.Method == method && c.Path == path {
			n++
		}
	}
	return n
}

func (e *env) registers() []time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]time.Time(nil), e.regTimes...)
}

func (e *env) history() []db.ResetHistory {
	rows, err := e.st.Q.ListResetHistory(e.ctx)
	require.NoError(e.t, err)
	return rows
}

func (e *env) setting(key string) (string, bool) {
	v, err := e.st.Q.GetSetting(e.ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false
	}
	require.NoError(e.t, err)
	return v, true
}

func (e *env) entries(kind string) []string {
	list, err := e.hist.Search(e.ctx, "", kind, "", 0, 500)
	require.NoError(e.t, err)
	var out []string
	for _, en := range list {
		out = append(out, en.Message)
	}
	return out
}

func (e *env) rows(table string) int {
	var n int
	require.NoError(e.t, e.st.DB.QueryRowContext(e.ctx, "SELECT COUNT(*) FROM "+table).Scan(&n))
	return n
}

func (e *env) agentToken() string {
	tok, err := e.tok.Get(e.ctx, tokens.Agent)
	if errors.Is(err, tokens.ErrNotFound) {
		return ""
	}
	require.NoError(e.t, err)
	return tok.Reveal()
}

func (e *env) paused() bool {
	p, err := e.ctl.Paused(e.ctx)
	require.NoError(e.t, err)
	return p
}

func (e *env) started() bool {
	c := e.eng.calls()
	return len(c) > 0 && c[len(c)-1] == "start"
}

func TestResetFromStatusChange(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	require.NoError(t, e.hist.SampleCredits(e.ctx, 999_999))
	_, err := e.hist.Record(e.ctx, "control", "", "Something from the old reset.")
	require.NoError(t, err)
	require.NoError(t, e.ctl.SetRole(e.ctx, callsign+"-1", control.RoleMiner))
	oldTok := e.agentToken()
	agent, ok := e.state.Agent()
	require.True(t, ok)
	ships := len(e.state.Ships())
	fulfilled := 0
	for _, c := range e.state.Contracts() {
		if c.Fulfilled {
			fulfilled++
		}
	}
	require.Positive(t, fulfilled)
	events, unsub := e.bus.Subscribe(64)
	defer unsub()
	e.start()

	e.srv.Reset(newDate)
	calls, err := e.st.Q.GetAPICalls(e.ctx)
	require.NoError(t, err)
	e.status(newDate)
	e.waitFor("the engine to start", e.started)

	rows := e.history()
	require.Len(t, rows, 1)
	r := rows[0]
	assert.Equal(t, callsign, r.Callsign)
	assert.Equal(t, "VOID", r.Faction)
	assert.Equal(t, "2026-12-13", r.ResetDate)
	assert.Equal(t, t0, r.EndedAt.UTC())
	assert.Equal(t, agent.Credits, r.FinalCredits)
	assert.Equal(t, int64(999_999), r.PeakCredits)
	assert.Equal(t, int64(ships), r.Ships)
	assert.Equal(t, int64(fulfilled), r.ContractsFulfilled)
	assert.Equal(t, calls, r.ApiCalls)

	assert.Equal(t, 0, e.rows("credit_samples"))
	assert.Equal(t, 0, e.rows("ship_control"))
	assert.Equal(t, []string{"The universe is remade. " + callsign + " rises again."}, e.entries(""),
		"the old reset's Chronicle is gone; the reset entry is the only one")
	assert.Equal(t, []string{"The universe is remade. " + callsign + " rises again."}, e.entries("reset"))
	now, err := e.st.Q.GetAPICalls(e.ctx)
	require.NoError(t, err)
	assert.Less(t, now, calls, "the counter restarted")

	row, err := e.st.Q.GetAgent(e.ctx)
	require.NoError(t, err)
	assert.Equal(t, newDate, row.ResetDate)
	assert.Equal(t, callsign, row.Symbol)
	assert.NotEmpty(t, e.agentToken())
	assert.NotEqual(t, oldTok, e.agentToken())
	_, pending := e.setting(game.SettingResetPending)
	assert.False(t, pending)
	_, hasAgent := e.state.Agent()
	assert.False(t, hasAgent, "State was cleared")

	assert.Equal(t, []string{"stop", "start"}, e.eng.calls(), "stopped then started")

	ns := e.notes.list()
	require.Len(t, ns, 1)
	assert.Equal(t, notify.KindReset, ns[0].Kind)
	assert.Equal(t, "The universe was remade. Last reset: 175,000 credits, 2 vessels, 1 pact sealed.", ns[0].Message)
	require.Equal(t, int64(175_000), agent.Credits)
	require.Equal(t, 2, ships)

	resets := 0
	for {
		select {
		case ev := <-events:
			if ev.Type == EventReset {
				resets++
				s, ok := ev.Payload.(Summary)
				require.True(t, ok)
				assert.Equal(t, callsign, s.Callsign)
			}
			continue
		default:
		}
		break
	}
	assert.Equal(t, 1, resets)
}

func TestBurstOfUnauthorizedResetsOnce(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	e.start()
	gets, regs := e.count(http.MethodGet, "/"), len(e.registers())

	e.srv.Reset(newDate)
	for range 20 {
		e.w.Unauthorized()
	}
	e.waitFor("the engine to start", e.started)
	// Let any queued signal be handled.
	e.signal()

	assert.Len(t, e.history(), 1)
	assert.Len(t, e.registers(), regs+1)
	// One check, then Reregister reads the reset date once.
	assert.Equal(t, gets+2, e.count(http.MethodGet, "/"))
	assert.Equal(t, []string{"stop", "start"}, e.eng.calls())
}

func TestUnauthorizedChecksAtMostEvery60s(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	e.start()
	gets := e.count(http.MethodGet, "/")

	e.signal()
	e.clk.Advance(10 * time.Second)
	e.signal()
	e.clk.Advance(60 * time.Second)
	e.signal()
	assert.Equal(t, gets+2, e.count(http.MethodGet, "/"))
}

func TestRefusedTokenStillsAndAsks(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	e.start()
	regs := len(e.registers())
	events := e.rows("events")

	e.srv.RevokeAgent(callsign)
	before := e.w.handled.Load()
	resp, err := e.client.GetMyAgentWithResponse(e.ctx)
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode())
	e.waitFor("the 401 to be handled", func() bool { return e.w.handled.Load() > before })

	assert.True(t, e.paused())
	v, ok := e.setting(game.SettingRefusedFlag)
	assert.True(t, ok)
	assert.Equal(t, "1", v)
	assert.Equal(t, []string{"SpaceTraders refused the agent token. The fleet is stilled."}, e.entries("error"))
	assert.True(t, e.w.Refused(e.ctx))

	assert.Empty(t, e.history())
	assert.Len(t, e.registers(), regs)
	assert.GreaterOrEqual(t, e.rows("events"), events, "nothing cleared")
	row, err := e.st.Q.GetAgent(e.ctx)
	require.NoError(t, err)
	assert.Equal(t, callsign, row.Symbol)
	assert.NotEmpty(t, e.agentToken())
	assert.Empty(t, e.eng.calls())

	e.clk.Advance(61 * time.Second)
	e.signal()
	assert.Len(t, e.entries("error"), 1, "the entry is recorded once")
}

func TestStatusUnreachableDoesNothing(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	e.start()
	gets, regs := e.count(http.MethodGet, "/"), len(e.registers())
	e.srv.Reset(newDate)
	e.srv.SetNextStatus(http.StatusServiceUnavailable, 5) // every attempt the dispatcher makes

	e.signal()
	assert.Greater(t, e.count(http.MethodGet, "/"), gets, "checked")
	assert.Empty(t, e.history())
	assert.Len(t, e.registers(), regs)
	row, err := e.st.Q.GetAgent(e.ctx)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-13", row.ResetDate)
	assert.False(t, e.paused())
	_, refused := e.setting(game.SettingRefusedFlag)
	assert.False(t, refused)
	assert.Empty(t, e.eng.calls())

	e.clk.Advance(60 * time.Second)
	e.w.Unauthorized()
	e.waitFor("the engine to start", e.started)
	assert.Len(t, e.history(), 1)
}

func TestReregisterRetriesTransient(t *testing.T) {
	e := newEnv(t)
	e.onboard()

	// The contract the Watcher relies on: a 503 on /register is not a FormError.
	e.srv.Reset(newDate)
	require.NoError(t, e.st.Q.DeleteToken(e.ctx, string(tokens.Agent)))
	e.regFail.Store(1)
	_, err := e.onb.Reregister(e.ctx, callsign)
	require.Error(t, err)
	var fe *game.FormError
	require.False(t, errors.As(err, &fe), "a 503 is transient, got %v", err)
	// Undo: back to an onboarded agent of the old reset.
	tok := e.srv.RevokeAgent(callsign)
	require.NoError(t, e.tok.Put(e.ctx, tokens.Agent, secret.Secret(tok)))

	e.start()
	first := len(e.registers())
	e.regFail.Store(3)
	done := e.publish(newDate)

	// Attempts 1..3 fail; each wait must pass in full before the next.
	for i, wait := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute} {
		e.waitFor("the Watcher to sleep", func() bool { return len(e.registers()) == first+i+1 })
		e.clk.BlockUntil(1)
		assert.False(t, e.started())
		_, failed := e.setting(game.SettingResetFailed)
		assert.False(t, failed)
		e.clk.Advance(wait - time.Second)
		time.Sleep(20 * time.Millisecond) // room for an early retry to show itself
		assert.Len(t, e.registers(), first+i+1, "retried before %s", wait)
		e.clk.Advance(time.Second)
	}
	e.waitHandled(done)
	regs := e.registers()[first:]
	require.Len(t, regs, 4)
	assert.GreaterOrEqual(t, regs[1].Sub(regs[0]), time.Minute)
	assert.GreaterOrEqual(t, regs[2].Sub(regs[1]), 2*time.Minute)
	assert.GreaterOrEqual(t, regs[3].Sub(regs[2]), 4*time.Minute)
	assert.Len(t, e.history(), 1)
}

func TestReregisterTakenStopsAndAsks(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	e.start()
	regs := len(e.registers())

	e.srv.Reset(newDate)
	e.srv.TakenSymbols[callsign] = true
	e.status(newDate)

	v, ok := e.setting(game.SettingResetFailed)
	assert.True(t, ok)
	assert.Equal(t, "Agent symbol has already been claimed.", v)
	p, ok := e.setting(game.SettingResetPending)
	assert.True(t, ok)
	assert.Equal(t, "1", p)
	assert.Equal(t, []string{"Re-registering after the reset failed: Agent symbol has already been claimed."}, e.entries("error"))
	assert.Equal(t, []string{"stop"}, e.eng.calls(), "the engine stays stopped")
	assert.Empty(t, e.agentToken())

	e.clk.Advance(time.Hour)
	e.signal()
	assert.Len(t, e.registers(), regs+1, "no retry after a permanent failure")
	assert.Len(t, e.history(), 1)
}

func TestResumesPendingRegistration(t *testing.T) {
	e := newEnv(t)
	e.srv.Reset(newDate)
	require.NoError(t, e.tok.Put(e.ctx, tokens.Account, secret.Secret(e.srv.AccountToken)))
	require.NoError(t, e.st.Q.PutSetting(e.ctx, db.PutSettingParams{Key: game.SettingResetPending, Value: "1"}))
	require.NoError(t, e.st.Q.PutSetting(e.ctx, db.PutSettingParams{Key: "default_callsign", Value: callsign}))
	require.NoError(t, e.st.Q.InsertResetHistory(e.ctx, db.InsertResetHistoryParams{
		Callsign: callsign, Faction: "VOID", ResetDate: "2026-12-13", StartedAt: t0.Add(-time.Hour), EndedAt: t0,
		FinalCredits: 1000, PeakCredits: 2000, Ships: 3, ContractsFulfilled: 4, ApiCalls: 5,
	}))

	e.start()
	e.waitHandled(0)
	require.True(t, e.started())

	assert.Len(t, e.history(), 1)
	assert.Len(t, e.registers(), 1)
	assert.NotEmpty(t, e.agentToken())
	row, err := e.st.Q.GetAgent(e.ctx)
	require.NoError(t, err)
	assert.Equal(t, newDate, row.ResetDate)
	_, pending := e.setting(game.SettingResetPending)
	assert.False(t, pending)
	assert.Equal(t, []string{"The universe is remade. " + callsign + " rises again."}, e.entries("reset"))
}

func TestResumeSkipsFailedReset(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.tok.Put(e.ctx, tokens.Account, secret.Secret(e.srv.AccountToken)))
	require.NoError(t, e.st.Q.PutSetting(e.ctx, db.PutSettingParams{Key: game.SettingResetPending, Value: "1"}))
	require.NoError(t, e.st.Q.PutSetting(e.ctx, db.PutSettingParams{Key: game.SettingResetFailed, Value: "Agent symbol has already been claimed."}))

	e.start()
	e.status(newDate)
	assert.Empty(t, e.registers())
	assert.Empty(t, e.eng.calls())
}

func TestResetKeepsPause(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	require.NoError(t, e.ctl.SetPaused(e.ctx, true))
	e.start()

	e.srv.Reset(newDate)
	e.status(newDate)
	e.waitFor("the engine to start", e.started)
	assert.True(t, e.paused())
}

func TestNoResetBeforeOnboarding(t *testing.T) {
	e := newEnv(t)
	e.start()
	e.status(newDate)
	e.signal()
	assert.Empty(t, e.history())
	assert.Empty(t, e.eng.calls())
	assert.Equal(t, 0, e.count(http.MethodGet, "/"), "no agent row: no check")
}

func TestRefusedFailsSafe(t *testing.T) {
	e := newEnv(t)
	assert.False(t, e.w.Refused(e.ctx))
	require.NoError(t, e.st.Q.PutSetting(e.ctx, db.PutSettingParams{Key: game.SettingRefusedFlag, Value: "1"}))
	assert.True(t, e.w.Refused(e.ctx))
	require.NoError(t, e.st.Q.DeleteSetting(e.ctx, game.SettingRefusedFlag))
	require.NoError(t, e.st.Close())
	assert.True(t, e.w.Refused(e.ctx), "an unreadable setting counts as refused")
}

func TestNoTokenInResetOutput(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	e.start()
	secrets := []string{e.srv.AccountToken, e.srv.ExistingAgentToken, e.agentToken()}

	// A refused token, then a reset with one transient registration failure.
	e.srv.RevokeAgent(callsign)
	e.signal()
	e.srv.Reset(newDate)
	e.regFail.Store(1)
	done := e.publish(newDate)
	e.waitFor("the Watcher to sleep", func() bool { return len(e.registers()) == 2 })
	e.clk.BlockUntil(1)
	e.clk.Advance(time.Minute)
	e.waitHandled(done)
	secrets = append(secrets, e.agentToken())

	var out []string
	out = append(out, e.logs.String())
	out = append(out, e.entries("")...)
	for _, n := range e.notes.list() {
		out = append(out, n.Kind+n.Ship+n.Message)
	}
	for _, r := range e.history() {
		out = append(out, r.Callsign, r.Faction, r.ResetDate)
	}
	for _, s := range secrets {
		require.NotEmpty(t, s)
		for _, o := range out {
			assert.NotContains(t, o, s)
		}
	}
}

func TestSignalsDuringResetAreDropped(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	// While the engine stops, the old agent token's last 401 and a status
	// still carrying the old reset date arrive.
	e.eng.onStop = func() {
		e.state.SetStatus(fleet.Status{Status: "online", ResetDate: "2026-12-13"})
		e.w.Unauthorized()
	}
	e.start()

	e.srv.Reset(newDate)
	e.status(newDate)
	e.eng.mu.Lock()
	e.eng.onStop = nil
	e.eng.mu.Unlock()
	e.status(newDate) // anything queued before it has now been handled

	assert.Len(t, e.history(), 1, "no second reset")
	assert.False(t, e.paused(), "the old token's 401 is not a refused new token")
	_, refused := e.setting(game.SettingRefusedFlag)
	assert.False(t, refused)
	assert.Equal(t, []string{"stop", "start"}, e.eng.calls())
}

// After a real reset the stored agent token is stale, and the real status
// endpoint answers 401 to a bad token. A 401 from any other endpoint must
// still lead to the reset being confirmed and a new agent registered.
func TestResetDetectedWithStaleTokenOnStatus(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	e.start()
	oldTok := e.agentToken()
	regs := len(e.registers())

	e.srv.Reset(newDate)
	before := e.w.handled.Load()
	resp, err := e.client.GetMyAgentWithResponse(e.ctx)
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode())
	e.waitFor("the 401 to be handled", func() bool { return e.w.handled.Load() > before })
	e.waitFor("the engine to start", e.started)

	assert.Len(t, e.history(), 1)
	assert.Len(t, e.registers(), regs+1)
	assert.NotEqual(t, oldTok, e.agentToken())
	row, err := e.st.Q.GetAgent(e.ctx)
	require.NoError(t, err)
	assert.Equal(t, newDate, row.ResetDate)
	assert.False(t, e.w.Refused(e.ctx))
}

func TestResetMessagePlurals(t *testing.T) {
	for _, tc := range []struct {
		credits, ships, pacts int64
		want                  string
	}{
		{1, 1, 1, "The universe was remade. Last reset: 1 credit, 1 vessel, 1 pact sealed."},
		{0, 0, 0, "The universe was remade. Last reset: 0 credits, 0 vessels, 0 pacts sealed."},
		{1_250_000, 12, 30, "The universe was remade. Last reset: 1,250,000 credits, 12 vessels, 30 pacts sealed."},
	} {
		got := resetMessage(Summary{FinalCredits: tc.credits, Ships: tc.ships, ContractsFulfilled: tc.pacts})
		assert.Equal(t, tc.want, got)
	}
}

// waitingReset starts a reset whose first registration attempt fails
// transiently, and returns once the Watcher sleeps before its retry, with the
// handled count from before the reset and the /register count so far.
func (e *env) waitingReset() (int64, int) {
	e.t.Helper()
	e.onboard()
	e.start()
	e.srv.Reset(newDate)
	e.regFail.Store(1)
	first := len(e.registers())
	done := e.publish(newDate)
	e.waitFor("the Watcher to sleep", func() bool { return len(e.registers()) == first+1 })
	e.clk.BlockUntil(1)
	require.Empty(e.t, e.agentToken(), "the reset cleared the agent token")
	return done, first + 1
}

// JP registers on /setup while the Watcher waits to retry: its retry must not
// register again, flag a failure or write a Chronicle error.
func TestRetryStopsAfterSetupRegisters(t *testing.T) {
	e := newEnv(t)
	done, regs := e.waitingReset()

	_, err := e.onb.Onboard(e.ctx, game.OnboardInput{Callsign: callsign, Faction: "VOID"})
	require.NoError(t, err)
	jpTok := e.agentToken()
	regs++

	e.clk.Advance(time.Minute)
	e.waitHandled(done)

	assert.Len(t, e.registers(), regs, "the Watcher did not register again")
	_, failed := e.setting(game.SettingResetFailed)
	assert.False(t, failed, "no stale failure")
	assert.Empty(t, e.entries("error"))
	assert.Equal(t, jpTok, e.agentToken())
}

// JP adopts an agent by its token on /setup while the Watcher waits to
// retry: the retry must not register a second agent over it.
func TestRetryStopsAfterSetupAdopts(t *testing.T) {
	e := newEnv(t)
	done, regs := e.waitingReset()

	adopted := e.srv.RevokeAgent("ADOPTED")
	_, err := e.onb.Onboard(e.ctx, game.OnboardInput{AgentToken: adopted, Callsign: "ADOPTED", Faction: "VOID"})
	require.NoError(t, err)

	e.clk.Advance(time.Minute)
	e.waitHandled(done)

	assert.Len(t, e.registers(), regs, "no second agent")
	assert.Equal(t, adopted, e.agentToken())
	row, err := e.st.Q.GetAgent(e.ctx)
	require.NoError(t, err)
	assert.Equal(t, "ADOPTED", row.Symbol)
	_, failed := e.setting(game.SettingResetFailed)
	assert.False(t, failed)
	assert.Empty(t, e.entries("error"))
}

// An engine that will not stop must not hold the reset up for ever.
func TestResetGoesOnWhenEngineWillNotStop(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	e.w.stopLimit = 50 * time.Millisecond
	release := make(chan struct{})
	var stopErr atomic.Value
	e.eng.stopWait = func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			stopErr.Store(ctx.Err())
			return ctx.Err()
		case <-release:
			return nil
		}
	}
	e.start()
	t.Cleanup(func() { close(release) }) // runs before the Watcher's cleanup

	e.srv.Reset(newDate)
	e.status(newDate)
	e.waitFor("the engine to start", e.started)

	assert.Len(t, e.history(), 1)
	assert.Equal(t, context.DeadlineExceeded, stopErr.Load())
	assert.Contains(t, e.logs.String(), "reset: stop engine")
}

// A 401 from the old agent token can still be in flight when the engine
// restarts after a reset. Within a minute of the reset it must not lead to a
// check that would take the new agent's token for refused.
func TestLateOldTokenUnauthorizedAfterReset(t *testing.T) {
	e := newEnv(t)
	e.onboard()
	e.start()

	e.srv.Reset(newDate)
	e.status(newDate)
	e.waitFor("the engine to start", e.started)
	gets := e.count(http.MethodGet, "/")

	e.signal()
	assert.Equal(t, gets, e.count(http.MethodGet, "/"), "no check right after the reset")
	assert.False(t, e.paused())
	assert.False(t, e.w.Refused(e.ctx))
}
