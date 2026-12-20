package automation

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// Route estimate constants.
const (
	// estimateBatches is how many tradeVolume batches the estimate assumes
	// a market takes at each end before its price runs away.
	estimateBatches = 3
	// visitTime is the allowance for docking and trading at one market.
	visitTime = 2 * time.Minute
	// defaultFuelPrice is the price of one market FUEL unit when no market
	// selling it is known.
	defaultFuelPrice = 100
	// fuelPerUnit is how many ship fuel units one market FUEL unit fills.
	fuelPerUnit = 100
)

// sells reports whether the market sells good to us: it exports or
// exchanges it, with a purchase price.
func sells(m world.Market, good string) (world.Good, bool) {
	g, ok := listing(m, good)
	return g, ok && g.Priced && (g.Kind == "EXPORT" || g.Kind == "EXCHANGE")
}

// fuelPrice is FUEL's purchase price at the nearest fresh market selling it,
// else at the newest-priced market selling it at any age, else
// defaultFuelPrice.
func fuelPrice(from world.Waypoint, wps []world.Waypoint, markets []world.Market, now time.Time, maxAge time.Duration) int64 {
	var (
		near, newest         world.Good
		nearDist             = math.Inf(1)
		newestAt             time.Time
		haveNear, haveNewest bool
	)
	for _, m := range markets {
		g, ok := sells(m, fuelGood)
		if !ok {
			continue
		}
		if wp, ok := waypoint(Snapshot{Waypoints: wps}, m.Waypoint); !ok || wp.System != from.System {
			continue
		}
		if !haveNewest || m.PricedAt.After(newestAt) {
			newest, newestAt, haveNewest = g, m.PricedAt, true
		}
		if !m.Fresh(now, maxAge) {
			continue
		}
		to, ok := waypoint(Snapshot{Waypoints: wps}, m.Waypoint)
		if !ok || to.System != from.System {
			continue
		}
		if d := world.Distance(from, to); d < nearDist {
			near, nearDist, haveNear = g, d, true
		}
	}
	switch {
	case haveNear:
		return near.Purchase
	case haveNewest:
		return newest.Purchase
	}
	return defaultFuelPrice
}

// contractGoods are the goods still owed on every live accepted contract.
func contractGoods(contracts []fleet.Contract, now time.Time) map[string]bool {
	out := map[string]bool{}
	for _, c := range contracts {
		if !live(c, now) {
			continue
		}
		for _, d := range c.Deliver {
			if d.Fulfilled < d.Required {
				out[d.Good] = true
			}
		}
	}
	return out
}

// routeIn is what rankRoutes weighs for one trader.
type routeIn struct {
	Now        time.Time
	Tune       tunables.Tunables
	Trader     fleet.Ship
	Waypoints  []world.Waypoint
	Markets    []world.Market
	Avoid      map[string]bool // goods the open contract needs
	Cooling    map[Route]bool
	Jobs       map[string]Job
	SpendLimit int64
	FuelPrice  int64
}

// scored is a route that passed, with its estimate.
type scored struct {
	Route
	Purchase, Sell      int64
	Units               int
	Profit              int64
	Score               float64 // credits per hour
	MaxPrice, BatchCost int64
}

// rankRoutes returns every route the trader may take, best first.
func rankRoutes(in routeIn) []scored {
	sh := in.Trader
	snap := Snapshot{Waypoints: in.Waypoints}
	fromSym := sh.Nav.Waypoint
	if sh.Nav.Status == statusTransit {
		fromSym = sh.Nav.Destination
	}
	from, _ := waypoint(snap, fromSym)

	type claim struct{ good, market string }
	buying, selling := map[claim]bool{}, map[claim]bool{}
	for _, j := range in.Jobs {
		if j.Kind == JobTrade {
			buying[claim{j.Good, j.BuyMarket}] = true
			selling[claim{j.Good, j.SellMarket}] = true
		}
	}

	type side struct {
		m  world.Market
		wp world.Waypoint
	}
	var fresh []side
	for _, m := range in.Markets {
		wp, ok := waypoint(snap, m.Waypoint)
		if ok && wp.System == sh.Nav.System && m.Fresh(in.Now, in.Tune.PriceMaxAge) {
			fresh = append(fresh, side{m, wp})
		}
	}

	var out []scored
	for _, b := range fresh {
		for _, bg := range b.m.Goods {
			good := bg.Symbol
			if _, ok := sells(b.m, good); !ok || bg.Purchase <= 0 || in.Avoid[good] || in.Tune.IsJunk(good) || buying[claim{good, b.m.Waypoint}] {
				continue
			}
			for _, s := range fresh {
				if s.m.Waypoint == b.m.Waypoint || selling[claim{good, s.m.Waypoint}] {
					continue
				}
				sg, ok := buys(s.m, good)
				if !ok || !sg.Priced {
					continue
				}
				r := Route{Good: good, Buy: b.m.Waypoint, Sell: s.m.Waypoint}
				if in.Cooling[r] {
					continue
				}
				if (sg.Sell-bg.Purchase)*100 < int64(in.Tune.MinMargin)*bg.Purchase {
					continue
				}
				units := min(int64(sh.Cargo.Capacity), in.SpendLimit/bg.Purchase,
					estimateBatches*bg.Volume, estimateBatches*sg.Volume)
				if units < 1 {
					continue
				}
				t1, f1 := world.Travel(world.Distance(from, b.wp), sh.Speed, modeCruise)
				t2, f2 := world.Travel(world.Distance(b.wp, s.wp), sh.Speed, modeCruise)
				fuelCost := int64((f1+f2+fuelPerUnit-1)/fuelPerUnit) * in.FuelPrice
				profit := units*(sg.Sell-bg.Purchase) - fuelCost
				if profit < in.Tune.MinProfit {
					continue
				}
				// The most a unit may cost and still make MinMargin on sell.
				maxPrice := sg.Sell * 100 / int64(100+in.Tune.MinMargin)
				if maxPrice < risen(bg.Purchase) {
					continue
				}
				batch := bg.Purchase * min(bg.Volume, int64(sh.Cargo.Capacity))
				if in.SpendLimit < batch {
					continue
				}
				hours := (t1 + t2 + 2*visitTime).Hours()
				out = append(out, scored{
					Route: r, Purchase: bg.Purchase, Sell: sg.Sell, Units: int(units), Profit: profit,
					Score: float64(profit) / hours, MaxPrice: maxPrice, BatchCost: batch,
				})
			}
		}
	}
	slices.SortFunc(out, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(b.Profit, a.Profit),
			cmp.Compare(a.Good, b.Good), cmp.Compare(a.Buy, b.Buy), cmp.Compare(a.Sell, b.Sell))
	})
	return out
}
