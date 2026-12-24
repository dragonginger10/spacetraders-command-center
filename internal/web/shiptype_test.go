package web

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

func TestShiptypeFullSpec(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-A1"))
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Headquarters: "X1-TEST-A1", Credits: 30000}, time.Now())
	require.Equal(t, http.StatusOK, e.do("GET", "/shipyards", nil, nil).Code)
	before := len(e.fake.Calls())

	w := e.do("GET", "/shipyards/SHIP_MINING_DRONE", nil, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Len(t, e.fake.Calls(), before, "cache reads only")
	body := w.Body.String()

	assert.Contains(t, body, `<body data-nav="shipyards">`)
	assert.Contains(t, body, `<a href="/shipyards" aria-current="page">The Shipyards</a>`)
	assert.Contains(t, body, `<a href="/shipyards">← Back to the Shipyards</a>`)
	assert.Contains(t, body, `<h1>Ship Mining Drone</h1>`)
	assert.Contains(t, body, "You own 0.")
	assert.Contains(t, body, `id="action-result"`)

	buys := forms(body, "/ships/BADGER-1/act/purchase-ship")
	require.NotEmpty(t, buys)
	for _, f := range buys {
		assert.Contains(t, f, `name="type" value="SHIP_MINING_DRONE"`)
		assert.Contains(t, f, `name="waypoint" value="X1-TEST-A1"`)
		assert.Contains(t, f, `hx-confirm="Buy SHIP_MINING_DRONE at X1-TEST-A1 for 50,000 credits?"`)
	}

	for _, want := range []string{
		`<h2>Flight</h2>`,
		`Speed</span><span>30</span>`,
		`Fuel</span><span>30</span>`,
		`Engine</span><span>Impulse Drive I</span>`,
		`<h2>Hold</h2>`,
		`Cargo</span><span>15</span>`,
		`Module slots</span><span>1 of 2 used</span>`,
		`Crew</span><span>1</span>`,
		`<h2>Frame</h2>`,
		`Frame</span><span>Drone</span>`,
		`Mount points</span><span>1 of 1 used</span>`,
		`Condition</span><span>100%</span>`,
		`<h2>Power</h2>`,
		`Reactor</span><span>Solar Reactor I</span>`,
		`Output</span><span>1</span>`,
		`Parts draw</span><span>0</span>`,
	} {
		assert.Contains(t, body, want)
	}

	assert.Contains(t, body, `<h2>Parts fitted</h2>`)
	assert.Contains(t, body, `<td>Mining Laser I</td><td>mount</td><td>strength 5 · IRON_ORE, COPPER_ORE</td>`)
	assert.Contains(t, body, `<td>Cargo Hold I</td><td>module</td><td>capacity 15</td>`)

	assert.Contains(t, body, `<h2>Same ship, every yard</h2>`)
	assert.Contains(t, body, `<span class="green">cheapest</span>`)
	assert.Contains(t, body, `<td>MODERATE</td>`)

	assert.Contains(t, body, `<h2>Against other ships</h2>`)
	assert.Contains(t, body, `<div class="annals__scroll">`)
	for _, want := range []string{
		`<th class="num">Ship Light Hauler</th>`,
		`<th class="num">Ship Probe</th>`,
		`<td>Best price</td><td class="num">100,000</td><td class="num">20,000</td>`,
		`<td>Cargo</td><td class="num">60</td><td class="num">0</td>`,
		`<td>Fuel</td><td class="num">70</td><td class="num">10</td>`,
		`<td>Speed</td><td class="num">25</td><td class="num">30</td>`,
		`<td>Mounting points</td><td class="num">2</td><td class="num">0</td>`,
		`<td>Credits per cargo unit</td><td class="num">1,666</td><td class="num">—</td>`,
	} {
		assert.Contains(t, body, want)
	}

	probe := e.do("GET", "/shipyards/SHIP_PROBE", nil, nil)
	require.Equal(t, http.StatusOK, probe.Code, probe.Body.String())
	assert.Contains(t, probe.Body.String(), "You own 1.")
	assert.Len(t, e.fake.Calls(), before, "cache reads only")
}

func TestShiptypeCheapestElsewhere(t *testing.T) {
	badger2 := docked("X1-TEST-B2")
	badger2.Symbol, badger2.Role = "BADGER-2", "SATELLITE"
	e := shipEnv(t, docked("X1-TEST-A1"), badger2)
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Headquarters: "X1-TEST-A1"}, time.Now())
	e.fake.PutWaypoint(fakest.Waypoint{
		Symbol: "X1-TEST-B2", Type: "MOON", X: 30, Y: 40,
		Traits: []string{"MARKETPLACE", "SHIPYARD"},
	})
	e.fake.PutShipyard("X1-TEST-B2", []fakest.ShipOffer{{Type: "SHIP_PROBE", Price: 10000}})
	require.Equal(t, http.StatusOK, e.do("GET", "/shipyards", nil, nil).Code)

	// Move the probe away so the cheaper yard has no ship of ours.
	badger2.Waypoint = "X1-TEST-C3"
	e.fake.PutShip("BADGER", badger2)
	e.loadFleet(t)
	before := len(e.fake.Calls())

	w := e.do("GET", "/shipyards/SHIP_PROBE", nil, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Len(t, e.fake.Calls(), before, "cache reads only")
	body := w.Body.String()

	assert.Contains(t, body, `<p class="muted">Cheapest right now: 10,000 at X1-TEST-B2, but no ship of yours is there.</p>`)
	buys := forms(body, "/ships/BADGER-1/act/purchase-ship")
	require.Len(t, buys, 2, "header and A1 row")
	for _, f := range buys {
		assert.Contains(t, f, `hx-confirm="Buy SHIP_PROBE at X1-TEST-A1 for 20,000 credits?"`)
	}
	assert.NotContains(t, body, "/ships/BADGER-2/act/purchase-ship")

	b2 := marketRowHTML(t, body, "yard-X1-TEST-B2")
	assert.Contains(t, b2, `<span class="green">cheapest</span>`)
	assert.Contains(t, b2, `10,000`)
	assert.Contains(t, b2, `<span class="muted">send a ship</span>`)
	assert.NotContains(t, b2, "act/purchase-ship")

	a1 := marketRowHTML(t, body, "yard-X1-TEST-A1")
	assert.Contains(t, a1, `&#43;10,000`)
	assert.Contains(t, a1, `20,000`)
	assert.Contains(t, a1, "/ships/BADGER-1/act/purchase-ship")
}

func TestShiptypeNoSpec(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-A1"))
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Headquarters: "X1-TEST-A1"}, time.Now())
	require.Equal(t, http.StatusOK, e.do("GET", "/shipyards", nil, nil).Code)
	require.NoError(t, e.st.Q.ClearShipSpecs(context.Background()))
	before := len(e.fake.Calls())

	w := e.do("GET", "/shipyards/SHIP_PROBE", nil, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Len(t, e.fake.Calls(), before, "cache reads only")
	body := w.Body.String()

	assert.Contains(t, body, `<h1>Ship Probe</h1>`)
	assert.Contains(t, body, "Send a ship to this yard to read the specs.")
	assert.Contains(t, body, "20,000")
	assert.Contains(t, body, `<h2>Same ship, every yard</h2>`)
	assert.NotContains(t, body, `<h2>Parts fitted</h2>`)
	assert.NotContains(t, body, `<h2>Flight</h2>`)
}

func TestShiptypeHistoryCharts(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-A1"))
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Headquarters: "X1-TEST-A1"}, time.Now())
	require.Equal(t, http.StatusOK, e.do("GET", "/shipyards", nil, nil).Code)
	before := len(e.fake.Calls())

	t0 := time.Now().UTC().Truncate(time.Second)
	add := func(wp string, at time.Time, price int64, supply string) {
		require.NoError(t, e.st.Q.InsertShipyardPrice(context.Background(), db.InsertShipyardPriceParams{
			Waypoint: wp, Type: "SHIP_MINING_DRONE", At: at, Price: price, Supply: supply, Activity: "WEAK",
		}))
	}
	add("X1-TEST-A1", t0, 50000, "MODERATE")
	add("X1-TEST-B2", t0, 52000, "LIMITED")
	add("X1-TEST-A1", t0.Add(time.Hour), 51000, "HIGH")
	add("X1-TEST-B2", t0.Add(2*time.Hour), 49000, "SCARCE")

	body := e.do("GET", "/shipyards/SHIP_MINING_DRONE", nil, nil).Body.String()
	assert.Len(t, e.fake.Calls(), before, "cache reads only")
	assert.Contains(t, body, `<div class="charts">`)
	assert.Contains(t, body, `<h2>Price over time</h2>`)
	assert.Contains(t, body, `<h2>Supply over time</h2>`)

	price := decodeChart(t, body, "chart-price")
	assert.Equal(t, []string{"X1-TEST-A1", "X1-TEST-B2"}, price.Labels)
	assert.Equal(t, []string{"--green", "--cyan"}, price.Colors)
	require.Len(t, price.Points, 3)
	for i, at := range []time.Time{t0, t0.Add(time.Hour), t0.Add(2 * time.Hour)} {
		require.NotNil(t, price.Points[i][0])
		assert.Equal(t, at.Unix(), *price.Points[i][0])
	}
	require.NotNil(t, price.Points[0][1])
	require.NotNil(t, price.Points[0][2])
	assert.Equal(t, int64(50000), *price.Points[0][1])
	assert.Equal(t, int64(52000), *price.Points[0][2])
	require.NotNil(t, price.Points[1][1])
	assert.Equal(t, int64(51000), *price.Points[1][1])
	assert.Nil(t, price.Points[1][2], "no B2 reading at the middle time")
	assert.Nil(t, price.Points[2][1], "no A1 reading at the last time")
	require.NotNil(t, price.Points[2][2])
	assert.Equal(t, int64(49000), *price.Points[2][2])

	supply := decodeChart(t, body, "chart-supply")
	assert.Equal(t, price.Labels, supply.Labels)
	assert.Equal(t, price.Colors, supply.Colors)
	require.Len(t, supply.Points, 3)
	assert.Equal(t, int64(3), *supply.Points[0][1])
	assert.Equal(t, int64(2), *supply.Points[0][2])
	assert.Equal(t, int64(4), *supply.Points[1][1])
	assert.Nil(t, supply.Points[1][2])
	assert.Nil(t, supply.Points[2][1])
	assert.Equal(t, int64(1), *supply.Points[2][2])
}

func TestShiptypeNotFound(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-A1"))
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Headquarters: "X1-TEST-A1"}, time.Now())
	before := len(e.fake.Calls())

	w := e.do("GET", "/shipyards/SHIP_PROBE", nil, nil)
	assert.Equal(t, http.StatusNotFound, w.Code, "no cached yard yet")
	assert.Len(t, e.fake.Calls(), before, "cache reads only")

	require.Equal(t, http.StatusOK, e.do("GET", "/shipyards", nil, nil).Code)
	w = e.do("GET", "/shipyards/SHIP_NOPE", nil, nil)
	assert.Equal(t, http.StatusNotFound, w.Code)
}
