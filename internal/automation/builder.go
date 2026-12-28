package automation

import (
	"math"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// planBuilder buys what the construction site still needs, with credits
// above the reserve only, and supplies it.
func planBuilder(s Snapshot) Move {
	if s.Site == nil || s.Site.IsComplete {
		if m, done := sellHold(s, ""); !done {
			return m
		}
		return Move{Op: OpIdle, Step: "idle", Detail: "Nothing is under construction."}
	}
	// What is already aboard goes first.
	for _, m := range s.Site.Materials {
		if m.Fulfilled < m.Required && heldUnits(s.Ship, m.Symbol) > 0 {
			return build(s, m)
		}
	}
	why := "The other builders carry all the site still needs."
	first := true
	for _, m := range s.Site.Materials {
		if stillNeeded(s, m) <= 0 {
			continue
		}
		mv := build(s, m)
		if mv.Op != OpIdle {
			return mv
		}
		if first {
			why, first = mv.Detail, false
		}
	}
	return Move{Op: OpIdle, Step: "idle", Detail: why}
}

// stillNeeded is how many units of m are neither supplied nor aboard
// another auto Builder, so two builders do not both buy them.
func stillNeeded(s Snapshot, m world.Material) int {
	n := m.Required - m.Fulfilled
	for _, sh := range autoWithRole(s, control.RoleBuilder) {
		if sh.Symbol != s.Ship.Symbol {
			n -= heldUnits(sh, m.Symbol)
		}
	}
	return n
}

// build is the next move toward supplying m: buy more while there is room
// and need, then carry it to the site.
func build(s Snapshot, m world.Material) Move {
	g := m.Symbol
	held := heldUnits(s.Ship, g)
	room := s.Ship.Cargo.Capacity - s.Ship.Cargo.Current
	full := s.Ship.Cargo.Capacity > 0 && room <= 0
	want := min(stillNeeded(s, m)-held, room)

	if held > 0 && (want <= 0 || full) {
		return supply(s, g, min(held, m.Required-m.Fulfilled))
	}
	if sellableHere(s, g) {
		if mv, done := sellHere(s, g); !done {
			return mv
		}
	}
	if full {
		if mv, done := sellHold(s, g); !done {
			return mv
		}
	}
	// A site pays nothing, so no price is too dear: the reserve is the limit.
	src := findSource(s, g, stillNeeded(s, m)-held, math.MaxInt64)
	why := src.why
	switch {
	case room <= 0:
		why = "No room in the hold for " + g + "."
	case src.buy != nil:
		mv := buy(s, *src.buy, g, want)
		if mv.Op != OpBuy {
			return mv
		}
		// The runner checks the credits again at this price before buying,
		// so plan no more than that check lets through.
		listed, _ := listing(*src.buy, g)
		mv.Price = listed.Purchase
		mv.Units = min(mv.Units, int((s.Agent.Credits-s.Tune.CreditReserve)/risen(mv.Price)))
		if mv.Units >= 1 {
			return mv
		}
		why = "Waiting on credits to buy " + g + " above the reserve."
	case src.scout != nil:
		return scout(s, *src.scout, g)
	}
	// Nothing more can be got for now: hand over what is aboard.
	if held > 0 {
		return supply(s, g, min(held, m.Required-m.Fulfilled))
	}
	return Move{Op: OpIdle, Step: "idle", Detail: why}
}

// supply heads to the site and hands units of good over, docked.
func supply(s Snapshot, good string, units int) Move {
	site := s.Site.Waypoint
	if m, done := goalTravel(s, site, "gate"); !done {
		return m
	}
	move := Move{Step: "supply", Waypoint: site, Detail: "Supplying " + good + " to " + site + "."}
	if !isDocked(s) {
		move.Op = OpDock
		return move
	}
	move.Op, move.Good, move.Units = OpSupply, good, units
	return move
}
