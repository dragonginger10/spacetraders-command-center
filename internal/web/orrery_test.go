package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

func orreryDataOf(t *testing.T, body string) orreryData {
	t.Helper()
	_, rest, ok := strings.Cut(body, `id="orrery-data">`)
	require.True(t, ok, "no orrery-data script")
	raw, _, ok := strings.Cut(rest, "</script>")
	require.True(t, ok, "unterminated orrery-data script")
	var d orreryData
	require.NoError(t, json.Unmarshal([]byte(raw), &d))
	return d
}

func TestGroupWaypoints(t *testing.T) {
	got := groupWaypoints([]world.Waypoint{
		{Symbol: "X1-TEST-A1", Type: "PLANET", X: 0, Y: 0},
		{Symbol: "X1-TEST-A2", Type: "MOON", X: 0, Y: 0},
		{Symbol: "X1-TEST-A3", Type: "ORBITAL_STATION", X: 0, Y: 0},
		{Symbol: "X1-TEST-B1", Type: "ASTEROID", X: 5, Y: 5},
		{Symbol: "X1-TEST-C1", Type: "MOON", X: 9, Y: 9},
		{Symbol: "X1-TEST-C2", Type: "ORBITAL_STATION", X: 9, Y: 9},
	})
	bySym := map[string]orreryWaypoint{}
	var order []string
	for _, wp := range got {
		bySym[wp.Symbol] = wp
		order = append(order, wp.Symbol)
	}
	assert.Equal(t, []string{
		"X1-TEST-A1", "X1-TEST-A2", "X1-TEST-A3",
		"X1-TEST-B1", "X1-TEST-C1", "X1-TEST-C2",
	}, order, "sorted by symbol")

	a1 := bySym["X1-TEST-A1"]
	assert.Equal(t, "X1-TEST-A1", a1.Anchor)
	assert.False(t, a1.Satellite)
	for _, sym := range []string{"X1-TEST-A2", "X1-TEST-A3"} {
		wp := bySym[sym]
		assert.Equal(t, "X1-TEST-A1", wp.Anchor, sym)
		assert.True(t, wp.Satellite, sym)
	}

	b1 := bySym["X1-TEST-B1"]
	assert.Equal(t, "X1-TEST-B1", b1.Anchor)
	assert.False(t, b1.Satellite)

	c1 := bySym["X1-TEST-C1"]
	assert.Equal(t, "X1-TEST-C1", c1.Anchor, "with no planet the first by symbol is the anchor")
	assert.False(t, c1.Satellite)
	c2 := bySym["X1-TEST-C2"]
	assert.Equal(t, "X1-TEST-C1", c2.Anchor)
	assert.True(t, c2.Satellite)
}

func TestOrreryShipOf(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	sh := fleet.Ship{Symbol: "BADGER-1", Nav: fleet.Nav{
		System: "X1-TEST", Status: "IN_TRANSIT",
		Origin: "X1-TEST-A1", Destination: "X1-TEST-B2",
		Departure: t0, Arrival: t0.Add(90 * time.Second),
	}}
	got := orreryShipOf(sh, control.RoleTrader)
	assert.Equal(t, "BADGER-1", got.Symbol)
	assert.Equal(t, control.RoleTrader, got.Role)
	assert.Equal(t, "IN_TRANSIT", got.Status)
	assert.Equal(t, "X1-TEST", got.System)
	assert.Equal(t, "X1-TEST-A1", got.Origin)
	assert.Equal(t, "X1-TEST-B2", got.Destination)
	assert.Equal(t, t0.UnixMilli(), got.Departure)
	assert.Equal(t, t0.UnixMilli()+90000, got.Arrival)

	zero := orreryShipOf(fleet.Ship{Symbol: "BADGER-2"}, control.RoleNone)
	assert.Equal(t, int64(0), zero.Departure)
	assert.Equal(t, int64(0), zero.Arrival)
}

func TestOrreryPage(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1")
	e.putMarket(t, "X1-TEST-A1", 2*time.Minute, testGood{"FUEL", "EXCHANGE", 70, 68, true})
	e.state.SetShips([]fleet.Ship{{
		Symbol: "BADGER-1", Name: "Badger",
		Nav: fleet.Nav{System: "X1-TEST", Waypoint: "X1-TEST-A1", Status: "DOCKED"},
	}}, time.Now())
	require.NoError(t, e.ctl.SetRole(context.Background(), "BADGER-1", control.RoleTrader))
	before := len(e.fake.Calls())

	w := e.do("GET", "/map", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "The Orrery")
	assert.Contains(t, body, `href="/map" aria-current="page"`)
	assert.Len(t, e.fake.Calls(), before, "no API call")

	d := orreryDataOf(t, body)
	assert.Equal(t, "X1-TEST", d.System)
	require.Len(t, d.Ships, 1)
	assert.Equal(t, control.RoleTrader, d.Ships[0].Role)
}

func TestOrreryEmbedsJSON(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t)
	require.NoError(t, e.world.PutWaypoint(context.Background(), world.Waypoint{
		Symbol: "X1-TEST-A1", System: "X1-TEST", Type: "PLANET",
		Traits: []string{"MARKETPLACE", "</script><b>"}, Charted: true,
	}))
	e.putMarket(t, "X1-TEST-A1", 2*time.Minute)

	body := e.do("GET", "/map", nil, nil).Body.String()
	assert.NotContains(t, body, "</script><b>", "traits are escaped inside the script tag")
	d := orreryDataOf(t, body)
	require.Len(t, d.Waypoints, 1)
	wp := d.Waypoints[0]
	assert.True(t, wp.Market)
	assert.WithinDuration(t, time.Now().Add(-2*time.Minute), time.UnixMilli(wp.PricedAt), 30*time.Second)
	assert.Contains(t, wp.Traits, "</script><b>")
}

func TestOrreryEmpty(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	before := len(e.fake.Calls())
	w := e.do("GET", "/map", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "The heavens are unmapped.")
	assert.NotContains(t, w.Body.String(), `id="orrery-data"`)
	assert.Len(t, e.fake.Calls(), before, "no API call")

	e.homeAt(t)
	before = len(e.fake.Calls())
	w = e.do("GET", "/map", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "The heavens are unmapped.")
	assert.NotContains(t, w.Body.String(), `id="orrery-data"`)
	assert.Len(t, e.fake.Calls(), before, "no API call")
}

func putGateUnderConstruction(t *testing.T, e *env) {
	t.Helper()
	require.NoError(t, e.world.PutWaypoint(context.Background(), world.Waypoint{
		Symbol: "X1-TEST-E5", System: "X1-TEST", Type: "JUMP_GATE",
		X: -90, Y: 0, Charted: true, IsUnderConstruction: true,
	}))
}

func TestOrreryWaypointUnderConstruction(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t)
	putGateUnderConstruction(t, e)

	body := e.do("GET", "/map", nil, nil).Body.String()
	d := orreryDataOf(t, body)
	bySym := map[string]orreryWaypoint{}
	for _, wp := range d.Waypoints {
		bySym[wp.Symbol] = wp
	}
	gate := bySym["X1-TEST-E5"]
	assert.True(t, gate.UnderConstruction)
	assert.Empty(t, gate.ConstructionErr)
	assert.Equal(t, []orreryMaterial{
		{Symbol: "FAB_MATS", Fulfilled: 0, Required: 40},
		{Symbol: "ADVANCED_CIRCUITRY", Fulfilled: 0, Required: 10},
		{Symbol: "QUANTUM_STABILIZERS", Fulfilled: 1, Required: 1},
	}, gate.Materials)
}

func TestOrreryWithoutConstruction(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1")
	before := len(e.fake.Calls())

	body := e.do("GET", "/map", nil, nil).Body.String()
	d := orreryDataOf(t, body)
	require.Len(t, d.Waypoints, 1)
	wp := d.Waypoints[0]
	assert.False(t, wp.UnderConstruction)
	assert.Empty(t, wp.Materials)
	assert.Empty(t, wp.ConstructionErr)
	assert.Len(t, e.fake.Calls(), before, "no construction fetch without an under-construction waypoint")
}

func TestOrreryConstructionFetchError(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t)
	putGateUnderConstruction(t, e)
	e.failed.Store("/systems/X1-TEST/waypoints/X1-TEST-E5/construction", http.StatusInternalServerError)

	w := e.do("GET", "/map", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	d := orreryDataOf(t, w.Body.String())
	bySym := map[string]orreryWaypoint{}
	for _, wp := range d.Waypoints {
		bySym[wp.Symbol] = wp
	}
	gate := bySym["X1-TEST-E5"]
	assert.True(t, gate.UnderConstruction)
	assert.Equal(t, genericError, gate.ConstructionErr)
	assert.Empty(t, gate.Materials)
}

func TestOrreryShipElsewhere(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1")
	e.state.SetShips([]fleet.Ship{{
		Symbol: "BADGER-1", Name: "Badger",
		Nav: fleet.Nav{System: "X1-OTHER", Waypoint: "X1-OTHER-G1", Status: "DOCKED"},
	}}, time.Now())

	d := orreryDataOf(t, e.do("GET", "/map", nil, nil).Body.String())
	require.Len(t, d.Ships, 1)
	assert.Equal(t, "BADGER-1", d.Ships[0].Symbol)
	assert.Equal(t, "X1-OTHER", d.Ships[0].System)
}
