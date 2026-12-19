package automation

import (
	"testing"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
)

func withMiner() snapOpt {
	return func(s *Snapshot) {
		others(ship(named("MINE-1"), at(C3)))(s)
		role("MINE-1", control.RoleMiner, control.ModeAuto)(s)
	}
}

func TestHaulerWaitsAtSite(t *testing.T) {
	m := Plan(control.RoleHauler, snap(ship(at(C3), hold(60, item("IRON_ORE", 10))), withMiner()))
	if m.Op != OpIdle || m.Detail != "Waiting on the miners at X1-TEST-C3." {
		t.Fatalf("at site: %+v", m)
	}
	m = Plan(control.RoleHauler, snap(ship(hold(60)), withMiner()))
	want(t, m, OpNavigate, C3)
	m = Plan(control.RoleHauler, snap(ship(at(C3), docked(), hold(60)), withMiner()))
	want(t, m, OpOrbit, C3)
}

func TestHaulerFullSells(t *testing.T) {
	m := Plan(control.RoleHauler, snap(ship(at(C3), hold(60, item("IRON_ORE", 54))), withMiner()))
	want(t, m, OpNavigate, B2)
	m = Plan(control.RoleHauler, snap(ship(at(B2), docked(), hold(60, item("IRON_ORE", 20))), withMiner()))
	want(t, m, OpSell, B2)
}

func TestHaulerSellsWhenNoMiner(t *testing.T) {
	m := Plan(control.RoleHauler, snap(ship(at(C3), hold(60, item("IRON_ORE", 5)))))
	want(t, m, OpNavigate, B2)
	// A Manual miner does not count.
	s := snap(ship(at(C3), hold(60, item("IRON_ORE", 5))), withMiner(), role("MINE-1", control.RoleMiner, control.ModeManual))
	want(t, Plan(control.RoleHauler, s), OpNavigate, B2)
	// Empty with no miner: it still goes to the site and waits.
	m = Plan(control.RoleHauler, snap(ship(at(C3), hold(60))))
	if m.Op != OpIdle || m.Detail != "Waiting on the miners at X1-TEST-C3." {
		t.Fatalf("empty, no miner: %+v", m)
	}
}
