package actions_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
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
	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

var t0 = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

const ship1 = "EXISTING-1"

// instant is the dispatcher's clock: every wait ends at once.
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

type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

// sent is one request as the dispatcher saw it.
type sent struct {
	Method, Path string
	Priority     dispatch.Priority
	Mode         string // ship1's mode when the request was sent
}

type env struct {
	srv   *fakest.Server
	clk   *clock.Fake
	state *fleet.State
	world *world.World
	ctl   *control.Control
	hist  *history.History
	svc   *actions.Service
	opts  actions.Options
	ctx   context.Context

	stopDispatch func()

	mu   sync.Mutex
	sent []sent
}

func newEnv(t *testing.T, ship fakest.Ship) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	clk := clock.NewFake(t0)
	srv := fakest.New(t)
	srv.Now = clk.Now
	ship.Symbol, ship.Role = ship1, "COMMAND"
	if ship.Departure.IsZero() {
		ship.Departure, ship.Arrival = t0, t0
	}
	srv.PutShip("EXISTING", ship)

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	disp := dispatch.New(dispatch.Options{
		HTTP: http.DefaultClient, Tokens: agentToken(srv.ExistingAgentToken), Clock: instant{},
		Rate: 100, Burst: 100, Logger: log,
	})
	dispCtx, stopDisp := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); disp.Run(dispCtx) }()
	t.Cleanup(func() { stopDisp(); <-done })

	b := bus.New(log)
	e := &env{srv: srv, clk: clk, ctx: ctx, stopDispatch: func() { stopDisp(); <-done }}
	e.state = fleet.NewState(b)
	e.hist = history.New(st, b, clk)
	e.ctl = control.New(st, b, e.hist)
	doer := doerFunc(func(r *http.Request) (*http.Response, error) {
		set, err := e.ctl.Get(context.Background(), ship1)
		if err != nil {
			return nil, err
		}
		e.mu.Lock()
		e.sent = append(e.sent, sent{r.Method, r.URL.Path, dispatch.PriorityFrom(r.Context()), set.Mode})
		e.mu.Unlock()
		return disp.Do(r)
	})
	client, err := stapi.NewClientWithResponses(srv.URL(), stapi.WithHTTPClient(doer))
	require.NoError(t, err)
	e.world = world.New(world.Options{Client: client, Store: st, State: e.state, Clock: clk, Logger: log})
	e.opts = actions.Options{
		Client: client, State: e.state, World: e.world, Control: e.ctl, History: e.hist,
		Clock: clk, Logger: log,
	}
	e.svc = actions.New(e.opts)
	e.load(t, client)
	return e
}

// load fills State from the fake, as the refresher would, then forgets the
// requests it took.
func (e *env) load(t *testing.T, c *stapi.ClientWithResponses) {
	t.Helper()
	ctx := dispatch.WithPriority(e.ctx, dispatch.Background)
	limit := 20
	ships, err := c.GetMyShips(ctx, &stapi.GetMyShipsParams{Limit: &limit})
	require.NoError(t, err)
	body, err := io.ReadAll(ships.Body)
	_ = ships.Body.Close()
	require.NoError(t, err)
	list, _, err := fleet.DecodeShipPage(body)
	require.NoError(t, err)
	e.state.SetShips(list, t0)

	ag, err := c.GetMyAgent(ctx)
	require.NoError(t, err)
	body, err = io.ReadAll(ag.Body)
	_ = ag.Body.Close()
	require.NoError(t, err)
	a, err := fleet.DecodeAgent(body)
	require.NoError(t, err)
	e.state.SetAgent(a, t0)

	e.mu.Lock()
	e.sent = nil
	e.mu.Unlock()
}

func (e *env) requests() []sent {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]sent(nil), e.sent...)
}

func (e *env) ship(t *testing.T) fleet.Ship {
	t.Helper()
	sh, ok := e.state.Ship(ship1)
	require.True(t, ok)
	return sh
}

func (e *env) mode(t *testing.T) string {
	t.Helper()
	s, err := e.ctl.Get(e.ctx, ship1)
	require.NoError(t, err)
	return s.Mode
}

func (e *env) entries(t *testing.T, kind string) []history.Entry {
	t.Helper()
	got, err := e.hist.Search(e.ctx, "", kind, "", 0, 100)
	require.NoError(t, err)
	return got
}

// actionError asserts err is an *actions.Error and returns its message.
func actionError(t *testing.T, err error) string {
	t.Helper()
	var ae *actions.Error
	require.True(t, errors.As(err, &ae), "want *actions.Error, got %v", err)
	return ae.Message
}

func TestActionTakesManualControl(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	require.Equal(t, control.ModeAuto, e.mode(t))

	_, err := e.svc.Orbit(e.ctx, ship1)
	require.NoError(t, err)

	assert.Equal(t, control.ModeManual, e.mode(t))
	reqs := e.requests()
	require.Len(t, reqs, 1)
	assert.Equal(t, control.ModeManual, reqs[0].Mode, "manual before the API call")
	ctl := e.entries(t, "control")
	require.Len(t, ctl, 1)
	assert.Equal(t, "EXISTING-1 taken in hand.", ctl[0].Message)
	assert.Equal(t, ship1, ctl[0].Ship)

	_, err = e.svc.Dock(e.ctx, ship1)
	require.NoError(t, err)
	assert.Len(t, e.entries(t, "control"), 1, "already manual: no second entry")
}

func TestFailedActionStillManual(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1", FuelCurrent: 400, FuelMax: 400})
	_, err := e.svc.Navigate(e.ctx, ship1, "X1-TEST-B2")
	require.Error(t, err)
	assert.Equal(t, control.ModeManual, e.mode(t))
	assert.Empty(t, e.entries(t, "action"))
}

func TestActionErrorShowsAPIMessage(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1", FuelCurrent: 400, FuelMax: 400})
	before := e.ship(t)
	_, err := e.svc.Navigate(e.ctx, ship1, "X1-TEST-B2")
	assert.Equal(t, "Ship is docked at X1-TEST-A1. Rise to orbit before navigating.", actionError(t, err))
	assert.Equal(t, before, e.ship(t), "state unchanged")

	e.srv.SetNextStatus(http.StatusBadRequest, 1) // "Injected failure."
	_, err = e.svc.Orbit(e.ctx, ship1)
	assert.Equal(t, "Injected failure.", actionError(t, err))
}

func TestActionErrorWithoutMessage(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	teapot := doerFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 418, Body: io.NopCloser(strings.NewReader("teapot")), Header: http.Header{}}, nil
	})
	client, err := stapi.NewClientWithResponses(e.srv.URL(), stapi.WithHTTPClient(teapot))
	require.NoError(t, err)
	o := e.opts
	o.Client = client
	_, err = actions.New(o).Orbit(e.ctx, ship1)
	assert.Equal(t, "SpaceTraders returned 418.", actionError(t, err))
}

func TestActionUsesManualPriority(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	ctx := dispatch.WithPriority(e.ctx, dispatch.Background)
	_, err := e.svc.Orbit(ctx, ship1)
	require.NoError(t, err)
	_, err = e.svc.Dock(e.ctx, ship1)
	require.NoError(t, err)
	reqs := e.requests()
	require.Len(t, reqs, 2)
	for _, r := range reqs {
		assert.Equal(t, dispatch.Manual, r.Priority, r.Path)
	}
}

func TestUnknownShip(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	_, err := e.svc.Dock(e.ctx, "NOPE-9")
	assert.Equal(t, "No such vessel answers.", actionError(t, err))
	assert.Empty(t, e.requests())
	s, err := e.ctl.Get(e.ctx, "NOPE-9")
	require.NoError(t, err)
	assert.Equal(t, control.ModeAuto, s.Mode)
	assert.Empty(t, e.entries(t, ""))
}

func TestStoppedDispatcherMessage(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	e.stopDispatch()
	_, err := e.svc.Orbit(e.ctx, ship1)
	assert.Equal(t, "The command center is shutting down.", actionError(t, err))
	assert.True(t, actions.IsStopped(err))
	assert.False(t, actions.IsNetwork(err))
}

func TestNetworkErrorMessage(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	e.srv.Close()
	_, err := e.svc.Orbit(e.ctx, ship1)
	assert.Equal(t, "SpaceTraders could not be reached. Try again in a moment.", actionError(t, err))
	assert.True(t, actions.IsNetwork(err))
	assert.False(t, actions.IsStopped(err))
	assert.False(t, actions.IsNetwork(errors.New("other")))
}

const msgUnread = "SpaceTraders accepted the order, but its answer could not be read. Reload before trying again."

// answering returns a Service whose API answers every request with status
// and body, logging to logs.
func (e *env) answering(t *testing.T, status int, body string, logs *strings.Builder) *actions.Service {
	t.Helper()
	fixed := doerFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	client, err := stapi.NewClientWithResponses(e.srv.URL(), stapi.WithHTTPClient(fixed))
	require.NoError(t, err)
	o := e.opts
	o.Client = client
	o.Logger = slog.New(slog.NewTextHandler(logs, nil))
	return actions.New(o)
}

func TestUnreadableAnswerSaysAccepted(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	before := e.ship(t)
	var logs strings.Builder
	_, err := e.answering(t, http.StatusOK, "{not json", &logs).Orbit(e.ctx, ship1)
	assert.Equal(t, msgUnread, actionError(t, err))
	assert.Equal(t, before, e.ship(t), "nothing decoded, nothing written")
	assert.Contains(t, logs.String(), "level=ERROR")
	assert.NotContains(t, logs.String(), e.srv.ExistingAgentToken)
}

func TestPurchaseShipWithoutShipAppliesAgent(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	var logs strings.Builder
	body := `{"data":{"agent":{"symbol":"EXISTING","headquarters":"X1-TEST-A1","credits":123456,"startingFaction":"COSMIC","shipCount":2}}}`
	_, err := e.answering(t, http.StatusCreated, body, &logs).PurchaseShip(e.ctx, "SHIP_PROBE", "X1-TEST-A1")
	assert.Equal(t, msgUnread, actionError(t, err))
	ag, ok := e.state.Agent()
	require.True(t, ok)
	assert.Equal(t, int64(123456), ag.Credits, "the decoded agent is applied")
	assert.Contains(t, logs.String(), "level=ERROR")
	assert.Empty(t, e.entries(t, "contract"))
}
