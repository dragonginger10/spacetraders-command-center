package automation

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// planTrader carries out a Trader's job: buy the good at the buy market in
// batches within the job's limits, carry it to the target and sell it, never
// waiting for prices to come back. A sell-off job sells whatever is aboard.
func planTrader(s Snapshot) Move {
	j := s.Job
	if j == nil {
		detail := "Awaiting a route."
		if s.Waiting != "" {
			detail = "Awaiting a route: " + s.Waiting + "."
		}
		return Move{Op: OpIdle, Step: "await-route", Detail: detail}
	}
	if j.Kind == JobSellOff {
		if m, done := sellHold(s, ""); !done {
			return m
		}
		return Move{Op: OpEndJob, Step: "end-job", Outcome: OutcomeSellOff, Detail: "Selling off the hold."}
	}
	if j.Phase == PhaseBuy {
		return traderBuy(s, *j)
	}
	return traderSell(s, *j)
}

// withCargo names the job's good aboard in a "Bound for" move of a Trader
// whose job is selling.
func withCargo(s Snapshot, m Move) Move {
	j := s.Job
	if j == nil || j.Kind != JobTrade || j.Phase != PhaseSell {
		return m
	}
	if n := heldUnits(s.Ship, j.Good); n > 0 && (m.Op == OpWait || m.Step == "to-sell") {
		m.Detail = fmt.Sprintf("Bound for %s with %d %s.", m.Waypoint, n, j.Good)
	}
	return m
}

// readMarket returns the move that brings the market copy at wp up to date
// (as sellHold does), or false when the copy may be traded on.
func readMarket(s Snapshot, wp string, move Move) (Move, bool) {
	m, ok := market(s, wp)
	if !ok {
		move.Op = OpMarket
		return move, true
	}
	age := s.Now.Sub(m.FetchedAt)
	if !m.Priced && age <= world.UnpricedRetry {
		move.Op, move.Until = OpWait, m.FetchedAt.Add(world.UnpricedRetry)
		return move, true
	}
	if !m.Priced || age > world.PriceTTL {
		move.Op = OpMarket
		return move, true
	}
	return Move{}, false
}

// latest is the trader's own last price when it is newer than the market
// copy, else the listed price: World keeps a copy for a minute, so it lags
// the trader's own trades.
func latest(j Job, m world.Market, listed, own int64) int64 {
	if own > 0 && j.LastTradeAt.After(m.FetchedAt) {
		return own
	}
	return listed
}

func traderBuy(s Snapshot, j Job) Move {
	detail := "Buying " + j.Good + " at " + j.BuyMarket + "."
	if m, done := travel(s, j.BuyMarket); !done {
		if m.Step == "travel" {
			m.Step = "to-buy"
		}
		return m
	}
	move := Move{Step: "buy", Waypoint: j.BuyMarket, Detail: detail}
	if !isDocked(s) {
		move.Op = OpDock
		return move
	}
	if m, wait := readMarket(s, j.BuyMarket, move); wait {
		return m
	}
	units, price, priced := buyUnits(s, j)
	if units > 0 {
		move.Op, move.Good, move.Units, move.Price = OpBuy, j.Good, units, price
		return move
	}
	if j.UnitsBought == 0 && heldUnits(s.Ship, j.Good) == 0 {
		// Only a price past the limit, or a market that stopped selling,
		// is the route's fault and cools it off.
		move.Op, move.Step, move.Outcome = OpEndJob, "end-job", OutcomeInterrupted
		if !priced {
			move.Outcome = OutcomeFailed
		}
		return move
	}
	move.Op, move.Step = OpEndBuy, "end-buy"
	return move
}

// buyUnits is the next batch: the free hold, at most the market's volume,
// within the job's spend limit and the credit reserve; 0 when the listing is
// gone or its price passes the job's MaxPrice; priced is false then.
func buyUnits(s Snapshot, j Job) (units int, price int64, priced bool) {
	m, _ := market(s, j.BuyMarket)
	g, ok := sells(m, j.Good)
	if !ok {
		return 0, 0, false
	}
	price = latest(j, m, g.Purchase, j.LastBuyPrice)
	if price <= 0 || risen(price) > j.MaxPrice {
		return 0, price, false
	}
	n := int64(s.Ship.Cargo.Capacity - s.Ship.Cargo.Current)
	if g.Volume > 0 {
		n = min(n, g.Volume)
	}
	n = min(n, (j.SpendLimit-j.SpentGoods)/risen(price), (s.Agent.Credits-s.Tune.CreditReserve)/risen(price))
	return int(max(n, 0)), price, true
}

func traderSell(s Snapshot, j Job) Move {
	detail := "Selling " + j.Good + " at " + j.Target + "."
	held := heldUnits(s.Ship, j.Good)
	if held == 0 {
		return Move{Op: OpEndJob, Step: "end-job", Waypoint: j.Target, Outcome: OutcomeDone, Detail: detail}
	}
	if m, done := travel(s, j.Target); !done {
		if m.Step == "travel" {
			m.Step = "to-sell"
		}
		return withCargo(s, m)
	}
	move := Move{Step: "sell", Waypoint: j.Target, Detail: detail}
	if !isDocked(s) {
		move.Op = OpDock
		return move
	}
	if m, wait := readMarket(s, j.Target, move); wait {
		return m
	}
	here, _ := market(s, j.Target)
	g, buysHere := buys(here, j.Good)
	sell := func() Move {
		units := held
		if g.Volume > 0 {
			units = min(units, int(g.Volume))
		}
		move.Op, move.Good, move.Units = OpSell, j.Good, units
		return move
	}
	if buysHere && g.Priced && latest(j, here, g.Sell, j.LastSellPrice) >= j.AvgCost() {
		return sell()
	}
	retarget := func(wp string) Move {
		move.Op, move.Step, move.Waypoint = OpRetarget, "retarget", wp
		return move
	}
	if !j.Retargeted {
		if wp, ok := bestSellMarket(s, j, true); ok {
			return retarget(wp)
		}
	}
	if buysHere {
		return sell() // at a loss: a trader never waits for prices
	}
	if wp, ok := bestSellMarket(s, j, false); ok {
		return retarget(wp)
	}
	return jettison(j.Good, held)
}

// bestSellMarket is the reachable market other than the target that buys
// the job's good for the most, then nearest, then by symbol. paying asks
// for a fresh market paying at least the average cost; without it any known
// price will do.
func bestSellMarket(s Snapshot, j Job, paying bool) (string, bool) {
	type cand struct {
		sym  string
		sell int64
		dist float64
	}
	from, _ := waypoint(s, s.Ship.Nav.Waypoint)
	var cands []cand
	for _, m := range reachableMarkets(s) {
		if m.Waypoint == j.Target {
			continue
		}
		g, ok := buys(m, j.Good)
		if !ok {
			continue
		}
		if paying && (!g.Priced || !m.Fresh(s.Now, s.Tune.PriceMaxAge) || g.Sell < j.AvgCost()) {
			continue
		}
		to, _ := waypoint(s, m.Waypoint)
		cands = append(cands, cand{m.Waypoint, g.Sell, world.Distance(from, to)})
	}
	if len(cands) == 0 {
		return "", false
	}
	best := slices.MinFunc(cands, func(a, b cand) int {
		return cmp.Or(cmp.Compare(b.sell, a.sell), cmp.Compare(a.dist, b.dist), cmp.Compare(a.sym, b.sym))
	})
	return best.sym, true
}

// priceRise is the percent a good's price may climb during one batch: a
// purchase moves the market, so the next batch costs more than the last
// transaction said. Batches are sized, and MaxPrice checked, at the risen
// price, so neither the reserve nor the price limit is passed.
const priceRise = 10

// risen is price after the largest rise one batch is allowed for, rounded
// up.
func risen(price int64) int64 { return (price*(100+priceRise) + 99) / 100 }
