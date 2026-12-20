package actions_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
)

func dockedEnv(t *testing.T) *env {
	t.Helper()
	return newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1", FuelCurrent: 400, FuelMax: 400})
}

func TestAutoUsesAutomationPriority(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "IN_ORBIT", Waypoint: "X1-TEST-A1", FuelCurrent: 400, FuelMax: 400})
	_, err := e.svc.Navigate(actions.Auto(e.ctx), ship1, "X1-TEST-B2")
	require.NoError(t, err)
	reqs := e.requests()
	require.Len(t, reqs, 1)
	assert.Equal(t, dispatch.Automation, reqs[0].Priority)
}

func TestAutoDoesNotTakeInHand(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "IN_ORBIT", Waypoint: "X1-TEST-A1"})
	_, err := e.svc.Dock(actions.Auto(e.ctx), ship1)
	require.NoError(t, err)
	assert.Equal(t, control.ModeAuto, e.mode(t))
	assert.Empty(t, e.entries(t, "control"))
	require.Len(t, e.requests(), 1)
}

func TestAutoYieldsToManual(t *testing.T) {
	e := dockedEnv(t)
	_, err := e.ctl.SetMode(e.ctx, ship1, control.ModeManual)
	require.NoError(t, err)
	_, err = e.svc.Dock(actions.Auto(e.ctx), ship1)
	assert.True(t, errors.Is(err, actions.ErrYielded))
	var ae *actions.Error
	assert.False(t, errors.As(err, &ae))
	assert.Empty(t, e.requests())
}

func TestAutoYieldsWhenPaused(t *testing.T) {
	e := dockedEnv(t)
	require.NoError(t, e.ctl.SetPaused(e.ctx, true))
	ctx := actions.Auto(e.ctx)
	_, err := e.svc.Dock(ctx, ship1)
	assert.ErrorIs(t, err, actions.ErrYielded)
	_, err = e.svc.Accept(ctx, "C1")
	assert.ErrorIs(t, err, actions.ErrYielded)
	_, err = e.svc.Fulfill(ctx, "C1")
	assert.ErrorIs(t, err, actions.ErrYielded)
	_, err = e.svc.PurchaseShip(ctx, "SHIP_MINING_DRONE", "X1-TEST-A1")
	assert.ErrorIs(t, err, actions.ErrYielded)
	assert.Empty(t, e.requests())
}

func TestAutoPauseUnreadableYields(t *testing.T) {
	e := dockedEnv(t)
	st, err := store.Open(e.ctx, filepath.Join(t.TempDir(), "closed.db"))
	require.NoError(t, err)
	require.NoError(t, st.Close())
	o := e.opts
	o.Control = control.New(st, nil, nil)
	svc := actions.New(o)

	ctx := actions.Auto(e.ctx)
	_, err = svc.Dock(ctx, ship1)
	assert.ErrorIs(t, err, actions.ErrYielded)
	_, err = svc.Accept(ctx, "C1")
	assert.ErrorIs(t, err, actions.ErrYielded)
	assert.Empty(t, e.requests())
}

func TestAutoUnknownShipIsNotYield(t *testing.T) {
	e := dockedEnv(t)
	_, err := e.svc.Dock(actions.Auto(e.ctx), "NOPE-1")
	assert.False(t, errors.Is(err, actions.ErrYielded))
	assert.Equal(t, "No such vessel answers.", actionError(t, err))
}

func TestIsAuto(t *testing.T) {
	assert.False(t, actions.IsAuto(context.Background()))
	assert.True(t, actions.IsAuto(actions.Auto(context.Background())))
}

func TestRefreshShipWritesState(t *testing.T) {
	e := dockedEnv(t)
	require.Equal(t, 400, e.ship(t).Fuel.Current)
	e.srv.PutShip("EXISTING", fakest.Ship{
		Symbol: ship1, Role: "COMMAND", Status: "DOCKED", Waypoint: "X1-TEST-A1",
		FuelCurrent: 123, FuelMax: 400, Departure: t0, Arrival: t0,
	})
	require.NoError(t, e.svc.RefreshShip(actions.Auto(e.ctx), ship1))
	assert.Equal(t, 123, e.ship(t).Fuel.Current)
	reqs := e.requests()
	require.Len(t, reqs, 1)
	assert.Equal(t, "GET", reqs[0].Method)
	assert.Equal(t, dispatch.Automation, reqs[0].Priority)
	assert.Equal(t, control.ModeAuto, e.mode(t))
}

func TestRefreshShipGoneRemoves(t *testing.T) {
	e := dockedEnv(t)
	e.state.PutShip(fleet.Ship{Symbol: "GHOST-1"}, t0)
	err := e.svc.RefreshShip(actions.Auto(e.ctx), "GHOST-1")
	require.Error(t, err)
	actionError(t, err)
	_, ok := e.state.Ship("GHOST-1")
	assert.False(t, ok)
}

// Auto pins Automation priority for every request made with it, world
// reads included, whatever priority the parent context carried.
func TestAutoPinsAutomationPriority(t *testing.T) {
	ctx := actions.Auto(dispatch.WithPriority(context.Background(), dispatch.Manual))
	assert.Equal(t, dispatch.Automation, dispatch.PriorityFrom(ctx))
	assert.True(t, actions.IsAuto(ctx))
}
