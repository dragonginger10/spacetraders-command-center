package automation

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

func TestWatchListCountsEachWaypointOnce(t *testing.T) {
	wps := append(fixtureWaypoints(), // A1 market+yard, B2 market, C3 asteroid
		world.Waypoint{Symbol: "X1-TEST-Y8", System: sys, Traits: []string{"SHIPYARD"}},
		world.Waypoint{Symbol: "X1-OTHER-A1", System: "X1-OTHER", Traits: []string{"MARKETPLACE"}},
	)
	var got []string
	for _, w := range watchList(wps, sys) {
		got = append(got, w.Symbol)
	}
	assert.Equal(t, []string{A1, B2, "X1-TEST-Y8"}, got)
}

func TestResolveTargetsAuto(t *testing.T) {
	tune := tunables.Defaults()
	got := resolveTargets(tune, 4)
	assert.Equal(t, map[string]int{"PROBE": 4, "TRADER": 2, "MINER": 6, "HAULER": 1}, got)
	assert.Equal(t, tunables.TargetAuto, tune.Targets["PROBE"], "tune not changed")
	tune.Targets["PROBE"] = 2
	assert.Equal(t, 2, resolveTargets(tune, 4)["PROBE"])
}

func TestBoundCounts(t *testing.T) {
	ships := []fleet.Ship{ship(named("A")), ship(named("B")), ship(named("C"))}
	settings := map[string]control.Setting{
		"A":    {Ship: "A", Role: control.RoleMiner, Mode: control.ModeAuto},
		"B":    {Ship: "B", Role: control.RoleMiner, Mode: control.ModeManual},
		"C":    {Ship: "C", Role: control.RoleNone, Mode: control.ModeAuto},
		"GONE": {Ship: "GONE", Role: control.RoleMiner, Mode: control.ModeAuto},
	}
	assert.Equal(t, map[string]int{control.RoleMiner: 2}, boundCounts(ships, settings))
}

func TestBuyOrderProbesFirst(t *testing.T) {
	got := buyOrder(map[string]int{"PROBE": 4, "TRADER": 2, "MINER": 0, "HAULER": 0}, map[string]int{"PROBE": 3})
	assert.Equal(t, []string{"PROBE", "TRADER"}, got)
}

func TestBuyOrderByShare(t *testing.T) {
	got := buyOrder(map[string]int{"PROBE": 2, "TRADER": 2, "MINER": 6, "HAULER": 1},
		map[string]int{"PROBE": 2, "TRADER": 1, "MINER": 2})
	assert.Equal(t, []string{"HAULER", "MINER", "TRADER"}, got)
}

func TestBuyOrderTies(t *testing.T) {
	got := buyOrder(map[string]int{"PROBE": 0, "TRADER": 2, "MINER": 2, "HAULER": 2}, map[string]int{})
	assert.Equal(t, []string{"TRADER", "MINER", "HAULER"}, got)
}

func TestBuyOrderZeroTargetNeverBuys(t *testing.T) {
	assert.Empty(t, buyOrder(map[string]int{"PROBE": 0, "TRADER": 0, "MINER": 0, "HAULER": 0}, map[string]int{}))
	assert.Empty(t, buyOrder(map[string]int{"PROBE": 1, "TRADER": 0, "MINER": 0, "HAULER": 0}, map[string]int{"PROBE": 3}))
}

func TestChoosePostTiers(t *testing.T) {
	wps := []world.Waypoint{
		{Symbol: "X1-TEST-HQ", System: sys, X: 100, Y: 0, Traits: []string{"MARKETPLACE"}},
		{Symbol: "X1-TEST-N1", System: sys, X: 10, Y: 0, Traits: []string{"MARKETPLACE"}},
		{Symbol: "X1-TEST-N2", System: sys, X: 0, Y: 10, Traits: []string{"SHIPYARD"}},
		{Symbol: "X1-TEST-FAR", System: sys, X: 500, Y: 0, Traits: []string{"MARKETPLACE"}},
		{Symbol: "X1-TEST-HOME", System: sys, X: 0, Y: 0},
	}
	probe := ship(named("P"), at("X1-TEST-HOME"))
	none := map[string]bool{}

	got, ok := choosePost(probe, wps, none, "X1-TEST-HQ", nil)
	assert.True(t, ok)
	assert.Equal(t, "X1-TEST-HQ", got, "the HQ beats a nearer waypoint")

	got, _ = choosePost(probe, wps, none, "X1-TEST-HQ", map[string]bool{"X1-TEST-FAR": true})
	assert.Equal(t, "X1-TEST-FAR", got, "a hot waypoint beats the HQ")

	got, _ = choosePost(probe, wps, map[string]bool{"X1-TEST-HQ": true}, "X1-TEST-HQ", nil)
	assert.Equal(t, "X1-TEST-N1", got, "equal distance: symbol")

	got, _ = choosePost(probe, wps, map[string]bool{"X1-TEST-HQ": true, "X1-TEST-N1": true}, "X1-TEST-HQ", nil)
	assert.Equal(t, "X1-TEST-N2", got, "a watched waypoint is never chosen")

	transit := ship(named("P"), at("X1-TEST-HOME"), inTransit("X1-TEST-FAR", t0))
	got, _ = choosePost(transit, wps, map[string]bool{"X1-TEST-HQ": true}, "X1-TEST-HQ", nil)
	assert.Equal(t, "X1-TEST-FAR", got, "distance is from the destination in transit")

	all := map[string]bool{"X1-TEST-HQ": true, "X1-TEST-N1": true, "X1-TEST-N2": true, "X1-TEST-FAR": true}
	_, ok = choosePost(probe, wps, all, "X1-TEST-HQ", nil)
	assert.False(t, ok)
}

func probeFrame() fleet.Ship {
	sh := ship(named("P"), fuel(0, 0))
	sh.Cargo = fleet.Gauge{}
	return sh
}

func TestChooseRoleProbeFrame(t *testing.T) {
	tune := tunables.Defaults()
	targets := resolveTargets(tune, 4)
	assert.Equal(t, control.RoleProbe, chooseRole(probeFrame(), tune, true, targets, map[string]int{}))
	tune.AssignRoles = []string{control.RoleMiner}
	assert.Equal(t, control.RoleNone, chooseRole(probeFrame(), tune, true, targets, map[string]int{}))
	assert.Equal(t, control.RoleMiner, chooseRole(ship(mounts("MOUNT_MINING_LASER_I")), tune, true, targets, map[string]int{}))
}

func TestChooseRoleTraderOrHauler(t *testing.T) {
	tune := tunables.Defaults()
	hold := ship(named("H"))
	targets := map[string]int{"TRADER": 2, "HAULER": 1}
	assert.Equal(t, control.RoleTrader, chooseRole(hold, tune, true, targets, map[string]int{}))
	assert.Equal(t, control.RoleHauler, chooseRole(hold, tune, true, targets, map[string]int{"TRADER": 2}))
	assert.Equal(t, control.RoleTrader, chooseRole(hold, tune, true, map[string]int{"TRADER": 1, "HAULER": 1}, map[string]int{}), "tie")
	tune.AssignRoles = []string{control.RoleHauler}
	assert.Equal(t, control.RoleHauler, chooseRole(hold, tune, true, targets, map[string]int{}))
	tune.AssignRoles = []string{control.RoleTrader}
	assert.Equal(t, control.RoleTrader, chooseRole(hold, tune, true, targets, map[string]int{"TRADER": 9}))
}
