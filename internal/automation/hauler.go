package automation

import (
	"slices"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

// planHauler waits in orbit at the mining site for the miners' cargo and
// sells it when the hold is full or no miner is left to fill it.
func planHauler(s Snapshot) Move {
	site, hasSite := miningSite(s)
	cargo := s.Ship.Cargo.Current > 0
	// Siphoners work at a gas giant and sell for themselves.
	minerAtSite := hasSite && slices.ContainsFunc(autoWithRole(s, control.RoleMiner), func(m fleet.Ship) bool { return !siphons(m) })
	if holdFull(s) || (cargo && !minerAtSite) {
		if m, done := sellHold(s, ""); !done {
			return m
		}
	}
	if isDocked(s) && cargo {
		if _, ok := market(s, s.Ship.Nav.Waypoint); ok {
			if m, done := sellHere(s, ""); !done {
				return m
			}
		}
	}
	if !hasSite {
		return Move{Op: OpIdle, Step: "idle", Detail: "No asteroid is known."}
	}
	wait := "Waiting on the miners at " + site.Symbol + "."
	if m, done := travel(s, site.Symbol); !done {
		if m.Step == "travel" {
			m.Step = "to-site"
		}
		return m
	}
	if isDocked(s) {
		return Move{Op: OpOrbit, Step: "await", Waypoint: site.Symbol, Detail: wait}
	}
	return Move{Op: OpIdle, Step: "await", Waypoint: site.Symbol, Detail: wait}
}
