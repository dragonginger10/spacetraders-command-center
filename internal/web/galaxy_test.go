package web

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGalaxyPage(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)

	body := e.do("GET", "/galaxy", nil, nil).Body.String()
	assert.Contains(t, body, `<a href="/galaxy" aria-current="page">The Galaxy</a>`)
	assert.Contains(t, body, "Charting the galaxy: 0 of ?")

	require.NoError(t, e.world.LoadGalaxy(context.Background()))
	before := len(e.fake.Calls())

	w := e.do("GET", "/galaxy", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body = w.Body.String()
	assert.NotContains(t, body, "Charting the galaxy")
	assert.Contains(t, body, "23 systems · page 1 of 1")

	body = e.do("GET", "/galaxy?q=gas_giant", nil, nil).Body.String()
	assert.Contains(t, body, "2 systems")
	assert.Contains(t, body, "X1-NEAR-G1 · GAS_GIANT")
	assert.NotContains(t, body, "X1-VOID00")

	body = e.do("GET", "/galaxy?type=RED_STAR&page=9", nil, nil).Body.String()
	assert.Contains(t, body, "1 systems · page 1 of 1")
	assert.Contains(t, body, "Neighbor")

	// The list reads SQLite only.
	assert.Len(t, e.fake.Calls(), before)
}

func TestShipWarpList(t *testing.T) {
	e := shipEnv(t)
	require.NoError(t, e.world.LoadGalaxy(context.Background()))

	body := e.page(t, "BADGER-1")
	assert.Contains(t, body, `list="warp-list-BADGER-1"`)
	assert.Contains(t, body, `<option value="X1-NEAR-G1">GAS_GIANT · 50 u</option>`)
	assert.NotContains(t, body, `<option value="X1-TEST-A1">GAS`)
	// Only the nearest systems are offered, not the far one.
	assert.NotContains(t, body, `<option value="X1-FAR-Z9">`)
}

func TestGalaxyMap(t *testing.T) {
	e := shipEnv(t)
	ctx := context.Background()
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Headquarters: "X1-TEST-A1"}, time.Now())
	require.NoError(t, e.world.LoadGalaxy(ctx))
	// Seeing a gate is what adds its links to the map.
	_, err := e.world.JumpGate(ctx, "X1-TEST-E5")
	require.NoError(t, err)
	before := len(e.fake.Calls())

	w := e.do("GET", "/galaxy/map", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `id="galaxy-data"`)
	assert.Contains(t, body, `"links":[["X1-OTHER","X1-TEST"]]`)
	assert.Contains(t, body, `"home":"X1-TEST"`)

	w = e.do("GET", "/galaxy/system/X1-TEST", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body = w.Body.String()
	assert.Contains(t, body, `data-system="X1-OTHER"`)
	assert.Contains(t, body, "X1-TEST-A1 · ")
	assert.Contains(t, body, "Open in The Orrery")

	body = e.do("GET", "/galaxy/system/X1-NEAR", nil, nil).Body.String()
	assert.Contains(t, body, "Neighbor")
	assert.Contains(t, body, "50 u from home")
	assert.Contains(t, body, "None seen.")

	assert.Equal(t, http.StatusNotFound, e.do("GET", "/galaxy/system/X1-NOPE", nil, nil).Code)
	// The map reads SQLite only.
	assert.Len(t, e.fake.Calls(), before)
}
