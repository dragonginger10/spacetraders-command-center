package automation

import (
	"testing"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
	"github.com/stretchr/testify/assert"
)

func TestMinerJettisonsJunk(t *testing.T) {
	s := snap(ship(at(C3), hold(40, item("IRON_ORE", 5), item("ICE_WATER", 7))))
	s.Tune.Junk = []string{"ICE_WATER"}
	m := Plan(control.RoleMiner, s)
	if m.Op != OpJettison || m.Good != "ICE_WATER" || m.Units != 7 || m.Detail != "Casting ICE_WATER into the void." {
		t.Fatalf("junk: %+v", m)
	}
}

func TestMinerFullTransfersToHauler(t *testing.T) {
	miner := ship(at(C3), hold(40, item("COPPER_ORE", 8), item("IRON_ORE", 30)))
	hauler := ship(named("HAUL-1"), at(C3), hold(60, item("IRON_ORE", 40)))
	s := snap(miner, others(hauler), role("SHIP-1", control.RoleMiner, control.ModeAuto), role("HAUL-1", control.RoleHauler, control.ModeAuto))
	m := Plan(control.RoleMiner, s)
	if m.Op != OpTransfer || m.Target != "HAUL-1" || m.Good != "IRON_ORE" || m.Units != 20 || m.Detail != "Passing cargo to HAUL-1." {
		t.Fatalf("transfer: %+v", m)
	}

	// A Manual hauler, a docked one, one elsewhere or a full one is passed over.
	cases := map[string]Snapshot{
		"manual": snap(miner, others(hauler), role("HAUL-1", control.RoleHauler, control.ModeManual)),
		"docked": snap(miner, others(ship(named("HAUL-1"), at(C3), docked(), hold(60))), role("HAUL-1", control.RoleHauler, control.ModeAuto)),
		"away":   snap(miner, others(ship(named("HAUL-1"), at(A1), hold(60))), role("HAUL-1", control.RoleHauler, control.ModeAuto)),
		"full":   snap(miner, others(ship(named("HAUL-1"), at(C3), hold(10, item("IRON_ORE", 10)))), role("HAUL-1", control.RoleHauler, control.ModeAuto)),
		"miner":  snap(miner, others(hauler), role("HAUL-1", control.RoleMiner, control.ModeAuto)),
	}
	for name, s := range cases {
		if m := Plan(control.RoleMiner, s); m.Op == OpTransfer {
			t.Errorf("%s: transferred %+v", name, m)
		}
	}
}

func TestMinerFullSellsWithoutHauler(t *testing.T) {
	s := snap(ship(at(C3), hold(40, item("IRON_ORE", 36))))
	m := Plan(control.RoleMiner, s)
	want(t, m, OpNavigate, B2)
	if m.Step != "to-market" {
		t.Fatalf("step = %q", m.Step)
	}
	// Below the threshold it keeps mining.
	m = Plan(control.RoleMiner, snap(ship(at(C3), hold(40, item("IRON_ORE", 35)))))
	want(t, m, OpExtract, C3)
	// Docked at a market that buys its cargo, it sells even when not full.
	m = Plan(control.RoleMiner, snap(ship(at(B2), docked(), hold(40, item("IRON_ORE", 5)))))
	want(t, m, OpSell, B2)
}

func TestMinerNoAsteroidIdles(t *testing.T) {
	m := Plan(control.RoleMiner, snap(ship(), waypoints(fixtureWaypoints()[:2]...)))
	if m.Op != OpIdle || m.Detail != "No asteroid is known." {
		t.Fatalf("no asteroid: %+v", m)
	}
}

func TestMinerSiphonsAtGasGiant(t *testing.T) {
	const giant = "X1-TEST-G1"
	wps := append(fixtureWaypoints(), world.Waypoint{Symbol: giant, System: "X1-TEST", Type: "GAS_GIANT"})
	siphoner := mounts("MOUNT_GAS_SIPHON_I")

	m := Plan(control.RoleMiner, snap(ship(at(C3), siphoner, hold(15)), waypoints(wps...)))
	want(t, m, OpNavigate, giant)
	m = Plan(control.RoleMiner, snap(ship(at(giant), siphoner, hold(15)), waypoints(wps...)))
	want(t, m, OpSiphon, giant)
	m = Plan(control.RoleMiner, snap(ship(at(giant), docked(), siphoner, hold(15)), waypoints(wps...)))
	want(t, m, OpOrbit, giant)
	m = Plan(control.RoleMiner, snap(ship(at(C3), siphoner, hold(15))))
	if m.Op != OpIdle || m.Detail != "No gas giant is known." {
		t.Fatalf("no gas giant: %+v", m)
	}
	assert.Equal(t, control.RoleMiner, chooseRole(ship(siphoner, hold(15)), snap(ship()).Tune, true, map[string]int{}, map[string]int{}))
}
