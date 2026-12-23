package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShipyardsOffersAndPurchase(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-A1"))
	w := e.do("GET", "/shipyards", nil, nil)
	require.Equal(t, 200, w.Code)
	body := w.Body.String()
	yard := element(t, body, "yard-X1-TEST-A1")
	buys := forms(yard, "/ships/BADGER-1/act/purchase-ship")
	assert.ElementsMatch(t, []string{"SHIP_MINING_DRONE", "SHIP_PROBE", "SHIP_LIGHT_HAULER"}, fieldValues(buys, "type"))
	assert.Contains(t, yard, `hx-confirm="Buy SHIP_PROBE at X1-TEST-A1 for 20,000 credits?"`)
	assert.Contains(t, body, `id="action-result"`)

	res := e.do("POST", "/ships/BADGER-1/act/purchase-ship", url.Values{"type": {"SHIP_PROBE"}, "waypoint": {"X1-TEST-A1"}}, htmx)
	assert.Contains(t, res.Body.String(), "bought for 20,000 credits.")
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
	assert.Contains(t, body, "No Vessel There")
	assert.Equal(t, before, e.calls(func(p string) bool { return strings.HasSuffix(p, "/shipyard") }))
}
