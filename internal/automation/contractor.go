package automation

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const procurement = "PROCUREMENT"

// planContractor takes and completes procurement pacts: it negotiates at
// the headquarters, then holds, buys or mines the contract good and
// delivers it.
func planContractor(s Snapshot) Move {
	pact, ok := activePact(s)
	if !ok {
		if offered(s) {
			return Move{Op: OpIdle, Step: "idle", Detail: "Awaiting a pact."}
		}
		hq := s.Agent.Headquarters
		if m, done := goalTravel(s, hq, "pact"); !done {
			return m
		}
		move := Move{Step: "pact", Waypoint: hq, Detail: "Seeking a pact at " + hq + "."}
		if !isDocked(s) {
			move.Op = OpDock
			return move
		}
		move.Op = OpNegotiate
		return move
	}
	var open *fleet.Delivery
	for i := range pact.Deliver {
		if pact.Deliver[i].Fulfilled < pact.Deliver[i].Required {
			open = &pact.Deliver[i]
			break
		}
	}
	if open == nil {
		return Move{Op: OpIdle, Step: "idle", Detail: "Awaiting the seal on " + pact.ID + "."}
	}
	g, dest, need := open.Good, open.Destination, open.Required-open.Fulfilled
	held := heldUnits(s.Ship, g)
	room := s.Ship.Cargo.Capacity - s.Ship.Cargo.Current
	full := s.Ship.Cargo.Capacity > 0 && room <= 0

	if held >= need || (held > 0 && full) {
		if m, done := goalTravel(s, dest, "deliver"); !done {
			return m
		}
		move := Move{Step: "deliver", Waypoint: dest, Detail: "Delivering " + g + " to " + dest + "."}
		if !isDocked(s) {
			move.Op = OpDock
			return move
		}
		move.Op, move.Good, move.Contract, move.Units = OpDeliver, g, pact.ID, min(held, need)
		return move
	}
	if sellableHere(s, g) {
		if m, done := sellHere(s, g); !done {
			return m
		}
	}
	if full {
		if m, done := sellHold(s, g); !done {
			return m
		}
	}
	if src, ok := chooseSource(s, g, need, room, pact.OnFulfilled); ok {
		if m, done := goalTravel(s, src.Waypoint, "source"); !done {
			return m
		}
		move := Move{Step: "source", Waypoint: src.Waypoint, Detail: "Buying " + g + " at " + src.Waypoint + "."}
		if !isDocked(s) {
			move.Op = OpDock
			return move
		}
		units := min(need-held, room)
		if gd, _ := listing(src, g); gd.Volume > 0 {
			units = min(units, int(gd.Volume))
		}
		move.Op, move.Good, move.Units = OpBuy, g, units
		return move
	}
	if hasMiningLaser(s.Ship) {
		if _, ok := miningSite(s); ok {
			return mine(s, g)
		}
	}
	return Move{Op: OpIdle, Step: "idle", Detail: "No source of " + g + " is known."}
}

// goalTravel is travel with its plain travel step renamed after the goal.
func goalTravel(s Snapshot, dest, goal string) (Move, bool) {
	m, done := travel(s, dest)
	if !done && m.Step == "travel" {
		m.Step = "to-" + goal
	}
	return m, done
}

// activePact is the accepted procurement pact to work. The API keeps an
// accepted pact past its deadline in the list; that one is lapsed.
func activePact(s Snapshot) (fleet.Contract, bool) {
	for _, c := range s.Contracts {
		if c.Type == procurement && live(c, s.Now) {
			return c, true
		}
	}
	return fleet.Contract{}, false
}

// live reports whether c is accepted, not fulfilled and not past its
// deadline.
func live(c fleet.Contract, now time.Time) bool {
	return c.Accepted && !c.Fulfilled && c.Deadline.After(now)
}

func offered(s Snapshot) bool {
	return slices.ContainsFunc(s.Contracts, func(c fleet.Contract) bool {
		return c.Type == procurement && !c.Accepted && !c.Fulfilled && c.AcceptBy.After(s.Now)
	})
}

func heldUnits(sh fleet.Ship, good string) int {
	n := 0
	for _, it := range sh.Items {
		if it.Symbol == good {
			n += it.Units
		}
	}
	return n
}

func hasMiningLaser(sh fleet.Ship) bool {
	return slices.ContainsFunc(sh.Mounts, func(m fleet.Mount) bool { return strings.HasPrefix(m.Symbol, "MOUNT_MINING_LASER") })
}

// chooseSource picks the market to buy good at: priced, selling it, cheap
// enough to profit and affordable above the reserve. The Prev source is
// kept while it qualifies; otherwise the cheapest, then nearest, then
// symbol.
func chooseSource(s Snapshot, good string, need, room int, reward int64) (world.Market, bool) {
	if room <= 0 {
		return world.Market{}, false
	}
	from, _ := waypoint(s, s.Ship.Nav.Waypoint)
	var cands []world.Market
	for _, m := range reachableMarkets(s) {
		g, ok := listing(m, good)
		if !ok || !g.Priced || (g.Kind != "EXPORT" && g.Kind != "EXCHANGE") {
			continue
		}
		if g.Purchase*int64(need) > reward || s.Agent.Credits-s.Tune.CreditReserve < g.Purchase*int64(min(need, room)) {
			continue
		}
		if (s.Prev.Step == "source" || s.Prev.Step == "to-source") && s.Prev.Waypoint == m.Waypoint {
			return m, true
		}
		cands = append(cands, m)
	}
	if len(cands) == 0 {
		return world.Market{}, false
	}
	price := func(m world.Market) int64 { g, _ := listing(m, good); return g.Purchase }
	dist := func(m world.Market) float64 { w, _ := waypoint(s, m.Waypoint); return world.Distance(from, w) }
	return slices.MinFunc(cands, func(a, b world.Market) int {
		return cmp.Or(cmp.Compare(price(a), price(b)), cmp.Compare(dist(a), dist(b)), cmp.Compare(a.Waypoint, b.Waypoint))
	}), true
}
