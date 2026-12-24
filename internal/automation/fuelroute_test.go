package automation

import (
	"strings"
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const (
	start = "X1-TEST-S0"
	mid   = "X1-TEST-S1"
	far   = "X1-TEST-S2"
)

// line is three waypoints 80 apart: with a tank of 100 the far one is only
// in CRUISE reach by way of the middle one.
func line(opts ...snapOpt) []snapOpt {
	return append([]snapOpt{waypoints(
		world.Waypoint{Symbol: start, System: sys},
		world.Waypoint{Symbol: mid, System: sys, X: 80},
		world.Waypoint{Symbol: far, System: sys, X: 160},
	), markets(fuelAt(start), fuelAt(mid))}, opts...)
}

func fuelAt(wp string) world.Market {
	return world.Market{Waypoint: wp, Priced: true, Goods: []world.Good{
		{Symbol: fuelGood, Kind: "EXCHANGE", Purchase: 100, Priced: true},
	}}
}

func TestTravelHopsBetweenFuelStops(t *testing.T) {
	m, _ := travel(snap(ship(at(start)), line()...), far)
	want(t, m, OpNavigate, far)
	if m.Via != mid || m.Detail != "Bound for "+far+" by way of "+mid+"." {
		t.Fatalf("first leg: %+v", m)
	}

	// In transit the goal is kept.
	arr := t0.Add(time.Minute)
	w, _ := travel(snap(ship(at(start), inTransit(mid, arr)), line(prev(Move{Step: "to-market", Waypoint: far, Via: mid}))...), far)
	if w.Op != OpWait || w.Step != "to-market" || w.Waypoint != far || w.Via != mid {
		t.Fatalf("in transit: %+v", w)
	}

	// At the stop: dock, refuel, carry on.
	m, _ = travel(snap(ship(at(mid), fuel(20, 100)), line()...), far)
	if m.Op != OpDock {
		t.Fatalf("at the stop in orbit: %+v", m)
	}
	m, _ = travel(snap(ship(at(mid), fuel(20, 100), docked()), line(prev(Move{Waypoint: far}))...), far)
	want(t, m, OpRefuel, far)
	m, _ = travel(snap(ship(at(mid), docked()), line()...), far)
	if m.Op != OpOrbit {
		t.Fatalf("full at the stop: %+v", m)
	}
}

func TestTravelKeepsTheCreditReserve(t *testing.T) {
	// A full tank costs 100, which would break the reserve of 30000.
	m, _ := travel(snap(ship(at(start), fuel(20, 100)), line(credits(30_050))...), far)
	if m.Op != OpFlightMode || m.Mode != modeDrift || m.Via != "" {
		t.Fatalf("cannot afford fuel: %+v", m)
	}
	m, _ = travel(snap(ship(at(start), docked(), fuel(20, 100)), line(credits(30_050))...), far)
	if m.Op != OpOrbit {
		t.Fatalf("docked and cannot afford fuel: %+v", m)
	}
}

func TestTravelKeepsFuelToGetBack(t *testing.T) {
	// From the stop, the far end is 80 away: 100 fuel reaches it but
	// cannot come back, and no tank can do better, so it flies anyway.
	m, _ := travel(snap(ship(at(mid)), line()...), far)
	want(t, m, OpNavigate, far)
}

// Applying each move in turn must reach the far end, not loop.
func TestTravelReachesAFarDestination(t *testing.T) {
	sh, last := ship(at(start), fuel(40, 100)), Move{}
	var ops []string
	for range 20 {
		s := snap(sh, line(prev(last))...)
		m, done := travel(s, far)
		if done {
			got := strings.Join(ops, " ")
			if want := "dock refuel orbit navigate dock refuel orbit navigate"; got != want {
				t.Fatalf("moves = %q, want %q", got, want)
			}
			return
		}
		ops, last = append(ops, m.Op), m
		switch m.Op {
		case OpDock:
			sh.Nav.Status = "DOCKED"
		case OpOrbit:
			sh.Nav.Status = statusOrbit
		case OpRefuel:
			sh.Fuel.Current = sh.Fuel.Capacity
		case OpNavigate:
			next := m.Waypoint
			if m.Via != "" {
				next = m.Via
			}
			sh.Nav.Waypoint, sh.Fuel.Current = next, sh.Fuel.Current-80
		default:
			t.Fatalf("unexpected move %+v", m)
		}
	}
	t.Fatalf("never arrived: %v", ops)
}
