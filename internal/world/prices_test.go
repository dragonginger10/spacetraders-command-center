package world_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// marketEvents drains ch and returns the payloads of every EventMarket.
func marketEvents(ch <-chan bus.Event) []any {
	var out []any
	for {
		select {
		case ev := <-ch:
			if ev.Type == world.EventMarket {
				out = append(out, ev.Payload)
			}
		default:
			return out
		}
	}
}

func (e *env) priceRows(t *testing.T, waypoint string) map[string][2]int64 {
	t.Helper()
	rows, err := e.st.DB.Query(`SELECT good, purchase, sell FROM market_prices WHERE waypoint = ?`, waypoint)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	out := map[string][2]int64{}
	for rows.Next() {
		var g string
		var p, s int64
		require.NoError(t, rows.Scan(&g, &p, &s))
		out[g] = [2]int64{p, s}
	}
	require.NoError(t, rows.Err())
	return out
}

func (e *env) countPrices(t *testing.T) int {
	t.Helper()
	var n int
	require.NoError(t, e.st.DB.QueryRow(`SELECT COUNT(*) FROM market_prices`).Scan(&n))
	return n
}

func TestPricedFetchRecordsHistory(t *testing.T) {
	e := newEnv(t)
	ch, unsub := e.bus.Subscribe(64)
	defer unsub()
	e.shipAt("X1-TEST-A1", "DOCKED")
	m, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)

	assert.Equal(t, map[string][2]int64{
		"FUEL": {70, 68}, "IRON_ORE": {80, 40}, "IRON": {240, 120}, "MOUNT_MINING_LASER_I": {9000, 4500},
		"FAB_MATS": {500, 250}, "ADVANCED_CIRCUITRY": {2000, 1000},
	}, e.priceRows(t, "X1-TEST-A1"))
	assert.Equal(t, t0, m.PricedAt)
	assert.Equal(t, []any{"X1-TEST-A1"}, marketEvents(ch))
}

func TestUnpricedFetchKeepsPricedAt(t *testing.T) {
	e := newEnv(t)
	e.shipAt("X1-TEST-A1", "DOCKED")
	_, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	ch, unsub := e.bus.Subscribe(64)
	defer unsub()

	// The fake no longer shows prices but the state still says the ship is
	// here, so the copy is fetched again, unpriced.
	e.srv.PutShip("EXISTING", fakeShipAt("X1-TEST-B2"))
	e.clk.Advance(2 * time.Minute)
	m, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 2, e.count("/waypoints/X1-TEST-A1/market"))
	assert.Equal(t, t0, m.PricedAt)
	assert.Equal(t, t0.Add(2*time.Minute), m.FetchedAt)
	assert.Equal(t, 6, e.countPrices(t))
	assert.Empty(t, marketEvents(ch))
}

func TestMarketFresh(t *testing.T) {
	now := t0
	cases := []struct {
		name     string
		pricedAt time.Time
		want     bool
	}{
		{"never priced", time.Time{}, false},
		{"14m59s old", now.Add(-14*time.Minute - 59*time.Second), true},
		{"15m old", now.Add(-15 * time.Minute), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := world.Market{PricedAt: c.pricedAt}
			assert.Equal(t, c.want, m.Fresh(now, 15*time.Minute))
			age, ok := m.Age(now)
			assert.Equal(t, !c.pricedAt.IsZero(), ok)
			if ok {
				assert.Equal(t, now.Sub(c.pricedAt), age)
			}
		})
	}
}

func TestPricesKeptUntilReset(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.st.Q.InsertMarketPrice(e.ctx, db.InsertMarketPriceParams{
		Waypoint: "X1-TEST-B2", Good: "FUEL", At: t0.Add(-30 * 24 * time.Hour).UTC(), Purchase: 1, Sell: 1,
		Supply: "MODERATE", Activity: "WEAK", Volume: 1,
	}))

	e.shipAt("X1-TEST-A1", "DOCKED")
	_, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 1+6, e.countPrices(t), "the 30-day-old row is still there")
}

func TestCachedShipyardsNeverFetches(t *testing.T) {
	e := newEnv(t)
	_, err := e.w.Waypoints(e.ctx, "X1-TEST")
	require.NoError(t, err)
	require.NoError(t, e.w.PutWaypoint(e.ctx, world.Waypoint{
		Symbol: "X1-TEST-Z9", System: "X1-TEST", Type: "ORBITAL_STATION", Traits: []string{"SHIPYARD"}, Charted: true,
	}))
	_, err = e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	before := len(e.srv.Calls())

	got, err := e.w.CachedShipyards(e.ctx, "X1-TEST")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "X1-TEST-A1", got[0].Waypoint)
	assert.Len(t, e.srv.Calls(), before)
}

func TestShipyardPriced(t *testing.T) {
	e := newEnv(t)
	y, err := e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.False(t, y.Priced)
	e.shipAt("X1-TEST-A1", "DOCKED")
	e.clk.Advance(61 * time.Second)
	y, err = e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.True(t, y.Priced)
}

func (e *env) countRows(t *testing.T, table string) int {
	t.Helper()
	var n int
	require.NoError(t, e.st.DB.QueryRow(`SELECT COUNT(*) FROM `+table).Scan(&n))
	return n
}

func TestShipyardRecordsPricesAndSpecs(t *testing.T) {
	e := newEnv(t)

	// No ship at the yard: the fetch is unpriced and records neither prices
	// nor specs.
	_, err := e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Zero(t, e.countRows(t, "shipyard_prices"))
	assert.Zero(t, e.countRows(t, "ship_specs"))
	specs, err := e.w.ShipSpecs(e.ctx)
	require.NoError(t, err)
	assert.Empty(t, specs)
	prices, err := e.w.ShipPrices(e.ctx, "SHIP_PROBE")
	require.NoError(t, err)
	assert.Empty(t, prices)

	// A ship arrives and the yard is fetched again priced: one price row per
	// offer and one spec per type.
	e.shipAt("X1-TEST-A1", "DOCKED")
	e.clk.Advance(61 * time.Second)
	y, err := e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	require.True(t, y.Priced)
	assert.Equal(t, len(y.Offers), e.countRows(t, "shipyard_prices"))
	assert.Equal(t, len(y.Offers), e.countRows(t, "ship_specs"))

	specs, err = e.w.ShipSpecs(e.ctx)
	require.NoError(t, err)
	require.Len(t, specs, len(y.Offers))
	for _, o := range y.Offers {
		assert.Contains(t, specs, o.Type)
	}
	assert.Equal(t, 60, specs["SHIP_LIGHT_HAULER"].Cargo())
	assert.Zero(t, specs["SHIP_PROBE"].Cargo())
	assert.Equal(t, "FRAME_LIGHT_FREIGHTER", specs["SHIP_LIGHT_HAULER"].Frame.Symbol)
	require.Len(t, specs["SHIP_MINING_DRONE"].Mounts, 1)
	assert.Equal(t, "MOUNT_MINING_LASER_I", specs["SHIP_MINING_DRONE"].Mounts[0].Symbol)

	prices, err = e.w.ShipPrices(e.ctx, "SHIP_PROBE")
	require.NoError(t, err)
	require.Len(t, prices, 1)
	assert.Equal(t, world.ShipPrice{
		Waypoint: "X1-TEST-A1", Type: "SHIP_PROBE", Price: 20000,
		Supply: "MODERATE", Activity: "GROWING", At: t0.Add(61 * time.Second),
	}, prices[0])

	// An unpriced refresh later adds no rows.
	e.srv.PutShip("EXISTING", fakeShipAt("X1-TEST-B2"))
	e.clk.Advance(2 * time.Minute)
	_, err = e.w.Shipyard(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.Equal(t, 3, e.count("/waypoints/X1-TEST-A1/shipyard"))
	assert.Equal(t, len(y.Offers), e.countRows(t, "shipyard_prices"))
	assert.Equal(t, len(y.Offers), e.countRows(t, "ship_specs"))
}

func TestSystemOf(t *testing.T) {
	assert.Equal(t, "X1-TEST", world.SystemOf("X1-TEST-A1"))
}

// fakeShipAt is the fixture ship docked at waypoint, in the fake only.
func fakeShipAt(waypoint string) fakest.Ship {
	return fakest.Ship{Symbol: "EXISTING-1", Role: "COMMAND", Status: "DOCKED", Waypoint: waypoint, Departure: t0, Arrival: t0}
}

func TestShipPresentOnceTripEnds(t *testing.T) {
	e := newEnv(t)
	e.srv.PutShip("EXISTING", fakest.Ship{Symbol: "EXISTING-1", Role: "COMMAND", Status: "IN_TRANSIT",
		Waypoint: "X1-TEST-A1", Origin: "X1-TEST-D4", Departure: t0, Arrival: t0.Add(time.Minute)})
	e.state.PutShip(fleet.Ship{
		Symbol: "EXISTING-1",
		Nav: fleet.Nav{System: "X1-TEST", Waypoint: "X1-TEST-D4", Destination: "X1-TEST-A1",
			Status: "IN_TRANSIT", Arrival: t0.Add(time.Minute)},
	}, time.Now())
	m, err := e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.False(t, m.Priced, "still under way: not present")

	e.clk.Advance(2 * time.Minute)
	m, err = e.w.Market(e.ctx, "X1-TEST-A1")
	require.NoError(t, err)
	assert.True(t, m.Priced, "the trip has ended: present at the destination")
}
