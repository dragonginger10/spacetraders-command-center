package world_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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
	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

var t0 = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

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

type env struct {
	srv   *fakest.Server
	st    *store.Store
	bus   *bus.Bus
	clk   *clock.Fake
	state *fleet.State
	w     *world.World
	ctx   context.Context
}

func newEnv(t *testing.T) *env { t.Helper(); return newEnvWrapped(t, nil) }

// newEnvWrapped is newEnv with the fake served behind wrap, if given.
func newEnvWrapped(t *testing.T, wrap func(http.Handler) http.Handler) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	clk := clock.NewFake(t0)
	srv := fakest.New(t)
	srv.Now = clk.Now

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	disp := dispatch.New(dispatch.Options{
		HTTP: http.DefaultClient, Tokens: agentToken(srv.ExistingAgentToken), Clock: instant{},
		Rate: 100, Burst: 100, Logger: log,
	})
	done := make(chan struct{})
	go func() { defer close(done); disp.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	url := srv.URL()
	if wrap != nil {
		front := httptest.NewServer(wrap(srv.Handler()))
		t.Cleanup(front.Close)
		url = front.URL
	}
	client, err := stapi.NewClientWithResponses(url, stapi.WithHTTPClient(disp))
	require.NoError(t, err)

	// Park the fixture ship away from the markets under test.
	srv.PutShip("EXISTING", fakest.Ship{
		Symbol: "EXISTING-1", Role: "COMMAND", Status: "DOCKED", Waypoint: "X1-TEST-D4",
		Departure: t0, Arrival: t0,
	})

	b := bus.New(log)
	state := fleet.NewState(b)
	w := world.New(world.Options{Client: client, Store: st, State: state, Clock: clk, Logger: log, Bus: b})
	return &env{srv: srv, st: st, bus: b, clk: clk, state: state, w: w,
		ctx: dispatch.WithPriority(ctx, dispatch.Manual)}
}

// shipAt puts our one ship at a waypoint, in the given status, in the state
// and in the fake (the fake shows prices only when a ship is there).
func (e *env) shipAt(waypoint, status string) {
	e.srv.PutShip("EXISTING", fakest.Ship{
		Symbol: "EXISTING-1", Role: "COMMAND", Status: status, Waypoint: waypoint,
		Departure: t0, Arrival: t0,
	})
	e.state.PutShip(fleet.Ship{
		Symbol: "EXISTING-1",
		Nav:    fleet.Nav{System: "X1-TEST", Waypoint: waypoint, Status: status},
	}, time.Now())
}

// count counts GETs whose path ends with suffix.
func (e *env) count(suffix string) int {
	n := 0
	for _, c := range e.srv.Calls() {
		if c.Method == http.MethodGet && strings.HasSuffix(c.Path, suffix) {
			n++
		}
	}
	return n
}

func TestWaypointsFetchedOnce(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 25; i++ {
		e.srv.PutWaypoint(fakest.Waypoint{Symbol: fmt.Sprintf("X1-TEST-Z%02d", i), Type: "ASTEROID", X: i, Y: -i})
	}
	got, err := e.w.Waypoints(e.ctx, "X1-TEST")
	require.NoError(t, err)
	assert.Len(t, got, 33)
	assert.Equal(t, 2, e.count("/systems/X1-TEST/waypoints"))
	for i := 1; i < len(got); i++ {
		assert.Less(t, got[i-1].Symbol, got[i].Symbol)
	}

	again, err := e.w.Waypoints(e.ctx, "X1-TEST")
	require.NoError(t, err)
	assert.Len(t, again, 33)
	assert.Equal(t, 2, e.count("/systems/X1-TEST/waypoints"), "second call is served from SQLite")

	a1, ok, err := e.w.Waypoint(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "PLANET", a1.Type)
	assert.True(t, a1.Has("SHIPYARD"))
	assert.False(t, a1.Has("NOPE"))
	assert.True(t, a1.Charted)
	c3, _, _ := e.w.Waypoint(e.ctx, "X1-TEST-C3")
	assert.Equal(t, -20, c3.X)
	assert.Equal(t, 15, c3.Y)
	_, ok, err = e.w.Waypoint(e.ctx, "X1-TEST-NOPE")
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Equal(t, 2, e.count("/systems/X1-TEST/waypoints"))
}

func TestPutWaypoint(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.w.PutWaypoint(e.ctx, world.Waypoint{
		Symbol: "X1-QQ-A1", System: "X1-QQ", Type: "PLANET", X: 3, Y: 4, Traits: []string{"MARKETPLACE"}, Charted: true,
	}))
	wp, ok, err := e.w.Waypoint(e.ctx, "X1-QQ-A1")
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, wp.Has("MARKETPLACE"))
	assert.Empty(t, e.srv.Calls())
}

func TestMarketPricesNeedShip(t *testing.T) {
	e := newEnv(t)
	m, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.False(t, m.Priced)
	require.Len(t, m.Goods, 6)
	for _, g := range m.Goods {
		assert.False(t, g.Priced, g.Symbol)
		assert.NotEmpty(t, g.Kind)
	}

	e.shipAt("X1-TEST-A1", "DOCKED")
	e.clk.Advance(61 * time.Second)
	m, err = e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.True(t, m.Priced)
	byGood := map[string]world.Good{}
	for _, g := range m.Goods {
		byGood[g.Symbol] = g
	}
	fuel := byGood["FUEL"]
	assert.Equal(t, "EXCHANGE", fuel.Kind)
	assert.EqualValues(t, 70, fuel.Purchase)
	assert.EqualValues(t, 68, fuel.Sell)
	assert.Equal(t, "MODERATE", fuel.Supply)
	assert.True(t, fuel.Priced)
	assert.EqualValues(t, 40, byGood["IRON_ORE"].Sell)
	assert.EqualValues(t, 9000, byGood["MOUNT_MINING_LASER_I"].Purchase)
	assert.Equal(t, t0.Add(61*time.Second), m.FetchedAt)
}

func TestMarketCachedWithinTTL(t *testing.T) {
	e := newEnv(t)
	e.shipAt("X1-TEST-A1", "IN_ORBIT")
	for i := 0; i < 10; i++ {
		_, err := e.w.Market(e.ctx, "X1-TEST-A1")
		require.NoError(t, err)
	}
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-A1/market"))
	e.clk.Advance(30 * time.Second)
	_, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-A1/market"))
	e.clk.Advance(31 * time.Second)
	_, err = e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 2, e.count("/waypoints/X1-TEST-A1/market"))
}

func TestMarketNoShipServesCache(t *testing.T) {
	e := newEnv(t)
	e.shipAt("X1-TEST-A1", "DOCKED")
	first, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	require.True(t, first.Priced)

	// The ship leaves: the old copy is served, prices intact, no new call.
	e.shipAt("X1-TEST-B2", "DOCKED")
	e.clk.Advance(time.Hour)
	again, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-A1/market"))
	assert.Equal(t, first, again)

	// A ship in transit does not count as present.
	e.shipAt("X1-TEST-A1", "IN_TRANSIT")
	_, err = e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-A1/market"))
}

func TestMarketKeepsPricesOnUnpricedResponse(t *testing.T) {
	e := newEnv(t)
	e.shipAt("X1-TEST-A1", "DOCKED")
	_, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)

	// The state still says the ship is here but the fake no longer shows
	// prices: the goods list refreshes, the earlier prices stay.
	e.srv.PutShip("EXISTING", fakest.Ship{
		Symbol: "EXISTING-1", Role: "COMMAND", Status: "DOCKED", Waypoint: "X1-TEST-B2",
		Departure: t0, Arrival: t0,
	})
	e.clk.Advance(2 * time.Minute)
	m, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 2, e.count("/waypoints/X1-TEST-A1/market"))
	assert.True(t, m.Priced)
	for _, g := range m.Goods {
		if g.Symbol == "FUEL" {
			assert.EqualValues(t, 70, g.Purchase)
		}
	}
	assert.Equal(t, t0.Add(2*time.Minute), m.FetchedAt)
}

func TestShipyardOffers(t *testing.T) {
	e := newEnv(t)
	y, err := e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	require.Len(t, y.Offers, 3)
	for _, o := range y.Offers {
		assert.False(t, o.Priced)
	}

	e.shipAt("X1-TEST-A1", "DOCKED")
	e.clk.Advance(61 * time.Second)
	y, err = e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	require.Len(t, y.Offers, 3)
	prices := map[string]int64{}
	for _, o := range y.Offers {
		assert.True(t, o.Priced)
		prices[o.Type] = o.Price
	}
	assert.Equal(t, map[string]int64{
		"SHIP_MINING_DRONE": 50000, "SHIP_PROBE": 20000, "SHIP_LIGHT_HAULER": 100000,
	}, prices)
	for i := 1; i < len(y.Offers); i++ {
		assert.Less(t, y.Offers[i-1].Type, y.Offers[i].Type)
	}
	assert.Equal(t, 2, e.count("/waypoints/X1-TEST-A1/shipyard"))
	_, err = e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 2, e.count("/waypoints/X1-TEST-A1/shipyard"))
}

func TestJumpGateOnce(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 3; i++ {
		conns, err := e.w.JumpGate(e.ctx, "X1-TEST-E5")
		require.NoError(t, err)
		assert.Equal(t, []string{"X1-OTHER-G1"}, conns)
	}
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-E5/jump-gate"))
}

func TestWaypointsDecodeConstructionFlag(t *testing.T) {
	e := newEnv(t)
	wps, err := e.w.Waypoints(e.ctx, "X1-TEST")
	require.NoError(t, err)
	flags := map[string]bool{}
	for _, wp := range wps {
		flags[wp.Symbol] = wp.IsUnderConstruction
	}
	assert.True(t, flags["X1-TEST-E5"])
	assert.False(t, flags["X1-TEST-A1"])
}

func TestConstructionFetchedAndCached(t *testing.T) {
	e := newEnv(t)
	c, err := e.w.Construction(e.ctx, "X1-TEST-E5")
	require.NoError(t, err)
	assert.Equal(t, "X1-TEST-E5", c.Waypoint)
	assert.False(t, c.IsComplete)
	assert.Equal(t, []world.Material{
		{Symbol: "FAB_MATS", Required: 40},
		{Symbol: "ADVANCED_CIRCUITRY", Required: 10},
		{Symbol: "QUANTUM_STABILIZERS", Required: 1, Fulfilled: 1},
	}, c.Materials)
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-E5/construction"))

	for i := 0; i < 3; i++ {
		_, err := e.w.Construction(e.ctx, "X1-TEST-E5")
		require.NoError(t, err)
	}
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-E5/construction"), "served from memory")
	e.clk.Advance(30 * time.Second)
	_, err = e.w.Construction(e.ctx, "X1-TEST-E5")
	require.NoError(t, err)
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-E5/construction"), "still within 60 s")
	e.clk.Advance(31 * time.Second)
	_, err = e.w.Construction(e.ctx, "X1-TEST-E5")
	require.NoError(t, err)
	assert.Equal(t, 2, e.count("/waypoints/X1-TEST-E5/construction"), "fetched again after 60 s")
}

func TestConstructionCompleteClearsWaypointFlag(t *testing.T) {
	wrap := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/waypoints/X1-TEST-E5/construction") {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{"symbol":"X1-TEST-E5","materials":[{"tradeSymbol":"FAB_MATS","required":40,"fulfilled":40}],"isComplete":true}}`))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	e := newEnvWrapped(t, wrap)
	wp, ok, err := e.w.Waypoint(e.ctx, "X1-TEST-E5")
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, wp.IsUnderConstruction)

	c, err := e.w.Construction(e.ctx, "X1-TEST-E5")
	require.NoError(t, err)
	assert.True(t, c.IsComplete)
	wp, ok, err = e.w.Waypoint(e.ctx, "X1-TEST-E5")
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, wp.IsUnderConstruction, "completion clears the stored flag")
}

func survey(sig, size string, expires time.Time) map[string]any {
	return map[string]any{
		"signature": sig, "symbol": "X1-TEST-C3", "size": size,
		"deposits":   []any{map[string]any{"symbol": "IRON_ORE"}, map[string]any{"symbol": "COPPER_ORE"}},
		"expiration": expires.UTC().Format("2006-01-02T15:04:05.000Z"),
	}
}

func TestSurveysExpireAndDrop(t *testing.T) {
	e := newEnv(t)
	raw, err := json.Marshal([]any{
		survey("s-small", "SMALL", t0.Add(10*time.Minute)),
		survey("s-large", "LARGE", t0.Add(20*time.Minute)),
		survey("s-mod", "MODERATE", t0.Add(5*time.Minute)),
	})
	require.NoError(t, err)
	added, err := e.w.AddSurveys(e.ctx, raw, "X1-TEST-C3")
	require.NoError(t, err)
	require.Len(t, added, 3)

	got, err := e.w.Surveys(e.ctx, "X1-TEST-C3")
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, []string{"s-large", "s-mod", "s-small"},
		[]string{got[0].Signature, got[1].Signature, got[2].Signature})
	assert.Equal(t, []string{"IRON_ORE", "COPPER_ORE"}, got[0].Deposits)
	assert.Equal(t, "LARGE", got[0].Size)
	assert.Equal(t, t0.Add(20*time.Minute), got[0].Expires)
	assert.JSONEq(t, `{"signature":"s-large","symbol":"X1-TEST-C3","size":"LARGE","deposits":[{"symbol":"IRON_ORE"},{"symbol":"COPPER_ORE"}],"expiration":"2026-12-18T12:20:00.000Z"}`, string(got[0].Raw))

	e.clk.Advance(6 * time.Minute)
	got, err = e.w.Surveys(e.ctx, "X1-TEST-C3")
	require.NoError(t, err)
	assert.Len(t, got, 2, "the 5 minute survey has expired")

	require.NoError(t, e.w.DropSurvey(e.ctx, "s-large"))
	got, err = e.w.Surveys(e.ctx, "X1-TEST-C3")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "s-small", got[0].Signature)

	other, err := e.w.Surveys(e.ctx, "X1-TEST-D4")
	require.NoError(t, err)
	assert.Empty(t, other)
}

func TestRecordTransaction(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.w.RecordTransaction(e.ctx, fleet.Transaction{
		Waypoint: "X1-TEST-A1", Ship: "EXISTING-1", Good: "FUEL", Type: "PURCHASE",
		Units: 10, PricePerUnit: 70, Total: 700, At: t0.Add(1500 * time.Millisecond),
	}))
	require.NoError(t, e.w.RecordTransaction(e.ctx, fleet.Transaction{
		Waypoint: "X1-TEST-B2", Ship: "EXISTING-1", Good: "IRON_ORE", Type: "SELL",
		Units: 5, PricePerUnit: 45, Total: 225,
	}))
	got, err := e.w.Transactions(e.ctx, 10)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "IRON_ORE", got[0].Good, "newest first")
	assert.Equal(t, t0, got[0].At, "a zero At falls back to the clock")
	assert.Equal(t, fleet.Transaction{
		Waypoint: "X1-TEST-A1", Ship: "EXISTING-1", Good: "FUEL", Type: "PURCHASE",
		Units: 10, PricePerUnit: 70, Total: 700, At: t0.Add(time.Second),
	}, got[1])
}

func TestTravelEstimates(t *testing.T) {
	for _, c := range []struct {
		d    float64
		spd  int
		mode string
		secs int
		fuel int
	}{
		{50, 30, "CRUISE", 57, 50},
		{50, 30, "DRIFT", 432, 1},
		{50, 30, "BURN", 36, 100},
		{50, 30, "STEALTH", 65, 50},
		{0, 30, "CRUISE", 16, 1},
	} {
		d, fuel := world.Travel(c.d, c.spd, c.mode)
		assert.Equal(t, time.Duration(c.secs)*time.Second, d, "%v %s", c.d, c.mode)
		assert.Equal(t, c.fuel, fuel, "%v %s", c.d, c.mode)
	}
}

func TestTravelZeroSpeed(t *testing.T) {
	d0, f0 := world.Travel(10, 0, "CRUISE")
	d1, f1 := world.Travel(10, 1, "CRUISE")
	d2, _ := world.Travel(10, -5, "CRUISE")
	assert.Equal(t, d1, d0)
	assert.Equal(t, f1, f0)
	assert.Equal(t, d1, d2)
	assert.Equal(t, 265*time.Second, d0)
}

func TestDistance(t *testing.T) {
	assert.InDelta(t, 50, world.Distance(world.Waypoint{X: 0, Y: 0}, world.Waypoint{X: 30, Y: 40}), 1e-9)
}

func TestMarketRefetchedWhenUnpricedAndShipArrives(t *testing.T) {
	e := newEnv(t)
	m, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	require.False(t, m.Priced)
	e.shipAt("X1-TEST-A1", "DOCKED")

	e.clk.Advance(3 * time.Second)
	m, err = e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.False(t, m.Priced)
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-A1/market"), "within 5 s: no fetch")

	e.clk.Advance(3 * time.Second)
	m, err = e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.True(t, m.Priced)
	assert.Equal(t, 2, e.count("/waypoints/X1-TEST-A1/market"))

	e.clk.Advance(30 * time.Second)
	_, err = e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 2, e.count("/waypoints/X1-TEST-A1/market"), "priced copy keeps the 60 s TTL")
}

func TestShipyardRefetchedWhenUnpricedAndShipArrives(t *testing.T) {
	e := newEnv(t)
	y, err := e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	require.False(t, y.Offers[0].Priced)
	e.shipAt("X1-TEST-A1", "DOCKED")

	e.clk.Advance(3 * time.Second)
	_, err = e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-A1/shipyard"), "within 5 s: no fetch")

	e.clk.Advance(3 * time.Second)
	y, err = e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.True(t, y.Offers[0].Priced)
	assert.Equal(t, 2, e.count("/waypoints/X1-TEST-A1/shipyard"))

	e.clk.Advance(30 * time.Second)
	_, err = e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 2, e.count("/waypoints/X1-TEST-A1/shipyard"))
}

func TestCachedMarketNeverFetches(t *testing.T) {
	e := newEnv(t)
	e.shipAt("X1-TEST-A1", "DOCKED")
	_, ok, err := e.w.CachedMarket(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.False(t, ok, "never fetched")
	assert.Zero(t, e.count("/market"))

	first, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	e.clk.Advance(time.Hour) // stale, ship present: Market would fetch
	got, ok, err := e.w.CachedMarket(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, first, got)
	assert.Equal(t, 1, e.count("/market"))
}

// TestCachedMarketDoesNotWaitForFetch: a live read of the cached market
// returns while another caller is in the middle of a slow fetch.
func TestCachedMarketDoesNotWaitForFetch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv := fakest.New(t)
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/waypoints") { // the system's waypoint list
			once.Do(func() { close(entered) })
			<-release
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(slow.Close)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	auth := func(_ context.Context, r *http.Request) error {
		r.Header.Set("Authorization", "Bearer "+srv.ExistingAgentToken)
		return nil
	}
	client, err := stapi.NewClientWithResponses(slow.URL, stapi.WithRequestEditorFn(auth))
	require.NoError(t, err)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := world.New(world.Options{Client: client, Store: st, State: fleet.NewState(bus.New(log)), Clock: clock.NewFake(t0), Logger: log})

	_, err = w.Market(ctx, "X1-TEST-A1")
	require.NoError(t, err)

	fetched := make(chan error, 1)
	go func() { _, err := w.Waypoints(ctx, "X1-TEST"); fetched <- err }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the waypoint fetch never started")
	}

	got := make(chan bool, 1)
	go func() { _, ok, _ := w.CachedMarket(ctx, "X1-TEST-A1"); got <- ok }()
	select {
	case ok := <-got:
		assert.True(t, ok)
	case <-time.After(2 * time.Second):
		t.Fatal("CachedMarket waited for the fetch")
	}
	close(release)
	require.NoError(t, <-fetched)
}

// holdA1 wraps the fake so the A1 market GET blocks until release is closed.
// entered is closed when the first such request arrives.
func holdA1(entered, release chan struct{}) func(http.Handler) http.Handler {
	var once sync.Once
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/waypoints/X1-TEST-A1/market") {
				once.Do(func() { close(entered) })
				<-release
			}
			next.ServeHTTP(w, r)
		})
	}
}

func TestFetchesForDifferentKeysRunConcurrently(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	e := newEnvWrapped(t, holdA1(entered, release))
	t.Cleanup(open)

	a1 := make(chan error, 1)
	go func() { _, err := e.w.Market(e.ctx, "X1-TEST-A1"); a1 <- err }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the A1 fetch never started")
	}

	b2 := make(chan error, 1)
	go func() { _, err := e.w.Market(e.ctx, "X1-TEST-B2"); b2 <- err }()
	select {
	case err := <-b2:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("B2 waited for the blocked A1 fetch")
	}
	assert.Empty(t, a1, "A1 returned while it should still be blocked")
	open()
	require.NoError(t, <-a1)
}

func TestSameKeySharesOneFetch(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	e := newEnvWrapped(t, holdA1(entered, release))
	t.Cleanup(open)
	e.shipAt("X1-TEST-A1", "DOCKED")

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := e.w.Market(e.ctx, "X1-TEST-A1"); errs <- err }()
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the fetch never started")
	}
	time.Sleep(100 * time.Millisecond) // let the second caller reach the lock
	open()
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, 1, e.count("/systems/X1-TEST/waypoints/X1-TEST-A1/market"))
}

func TestMarketsListsSystemMarkets(t *testing.T) {
	e := newEnv(t)
	e.shipAt("X1-TEST-A1", "DOCKED")
	got, err := e.w.Markets(e.ctx, "X1-TEST")
	require.NoError(t, err)
	require.Len(t, got, 4)
	assert.Equal(t, "X1-TEST-A1", got[0].Waypoint)
	assert.Equal(t, "X1-TEST-F6", got[2].Waypoint)
	assert.Equal(t, "X1-TEST-G7", got[3].Waypoint)
	assert.Equal(t, "X1-TEST-B2", got[1].Waypoint)
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-A1/market"))
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-B2/market"))

	e.clk.Advance(time.Hour) // stale with a ship present: Market would refetch A1
	again, err := e.w.Markets(e.ctx, "X1-TEST")
	require.NoError(t, err)
	assert.Equal(t, got, again)
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-A1/market"))
	assert.Equal(t, 1, e.count("/waypoints/X1-TEST-B2/market"))
}

func TestCachedShipyardNeverFetches(t *testing.T) {
	e := newEnv(t)
	e.shipAt("X1-TEST-A1", "DOCKED")
	_, ok, err := e.w.CachedShipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.False(t, ok, "never fetched")
	assert.Zero(t, e.count("/shipyard"))

	first, err := e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	e.clk.Advance(time.Hour)
	got, ok, err := e.w.CachedShipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, first, got)
	assert.Equal(t, 1, e.count("/shipyard"))
}
