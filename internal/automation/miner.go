package automation

import (
	"slices"
	"strings"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

// planMiner casts out junk, passes a full hold to a waiting hauler or sells
// it, and otherwise mines, or siphons if it has a gas siphon instead.
func planMiner(s Snapshot) Move {
	for _, it := range s.Ship.Items {
		if it.Units > 0 && s.Tune.IsJunk(it.Symbol) {
			return jettison(it.Symbol, it.Units)
		}
	}
	if holdFull(s) {
		if m, ok := transferToHauler(s); ok {
			return m
		}
		if m, done := sellHold(s, ""); !done {
			return m
		}
	}
	if sellableHere(s, "") {
		if m, done := sellHere(s, ""); !done {
			return m
		}
	}
	if siphons(s.Ship) {
		return siphon(s)
	}
	if _, ok := miningSite(s); !ok {
		return Move{Op: OpIdle, Step: "idle", Detail: "No asteroid is known."}
	}
	return mine(s, "")
}

// transferToHauler passes the largest stack to an auto hauler in orbit at
// the same waypoint with room.
func transferToHauler(s Snapshot) (Move, bool) {
	sh := s.Ship
	if sh.Nav.Status != statusOrbit || len(sh.Items) == 0 {
		return Move{}, false
	}
	haulers := autoWithRole(s, control.RoleHauler)
	slices.SortFunc(haulers, func(a, b fleet.Ship) int { return strings.Compare(a.Symbol, b.Symbol) })
	for _, h := range haulers {
		room := h.Cargo.Capacity - h.Cargo.Current
		if h.Nav.Waypoint != sh.Nav.Waypoint || h.Nav.Status != statusOrbit || room <= 0 {
			continue
		}
		big := sh.Items[0]
		for _, it := range sh.Items[1:] {
			if it.Units > big.Units {
				big = it
			}
		}
		return Move{Op: OpTransfer, Step: "transfer", Waypoint: sh.Nav.Waypoint, Good: big.Symbol,
			Target: h.Symbol, Units: min(big.Units, room), Detail: "Passing cargo to " + h.Symbol + "."}, true
	}
	return Move{}, false
}
