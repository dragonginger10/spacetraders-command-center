package automation

import (
	"slices"
	"strings"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

// planSurveyor waits at the mining site and surveys it after every
// cooldown, for the miners to extract with.
func planSurveyor(s Snapshot) Move {
	if !hasSurveyor(s.Ship) {
		return Move{Op: OpIdle, Step: "idle", Detail: "No surveyor is mounted."}
	}
	site, ok := miningSite(s)
	if !ok {
		return Move{Op: OpIdle, Step: "idle", Detail: "No asteroid is known."}
	}
	if m, done := travel(s, site.Symbol); !done {
		if m.Step == "travel" {
			m.Step = "to-site"
		}
		return m
	}
	move := Move{Op: OpSurvey, Step: "survey", Waypoint: site.Symbol, Detail: "Surveying " + site.Symbol + "."}
	if isDocked(s) {
		move.Op = OpOrbit
		return move
	}
	if cd := s.Ship.Cooldown; cd != nil && cd.Expires.After(s.Now) {
		move.Op, move.Until = OpWait, cd.Expires
	}
	return move
}

func hasSurveyor(sh fleet.Ship) bool {
	return slices.ContainsFunc(sh.Mounts, func(m fleet.Mount) bool { return strings.HasPrefix(m.Symbol, "MOUNT_SURVEYOR") })
}
