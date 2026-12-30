package refresher_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/refresher"
	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
)

var t0 = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

const (
	waitFor = 5 * time.Second
	tick    = 5 * time.Millisecond
	never   = 1000 * time.Hour
)

// instant is the dispatcher's clock: real time, but every wait (backoff,
// rate-limit, 502 pause) ends at once so retries do not slow the tests.
type instant struct{}

func (instant) Now() time.Time { return time.Now() }
func (instant) After(time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	ch <- time.Now()
	return ch
}

type agentToken string

func (a agentToken) Get(context.Context, tokens.Kind) (secret.Secret, error) {
	return secret.Secret(a), nil
}

// doerFunc adapts a function to stapi.HttpRequestDoer.
type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

type env struct {
	srv   *fakest.Server
	clk   *clock.Fake
	state *fleet.State
	hist  *history.History
	ref   *refresher.Refresher

	stopDispatch func()

	mu    sync.Mutex
	prios []dispatch.Priority
}

type opts struct {
	agent, ships, contracts, events, status time.Duration
	setup                                   func(srv *fakest.Server)
}

func newEnv(t *testing.T, o opts) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	clk := clock.NewFake(t0)
	srv := fakest.New(t)
	srv.Now = clk.Now
	if o.setup != nil {
		o.setup(srv)
	}

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	disp := dispatch.New(dispatch.Options{
		HTTP: http.DefaultClient, Tokens: agentToken(srv.ExistingAgentToken), Clock: instant{},
		Rate: 100, Burst: 100, Logger: log,
	})
	dispCtx, stopDisp := context.WithCancel(ctx)
	dispDone := make(chan struct{})
	go func() { defer close(dispDone); disp.Run(dispCtx) }()

	e := &env{srv: srv, clk: clk, stopDispatch: func() { stopDisp(); <-dispDone }}
	doer := doerFunc(func(r *http.Request) (*http.Response, error) {
		e.mu.Lock()
		e.prios = append(e.prios, dispatch.PriorityFrom(r.Context()))
		e.mu.Unlock()
		return disp.Do(r)
	})
	client, err := stapi.NewClientWithResponses(srv.URL(), stapi.WithHTTPClient(doer))
	require.NoError(t, err)

	b := bus.New(log)
	e.state = fleet.NewState(b)
	e.hist = history.New(st, b, clk)
	e.ref = refresher.New(refresher.Options{
		Client: client, State: e.state, History: e.hist, Clock: clk, Logger: log,
		AgentEvery: o.agent, ShipsEvery: o.ships, ContractsEvery: o.contracts,
		EventsEvery: o.events, StatusEvery: o.status,
	})
	t.Cleanup(func() {
		sctx, c := context.WithTimeout(context.Background(), waitFor)
		defer c()
		assert.NoError(t, e.ref.Stop(sctx))
		cancel()
		<-dispDone
	})
	return e
}

func (e *env) start(t *testing.T) {
	t.Helper()
	require.NoError(t, e.ref.Start(context.Background()))
}

// waitLoaded waits until agent, ships, contracts and status are all cached.
func (e *env) waitLoaded(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		_, ok := e.state.Status()
		return e.state.Loaded() && ok && len(e.state.Contracts()) > 0
	}, waitFor, tick)
}

func (e *env) entries(t *testing.T, kind string) []history.Entry {
	t.Helper()
	got, err := e.hist.Search(context.Background(), "", kind, "", 0, 1000)
	require.NoError(t, err)
	return got
}

func messages(es []history.Entry) []string {
	out := make([]string, 0, len(es))
	for i := len(es) - 1; i >= 0; i-- { // oldest first
		out = append(out, es[i].Message)
	}
	return out
}

func (e *env) countCalls(method, path string) int {
	n := 0
	for _, c := range e.srv.Calls() {
		if c.Method == method && c.Path == path {
			n++
		}
	}
	return n
}

func TestInitialLoad(t *testing.T) {
	e := newEnv(t, opts{})
	e.start(t)
	e.waitLoaded(t)

	assert.Len(t, e.state.Ships(), 2)
	assert.Len(t, e.state.Contracts(), 2)
	st, _ := e.state.Status()
	assert.Len(t, st.Leaders, 5)
	a, _ := e.state.Agent()
	assert.Equal(t, "EXISTING", a.Symbol)

	require.Eventually(t, func() bool { return len(e.entries(t, "")) > 0 }, waitFor, tick)
	engine := e.entries(t, "engine")
	require.Len(t, engine, 1, "the first load records no diffs: %v", messages(engine))
	assert.Equal(t, "engine", engine[0].Kind)
	assert.Equal(t, "The fleet stirs.", engine[0].Message)
	require.Eventually(t, func() bool { return len(e.entries(t, "game")) == 3 }, waitFor, tick,
		"the fixture's events are copied once")

	pts, err := e.hist.Series(context.Background(), t0.Add(-time.Hour))
	require.NoError(t, err)
	require.Len(t, pts, 1)
	assert.Equal(t, int64(175000), pts[0].Credits)
}

func TestPagingCollectsAllShips(t *testing.T) {
	e := newEnv(t, opts{setup: func(srv *fakest.Server) {
		for i := 3; i <= 25; i++ {
			srv.PutShip("EXISTING", fakest.Ship{
				Symbol: fmt.Sprintf("EXISTING-%d", i), Role: "SATELLITE", Status: "DOCKED",
				Waypoint: "X1-TEST-A1", Departure: t0, Arrival: t0,
			})
		}
	}})
	e.start(t)
	e.waitLoaded(t)
	assert.Len(t, e.state.Ships(), 25)
	assert.Equal(t, 2, e.countCalls("GET", "/my/ships"))
}

func TestArrivalRefetch(t *testing.T) {
	e := newEnv(t, opts{agent: never, ships: never, contracts: never, status: never})
	e.start(t)
	e.waitLoaded(t)
	sh, ok := e.state.Ship("EXISTING-2")
	require.True(t, ok)
	require.Equal(t, "IN_TRANSIT", sh.Nav.Status)
	arrival := sh.Nav.Arrival
	require.Equal(t, t0.Add(3*time.Minute), arrival)

	// agent, ships, contracts, status, credit sample, arrival.
	e.clk.BlockUntil(7)
	ships := e.srv.Ships("EXISTING")
	arrived := ships[1]
	arrived.Status = "IN_ORBIT"
	e.srv.PutShip("EXISTING", arrived)

	e.clk.Advance(arrival.Add(time.Second - time.Millisecond).Sub(t0))
	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, e.countCalls("GET", "/my/ships/EXISTING-2"), "no re-fetch before arrival+1s")

	e.clk.Advance(time.Millisecond)
	require.Eventually(t, func() bool { return len(e.entries(t, "arrival")) == 1 }, waitFor, tick)
	got := e.entries(t, "arrival")[0]
	assert.Equal(t, "EXISTING-2", got.Ship)
	assert.Equal(t, "EXISTING-2 arrived at X1-TEST-B2.", got.Message)
	sh, _ = e.state.Ship("EXISTING-2")
	assert.Equal(t, "IN_ORBIT", sh.Nav.Status)

	e.clk.Advance(time.Hour)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, 1, e.countCalls("GET", "/my/ships/EXISTING-2"))
}

func TestArrivalRescheduled(t *testing.T) {
	e := newEnv(t, opts{agent: never, ships: time.Minute, contracts: never, status: never})
	e.start(t)
	e.waitLoaded(t)
	e.clk.BlockUntil(7)

	// The ship's arrival moves later; the ships refresh must replace the timer.
	ships := e.srv.Ships("EXISTING")
	later := ships[1]
	later.Arrival = t0.Add(10 * time.Minute)
	e.srv.PutShip("EXISTING", later)
	e.clk.Advance(time.Minute)
	require.Eventually(t, func() bool {
		sh, _ := e.state.Ship("EXISTING-2")
		return sh.Nav.Arrival.Equal(t0.Add(10 * time.Minute))
	}, waitFor, tick)
	e.clk.BlockUntil(8) // the replaced timer still counts until it fires

	e.clk.Advance(3 * time.Minute) // past the old arrival+1s
	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, e.countCalls("GET", "/my/ships/EXISTING-2"), "the old arrival timer was replaced")
}

func TestCreditsDiffRecorded(t *testing.T) {
	e := newEnv(t, opts{agent: 30 * time.Second, ships: never, contracts: never, status: never})
	e.start(t)
	e.waitLoaded(t)
	e.clk.BlockUntil(7)

	e.srv.SetCredits("EXISTING", 175000+1234)
	e.clk.Advance(30 * time.Second)
	require.Eventually(t, func() bool { return len(e.entries(t, "credits")) == 1 }, waitFor, tick)
	e.clk.BlockUntil(7)

	e.srv.SetCredits("EXISTING", 175000+1234-1_000_000)
	e.clk.Advance(30 * time.Second)
	require.Eventually(t, func() bool { return len(e.entries(t, "credits")) == 2 }, waitFor, tick)
	assert.Equal(t, []string{"+1,234 credits", "−1,000,000 credits"}, messages(e.entries(t, "credits")))

	require.Eventually(t, func() bool { // every agent refresh samples credits
		pts, err := e.hist.Series(context.Background(), t0.Add(-time.Hour))
		return err == nil && len(pts) == 3
	}, waitFor, tick)
}

func TestCreditSampleEveryFiveMinutes(t *testing.T) {
	e := newEnv(t, opts{agent: never, ships: never, contracts: never, status: never})
	e.start(t)
	e.waitLoaded(t)
	e.clk.BlockUntil(7)
	e.clk.Advance(5 * time.Minute)
	require.Eventually(t, func() bool {
		pts, err := e.hist.Series(context.Background(), t0.Add(-time.Hour))
		return err == nil && len(pts) == 2
	}, waitFor, tick)
}

func TestContractDiffs(t *testing.T) {
	e := newEnv(t, opts{agent: never, ships: never, contracts: 4 * time.Minute, status: never,
		setup: dockAll})
	e.start(t)
	e.waitLoaded(t)
	e.clk.BlockUntil(6) // agent, ships, contracts, events, status, credit sample

	fresh := fakest.Contract{
		ID: "c-new", Faction: "VOID", Type: "TRANSPORT", Deadline: t0.Add(time.Hour),
		TradeSymbol: "FUEL", Destination: "X1-TEST-A1", UnitsRequired: 10, OnFulfilled: 1500,
	}
	e.srv.PutContract("EXISTING", fresh)
	old := e.srv.Contracts("EXISTING")[0]
	old.Fulfilled, old.UnitsDone = true, old.UnitsRequired
	e.srv.PutContract("EXISTING", old)
	e.clk.Advance(4 * time.Minute)
	require.Eventually(t, func() bool { return len(e.entries(t, "contract")) == 2 }, waitFor, tick)
	assert.ElementsMatch(t, []string{"New pact from VOID: TRANSPORT.", "Pact fulfilled. +50,000 credits."},
		messages(e.entries(t, "contract")))
	e.clk.BlockUntil(6)

	fresh.Accepted = true
	e.srv.PutContract("EXISTING", fresh)
	e.clk.Advance(4 * time.Minute)
	require.Eventually(t, func() bool { return len(e.entries(t, "contract")) == 3 }, waitFor, tick)
	assert.Equal(t, "Pact accepted.", e.entries(t, "contract")[0].Message)
}

func TestRefreshErrorRecordedOnce(t *testing.T) {
	e := newEnv(t, opts{agent: never, ships: time.Minute, contracts: never, status: never,
		setup: dockAll}) // no arrival timer: only the ships tick fetches
	e.start(t)
	e.waitLoaded(t)
	before := e.countCalls("GET", "/my/ships")

	for i := 1; i <= 3; i++ {
		e.clk.BlockUntil(6)                                   // agent, ships, contracts, events, status, credit sample
		e.srv.SetNextStatus(http.StatusServiceUnavailable, 5) // the dispatcher tries a GET 5 times
		e.clk.Advance(time.Minute)
		require.Eventually(t, func() bool { return e.countCalls("GET", "/my/ships") == before+5*i }, waitFor, tick)
	}
	e.clk.BlockUntil(6)
	errs := e.entries(t, "error")
	require.Len(t, errs, 1)
	assert.Equal(t, "Could not refresh ships: SpaceTraders returned 503.", errs[0].Message)

	// It recovers on the next tick.
	e.srv.PutShip("EXISTING", fakest.Ship{Symbol: "EXISTING-9", Role: "SATELLITE", Status: "DOCKED",
		Waypoint: "X1-TEST-A1", Departure: t0, Arrival: t0})
	e.clk.Advance(time.Minute)
	require.Eventually(t, func() bool { return len(e.state.Ships()) == 3 }, waitFor, tick)
}

func TestStopStartRestarts(t *testing.T) {
	e := newEnv(t, opts{})
	e.start(t)
	e.start(t) // no-op while running
	e.waitLoaded(t)
	ctx := context.Background()
	require.NoError(t, e.ref.Stop(ctx))
	require.NoError(t, e.ref.Stop(ctx), "Stop when stopped is a no-op")
	assert.Len(t, e.entries(t, "engine"), 1)
	agentCalls := e.countCalls("GET", "/my/agent")

	e.start(t)
	require.Eventually(t, func() bool {
		return len(e.entries(t, "engine")) == 2 && e.countCalls("GET", "/my/agent") > agentCalls
	}, waitFor, tick)
}

func TestDispatcherStoppedEndsQuietly(t *testing.T) {
	e := newEnv(t, opts{agent: time.Minute, ships: never, contracts: never, status: never})
	e.start(t)
	e.waitLoaded(t)
	e.clk.BlockUntil(7)
	e.stopDispatch()
	e.clk.Advance(time.Minute)
	time.Sleep(50 * time.Millisecond)
	assert.Empty(t, e.entries(t, "error"), "dispatch.ErrStopped is not a refresh failure")
	sctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()
	require.NoError(t, e.ref.Stop(sctx))
}

func TestUsesBackgroundPriority(t *testing.T) {
	e := newEnv(t, opts{})
	e.start(t)
	e.waitLoaded(t)
	e.mu.Lock()
	defer e.mu.Unlock()
	require.NotEmpty(t, e.prios)
	for _, p := range e.prios {
		assert.Equal(t, dispatch.Background, p)
	}
}

func TestGameEventsLoggedOnce(t *testing.T) {
	e := newEnv(t, opts{agent: never, ships: never, contracts: never, status: never,
		events: time.Minute, setup: dockAll})
	e.start(t)
	e.waitLoaded(t)
	require.Eventually(t, func() bool { return len(e.entries(t, "game")) == 3 }, waitFor, tick)
	assert.ElementsMatch(t, []string{"Agent registered.", "Ship purchased.", "Contract accepted."},
		messages(e.entries(t, "game")))
	require.Equal(t, 1, e.countCalls("GET", "/my/agent/events"))

	e.clk.BlockUntil(6) // agent, ships, contracts, events, status, credit sample
	e.clk.Advance(time.Minute)
	require.Eventually(t, func() bool { return e.countCalls("GET", "/my/agent/events") == 2 }, waitFor, tick)
	assert.Len(t, e.entries(t, "game"), 3, "the second poll logs no duplicates")
}

func TestGameEventPollFailureLogged(t *testing.T) {
	e := newEnv(t, opts{agent: never, ships: never, contracts: never, status: never,
		events: time.Minute, setup: dockAll})
	e.start(t)
	e.waitLoaded(t)
	require.Eventually(t, func() bool { return len(e.entries(t, "game")) == 3 }, waitFor, tick)

	e.clk.BlockUntil(6)
	e.srv.SetNextStatus(http.StatusServiceUnavailable, 5)
	e.clk.Advance(time.Minute)
	require.Eventually(t, func() bool { return len(e.entries(t, "error")) == 1 }, waitFor, tick)
	errs := e.entries(t, "error")
	assert.Equal(t, "Could not refresh events: SpaceTraders returned 503.", errs[0].Message)
	assert.Len(t, e.entries(t, "game"), 3, "a failed poll changes nothing else")
}

// dockAll docks the in-transit fixture ship so no arrival timer is pending.
func dockAll(srv *fakest.Server) {
	sh := srv.Ships("EXISTING")[1]
	sh.Status = "DOCKED"
	srv.PutShip("EXISTING", sh)
}

// A ship moved by someone else (a manual action) gets its arrival re-fetch.
func TestArrivalForShipMovedElsewhere(t *testing.T) {
	e := newEnv(t, opts{agent: never, ships: never, contracts: never, status: never, setup: dockAll})
	e.start(t)
	e.waitLoaded(t)
	e.clk.BlockUntil(6) // agent, ships, contracts, events, status, credit sample

	sh, ok := e.state.Ship("EXISTING-1")
	require.True(t, ok)
	require.NotEqual(t, "IN_TRANSIT", sh.Nav.Status)
	arrival := t0.Add(2 * time.Minute)
	sh.Nav.Status, sh.Nav.Destination, sh.Nav.Departure, sh.Nav.Arrival = "IN_TRANSIT", "X1-TEST-B2", t0, arrival
	e.state.PutShip(sh, e.clk.Now())
	timer := make(chan struct{})
	go func() { e.clk.BlockUntil(7); close(timer) }() // + the arrival timer
	select {
	case <-timer:
	case <-time.After(waitFor):
		t.Fatal("no arrival timer was scheduled for the moved ship")
	}

	e.clk.Advance(arrival.Add(time.Second - time.Millisecond).Sub(t0))
	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, e.countCalls("GET", "/my/ships/EXISTING-1"), "no re-fetch before arrival+1s")

	e.clk.Advance(time.Millisecond)
	require.Eventually(t, func() bool { return e.countCalls("GET", "/my/ships/EXISTING-1") == 1 }, waitFor, tick)
	require.Eventually(t, func() bool {
		got, _ := e.state.Ship("EXISTING-1")
		return got.Nav.Status != "IN_TRANSIT"
	}, waitFor, tick)
	e.clk.Advance(time.Hour)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, 1, e.countCalls("GET", "/my/ships/EXISTING-1"))
}
