package automation

import (
	"math"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// canBuyFuel reports whether market sym sells FUEL and buying missing tank
// fuel there keeps the credits at or above the credit reserve. An unpriced
// market only asks for credits above the reserve.
func canBuyFuel(s Snapshot, sym string, missing int) bool {
	m, ok := market(s, sym)
	if !ok {
		return false
	}
	g, ok := listing(m, fuelGood)
	if !ok {
		return false
	}
	spare := s.Agent.Credits - s.Tune.CreditReserve
	if g.Purchase <= 0 {
		return spare > 0
	}
	return spare >= int64((missing+fuelPerUnit-1)/fuelPerUnit)*g.Purchase
}

// course is the first leg of the quickest way to a waypoint.
type course struct {
	stop  string // the waypoint to fly to next
	mode  string
	topUp bool // refuel here before leaving
}

// plotCourse finds the quickest way from from to to, filling the tank at
// every stop that sells FUEL within the credit reserve. A leg the tank
// cannot cover is drifted. It prefers to reach to with enough fuel to get
// back to a seller.
func plotCourse(s Snapshot, from, to world.Waypoint) course {
	sh := s.Ship
	tank := sh.Fuel.Capacity
	span := func(a, b world.Waypoint, mode string) (time.Duration, int) {
		return world.Travel(world.Distance(a, b), sh.Speed, mode)
	}

	var stops []world.Waypoint
	toSells := false
	for _, w := range s.Waypoints {
		if w.System != sh.Nav.System || !canBuyFuel(s, w.Symbol, tank) {
			continue
		}
		if w.Symbol == to.Symbol {
			toSells = true
		} else if w.Symbol != from.Symbol {
			stops = append(stops, w)
		}
	}
	here := sh.Fuel.Current < tank && canBuyFuel(s, from.Symbol, tank-sh.Fuel.Current)

	// home is the fuel needed to get from to to the nearest seller: 0 when
	// to sells it, or when no tank could make the way back.
	home := 0
	if !toSells {
		nearest := math.MaxInt
		for _, w := range s.Waypoints {
			if w.System == sh.Nav.System && w.Symbol != to.Symbol && canBuyFuel(s, w.Symbol, tank) {
				_, need := span(to, w, modeCruise)
				nearest = min(nearest, need)
			}
		}
		if nearest < tank {
			home = nearest
		}
	}

	// leg is the cost and mode of flying a to b with have fuel aboard.
	leg := func(a, b world.Waypoint, have int) (time.Duration, string) {
		// Arriving with too little to get back means drifting back later.
		stranded := func(used int) time.Duration {
			if b.Symbol != to.Symbol || home == 0 || have-used > home {
				return 0
			}
			slow, _ := span(to, a, modeDrift)
			fast, _ := span(to, a, modeCruise)
			return slow - fast
		}
		slow, used := span(a, b, modeDrift)
		cost, mode := slow+stranded(used), modeDrift
		// CRUISE never lands at 0 fuel.
		if t, need := span(a, b, modeCruise); need < have && t+stranded(need) <= cost {
			cost, mode = t+stranded(need), modeCruise
		}
		return cost, mode
	}

	start := sh.Fuel.Current
	if here {
		start = tank
	}
	nodes := append([]world.Waypoint{from}, append(stops, to)...)
	last := len(nodes) - 1
	best := make([]time.Duration, len(nodes))
	first := make([]int, len(nodes)) // the node after from on the way here
	done := make([]bool, len(nodes))
	for i := 1; i < len(nodes); i++ {
		best[i] = math.MaxInt64
	}
	for {
		u := -1
		for i := range nodes {
			if !done[i] && best[i] < math.MaxInt64 && (u < 0 || best[i] < best[u]) {
				u = i
			}
		}
		if u < 0 || u == last {
			break
		}
		done[u] = true
		have := tank
		if u == 0 {
			have = start
		}
		for v := 1; v < len(nodes); v++ {
			if done[v] {
				continue
			}
			cost, _ := leg(nodes[u], nodes[v], have)
			if t := best[u] + cost; t < best[v] {
				best[v], first[v] = t, first[u]
				if u == 0 {
					first[v] = v
				}
			}
		}
	}

	next := nodes[first[last]]
	cost, mode := leg(from, next, start)
	now, nowMode := leg(from, next, sh.Fuel.Current)
	return course{stop: next.Symbol, mode: mode, topUp: here && (now > cost || nowMode != mode)}
}
