package automation

import (
	"cmp"
	"slices"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const traitMarket = "MARKETPLACE"

// watchList is every waypoint of system with a market or a shipyard, once
// each, sorted by symbol.
func watchList(wps []world.Waypoint, system string) []world.Waypoint {
	var out []world.Waypoint
	for _, w := range wps {
		if w.System == system && (w.Has(traitMarket) || w.Has(traitShipyard)) {
			out = append(out, w)
		}
	}
	slices.SortFunc(out, func(a, b world.Waypoint) int { return cmp.Compare(a.Symbol, b.Symbol) })
	return out
}

// resolveTargets is each buyable role's target, with an auto probe target
// made the length of the watch list.
func resolveTargets(tune tunables.Tunables, watchCount int) map[string]int {
	out := make(map[string]int, len(tunables.Buyable))
	for _, r := range tunables.Buyable {
		out[r] = tune.Targets[r]
		if out[r] == tunables.TargetAuto {
			out[r] = watchCount
		}
	}
	return out
}

// boundCounts counts the ships in State bound to each role, Auto and Manual
// alike.
func boundCounts(ships []fleet.Ship, settings map[string]control.Setting) map[string]int {
	out := map[string]int{}
	for _, sh := range ships {
		if set, ok := settings[sh.Symbol]; ok && set.Role != control.RoleNone && set.Role != "" {
			out[set.Role]++
		}
	}
	return out
}

// buyOrder lists the roles short of their target in the order the
// commander buys for them: Probe first, then the largest share missing,
// ties in buyable order.
func buyOrder(targets, counts map[string]int) []string {
	var out []string
	for _, r := range tunables.Buyable {
		if targets[r] > 0 && targets[r]-counts[r] > 0 {
			out = append(out, r)
		}
	}
	share := func(r string) float64 { return float64(targets[r]-counts[r]) / float64(targets[r]) }
	rank := func(r string) int {
		if r == control.RoleProbe {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b string) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(share(b), share(a)))
	})
	return out
}

// choosePost is the unwatched watch-list waypoint of the probe's system
// with the lowest (tier, distance, symbol): tier 0 is hot, 1 the
// headquarters, 2 the rest. Distance is from the probe's waypoint, or its
// destination while in transit.
func choosePost(probe fleet.Ship, wps []world.Waypoint, watched map[string]bool, hq string, hot map[string]bool) (string, bool) {
	from := probe.Nav.Waypoint
	if probe.Nav.Status == statusTransit && probe.Nav.Destination != "" {
		from = probe.Nav.Destination
	}
	var here world.Waypoint
	for _, w := range wps {
		if w.Symbol == from {
			here = w
		}
	}
	tier := func(w world.Waypoint) int {
		switch {
		case hot[w.Symbol]:
			return 0
		case w.Symbol == hq:
			return 1
		}
		return 2
	}
	var best world.Waypoint
	found := false
	for _, w := range watchList(wps, probe.Nav.System) {
		if watched[w.Symbol] {
			continue
		}
		if !found || cmp.Or(
			cmp.Compare(tier(w), tier(best)),
			cmp.Compare(world.Distance(here, w), world.Distance(here, best)),
			cmp.Compare(w.Symbol, best.Symbol)) < 0 {
			best, found = w, true
		}
	}
	return best.Symbol, found
}

// chooseRole is the role auto-assign gives an unbound ship, or NONE. Each
// rule applies only when its role may be assigned: the first COMMAND ship
// with a hold is the Contractor, a ship with a mining laser or gas siphon
// a Miner, any other with a surveyor a Surveyor, one with neither hold nor
// laser a Probe, and any other with a hold the Trader or Hauler, whichever
// is further below its target (ties to Trader).
func chooseRole(sh fleet.Ship, tune tunables.Tunables, contractorTaken bool, targets, counts map[string]int) string {
	laser := hasMiningLaser(sh) || siphons(sh)
	hold := sh.Cargo.Capacity > 0
	switch {
	case tune.MayAssign(control.RoleContractor) && !contractorTaken && hold && sh.Role == "COMMAND":
		return control.RoleContractor
	case tune.MayAssign(control.RoleMiner) && laser:
		return control.RoleMiner
	case tune.MayAssign(control.RoleSurveyor) && !laser && hasSurveyor(sh):
		return control.RoleSurveyor
	case tune.MayAssign(control.RoleProbe) && !hold && !laser && !hasSurveyor(sh):
		return control.RoleProbe
	case !hold || laser || hasSurveyor(sh):
		return control.RoleNone
	}
	trader, hauler := tune.MayAssign(control.RoleTrader), tune.MayAssign(control.RoleHauler)
	switch {
	case trader && hauler:
		if targets[control.RoleHauler]-counts[control.RoleHauler] > targets[control.RoleTrader]-counts[control.RoleTrader] {
			return control.RoleHauler
		}
		return control.RoleTrader
	case trader:
		return control.RoleTrader
	case hauler:
		return control.RoleHauler
	}
	return control.RoleNone
}
