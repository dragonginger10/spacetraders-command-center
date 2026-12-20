package automation

import (
	"context"
	"encoding/json"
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

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const runShip = "EXISTING-1"

type agentToken string

func (a agentToken) Get(context.Context, tokens.Kind) (secret.Secret, error) {
	return secret.Secret(a), nil
}

type tripFunc func(*http.Request) (*http.Response, error)

func (f tripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// call is one request that reached the transport, at simulated time At.
type call struct {
	At           time.Time
	Method, Path string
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

func (n *notes) kinds() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, e := range n.events {
		out = append(out, e.Kind)
	}
	return out
}

type renv struct {
	t      *testing.T
	ctx    context.Context
	srv    *fakest.Server
	clk    *clock.Fake
	st     *store.Store
	d      *deps
	notes  *notes
	client *stapi.ClientWithResponses

	failPOST   atomic.Int32                               // POSTs the transport fails before reaching the fake
	inflight   atomic.Int32                               // requests the transport is serving
	refusePOST atomic.Bool                                // POSTs get an API refusal (400) without reaching the fake
	dropPOST   atomic.Int32                               // POSTs the fake serves whose answer is then lost
	onGet      atomic.Pointer[func(*renv, *http.Request)] // sees every GET before it is served

	mu    sync.Mutex
	calls []call

	r    *runner
	done chan struct{}
}

// minerShip is a mining ship in orbit at wp with an empty hold.
func minerShip(wp string, cargo int) fakest.Ship {
	return fakest.Ship{Status: "IN_ORBIT", Waypoint: wp, FuelCurrent: 400, FuelMax: 400,
		CargoMax: cargo, Mounts: []string{"MOUNT_MINING_LASER_I"}}
}

func newRenv(t *testing.T, sh fakest.Ship, role string) *renv {
	t.Helper()
	e := newEnv(t, func(srv *fakest.Server) {
		sh.Symbol, sh.Role = runShip, "EXCAVATOR"
		if sh.Departure.IsZero() {
			sh.Departure, sh.Arrival = t0, t0
		}
		srv.PutShip("EXISTING", sh)
	})
	require.NoError(t, e.d.Control.SetRole(e.ctx, runShip, role))
	return e
}

// newEnv builds deps on a fake server and a fake clock at t0. prepare
// changes the fake before State is loaded from it.
func newEnv(t *testing.T, prepare func(*fakest.Server)) *renv {
	t.Helper()
	e := newBareEnv(t, prepare, nil)
	e.load(e.client)
	return e
}

// newBareEnv is newEnv with State left empty. onPost, when set, sees every
// POST or PATCH before it is served.
func newBareEnv(t *testing.T, prepare func(*fakest.Server), onPost func(*renv, *http.Request)) *renv {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	clk := clock.NewFake(t0)
	srv := fakest.New(t)
	srv.Now = clk.Now
	if prepare != nil {
		prepare(srv)
	}

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	e := &renv{t: t, ctx: ctx, srv: srv, clk: clk, st: st, notes: &notes{}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	transport := tripFunc(func(r *http.Request) (*http.Response, error) {
		e.mu.Lock()
		e.calls = append(e.calls, call{clk.Now(), r.Method, r.URL.Path})
		e.mu.Unlock()
		e.inflight.Add(1)
		defer e.inflight.Add(-1)
		if r.Method != http.MethodGet && onPost != nil {
			onPost(e, r)
		}
		if f := e.onGet.Load(); f != nil && r.Method == http.MethodGet {
			(*f)(e, r)
		}
		if r.Method == http.MethodPost && e.refusePOST.Load() {
			body := `{"error":{"code":4604,"message":"Refused for the test."}}`
			return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		}
		if r.Method == http.MethodPost && e.failPOST.Load() > 0 {
			e.failPOST.Add(-1)
			return nil, errors.New("connection refused")
		}
		if r.Method == http.MethodPost && e.dropPOST.Load() > 0 {
			e.dropPOST.Add(-1)
			if resp, err := http.DefaultTransport.RoundTrip(r); err == nil {
				_ = resp.Body.Close()
			}
			return nil, errors.New("connection reset by peer")
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	disp := dispatch.New(dispatch.Options{
		HTTP: &http.Client{Transport: transport}, Tokens: agentToken(srv.ExistingAgentToken),
		Clock: clk, Rate: 100, Burst: 100, Logger: log,
	})
	dispCtx, stopDisp := context.WithCancel(ctx)
	dispDone := make(chan struct{})
	go func() { defer close(dispDone); disp.Run(dispCtx) }()
	t.Cleanup(func() { stopDisp(); <-dispDone })

	client, err := stapi.NewClientWithResponses(srv.URL(), stapi.WithHTTPClient(disp))
	require.NoError(t, err)
	b := bus.New(log)
	state := fleet.NewState(b)
	hist := history.New(st, b, clk)
	ctl := control.New(st, b, hist)
	w := world.New(world.Options{Client: client, Store: st, State: state, Clock: clk, Logger: log})
	svc := actions.New(actions.Options{Client: client, State: state, World: w, Control: ctl,
		History: hist, Clock: clk, Logger: log})
	e.d = &deps{
		Actions: svc, State: state, World: w, Control: ctl, History: hist,
		Tunables: tunables.New(st), Statuses: NewStatuses(st), Posts: NewPosts(st), Jobs: NewJobs(st), Notifier: e.notes,
		Milestones: notify.NewMilestones(st, hist, e.notes), Clock: clk, Logger: log, Bus: b,
	}
	e.client = client
	return e
}

// load fills State from the fake, as the refresher would, then forgets
// the requests it took.
func (e *renv) load(c *stapi.ClientWithResponses) {
	t := e.t
	ctx := dispatch.WithPriority(e.ctx, dispatch.Background)
	limit := 20
	resp, err := c.GetMyShipsWithResponse(ctx, &stapi.GetMyShipsParams{Limit: &limit})
	require.NoError(t, err)
	list, _, err := fleet.DecodeShipPage(resp.Body)
	require.NoError(t, err)
	e.d.State.SetShips(list, t0)
	ag, err := c.GetMyAgentWithResponse(ctx)
	require.NoError(t, err)
	a, err := fleet.DecodeAgent(ag.Body)
	require.NoError(t, err)
	e.d.State.SetAgent(a, t0)
	e.mu.Lock()
	e.calls = nil
	e.mu.Unlock()
}

func (e *renv) start() {
	e.r = newRunner(e.d, runShip)
	e.done = make(chan struct{})
	ctx, cancel := context.WithCancel(e.ctx)
	go func() { defer close(e.done); e.r.run(ctx) }()
	e.t.Cleanup(func() { cancel(); <-e.done })
	e.settle()
}

func (e *renv) exited() bool {
	select {
	case <-e.done:
		return true
	default:
		return false
	}
}

// quiet reports whether the runner sleeps on a timer still in the future
// with no kick it listens for pending.
func (e *renv) quiet() bool {
	p := &e.r.probe
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.blocked && p.until.After(e.clk.Now()) && len(e.r.ctl) == 0 && (!p.world || len(e.r.world) == 0)
}

// settle waits (in real time) until the runner is quiet or has exited.
func (e *renv) settle() {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !e.exited() && !e.quiet() {
		if time.Now().After(deadline) {
			e.t.Fatal("runner never settled")
		}
		time.Sleep(200 * time.Microsecond)
	}
}

// until advances the simulated clock from wake-up to wake-up until cond
// holds, failing after limit of simulated time.
func (e *renv) until(limit time.Duration, cond func() bool) {
	e.t.Helper()
	end := e.clk.Now().Add(limit)
	for {
		e.settle()
		if cond() {
			return
		}
		require.False(e.t, e.exited(), "runner exited")
		e.r.probe.mu.Lock()
		next := e.r.probe.until
		e.r.probe.mu.Unlock()
		if next.After(end) {
			e.t.Fatalf("condition not met within %s of simulated time", limit)
		}
		e.clk.Advance(next.Sub(e.clk.Now()))
	}
}

// advance moves the simulated clock forward by d, letting the runner wake
// at each of its deadlines on the way.
func (e *renv) advance(d time.Duration) {
	e.t.Helper()
	end := e.clk.Now().Add(d)
	for e.clk.Now().Before(end) {
		e.settle()
		next := end
		if !e.exited() {
			e.r.probe.mu.Lock()
			if e.r.probe.until.Before(next) {
				next = e.r.probe.until
			}
			e.r.probe.mu.Unlock()
		}
		e.clk.Advance(next.Sub(e.clk.Now()))
	}
	e.settle()
}

// kick sends a kick and waits until the runner has taken it and settled.
func (e *renv) kick(send func()) {
	e.t.Helper()
	p := &e.r.probe
	p.mu.Lock()
	before := p.wakes
	p.mu.Unlock()
	send()
	deadline := time.Now().Add(10 * time.Second)
	for {
		p.mu.Lock()
		woke := p.wakes > before
		p.mu.Unlock()
		if woke || e.exited() {
			break
		}
		if time.Now().After(deadline) {
			e.t.Fatal("kick never taken")
		}
		time.Sleep(200 * time.Microsecond)
	}
	e.settle()
}

func (e *renv) allCalls() []call {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]call(nil), e.calls...)
}

// posts are the ship action requests made so far, in order.
func (e *renv) posts() []call {
	var out []call
	for _, c := range e.allCalls() {
		if c.Method != http.MethodGet && strings.HasPrefix(c.Path, "/my/ships/"+runShip+"/") {
			out = append(out, c)
		}
	}
	return out
}

func (e *renv) postsTo(action string) []call {
	var out []call
	for _, c := range e.posts() {
		if strings.HasSuffix(c.Path, "/"+action) {
			out = append(out, c)
		}
	}
	return out
}

func (e *renv) status() Status {
	e.t.Helper()
	s, ok, err := e.d.Statuses.Get(e.ctx, runShip)
	require.NoError(e.t, err)
	require.True(e.t, ok)
	return s
}

func (e *renv) chronicle(kind string) []string {
	e.t.Helper()
	entries, err := e.d.History.Search(e.ctx, "", kind, runShip, 0, 500)
	require.NoError(e.t, err)
	var out []string
	for _, en := range entries {
		out = append(out, en.Message)
	}
	return out
}

func (e *renv) mode() string {
	e.t.Helper()
	s, err := e.d.Control.Get(e.ctx, runShip)
	require.NoError(e.t, err)
	return s.Mode
}

func containing(msgs []string, sub string) int {
	n := 0
	for _, m := range msgs {
		if strings.Contains(m, sub) {
			n++
		}
	}
	return n
}

func TestRunnerMinesAndSells(t *testing.T) {
	e := newRenv(t, minerShip(C3, 15), control.RoleMiner)
	e.start()
	// Back at the asteroid after a sale: an extract follows a sell.
	e.until(40*time.Minute, func() bool {
		sells := e.postsTo("sell")
		if len(sells) == 0 {
			return false
		}
		for _, c := range e.postsTo("extract") {
			if c.At.After(sells[0].At) {
				return true
			}
		}
		return false
	})
	acts := e.chronicle("action")
	assert.Equal(t, 4, containing(acts, " extracted "), acts)
	assert.Equal(t, 2, containing(acts, " departs for "), acts)
	assert.Equal(t, 1, containing(acts, " sold 15 IRON_ORE"), acts)
	txs, err := e.d.World.Transactions(e.ctx, 10)
	require.NoError(t, err)
	require.Len(t, txs, 1)
	assert.Equal(t, "SELL", txs[0].Type)
	sh, ok := e.d.State.Ship(runShip)
	require.True(t, ok)
	assert.Equal(t, C3, sh.Nav.Waypoint)
	assert.Equal(t, control.ModeAuto, e.mode())
}

func TestRunnerWaitsExactly(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	e.start()
	first := e.postsTo("extract")
	require.Len(t, first, 1)
	sh, _ := e.d.State.Ship(runShip)
	require.NotNil(t, sh.Cooldown)
	expires := sh.Cooldown.Expires
	assert.Equal(t, first[0].At.Add(70*time.Second), expires)

	e.advance(expires.Sub(e.clk.Now()) - time.Second)
	assert.Len(t, e.posts(), 1, "no call while the cooldown runs")
	e.advance(2 * time.Second)
	ex := e.postsTo("extract")
	require.Len(t, ex, 2)
	assert.WithinDuration(t, expires, ex[1].At, time.Second)
	assert.Len(t, e.posts(), 2)
}

func TestManualDuringWaitMakesNoCall(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	e.start()
	require.Len(t, e.posts(), 1)
	_, err := e.d.Control.SetMode(e.ctx, runShip, control.ModeManual)
	require.NoError(t, err)
	e.kick(e.r.kickControl)
	e.advance(10 * time.Minute)
	assert.Len(t, e.posts(), 1)
	s := e.status()
	assert.Equal(t, "In your hands.", s.Detail)
}

func TestResumeAutoRefreshesFirst(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	e.start()
	_, err := e.d.Control.SetMode(e.ctx, runShip, control.ModeManual)
	require.NoError(t, err)
	e.kick(e.r.kickControl)
	e.advance(5 * time.Minute)
	n := len(e.allCalls())

	_, err = e.d.Control.SetMode(e.ctx, runShip, control.ModeAuto)
	require.NoError(t, err)
	e.kick(e.r.kickControl)
	after := e.allCalls()[n:]
	require.GreaterOrEqual(t, len(after), 2, after)
	assert.Equal(t, call{after[0].At, http.MethodGet, "/my/ships/" + runShip}, after[0])
	gets := 0
	for _, c := range after {
		if c.Path == "/my/ships/"+runShip {
			gets++
		}
	}
	assert.Equal(t, 1, gets)
	assert.Equal(t, "/my/ships/"+runShip+"/extract", after[1].Path)
}

func TestPausedRunnerParks(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	require.NoError(t, e.d.Control.SetPaused(e.ctx, true))
	e.start()
	assert.Equal(t, "Stilled.", e.status().Detail)
	e.advance(10 * time.Minute)
	assert.Empty(t, e.posts())

	require.NoError(t, e.d.Control.SetPaused(e.ctx, false))
	e.kick(e.r.kickControl)
	assert.Len(t, e.postsTo("extract"), 1)
	assert.Equal(t, "Mining at "+C3+".", e.status().Detail)
}

func TestRepeatedFailureBacksOffThenSticks(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	e.warm()
	e.srv.SetNextStatus(http.StatusBadRequest, 10)
	e.start()
	var rests []string
	e.until(30*time.Minute, func() bool {
		if d := e.status().Detail; strings.HasPrefix(d, "Resting") && (len(rests) == 0 || rests[len(rests)-1] != d) {
			rests = append(rests, d)
		}
		return e.mode() == control.ModeManual
	})
	ex := e.postsTo("extract")
	require.Len(t, ex, 5)
	for i, gap := range []time.Duration{30, 60, 120, 240} {
		assert.GreaterOrEqual(t, ex[i+1].At.Sub(ex[i].At), gap*time.Second, "gap %d", i)
	}
	assert.Equal(t, []string{"Resting 30s.", "Resting 1m0s.", "Resting 2m0s.", "Resting 4m0s."}, rests)
	errs := e.chronicle("error")
	assert.Equal(t, 1, containing(errs, runShip+" is stuck and waits for your hand: Injected failure."), errs)
	assert.Equal(t, 1, containing(errs, runShip+" falters: Injected failure."), errs, "rate-limited")
	assert.Equal(t, []string{notify.KindShipStuck}, e.notes.kinds())
	assert.Equal(t, "In your hands.", e.status().Detail)

	e.advance(30 * time.Minute)
	assert.Len(t, e.posts(), 5, "no call after the ship is stuck")
}

func TestNetworkErrorsDoNotStick(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	e.failPOST.Store(8)
	e.start()
	e.until(60*time.Minute, func() bool {
		sh, ok := e.d.State.Ship(runShip)
		return ok && sh.Cargo.Current > 0
	})
	assert.Len(t, e.postsTo("extract"), 9)
	assert.Equal(t, control.ModeAuto, e.mode())
	assert.Empty(t, e.chronicle("error"))
	assert.Empty(t, e.notes.kinds())
}

func TestResumeMidTripWaitsThenSells(t *testing.T) {
	sh := minerShip(A1, 20)
	sh.Status, sh.Origin = "IN_TRANSIT", C3
	sh.Departure, sh.Arrival = t0.Add(-time.Minute), t0.Add(30*time.Second)
	sh.Items = []fakest.Item{{Symbol: "IRON_ORE", Units: 20}}
	e := newRenv(t, sh, control.RoleMiner)
	// Another ship at B2 lets its market be priced: B2 pays more than A1.
	other := fakest.Ship{Symbol: "EXISTING-9", Role: "SATELLITE", Status: "DOCKED", Waypoint: B2, Departure: t0, Arrival: t0}
	e.srv.PutShip("EXISTING", other)
	e.d.State.PutShip(fleet.Ship{Symbol: other.Symbol, Nav: fleet.Nav{System: sys, Waypoint: B2, Status: "DOCKED"}}, t0)
	b2, err := e.d.World.Market(e.ctx, B2)
	require.NoError(t, err)
	require.True(t, b2.Priced)
	data, err := json.Marshal(Move{Op: OpNavigate, Step: "to-market", Waypoint: A1, Detail: "Bound for " + A1 + "."})
	require.NoError(t, err)
	require.NoError(t, e.st.Q.PutShipRunner(e.ctx, db.PutShipRunnerParams{
		Symbol: runShip, Step: "to-market", Detail: "Bound for " + A1 + ".", Data: string(data), UpdatedAt: t0,
	}))
	e.mu.Lock()
	e.calls = nil
	e.mu.Unlock()

	e.start()
	assert.Empty(t, e.posts(), "waits out the trip")
	assert.Equal(t, "to-market", e.status().Step)
	e.until(10*time.Minute, func() bool { return len(e.postsTo("sell")) > 0 })
	var before []string
	for _, c := range e.posts() {
		if strings.HasSuffix(c.Path, "/sell") {
			break
		}
		before = append(before, c.Path)
	}
	p := "/my/ships/" + runShip
	assert.Equal(t, []string{p + "/dock"}, before, "docks and sells where it was bound")
	assert.Equal(t, 1, containing(e.chronicle("action"), " sold 20 IRON_ORE"))
	txs, err := e.d.World.Transactions(e.ctx, 10)
	require.NoError(t, err)
	require.Len(t, txs, 1)
	assert.Equal(t, A1, txs[0].Waypoint)
}

func TestStatusPersistedAndPublished(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	sub, stop := e.d.Bus.Subscribe(100)
	defer stop()
	e.start()
	e.until(5*time.Minute, func() bool { return len(e.postsTo("extract")) >= 3 })

	s := e.status()
	assert.Equal(t, "mine", s.Step)
	assert.Equal(t, "Mining at "+C3+".", s.Detail)
	assert.False(t, s.Updated.IsZero())
	all, err := e.d.Statuses.All(e.ctx)
	require.NoError(t, err)
	assert.Equal(t, s, all[runShip])

	var published []Status
	for len(sub) > 0 {
		ev := <-sub
		if ev.Type == EventRunner {
			published = append(published, ev.Payload.(Status))
		}
	}
	require.Len(t, published, 1, "published only when step or detail changes")
	assert.Equal(t, runShip, published[0].Ship)
	assert.Equal(t, "Mining at "+C3+".", published[0].Detail)

	_, err = e.d.Control.SetMode(e.ctx, runShip, control.ModeManual)
	require.NoError(t, err)
	e.kick(e.r.kickControl)
	var last Status
	for len(sub) > 0 {
		if ev := <-sub; ev.Type == EventRunner {
			last = ev.Payload.(Status)
		}
	}
	assert.Equal(t, "In your hands.", last.Detail)
	assert.Equal(t, "In your hands.", e.status().Detail)
}

func TestRunnerExitsWhenShipRemoved(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleNone)
	e.start()
	assert.Equal(t, "Unbound.", e.status().Detail)
	assert.Empty(t, e.posts())
	e.d.State.RemoveShip(runShip, t0.Add(time.Hour))
	e.r.kickWorld()
	select {
	case <-e.done:
	case <-time.After(10 * time.Second):
		t.Fatal("runner did not exit")
	}
}

// warm fills the world cache the runner reads, so injected failures meet
// the ship's own actions.
func (e *renv) warm() {
	e.t.Helper()
	_, err := e.d.World.Markets(e.ctx, sys)
	require.NoError(e.t, err)
}

func TestFailedSurveyExtractDropsSurvey(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	e.warm()
	raw := `[{"signature":"C3-SV1","symbol":"` + C3 + `","size":"LARGE","expiration":"` +
		t0.Add(time.Hour).Format(time.RFC3339) + `","deposits":[{"symbol":"IRON_ORE"}]}]`
	_, err := e.d.World.AddSurveys(e.ctx, json.RawMessage(raw), C3)
	require.NoError(t, err)
	e.srv.SetNextStatus(http.StatusBadRequest, 1)
	e.start()
	live, err := e.d.World.Surveys(e.ctx, C3)
	require.NoError(t, err)
	assert.Empty(t, live, "the refused survey is dropped")
	assert.Equal(t, "Resting 30s.", e.status().Detail)
	e.until(time.Minute, func() bool { return len(e.postsTo("extract")) > 0 })
	assert.Len(t, e.postsTo("extract/survey"), 1)
	assert.Len(t, e.postsTo("extract"), 1, "the next extract goes without the survey")
}

// R12: a successful market read between refusals is not a successful step,
// so a sell refused forever still backs off and goes stuck.
func TestRefusalsWithMarketReadsBetweenStillStick(t *testing.T) {
	sh := fakest.Ship{Status: "DOCKED", Waypoint: A1, FuelCurrent: 400, FuelMax: 400, CargoMax: 40,
		Items: []fakest.Item{{Symbol: "IRON_ORE", Units: 40}}, Mounts: []string{"MOUNT_MINING_LASER_I"}}
	e := newRenv(t, sh, control.RoleMiner)
	e.warm()
	e.refusePOST.Store(true)
	e.start()
	e.until(time.Hour, func() bool { return e.mode() == control.ModeManual })

	sells := e.postsTo("sell")
	require.Len(t, sells, stuckAfter)
	for i, gap := range []time.Duration{30, 60, 120, 240} {
		assert.GreaterOrEqual(t, sells[i+1].At.Sub(sells[i].At), gap*time.Second, "gap %d", i)
	}
	reads := 0
	for _, c := range e.allCalls() {
		if c.Method == http.MethodGet && strings.HasSuffix(c.Path, "/"+A1+"/market") &&
			c.At.After(sells[0].At) && c.At.Before(sells[len(sells)-1].At) {
			reads++
		}
	}
	assert.Positive(t, reads, "the market was read again between refusals")
	assert.Equal(t, 1, containing(e.chronicle("error"), runShip+" is stuck and waits for your hand: Refused for the test."))
	e.advance(30 * time.Minute)
	assert.Len(t, e.postsTo("sell"), stuckAfter, "no call after the ship is stuck")
}

// yieldOnRefresh turns the ship manual while the runner's refresh GET is
// in flight, once, so the action after it yields to JP.
func (e *renv) yieldOnRefresh() {
	var once sync.Once
	f := func(e *renv, r *http.Request) {
		if r.URL.Path != "/my/ships/"+runShip {
			return
		}
		once.Do(func() {
			_, err := e.d.Control.SetMode(e.ctx, runShip, control.ModeManual)
			assert.NoError(e.t, err)
		})
	}
	e.onGet.Store(&f)
}

// A yield followed by a park must not leave the yield behind: back in
// auto, the ship acts at once, with no world kick.
func TestYieldThenManualThenAutoActsPromptly(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	_, err := e.d.Control.SetMode(e.ctx, runShip, control.ModeManual)
	require.NoError(t, err)
	e.start()
	require.Equal(t, detailManual, e.status().Detail)

	e.yieldOnRefresh()
	_, err = e.d.Control.SetMode(e.ctx, runShip, control.ModeAuto)
	require.NoError(t, err)
	e.kick(e.r.kickControl)
	require.Empty(t, e.posts(), "the extract yielded")
	require.Equal(t, control.ModeManual, e.mode())
	require.Equal(t, detailManual, e.status().Detail)

	_, err = e.d.Control.SetMode(e.ctx, runShip, control.ModeAuto)
	require.NoError(t, err)
	e.kick(e.r.kickControl)
	assert.Len(t, e.postsTo("extract"), 1, "acts at once after Resume Auto")
}

// R2: a yield whose next check passes waits like OpIdle, for a world kick
// or the recheck, and does not retry at once.
func TestYieldWhoseCheckPassesIdles(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	e.r = newRunner(e.d, runShip)
	e.r.yielded = true
	e.done = make(chan struct{})
	ctx, cancel := context.WithCancel(e.ctx)
	go func() { defer close(e.done); e.r.run(ctx) }()
	t.Cleanup(func() { cancel(); <-e.done })
	e.settle()

	assert.Empty(t, e.posts())
	p := &e.r.probe
	p.mu.Lock()
	until, world := p.until, p.world
	p.mu.Unlock()
	assert.Equal(t, t0.Add(recheck), until)
	assert.True(t, world, "a world kick ends the wait")
	e.kick(e.r.kickWorld)
	assert.Len(t, e.postsTo("extract"), 1)
}

// failManualSave makes saving a manual mode fail, as a full disk would,
// until the returned func is called.
func (e *renv) failManualSave() func() {
	e.t.Helper()
	_, err := e.st.DB.ExecContext(e.ctx, `CREATE TRIGGER no_manual BEFORE UPDATE ON ship_control
		WHEN NEW.mode = 'manual' BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	require.NoError(e.t, err)
	return func() {
		_, err := e.st.DB.ExecContext(e.ctx, `DROP TRIGGER no_manual`)
		require.NoError(e.t, err)
	}
}

// A stuck ship whose manual mode cannot be saved is not reported stuck: it
// rests the longest backoff and tries stuck again on the next refusal.
func TestStuckWithFailedSaveRestsAndRetries(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	e.warm()
	heal := e.failManualSave()
	e.refusePOST.Store(true)
	e.start()
	e.until(30*time.Minute, func() bool { return len(e.postsTo("extract")) == stuckAfter })

	assert.Equal(t, control.ModeAuto, e.mode())
	assert.Zero(t, containing(e.chronicle("error"), " is stuck "), "no false stuck entry")
	assert.Empty(t, e.notes.kinds(), "no false stuck notice")
	assert.Equal(t, "Resting 10m0s.", e.status().Detail)

	heal()
	e.until(30*time.Minute, func() bool { return e.mode() == control.ModeManual })
	ex := e.postsTo("extract")
	require.Len(t, ex, stuckAfter+1, "the next refusal goes stuck again")
	assert.GreaterOrEqual(t, ex[stuckAfter].At.Sub(ex[stuckAfter-1].At), backoffMax)
	assert.Equal(t, 1, containing(e.chronicle("error"), runShip+" is stuck and waits for your hand: Refused for the test."))
	assert.Equal(t, []string{notify.KindShipStuck}, e.notes.kinds())
}

// A lost answer leaves the ship's cache stale, so the runner reads the ship
// once after the rest before it plans again.
func TestNetworkErrorRefreshesShip(t *testing.T) {
	e := newRenv(t, minerShip(C3, 40), control.RoleMiner)
	e.warm()
	e.dropPOST.Store(1)
	e.start()
	e.until(10*time.Minute, func() bool { return len(e.postsTo("extract")) == 2 })
	ex := e.postsTo("extract")
	gets := 0
	for _, c := range e.allCalls() {
		if c.Method == http.MethodGet && c.Path == "/my/ships/"+runShip && c.At.After(ex[0].At) && !c.At.After(ex[1].At) {
			gets++
		}
	}
	assert.Equal(t, 1, gets, "one ship read between the lost answer and the next extract")
	assert.GreaterOrEqual(t, ex[1].At.Sub(ex[0].At), 70*time.Second, "waits out the cooldown it learned")
	assert.Empty(t, e.chronicle("error"))
}
