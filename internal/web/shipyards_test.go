package web

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

func TestShipyardsOffersAndPurchase(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-A1"))
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Headquarters: "X1-TEST-A1", Credits: 30000}, time.Now())
	w := e.do("GET", "/shipyards", nil, nil)
	require.Equal(t, 200, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `data-list="yards"`)
	assert.Contains(t, body, "Treasury 30,000 credits")
	for _, h := range []string{"Ship", "Yard", "Price", "Supply", "Cargo", "Fuel", "Speed", "Mounts", "Your ship there", "Last seen", "Buy"} {
		assert.Contains(t, body, h)
	}
	buys := forms(body, "/ships/BADGER-1/act/purchase-ship")
	assert.ElementsMatch(t, []string{"SHIP_MINING_DRONE", "SHIP_PROBE", "SHIP_LIGHT_HAULER"}, fieldValues(buys, "type"))
	assert.Equal(t, []string{"X1-TEST-A1", "X1-TEST-A1", "X1-TEST-A1"}, fieldValues(buys, "waypoint"))
	assert.Contains(t, body, `hx-confirm="Buy SHIP_PROBE at X1-TEST-A1 for 20,000 credits?"`)
	assert.Contains(t, body, `id="action-result"`)

	probe := marketRowHTML(t, body, "yard-X1-TEST-A1-SHIP_PROBE")
	assert.Contains(t, probe, `data-type="SHIP_PROBE"`)
	assert.Contains(t, probe, `data-yard="X1-TEST-A1"`)
	assert.Contains(t, probe, `data-price="20000"`)
	assert.Contains(t, probe, `data-supply="MODERATE"`)
	assert.Contains(t, probe, `data-cargo="0"`)
	assert.Contains(t, probe, `data-fuel="10"`)
	assert.Contains(t, probe, `data-tags="buy afford"`)
	assert.Contains(t, probe, `<a href="/shipyards/SHIP_PROBE">Ship Probe</a>`)
	assert.Contains(t, probe, `<a href="/ships/BADGER-1">BADGER-1</a>`)
	assert.Contains(t, probe, "20,000")
	assert.Contains(t, probe, "0/0")

	drone := marketRowHTML(t, body, "yard-X1-TEST-A1-SHIP_MINING_DRONE")
	assert.Contains(t, drone, `data-cargo="15"`)
	assert.Contains(t, drone, `data-fuel="30"`)
	assert.Contains(t, drone, `data-tags="buy hascargo mine"`)
	assert.Contains(t, drone, "1/1")

	hauler := marketRowHTML(t, body, "yard-X1-TEST-A1-SHIP_LIGHT_HAULER")
	assert.Contains(t, hauler, `data-cargo="60"`)
	assert.Contains(t, hauler, `data-fuel="70"`)
	assert.Contains(t, hauler, `data-tags="buy hascargo"`)
	assert.Contains(t, hauler, "0/2")

	res := e.do("POST", "/ships/BADGER-1/act/purchase-ship", url.Values{"type": {"SHIP_PROBE"}, "waypoint": {"X1-TEST-A1"}}, htmx)
	assert.Contains(t, res.Body.String(), "bought for 20,000 credits.")
}

func TestShipyardsFilters(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-A1"))
	body := e.do("GET", "/shipyards", nil, nil).Body.String()
	assert.Contains(t, body, `<section class="sanctum__section" data-list="yards">`)
	assert.Contains(t, body, `data-list-search placeholder="Search ship type, name, yard or part…"`)
	assert.Contains(t, body, `<select data-list-filter="yard" aria-label="Yard">`)
	assert.Contains(t, body, `<option value="X1-TEST-A1">X1-TEST-A1</option>`)
	assert.Contains(t, body, `<select data-list-filter="supply" aria-label="Supply">`)
	for _, s := range []string{"SCARCE", "LIMITED", "MODERATE", "HIGH", "ABUNDANT"} {
		assert.Contains(t, body, `<option value="`+s+`">`+s+`</option>`)
	}
	assert.Contains(t, body, `<select data-list-sort aria-label="Sort">`)
	for _, s := range []string{`value="price"`, `value="name"`, `value="-cargo"`, `value="-fuel"`} {
		assert.Contains(t, body, s)
	}
	for _, c := range [][2]string{
		{"", "All"}, {"buy", "Can buy now"}, {"afford", "Can afford"}, {"hascargo", "Has cargo"}, {"mine", "Can mine"},
	} {
		assert.Contains(t, body, `<button type="button" class="chip" data-list-chip="tags" value="`+c[0]+`" aria-pressed="`)
		assert.Contains(t, body, ">"+c[1]+"</button>")
	}
	assert.Contains(t, body, `<tbody data-list-items data-list-default="price">`)
	assert.Contains(t, body, `col--wide num">Speed</th>`)
	for _, h := range []string{"Mounts", "Your ship there", "Last seen"} {
		assert.Contains(t, body, `col--wide">`+h+`</th>`)
	}
}

func TestShipyardsNoVesselThere(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-B2"))
	// The starting probe leaves the shipyard too.
	for _, sh := range e.state.Ships() {
		if sh.Symbol != "BADGER-1" {
			e.fake.PutShip("BADGER", orbiting("X1-TEST-B2"))
		}
	}
	e.loadFleet(t)
	before := e.calls(func(p string) bool { return strings.HasSuffix(p, "/shipyard") })
	body := e.do("GET", "/shipyards", nil, nil).Body.String()
	assert.NotContains(t, body, "act/purchase-ship")
	assert.NotContains(t, body, "No Vessel There")
	assert.Contains(t, body, "No shipyard offers are known yet.")
	assert.Equal(t, before, e.calls(func(p string) bool { return strings.HasSuffix(p, "/shipyard") }))
}

func TestShipyardsCachedAwayYardShowsSendAShip(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-A1"))
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Headquarters: "X1-TEST-A1", Credits: 0}, time.Now())
	// First load reads and caches the yard with our ship there.
	_ = e.do("GET", "/shipyards", nil, nil)
	for _, sh := range e.state.Ships() {
		moved := docked("X1-TEST-B2")
		moved.Symbol = sh.Symbol
		e.fake.PutShip("BADGER", moved)
	}
	e.loadFleet(t)
	before := e.calls(func(p string) bool { return strings.HasSuffix(p, "/shipyard") })
	body := e.do("GET", "/shipyards", nil, nil).Body.String()
	assert.Equal(t, before, e.calls(func(p string) bool { return strings.HasSuffix(p, "/shipyard") }), "cache only away from a yard")
	assert.NotContains(t, body, "act/purchase-ship")
	assert.Contains(t, body, "send a ship")
	probe := marketRowHTML(t, body, "yard-X1-TEST-A1-SHIP_PROBE")
	assert.Contains(t, probe, `<span class="muted">send a ship</span>`)
	assert.Contains(t, probe, `data-tags=""`)
	assert.NotContains(t, probe, "BADGER-1")
	assert.Contains(t, probe, `<td class="col--wide">—</td>`, "no ship there")
}

func TestShipyardsYardErrorAboveTable(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-A1"))
	e.failed.Store("/systems/X1-TEST/waypoints/X1-TEST-A1/shipyard", 400)
	body := e.do("GET", "/shipyards", nil, nil).Body.String()
	assert.Contains(t, body, `<p class="error">X1-TEST-A1: `+genericError+`</p>`)
	assert.NotContains(t, body, "act/purchase-ship")
}
