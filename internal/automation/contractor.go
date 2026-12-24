package automation

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const procurement = "PROCUREMENT"

// planContractor takes and completes procurement pacts: it negotiates at
// the headquarters, then buys the contract good (reading the price at a
// seller first when none is known), or mines it, and delivers it.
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
		return deliver(s, pact.ID, g, dest, min(held, need))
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
	src := findSource(s, g, need-held, pact.OnFulfilled)
	if room > 0 && src.buy != nil {
		return buy(s, *src.buy, g, min(need-held, room))
	}
	if room > 0 && src.scout != nil {
		return scout(s, *src.scout, g)
	}
	if minable(g) && hasMiningLaser(s.Ship) {
		if _, ok := miningSite(s); ok {
			return mine(s, g)
		}
	}
	// Nothing more can be got for now: hand over what is aboard.
	if held > 0 {
		return deliver(s, pact.ID, g, dest, min(held, need))
	}
	return Move{Op: OpIdle, Step: "idle", Detail: src.why}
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

// deliver heads to dest and hands units of good to the pact.
func deliver(s Snapshot, pact, good, dest string, units int) Move {
	if m, done := goalTravel(s, dest, "deliver"); !done {
		return m
	}
	move := Move{Step: "deliver", Waypoint: dest, Detail: "Delivering " + good + " to " + dest + "."}
	if !isDocked(s) {
		move.Op = OpDock
		return move
	}
	move.Op, move.Good, move.Contract, move.Units = OpDeliver, good, pact, units
	return move
}

// buy heads to the source market and buys up to want units of good, no more
// than one trade volume and what the credits above the reserve pay for. It
// reads a stale price again before spending on it.
func buy(s Snapshot, src world.Market, good string, want int) Move {
	if m, done := goalTravel(s, src.Waypoint, "source"); !done {
		return m
	}
	move := Move{Step: "source", Waypoint: src.Waypoint, Detail: "Buying " + good + " at " + src.Waypoint + "."}
	if !isDocked(s) {
		move.Op = OpDock
		return move
	}
	if s.Now.Sub(src.FetchedAt) > world.PriceTTL {
		move.Op = OpMarket
		return move
	}
	g, _ := listing(src, good)
	units := min(want, int((s.Agent.Credits-s.Tune.CreditReserve)/g.Purchase))
	if g.Volume > 0 {
		units = min(units, int(g.Volume))
	}
	move.Op, move.Good, move.Units = OpBuy, good, units
	return move
}

// scout heads to a seller of good and reads its prices.
func scout(s Snapshot, m world.Market, good string) Move {
	if mv, done := goalTravel(s, m.Waypoint, "scout"); !done {
		return mv
	}
	move := Move{Op: OpMarket, Step: "scout", Waypoint: m.Waypoint, Detail: "Reading the price of " + good + " at " + m.Waypoint + "."}
	// As in sellHold: World only fetches an unpriced copy again once it is
	// UnpricedRetry old.
	if !m.Priced && s.Now.Sub(m.FetchedAt) <= world.UnpricedRetry {
		move.Op, move.Until = OpWait, m.FetchedAt.Add(world.UnpricedRetry)
	}
	return move
}

// source is where to get more of a contract good: a market to buy at, a
// seller whose price is still to be read, or neither and why.
type source struct {
	buy, scout *world.Market
	why        string
}

// findSource picks the cheapest, then nearest seller of good where the
// remaining units cost no more than reward and one is affordable above the
// reserve. When no known price is worth paying, it picks the nearest seller
// with no known price. The Prev choice is kept while it qualifies.
func findSource(s Snapshot, good string, remaining int, reward int64) source {
	from, _ := waypoint(s, s.Ship.Nav.Waypoint)
	dist := func(m world.Market) float64 { w, _ := waypoint(s, m.Waypoint); return world.Distance(from, w) }
	price := func(m world.Market) int64 { g, _ := listing(m, good); return g.Purchase }
	var priced, worth, affordable, unpriced []world.Market
	for _, m := range reachableMarkets(s) {
		g, ok := listing(m, good)
		if !ok || (g.Kind != "EXPORT" && g.Kind != "EXCHANGE") {
			continue
		}
		if !g.Priced || g.Purchase <= 0 {
			// A market just read that shows no price has none to give.
			if !m.Priced || s.Now.Sub(m.FetchedAt) > world.PriceTTL {
				unpriced = append(unpriced, m)
			}
			continue
		}
		priced = append(priced, m)
		if g.Purchase*int64(remaining) > reward {
			continue
		}
		worth = append(worth, m)
		if g.Purchase <= s.Agent.Credits-s.Tune.CreditReserve {
			affordable = append(affordable, m)
		}
	}
	cheapest := func(a, b world.Market) int {
		return cmp.Or(cmp.Compare(price(a), price(b)), cmp.Compare(dist(a), dist(b)), cmp.Compare(a.Waypoint, b.Waypoint))
	}
	nearest := func(a, b world.Market) int {
		return cmp.Or(cmp.Compare(dist(a), dist(b)), cmp.Compare(a.Waypoint, b.Waypoint))
	}
	pick := func(cands []world.Market, step string, order func(a, b world.Market) int) *world.Market {
		for i := range cands {
			if (s.Prev.Step == step || s.Prev.Step == "to-"+step) && s.Prev.Waypoint == cands[i].Waypoint {
				return &cands[i]
			}
		}
		m := slices.MinFunc(cands, order)
		return &m
	}
	switch {
	case len(affordable) > 0:
		return source{buy: pick(affordable, "source", cheapest)}
	case len(worth) > 0:
		m := slices.MinFunc(worth, cheapest)
		return source{why: fmt.Sprintf("Waiting on credits: %s is %d at %s, with %d to keep in reserve.",
			good, price(m), m.Waypoint, s.Tune.CreditReserve)}
	case len(unpriced) > 0:
		return source{scout: pick(unpriced, "scout", nearest)}
	case len(priced) > 0:
		m := slices.MinFunc(priced, cheapest)
		return source{why: fmt.Sprintf("Too dear: %d %s cost about %d at %s, and the delivery pays %d.",
			remaining, good, price(m)*int64(remaining), m.Waypoint, reward)}
	}
	return source{why: "No market in this system sells " + good + "."}
}

// siphons reports whether the ship gathers gas rather than ore: it has a
// gas siphon and no mining laser.
func siphons(sh fleet.Ship) bool {
	return !hasMiningLaser(sh) && slices.ContainsFunc(sh.Mounts, func(m fleet.Mount) bool { return strings.HasPrefix(m.Symbol, "MOUNT_GAS_SIPHON") })
}

// minable reports whether extracting at an asteroid can yield good.
func minable(good string) bool {
	switch good {
	case "ICE_WATER", "AMMONIA_ICE", "QUARTZ_SAND", "SILICON_CRYSTALS", "PRECIOUS_STONES", "DIAMONDS":
		return true
	}
	return strings.HasSuffix(good, "_ORE")
}
