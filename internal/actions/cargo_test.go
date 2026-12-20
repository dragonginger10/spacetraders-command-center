package actions_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

func dockedAt(items ...fakest.Item) fakest.Ship {
	return fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1", CargoMax: 60, Items: items}
}

func TestSellUpdatesCreditsCargoAndChronicle(t *testing.T) {
	e := newEnv(t, dockedAt(fakest.Item{Symbol: "IRON_ORE", Units: 15}))
	res, err := e.svc.Sell(e.ctx, ship1, "IRON_ORE", 12)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 sold 12 IRON_ORE for 480 credits.", res.Message)

	sh := e.ship(t)
	assert.Equal(t, 3, sh.Cargo.Current)
	require.Len(t, sh.Items, 1)
	assert.Equal(t, 3, sh.Items[0].Units)
	a, ok := e.state.Agent()
	require.True(t, ok)
	assert.Equal(t, int64(175000+480), a.Credits)

	txs, err := e.world.Transactions(e.ctx, 10)
	require.NoError(t, err)
	require.Len(t, txs, 1)
	assert.Equal(t, "SELL", txs[0].Type)
	assert.Equal(t, "IRON_ORE", txs[0].Good)
	assert.Equal(t, int64(480), txs[0].Total)

	got := e.entries(t, "action")
	require.Len(t, got, 1)
	assert.Equal(t, res.Message, got[0].Message)
	assert.Equal(t, ship1, got[0].Ship)
	assert.Equal(t, control.ModeManual, e.mode(t))
}

func TestBuyAddsCargoAndSpends(t *testing.T) {
	e := newEnv(t, dockedAt())
	res, err := e.svc.Buy(e.ctx, ship1, "IRON_ORE", 10)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 bought 10 IRON_ORE for 800 credits.", res.Message)
	assert.Equal(t, 10, e.ship(t).Cargo.Current)
	a, _ := e.state.Agent()
	assert.Equal(t, int64(175000-800), a.Credits)
}

func TestBuyRespectsVolumeError(t *testing.T) {
	e := newEnv(t, dockedAt())
	before := e.ship(t)
	_, err := e.svc.Buy(e.ctx, ship1, "IRON_ORE", 61)
	assert.Equal(t, "Market transaction failed. Trade good IRON_ORE has a trade volume of 60. Cannot trade 61 units.", actionError(t, err))
	assert.Equal(t, before, e.ship(t))
	assert.Empty(t, e.entries(t, "action"))
	txs, err := e.world.Transactions(e.ctx, 10)
	require.NoError(t, err)
	assert.Empty(t, txs)
}

func TestJettisonNeedsConfirm(t *testing.T) {
	e := newEnv(t, dockedAt(fakest.Item{Symbol: "IRON_ORE", Units: 15}))
	_, err := e.svc.Jettison(e.ctx, ship1, "IRON_ORE", 5, false)
	assert.Equal(t, "Confirm first.", actionError(t, err))
	assert.Empty(t, e.requests())
	assert.Equal(t, control.ModeAuto, e.mode(t))
	assert.Equal(t, 15, e.ship(t).Cargo.Current)
}

func TestJettison(t *testing.T) {
	e := newEnv(t, dockedAt(fakest.Item{Symbol: "IRON_ORE", Units: 1500}))
	res, err := e.svc.Jettison(e.ctx, ship1, "IRON_ORE", 5, true)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 jettisoned 5 IRON_ORE.", res.Message)
	assert.Equal(t, 1495, e.ship(t).Items[0].Units)
	assert.Equal(t, control.ModeManual, e.mode(t))
	got := e.entries(t, "action")
	require.Len(t, got, 1)
	assert.Equal(t, res.Message, got[0].Message)
}

func TestTransferUpdatesBothShips(t *testing.T) {
	e := newEnv(t, dockedAt(fakest.Item{Symbol: "IRON_ORE", Units: 30}))
	e.srv.PutShip("EXISTING", fakest.Ship{Symbol: "EXISTING-2", Role: "HAULER", Status: "DOCKED", Waypoint: "X1-TEST-A1", CargoMax: 40})
	e.load(t, e.opts.Client)

	res, err := e.svc.Transfer(e.ctx, ship1, "IRON_ORE", 20, "EXISTING-2")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 transferred 20 IRON_ORE to EXISTING-2.", res.Message)

	assert.Equal(t, 10, e.ship(t).Cargo.Current)
	to, ok := e.state.Ship("EXISTING-2")
	require.True(t, ok)
	assert.Equal(t, 20, to.Cargo.Current)
	require.Len(t, to.Items, 1)
	assert.Equal(t, "IRON_ORE", to.Items[0].Symbol)

	assert.Equal(t, control.ModeManual, e.mode(t))
	m, err := e.ctl.Get(e.ctx, "EXISTING-2")
	require.NoError(t, err)
	assert.Equal(t, control.ModeAuto, m.Mode, "receiving ship keeps its mode")
	assert.Len(t, e.entries(t, "action"), 1)
}

func TestRefine(t *testing.T) {
	sh := dockedAt(fakest.Item{Symbol: "IRON_ORE", Units: 40})
	sh.Modules = []string{"MODULE_ORE_REFINERY_I"}
	e := newEnv(t, sh)
	res, err := e.svc.Refine(e.ctx, ship1, "IRON")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 refined IRON_ORE into 10 IRON.", res.Message)

	got := e.ship(t)
	require.NotNil(t, got.Cooldown)
	assert.Equal(t, 60, got.Cooldown.Remaining)
	assert.Equal(t, 20, got.Cargo.Current)
	assert.Len(t, e.entries(t, "action"), 1)
}

func TestUnitsValidated(t *testing.T) {
	e := newEnv(t, dockedAt(fakest.Item{Symbol: "IRON_ORE", Units: 15}))
	for _, u := range []int{0, -3} {
		_, err := e.svc.Buy(e.ctx, ship1, "IRON_ORE", u)
		assert.Equal(t, "Units must be at least 1.", actionError(t, err))
		_, err = e.svc.Sell(e.ctx, ship1, "IRON_ORE", u)
		assert.Equal(t, "Units must be at least 1.", actionError(t, err))
		_, err = e.svc.Jettison(e.ctx, ship1, "IRON_ORE", u, true)
		assert.Equal(t, "Units must be at least 1.", actionError(t, err))
		_, err = e.svc.Transfer(e.ctx, ship1, "IRON_ORE", u, "EXISTING-2")
		assert.Equal(t, "Units must be at least 1.", actionError(t, err))
	}
	assert.Empty(t, e.requests())
	assert.Equal(t, control.ModeAuto, e.mode(t))
}

func TestBuySellRefuelReturnTransaction(t *testing.T) {
	e := newEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1", FuelCurrent: 250, FuelMax: 400, CargoMax: 40,
		Items: []fakest.Item{{Symbol: "IRON_ORE", Units: 15}}})

	res, err := e.svc.Buy(e.ctx, ship1, "IRON_ORE", 10)
	require.NoError(t, err)
	tx, ok := res.Detail.(*fleet.Transaction)
	require.True(t, ok, "buy detail is %T", res.Detail)
	assert.Equal(t, 10, tx.Units)
	assert.Equal(t, int64(800), tx.Total)
	assert.Equal(t, int64(80), tx.PricePerUnit)

	res, err = e.svc.Sell(e.ctx, ship1, "IRON_ORE", 12)
	require.NoError(t, err)
	tx, ok = res.Detail.(*fleet.Transaction)
	require.True(t, ok, "sell detail is %T", res.Detail)
	assert.Equal(t, 12, tx.Units)
	assert.Equal(t, int64(504), tx.Total, "the buy raised the price one step: 40 × 105%")

	res, err = e.svc.Refuel(e.ctx, ship1, 0, false)
	require.NoError(t, err)
	tx, ok = res.Detail.(*fleet.Transaction)
	require.True(t, ok, "refuel detail is %T", res.Detail)
	assert.Positive(t, tx.Total)
}
