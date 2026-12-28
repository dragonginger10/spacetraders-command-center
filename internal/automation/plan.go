package automation

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// Nav statuses.
const (
	statusTransit = "IN_TRANSIT"
	statusOrbit   = "IN_ORBIT"
	statusDocked  = "DOCKED"
)

// Flight modes.
const (
	modeCruise = "CRUISE"
	modeDrift  = "DRIFT"
)

const fuelGood = "FUEL"

// arrivalSlack is added to a ship's arrival before it is woken.
const arrivalSlack = time.Second

// Plan returns the next move for a ship with the given role.
func Plan(role string, s Snapshot) Move {
	switch role {
	case control.RoleMiner, control.RoleHauler, control.RoleContractor, control.RoleProbe, control.RoleTrader, control.RoleSurveyor, control.RoleBuilder:
	default:
		return Move{Op: OpIdle, Step: "idle", Detail: "Unbound."}
	}
	if s.Ship.Nav.Status == statusTransit {
		if role == control.RoleTrader {
			return withCargo(s, transitWait(s))
		}
		return transitWait(s)
	}
	switch role {
	case control.RoleMiner:
		return planMiner(s)
	case control.RoleProbe:
		return planProbe(s)
	case control.RoleTrader:
		return planTrader(s)
	case control.RoleHauler:
		return planHauler(s)
	case control.RoleSurveyor:
		return planSurveyor(s)
	case control.RoleBuilder:
		return planBuilder(s)
	default:
		return planContractor(s)
	}
}

// transitWait waits out a trip. It keeps the previous step when that step
// was bound for the same destination, so a goal survives the wait.
func transitWait(s Snapshot) Move {
	nav := s.Ship.Nav
	step, dest, via := "travel", nav.Destination, ""
	switch {
	case s.Prev.Step != "" && s.Prev.Via == nav.Destination:
		step, dest, via = s.Prev.Step, s.Prev.Waypoint, s.Prev.Via
	case s.Prev.Step != "" && s.Prev.Waypoint == nav.Destination:
		step = s.Prev.Step
	}
	return Move{Op: OpWait, Step: step, Waypoint: dest, Via: via,
		Detail: bound(dest, via), Until: nav.Arrival.Add(arrivalSlack)}
}

// bound is the detail of a trip to dest, by way of via when it is set.
func bound(dest, via string) string {
	if via == "" {
		return "Bound for " + dest + "."
	}
	return "Bound for " + dest + " by way of " + via + "."
}

func waypoint(s Snapshot, sym string) (world.Waypoint, bool) {
	for _, w := range s.Waypoints {
		if w.Symbol == sym {
			return w, true
		}
	}
	return world.Waypoint{}, false
}

func market(s Snapshot, sym string) (world.Market, bool) {
	for _, m := range s.Markets {
		if m.Waypoint == sym {
			return m, true
		}
	}
	return world.Market{}, false
}

func listing(m world.Market, good string) (world.Good, bool) {
	for _, g := range m.Goods {
		if g.Symbol == good {
			return g, true
		}
	}
	return world.Good{}, false
}

// reachableMarkets are the markets at known waypoints of the ship's system:
// the only ones the ship may sell at.
func reachableMarkets(s Snapshot) []world.Market {
	var out []world.Market
	for _, m := range s.Markets {
		if w, ok := waypoint(s, m.Waypoint); ok && w.System == s.Ship.Nav.System {
			out = append(out, m)
		}
	}
	return out
}

// buys reports whether the market takes good: it imports or exchanges it.
func buys(m world.Market, good string) (world.Good, bool) {
	g, ok := listing(m, good)
	return g, ok && (g.Kind == "IMPORT" || g.Kind == "EXCHANGE")
}

func isDocked(s Snapshot) bool { return s.Ship.Nav.Status == statusDocked }

// below reports whether g is under pct percent full; an empty gauge
// capacity never is.
func below(g fleet.Gauge, pct int) bool {
	return g.Capacity > 0 && g.Current*100 < pct*g.Capacity
}

// holdFull reports whether the hold is at least SellAt percent full.
func holdFull(s Snapshot) bool {
	c := s.Ship.Cargo
	return c.Capacity > 0 && c.Current*100 >= s.Tune.SellAt*c.Capacity
}

// refuelHere returns a refuel move when the ship is docked at a market
// that sells FUEL, its tank is below RefuelAt percent and filling it keeps
// the credit reserve.
func refuelHere(s Snapshot) (Move, bool) {
	here := s.Ship.Nav.Waypoint
	if !isDocked(s) || !below(s.Ship.Fuel, s.Tune.RefuelAt) {
		return Move{}, false
	}
	if !canBuyFuel(s, here, s.Ship.Fuel.Capacity-s.Ship.Fuel.Current) {
		return Move{}, false
	}
	return Move{Op: OpRefuel, Step: "refuel", Waypoint: here, Detail: "Refueling at " + here + "."}, true
}

// travel returns the next move toward dest, or done when the ship is there.
// It never leaves the ship's system. A trip longer than the tank stops to
// refuel on the way.
func travel(s Snapshot, dest string) (Move, bool) {
	sh := s.Ship
	if sh.Nav.Status == statusTransit {
		return transitWait(s), false
	}
	if sh.Nav.Waypoint == dest {
		return Move{}, true
	}
	to, ok := waypoint(s, dest)
	if !ok || to.System != sh.Nav.System {
		return Move{Op: OpIdle, Step: "idle", Waypoint: dest, Detail: "No course to " + dest + " is known."}, false
	}
	if m, ok := refuelHere(s); ok {
		// A stop on the way keeps the goal, so it survives the refuel.
		if s.Prev.Waypoint == dest {
			m.Step, m.Waypoint = "travel", dest
		}
		return m, false
	}
	c := course{stop: dest, mode: modeCruise}
	if sh.Fuel.Capacity > 0 {
		from, _ := waypoint(s, sh.Nav.Waypoint)
		from.Symbol = sh.Nav.Waypoint
		c = plotCourse(s, from, to)
	}
	via := c.stop
	if via == dest {
		via = ""
	}
	move := Move{Step: "travel", Waypoint: dest, Via: via, Detail: bound(dest, via)}
	switch {
	case c.topUp && isDocked(s):
		move.Op, move.Detail = OpRefuel, "Refueling at "+sh.Nav.Waypoint+"."
	case c.topUp:
		move.Op = OpDock
	case isDocked(s):
		move.Op = OpOrbit
	case sh.Nav.FlightMode != c.mode:
		move.Op, move.Mode = OpFlightMode, c.mode
	default:
		move.Op = OpNavigate
	}
	return move, false
}

// miningSite is the asteroid with deposits nearest the headquarters, then
// by symbol, so every miner and hauler picks the same one.
func miningSite(s Snapshot) (world.Waypoint, bool) {
	return nearestHQ(s, func(w world.Waypoint) bool {
		return strings.Contains(w.Type, "ASTEROID") && slices.ContainsFunc(w.Traits, func(t string) bool { return strings.HasSuffix(t, "_DEPOSITS") })
	})
}

// nearestHQ is the matching waypoint nearest the headquarters, then by
// symbol.
func nearestHQ(s Snapshot, match func(world.Waypoint) bool) (world.Waypoint, bool) {
	hq, hasHQ := waypoint(s, s.Agent.Headquarters)
	dist := func(w world.Waypoint) float64 {
		if !hasHQ {
			return 0
		}
		return world.Distance(hq, w)
	}
	var best world.Waypoint
	found := false
	for _, w := range s.Waypoints {
		if !match(w) {
			continue
		}
		if !found || dist(w) < dist(best) || (dist(w) == dist(best) && w.Symbol < best.Symbol) {
			best, found = w, true
		}
	}
	return best, found
}

// sellHold sells or casts out everything aboard except keep. It returns
// done once nothing is left to sell and the tank is seen to.
func sellHold(s Snapshot, keep string) (Move, bool) {
	var held []fleet.CargoItem
	for _, it := range s.Ship.Items {
		if it.Symbol != keep && it.Units > 0 {
			held = append(held, it)
		}
	}
	// Goods no known market buys are cast out first, wherever the ship is.
	for _, it := range held {
		if !slices.ContainsFunc(reachableMarkets(s), func(m world.Market) bool { _, ok := buys(m, it.Symbol); return ok }) {
			return jettison(it.Symbol, it.Units), false
		}
	}
	dest, ok := chooseMarket(s, held)
	if !ok {
		if m, ok := refuelHere(s); ok {
			m.Step = "sell"
			return m, false
		}
		return Move{}, true
	}
	if m, done := travel(s, dest); !done {
		if m.Step == "travel" {
			m.Step = "to-market"
		}
		return m, false
	}
	move := Move{Step: "sell", Waypoint: dest, Detail: "Selling at " + dest + "."}
	if !isDocked(s) {
		move.Op = OpDock
		return move, false
	}
	m, _ := market(s, dest)
	// Mirror world's refetch rule, so OpMarket always leads to a fetch: an
	// unpriced copy is fetched again only once it is UnpricedRetry old.
	age := s.Now.Sub(m.FetchedAt)
	if !m.Priced && age <= world.UnpricedRetry {
		move.Op, move.Until = OpWait, m.FetchedAt.Add(world.UnpricedRetry)
		return move, false
	}
	if !m.Priced || age > world.PriceTTL {
		move.Op = OpMarket
		return move, false
	}
	for _, it := range held {
		g, ok := buys(m, it.Symbol)
		if !ok {
			continue
		}
		units := it.Units
		if g.Volume > 0 && int64(units) > g.Volume {
			units = int(g.Volume)
		}
		move.Op, move.Good, move.Units = OpSell, it.Symbol, units
		return move, false
	}
	// Unreachable: a chosen market buys at least one held good.
	return Move{}, true
}

// chooseMarket picks where to sell held: the Prev market while it still
// buys something held, else the highest value, then nearest, then symbol.
func chooseMarket(s Snapshot, held []fleet.CargoItem) (string, bool) {
	type cand struct {
		sym   string
		value int64
		dist  float64
	}
	from, _ := waypoint(s, s.Ship.Nav.Waypoint)
	var cands []cand
	for _, m := range reachableMarkets(s) {
		var value int64
		trades := false
		for _, it := range held {
			g, ok := buys(m, it.Symbol)
			if !ok {
				continue
			}
			trades = true
			if g.Priced {
				value += int64(it.Units) * g.Sell
			}
		}
		if !trades {
			continue
		}
		if (s.Prev.Step == "to-market" || s.Prev.Step == "sell") && s.Prev.Waypoint == m.Waypoint {
			return m.Waypoint, true
		}
		to, _ := waypoint(s, m.Waypoint)
		cands = append(cands, cand{m.Waypoint, value, world.Distance(from, to)})
	}
	if len(cands) == 0 {
		return "", false
	}
	best := slices.MinFunc(cands, func(a, b cand) int {
		return cmp.Or(cmp.Compare(b.value, a.value), cmp.Compare(a.dist, b.dist), cmp.Compare(a.sym, b.sym))
	})
	return best.sym, true
}

func jettison(good string, units int) Move {
	return Move{Op: OpJettison, Step: "jettison", Good: good, Units: units,
		Detail: "Casting " + good + " into the void."}
}

// mine returns the next move toward extracting at the mining site,
// preferring surveys rich in prefer.
func mine(s Snapshot, prefer string) Move {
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
	move := Move{Step: "mine", Waypoint: site.Symbol, Detail: "Mining at " + site.Symbol + "."}
	if isDocked(s) {
		move.Op = OpOrbit
		return move
	}
	live := liveSurveys(s, site.Symbol)
	if len(live) == 0 && hasSurveyor(s.Ship) {
		move.Op, move.Step, move.Detail = OpSurvey, "survey", "Surveying "+site.Symbol+"."
	} else {
		move.Op, move.Survey = OpExtract, bestSurvey(s, live, prefer)
	}
	if cd := s.Ship.Cooldown; cd != nil && cd.Expires.After(s.Now) {
		move.Op, move.Until, move.Survey = OpWait, cd.Expires, ""
	}
	return move
}

// siphon returns the next move toward siphoning at the gas giant nearest
// the headquarters.
func siphon(s Snapshot) Move {
	site, ok := nearestHQ(s, func(w world.Waypoint) bool { return w.Type == "GAS_GIANT" })
	if !ok {
		return Move{Op: OpIdle, Step: "idle", Detail: "No gas giant is known."}
	}
	if m, done := travel(s, site.Symbol); !done {
		if m.Step == "travel" {
			m.Step = "to-site"
		}
		return m
	}
	move := Move{Op: OpSiphon, Step: "mine", Waypoint: site.Symbol, Detail: "Siphoning at " + site.Symbol + "."}
	if isDocked(s) {
		move.Op = OpOrbit
		return move
	}
	if cd := s.Ship.Cooldown; cd != nil && cd.Expires.After(s.Now) {
		move.Op, move.Until = OpWait, cd.Expires
	}
	return move
}

func liveSurveys(s Snapshot, site string) []world.Survey {
	var out []world.Survey
	for _, sv := range s.Surveys {
		if sv.Waypoint == site && sv.Expires.After(s.Now) {
			out = append(out, sv)
		}
	}
	return out
}

// bestSurvey is the survey with the most prefer deposits, else the most
// deposits that are not junk; ties go to the one expiring latest. It
// returns "" when no survey offers anything.
func bestSurvey(s Snapshot, live []world.Survey, prefer string) string {
	pick := func(score func(string) bool) string {
		var best world.Survey
		bestN := 0
		for _, sv := range live {
			n := 0
			for _, d := range sv.Deposits {
				if score(d) {
					n++
				}
			}
			if n > bestN || (n == bestN && n > 0 && sv.Expires.After(best.Expires)) {
				best, bestN = sv, n
			}
		}
		return best.Signature
	}
	if prefer != "" {
		if sig := pick(func(d string) bool { return d == prefer }); sig != "" {
			return sig
		}
	}
	return pick(func(d string) bool { return !s.Tune.IsJunk(d) })
}

// autoWithRole lists the other fleet ships bound to role in auto mode.
func autoWithRole(s Snapshot, role string) []fleet.Ship {
	var out []fleet.Ship
	for _, sh := range s.Fleet {
		if sh.Symbol == s.Ship.Symbol {
			continue
		}
		if set, ok := s.Settings[sh.Symbol]; ok && set.Role == role && set.Mode == control.ModeAuto {
			out = append(out, sh)
		}
	}
	return out
}

// sellableHere reports whether the ship is docked at a market that buys a
// held good other than keep.
func sellableHere(s Snapshot, keep string) bool {
	if !isDocked(s) {
		return false
	}
	m, ok := market(s, s.Ship.Nav.Waypoint)
	if !ok {
		return false
	}
	return slices.ContainsFunc(s.Ship.Items, func(it fleet.CargoItem) bool {
		_, ok := buys(m, it.Symbol)
		return ok && it.Units > 0 && it.Symbol != keep
	})
}

// sellHere is sellHold for a ship docked at a market: the market it stands
// at wins while it buys anything held, so it never leaves for a better one.
func sellHere(s Snapshot, keep string) (Move, bool) {
	s.Prev = Move{Step: "sell", Waypoint: s.Ship.Nav.Waypoint}
	return sellHold(s, keep)
}
