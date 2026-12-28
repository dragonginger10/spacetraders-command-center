package actions_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

const a1 = "X1-TEST-A1"

func dockedAtA1(items ...fakest.Item) fakest.Ship {
	return fakest.Ship{Status: "DOCKED", Waypoint: a1, CargoMax: 40, FuelCurrent: 400, FuelMax: 400, Items: items}
}

func (e *env) contract(t *testing.T, id string) fleet.Contract {
	t.Helper()
	for _, c := range e.state.Contracts() {
		if c.ID == id {
			return c
		}
	}
	require.Failf(t, "contract missing", "no contract %s", id)
	return fleet.Contract{}
}

func (e *env) credits(t *testing.T) int64 {
	t.Helper()
	a, ok := e.state.Agent()
	require.True(t, ok)
	return a.Credits
}

func TestAcceptAndFulfill(t *testing.T) {
	e := newEnv(t, dockedAtA1())
	e.srv.PutContract("EXISTING", fakest.Contract{
		ID: "C2", Faction: "COSMIC", Type: "PROCUREMENT", Deadline: t0.Add(24 * time.Hour),
		TradeSymbol: "IRON_ORE", Destination: a1, UnitsRequired: 10, UnitsDone: 10,
		OnAccepted: 12000, OnFulfilled: 34000,
	})
	before := e.credits(t)

	res, err := e.svc.Accept(e.ctx, "C2")
	require.NoError(t, err)
	assert.Equal(t, "Pact accepted. +12,000 credits.", res.Message)
	assert.True(t, e.contract(t, "C2").Accepted)
	assert.Equal(t, before+12000, e.credits(t))

	res, err = e.svc.Fulfill(e.ctx, "C2")
	require.NoError(t, err)
	assert.Equal(t, "Pact fulfilled. +34,000 credits.", res.Message)
	assert.True(t, e.contract(t, "C2").Fulfilled)
	assert.Equal(t, before+46000, e.credits(t))

	got := e.entries(t, "contract")
	require.Len(t, got, 2)
	assert.Empty(t, got[0].Ship)
	assert.Equal(t, control.ModeAuto, e.mode(t), "pacts lock no ship")

	_, err = e.svc.Accept(e.ctx, "C2")
	assert.Equal(t, "Contract has already been accepted.", actionError(t, err))
}

func TestDeliverUpdatesCargoAndContract(t *testing.T) {
	e := newEnv(t, dockedAtA1(fakest.Item{Symbol: "IRON_ORE", Units: 12}))
	res, err := e.svc.Deliver(e.ctx, ship1, "EXISTING-contract-1", "IRON_ORE", 5)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 delivered 5 IRON_ORE to a pact.", res.Message)

	sh := e.ship(t)
	require.Len(t, sh.Items, 1)
	assert.Equal(t, 7, sh.Items[0].Units)
	assert.Equal(t, 7, sh.Cargo.Current)
	assert.Equal(t, 100, e.contract(t, "EXISTING-contract-1").Deliver[0].Fulfilled)
	assert.Equal(t, control.ModeManual, e.mode(t))
	assert.Len(t, e.entries(t, "action"), 1)

	_, err = e.svc.Deliver(e.ctx, ship1, "EXISTING-contract-1", "IRON_ORE", 0)
	assert.Equal(t, "Units must be at least 1.", actionError(t, err))
	_, err = e.svc.Deliver(e.ctx, ship1, "EXISTING-contract-1", "IRON_ORE", 8)
	assert.Equal(t, "Ship has 7 IRON_ORE; cannot deliver 8.", actionError(t, err))
}

func TestDeliverUnitsCheckedBeforeLock(t *testing.T) {
	e := newEnv(t, dockedAtA1())
	_, err := e.svc.Deliver(e.ctx, ship1, "EXISTING-contract-1", "IRON_ORE", 0)
	assert.Equal(t, "Units must be at least 1.", actionError(t, err))
	assert.Empty(t, e.requests())
	assert.Equal(t, control.ModeAuto, e.mode(t))
}

func TestSupplyUpdatesCargoAndDropsConstructionCache(t *testing.T) {
	e := newEnv(t, fakest.Ship{
		Status: "DOCKED", Waypoint: "X1-TEST-E5", CargoMax: 40,
		FuelCurrent: 400, FuelMax: 400, Items: []fakest.Item{{Symbol: "FAB_MATS", Units: 12}},
	})
	before, err := e.world.Construction(e.ctx, "X1-TEST-E5")
	require.NoError(t, err)
	require.Equal(t, 0, before.Materials[0].Fulfilled)

	res, err := e.svc.Supply(e.ctx, ship1, "FAB_MATS", 5)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 supplied 5 FAB_MATS to X1-TEST-E5.", res.Message)

	sh := e.ship(t)
	require.Len(t, sh.Items, 1)
	assert.Equal(t, 7, sh.Items[0].Units)
	assert.Equal(t, 7, sh.Cargo.Current)
	assert.Equal(t, control.ModeManual, e.mode(t))
	assert.Len(t, e.entries(t, "action"), 1)

	after, err := e.world.Construction(e.ctx, "X1-TEST-E5")
	require.NoError(t, err)
	assert.Equal(t, 5, after.Materials[0].Fulfilled, "the cached construction was dropped")
}

func TestSupplyValidation(t *testing.T) {
	e := newEnv(t, dockedAtA1(fakest.Item{Symbol: "FAB_MATS", Units: 5}))
	_, err := e.svc.Supply(e.ctx, ship1, "FAB_MATS", 0)
	assert.Equal(t, "Units must be at least 1.", actionError(t, err))
	assert.Empty(t, e.requests())
	assert.Equal(t, control.ModeAuto, e.mode(t))

	_, err = e.svc.Supply(e.ctx, ship1, "FAB_MATS", 5)
	assert.Equal(t, "Waypoint X1-TEST-A1 is not under construction.", actionError(t, err))
	_, err = e.svc.Supply(e.ctx, "NOPE-1", "FAB_MATS", 1)
	assert.Equal(t, "No such vessel answers.", actionError(t, err))
}

func TestNegotiate(t *testing.T) {
	e := newEnv(t, dockedAtA1())
	_, err := e.svc.Negotiate(e.ctx, ship1)
	assert.Equal(t, "Agent already has an active contract.", actionError(t, err))
	assert.Equal(t, control.ModeManual, e.mode(t))

	e.srv.PutContract("EXISTING", fakest.Contract{
		ID: "EXISTING-contract-1", Faction: "COSMIC", Type: "PROCUREMENT", Accepted: true, Fulfilled: true,
		Deadline: t0.Add(time.Hour), TradeSymbol: "IRON_ORE", Destination: a1, UnitsRequired: 1, UnitsDone: 1,
	})
	res, err := e.svc.Negotiate(e.ctx, ship1)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 negotiated a new pact.", res.Message)
	c := e.contract(t, "EXISTING-contract-3")
	assert.False(t, c.Accepted)
	assert.Equal(t, "COPPER_ORE", c.Deliver[0].Good)
	assert.Len(t, e.entries(t, "action"), 1)
}

func TestPurchaseShipAddsShip(t *testing.T) {
	e := newEnv(t, dockedAtA1())
	before := e.credits(t)
	res, err := e.svc.PurchaseShip(e.ctx, "SHIP_MINING_DRONE", a1)
	require.NoError(t, err)
	assert.Equal(t, "New vessel EXISTING-3 bought for 50,000 credits.", res.Message)

	sh, ok := e.state.Ship("EXISTING-3")
	require.True(t, ok)
	assert.Equal(t, "EXCAVATOR", sh.Role)
	assert.Equal(t, before-50000, e.credits(t))

	set, err := e.ctl.Get(e.ctx, "EXISTING-3")
	require.NoError(t, err)
	assert.Equal(t, control.ModeAuto, set.Mode)
	assert.Equal(t, control.RoleNone, set.Role)

	got := e.entries(t, "contract")
	require.Len(t, got, 1)
	assert.Equal(t, res.Message, got[0].Message)
	assert.Empty(t, got[0].Ship)
}

func TestPurchaseShipRefusals(t *testing.T) {
	e := newEnv(t, dockedAtA1())
	e.srv.SetCredits("EXISTING", 100)
	_, err := e.svc.PurchaseShip(e.ctx, "SHIP_PROBE", a1)
	assert.Equal(t, "Purchase costs 20000 credits; the agent has 100.", actionError(t, err))
	_, err = e.svc.PurchaseShip(e.ctx, "SHIP_NOPE", a1)
	assert.Equal(t, "Shipyard does not sell SHIP_NOPE.", actionError(t, err))
	assert.Empty(t, e.entries(t, "contract"))
}

func TestPurchaseDoesNotLock(t *testing.T) {
	e := newEnv(t, dockedAtA1())
	_, err := e.svc.PurchaseShip(e.ctx, "SHIP_PROBE", a1)
	require.NoError(t, err)
	assert.Equal(t, control.ModeAuto, e.mode(t))
	assert.Empty(t, e.entries(t, "control"))
	for _, r := range e.requests() {
		assert.Equal(t, control.ModeAuto, r.Mode)
	}
}

func TestRepairQuoteThenRepair(t *testing.T) {
	e := newEnv(t, dockedAtA1())
	before := e.credits(t)
	res, err := e.svc.RepairQuote(e.ctx, ship1)
	require.NoError(t, err)
	assert.Equal(t, "Repair for 500 credits?", res.Message)
	assert.Equal(t, actions.Quote{Credits: 500}, res.Detail)
	assert.Equal(t, control.ModeAuto, e.mode(t), "a quote locks nothing")
	assert.Empty(t, e.entries(t, "action"))
	assert.Equal(t, before, e.credits(t))

	res, err = e.svc.Repair(e.ctx, ship1)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 repaired for 500 credits.", res.Message)
	assert.Equal(t, before-500, e.credits(t))
	assert.Equal(t, control.ModeManual, e.mode(t))
	assert.Len(t, e.entries(t, "action"), 1)
}

func TestRepairNeedsShipyard(t *testing.T) {
	s := dockedAtA1()
	s.Waypoint = "X1-TEST-B2"
	e := newEnv(t, s)
	_, err := e.svc.RepairQuote(e.ctx, ship1)
	assert.Equal(t, "Ship must be docked at a shipyard.", actionError(t, err))
	_, err = e.svc.RepairQuote(e.ctx, "NOPE-1")
	assert.Equal(t, "No such vessel answers.", actionError(t, err))
}

func TestScrapNeedsConfirm(t *testing.T) {
	e := newEnv(t, dockedAtA1())
	_, err := e.svc.Scrap(e.ctx, ship1, false)
	assert.Equal(t, "Confirm first.", actionError(t, err))
	assert.Empty(t, e.requests())
	assert.Equal(t, control.ModeAuto, e.mode(t))
	_, ok := e.state.Ship(ship1)
	assert.True(t, ok)
}

func TestScrapRemovesShip(t *testing.T) {
	e := newEnv(t, dockedAtA1())
	events, cancel := e.state.Subscribe(16)
	defer cancel()
	before := e.credits(t)

	res, err := e.svc.ScrapQuote(e.ctx, ship1)
	require.NoError(t, err)
	assert.Equal(t, "Scrap for 10,000 credits?", res.Message)
	assert.Equal(t, actions.Quote{Credits: 10000}, res.Detail)

	res, err = e.svc.Scrap(e.ctx, ship1, true)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 scrapped for 10,000 credits.", res.Message)
	_, ok := e.state.Ship(ship1)
	assert.False(t, ok)
	assert.Equal(t, before+10000, e.credits(t))
	assert.Len(t, e.entries(t, "action"), 1)

	var removed bool
	for len(events) > 0 {
		if ev := <-events; ev.Type == fleet.EventShipRemoved {
			removed = true
			assert.Equal(t, ship1, ev.Payload)
		}
	}
	assert.True(t, removed, "EventShipRemoved published")
}

func TestInstallRemoveMount(t *testing.T) {
	e := newEnv(t, dockedAtA1(fakest.Item{Symbol: "MOUNT_MINING_LASER_I", Units: 1}))
	before := e.credits(t)
	res, err := e.svc.InstallMount(e.ctx, ship1, "MOUNT_MINING_LASER_I")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 installed MOUNT_MINING_LASER_I.", res.Message)
	sh := e.ship(t)
	require.Len(t, sh.Mounts, 1)
	assert.Equal(t, "MOUNT_MINING_LASER_I", sh.Mounts[0].Symbol)
	assert.Empty(t, sh.Items)
	assert.Equal(t, before-1000, e.credits(t))
	assert.Equal(t, control.ModeManual, e.mode(t))

	res, err = e.svc.RemoveMount(e.ctx, ship1, "MOUNT_MINING_LASER_I")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 removed MOUNT_MINING_LASER_I.", res.Message)
	sh = e.ship(t)
	assert.Empty(t, sh.Mounts)
	require.Len(t, sh.Items, 1)
	assert.Equal(t, "MOUNT_MINING_LASER_I", sh.Items[0].Symbol)
	assert.Equal(t, before-2000, e.credits(t))
	assert.Len(t, e.entries(t, "action"), 2)

	_, err = e.svc.RemoveMount(e.ctx, ship1, "MOUNT_MINING_LASER_I")
	assert.Equal(t, "Ship has no MOUNT_MINING_LASER_I installed.", actionError(t, err))
}

func TestInstallRemoveModule(t *testing.T) {
	e := newEnv(t, dockedAtA1(fakest.Item{Symbol: "MODULE_ORE_REFINERY_I", Units: 1}))
	before := e.credits(t)
	res, err := e.svc.InstallModule(e.ctx, ship1, "MODULE_ORE_REFINERY_I")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 installed MODULE_ORE_REFINERY_I.", res.Message)
	sh := e.ship(t)
	require.Len(t, sh.Modules, 1)
	assert.Equal(t, "MODULE_ORE_REFINERY_I", sh.Modules[0].Symbol)
	assert.Empty(t, sh.Items)
	assert.Equal(t, before-1000, e.credits(t))
	assert.Equal(t, control.ModeManual, e.mode(t))

	res, err = e.svc.RemoveModule(e.ctx, ship1, "MODULE_ORE_REFINERY_I")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 removed MODULE_ORE_REFINERY_I.", res.Message)
	sh = e.ship(t)
	assert.Empty(t, sh.Modules)
	require.Len(t, sh.Items, 1)
	assert.Equal(t, "MODULE_ORE_REFINERY_I", sh.Items[0].Symbol)
	assert.Equal(t, before-2000, e.credits(t))
	assert.Len(t, e.entries(t, "action"), 2)

	_, err = e.svc.RemoveModule(e.ctx, ship1, "MODULE_ORE_REFINERY_I")
	assert.Equal(t, "Ship has no MODULE_ORE_REFINERY_I installed.", actionError(t, err))
	_, err = e.svc.InstallModule(e.ctx, ship1, "MODULE_ORE_REFINERY_I")
	require.NoError(t, err, "the removed module is back in the hold")
}

func TestInstallModuleNeedsCargoAndShipyard(t *testing.T) {
	e := newEnv(t, dockedAtA1())
	_, err := e.svc.InstallModule(e.ctx, ship1, "MODULE_ORE_REFINERY_I")
	assert.Equal(t, "Ship has no MODULE_ORE_REFINERY_I in its cargo.", actionError(t, err))
	assert.Zero(t, len(e.entries(t, "action")))

	s := dockedAtA1(fakest.Item{Symbol: "MODULE_ORE_REFINERY_I", Units: 1})
	s.Waypoint = "X1-TEST-B2"
	e = newEnv(t, s)
	_, err = e.svc.InstallModule(e.ctx, ship1, "MODULE_ORE_REFINERY_I")
	assert.Equal(t, "Ship must be docked at a shipyard.", actionError(t, err))
}

func TestPurchaseShipDetailIsSymbol(t *testing.T) {
	e := newEnv(t, dockedAtA1())
	res, err := e.svc.PurchaseShip(e.ctx, "SHIP_PROBE", a1)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-3", res.Detail)
}
