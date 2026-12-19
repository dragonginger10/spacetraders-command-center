package actions_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
)

func TestNavigateUpdatesStateAndChronicle(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "IN_ORBIT", Waypoint: "X1-TEST-A1", FuelCurrent: 400, FuelMax: 400})
	res, err := e.svc.Navigate(e.ctx, ship1, "X1-TEST-B2")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 departs for X1-TEST-B2.", res.Message)

	sh := e.ship(t)
	assert.Equal(t, "IN_TRANSIT", sh.Nav.Status)
	assert.Equal(t, "X1-TEST-B2", sh.Nav.Waypoint)
	assert.Equal(t, t0.Add(57*time.Second), sh.Nav.Arrival)
	assert.Equal(t, 350, sh.Fuel.Current)

	got := e.entries(t, "action")
	require.Len(t, got, 1)
	assert.Equal(t, "EXISTING-1 departs for X1-TEST-B2.", got[0].Message)
	assert.Equal(t, ship1, got[0].Ship)
}

func TestDockOrbit(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	res, err := e.svc.Orbit(e.ctx, ship1)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 rose to orbit at X1-TEST-A1.", res.Message)
	assert.Equal(t, "IN_ORBIT", e.ship(t).Nav.Status)

	res, err = e.svc.Dock(e.ctx, ship1)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 docked at X1-TEST-A1.", res.Message)
	assert.Equal(t, "DOCKED", e.ship(t).Nav.Status)

	got := e.entries(t, "action")
	require.Len(t, got, 2)
	assert.Equal(t, "EXISTING-1 docked at X1-TEST-A1.", got[0].Message) // newest first
}

func TestRefuelChargesCredits(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1", FuelCurrent: 250, FuelMax: 400})
	e.srv.PutMarket("X1-TEST-A1", []fakest.Good{{Symbol: "FUEL", Kind: "EXCHANGE", Purchase: 700, Sell: 680, Supply: "MODERATE", Activity: "WEAK", Volume: 100}})

	res, err := e.svc.Refuel(e.ctx, ship1, 0, false)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 refueled 150 for 1,400 credits.", res.Message)

	assert.Equal(t, 400, e.ship(t).Fuel.Current)
	a, ok := e.state.Agent()
	require.True(t, ok)
	assert.Equal(t, int64(175000-1400), a.Credits)

	txs, err := e.world.Transactions(e.ctx, 10)
	require.NoError(t, err)
	require.Len(t, txs, 1)
	assert.Equal(t, "FUEL", txs[0].Good)
	assert.Equal(t, "PURCHASE", txs[0].Type)
	assert.Equal(t, ship1, txs[0].Ship)
	assert.Equal(t, 2, txs[0].Units)
	assert.Equal(t, int64(1400), txs[0].Total)

	pt, ok, err := e.hist.Latest(e.ctx)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, int64(175000-1400), pt.Credits, "credit sample taken")

	got := e.entries(t, "action")
	require.Len(t, got, 1)
	assert.Equal(t, res.Message, got[0].Message)
}

func TestRefuelUnits(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1", FuelCurrent: 250, FuelMax: 400})
	res, err := e.svc.Refuel(e.ctx, ship1, 50, false)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 refueled 50 for 70 credits.", res.Message)
	assert.Equal(t, 300, e.ship(t).Fuel.Current)
}

func TestFlightModeValidates(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	_, err := e.svc.FlightMode(e.ctx, ship1, "WARP9")
	assert.Equal(t, "Unknown flight mode.", actionError(t, err))
	assert.Empty(t, e.requests(), "no API call")
	assert.Equal(t, control.ModeAuto, e.mode(t), "no mode change")

	res, err := e.svc.FlightMode(e.ctx, ship1, "DRIFT")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 flight mode set to DRIFT.", res.Message)
	assert.Equal(t, "DRIFT", e.ship(t).Nav.FlightMode)
	assert.Equal(t, control.ModeManual, e.mode(t))
}

func TestJump(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "IN_ORBIT", Waypoint: "X1-TEST-E5"})
	res, err := e.svc.Jump(e.ctx, ship1, "X1-OTHER-G1")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 jumped to X1-OTHER-G1.", res.Message)

	sh := e.ship(t)
	assert.Equal(t, "X1-OTHER-G1", sh.Nav.Waypoint)
	assert.Equal(t, "X1-OTHER", sh.Nav.System)
	require.NotNil(t, sh.Cooldown)
	assert.Equal(t, 60, sh.Cooldown.Remaining)
	assert.Equal(t, t0.Add(time.Minute), sh.Cooldown.Expires)

	e.clk.Advance(10 * time.Second)
	_, err = e.svc.Jump(e.ctx, ship1, "X1-OTHER-G1")
	assert.Equal(t, "Ship is on cooldown for 50 more seconds.", actionError(t, err))
}

func TestWarp(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "IN_ORBIT", Waypoint: "X1-TEST-A1", FuelCurrent: 400, FuelMax: 400,
		Modules: []string{"MODULE_WARP_DRIVE_I"}})
	res, err := e.svc.Warp(e.ctx, ship1, "X1-OTHER-G1")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 warps to X1-OTHER-G1.", res.Message)
	sh := e.ship(t)
	assert.Equal(t, "IN_TRANSIT", sh.Nav.Status)
	assert.Equal(t, "X1-OTHER-G1", sh.Nav.Waypoint)
}
