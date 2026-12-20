package automation

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// The fake API's four markets, at the fake's coordinates.
func tradeWaypoints() []world.Waypoint {
	return []world.Waypoint{
		{Symbol: A1, System: sys, Type: "PLANET", X: 0, Y: 0, Traits: []string{"HEADQUARTERS", "MARKETPLACE", "SHIPYARD"}},
		{Symbol: B2, System: sys, Type: "MOON", X: 30, Y: 40, Traits: []string{"MARKETPLACE"}},
		{Symbol: F6, System: sys, Type: "ORBITAL_STATION", X: 50, Y: 10, Traits: []string{"MARKETPLACE"}},
		{Symbol: G7, System: sys, Type: "PLANET", X: -40, Y: -60, Traits: []string{"MARKETPLACE"}},
	}
}

func tg(sym, kind string, purchase, sell, volume int64) world.Good {
	return world.Good{Symbol: sym, Kind: kind, Purchase: purchase, Sell: sell, Volume: volume, Priced: true}
}

func pricedMarket(wp string, at time.Time, goods ...world.Good) world.Market {
	return world.Market{Waypoint: wp, Goods: goods, FetchedAt: at, PricedAt: at, Priced: true}
}

// tradeMarkets are the fake's markets, priced at t0.
func tradeMarkets() []world.Market {
	return []world.Market{
		pricedMarket(A1, t0, tg("FUEL", "EXCHANGE", 70, 68, 100), tg("IRON_ORE", "IMPORT", 80, 40, 60), tg("IRON", "IMPORT", 240, 120, 40)),
		pricedMarket(B2, t0, tg("IRON_ORE", "IMPORT", 90, 45, 60), tg("FUEL", "EXCHANGE", 75, 72, 100), tg("ALUMINUM", "EXCHANGE", 140, 130, 20)),
		pricedMarket(F6, t0, tg("ALUMINUM", "EXPORT", 100, 95, 20), tg("FUEL", "EXCHANGE", 72, 70, 100)),
		pricedMarket(G7, t0, tg("ALUMINUM", "IMPORT", 160, 150, 20)),
	}
}

func trader() fleet.Ship {
	return ship(named("T-1"), func(s *fleet.Ship) {
		s.Cargo = fleet.Gauge{Capacity: 80}
		s.Fuel = fleet.Gauge{Current: 600, Capacity: 600}
	})
}

func routeInput() routeIn {
	return routeIn{
		Now: t0.Add(time.Minute), Tune: tunables.Defaults(), Trader: trader(),
		Waypoints: tradeWaypoints(), Markets: tradeMarkets(), SpendLimit: 50_000, FuelPrice: 70,
	}
}

func routesOf(sc []scored) []Route {
	out := make([]Route, len(sc))
	for i, s := range sc {
		out[i] = s.Route
	}
	return out
}

var (
	f6g7 = Route{Good: "ALUMINUM", Buy: F6, Sell: G7}
	f6b2 = Route{Good: "ALUMINUM", Buy: F6, Sell: B2}
	b2g7 = Route{Good: "ALUMINUM", Buy: B2, Sell: G7}
)

func TestRankRoutesFixture(t *testing.T) {
	got := rankRoutes(routeInput())
	require.NotEmpty(t, got)
	assert.Equal(t, []Route{f6g7, f6b2}, routesOf(got), "B2 → G7 (7%) is dropped, and no FUEL route clears 10%")
	best := got[0]
	assert.Equal(t, 60, best.Units, "3 × volume 20")
	assert.Equal(t, int64(100), best.Purchase)
	assert.Equal(t, int64(150), best.Sell)
	assert.Equal(t, int64(136), best.MaxPrice, "150 × 100 / 110, the most that still makes a 10% margin")
	assert.Equal(t, int64(2000), best.BatchCost, "100 × min(volume 20, cargo 80)")
}

func TestRankRoutesFuelCost(t *testing.T) {
	in := routeInput()
	in.FuelPrice = 72
	best := rankRoutes(in)[0]
	from, _ := waypoint(Snapshot{Waypoints: in.Waypoints}, A1)
	buy, _ := waypoint(Snapshot{Waypoints: in.Waypoints}, F6)
	sell, _ := waypoint(Snapshot{Waypoints: in.Waypoints}, G7)
	t1, f1 := world.Travel(world.Distance(from, buy), 30, "CRUISE")
	t2, f2 := world.Travel(world.Distance(buy, sell), 30, "CRUISE")
	fuelCost := int64(math.Ceil(float64(f1+f2)/100)) * 72
	assert.Equal(t, int64(60*50)-fuelCost, best.Profit)
	hours := (t1 + t2 + 2*visitTime).Hours()
	assert.InDelta(t, float64(best.Profit)/hours, best.Score, 0.001)
}

func TestRankRoutesClaims(t *testing.T) {
	in := routeInput()
	in.Jobs = map[string]Job{"T-9": {Ship: "T-9", Kind: JobTrade, Good: "ALUMINUM", BuyMarket: F6, SellMarket: "X1-ELSE"}}
	assert.Empty(t, rankRoutes(in), "F6's ALUMINUM buy is claimed")

	in.Jobs = map[string]Job{"T-9": {Ship: "T-9", Kind: JobTrade, Good: "ALUMINUM", BuyMarket: "X1-ELSE", SellMarket: G7}}
	assert.Equal(t, []Route{f6b2}, routesOf(rankRoutes(in)), "G7's ALUMINUM sell is claimed")

	in.Jobs = map[string]Job{"T-9": {Ship: "T-9", Kind: JobSellOff, Phase: PhaseSell}}
	assert.Equal(t, []Route{f6g7, f6b2}, routesOf(rankRoutes(in)), "a sell-off claims nothing")
}

func TestRankRoutesFilters(t *testing.T) {
	cases := []struct {
		name string
		mod  func(in *routeIn)
		want []Route
	}{
		{"stale buy market", func(in *routeIn) { in.Now = t0.Add(time.Minute); in.Markets[2].PricedAt = t0.Add(-15 * time.Minute) }, nil},
		{"stale sell market", func(in *routeIn) { in.Markets[3].PricedAt = t0.Add(-20 * time.Minute) }, []Route{f6b2}},
		{"unpriced listing", func(in *routeIn) { in.Markets[3].Goods[0].Priced = false }, []Route{f6b2}},
		{"junk good", func(in *routeIn) { in.Tune.Junk = []string{"ALUMINUM"} }, nil},
		{"contract good", func(in *routeIn) { in.Avoid = map[string]bool{"ALUMINUM": true} }, nil},
		{"cooling route", func(in *routeIn) { in.Cooling = map[Route]bool{f6g7: true} }, []Route{f6b2}},
		{"min profit", func(in *routeIn) { in.Tune.MinProfit = 2_000 }, []Route{f6g7}},
		{"min margin", func(in *routeIn) { in.Tune.MinMargin = 35 }, []Route{f6g7}},
		{"margin 100 still leaves a price to pay", func(in *routeIn) { in.Tune.MinMargin = 100; in.Markets[3].Goods[0].Sell = 400 }, []Route{f6g7, b2g7}},
		{"low margin and profit floors", func(in *routeIn) { in.Tune.MinMargin, in.Tune.MinProfit = 5, 0 }, []Route{f6g7, f6b2}}, // b2g7: a 10% rise on its buy would pass MaxPrice
		{"spend limit below one batch", func(in *routeIn) { in.SpendLimit = 1_999 }, nil},
		{"other system", func(in *routeIn) { in.Waypoints[3].System = "X1-OTHER" }, []Route{f6b2}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := routeInput()
			c.mod(&in)
			assert.Equal(t, c.want, nilIfEmpty(routesOf(rankRoutes(in))))
		})
	}
}

func nilIfEmpty(r []Route) []Route {
	if len(r) == 0 {
		return nil
	}
	return r
}

func TestRankRoutesSpendLimitCapsUnits(t *testing.T) {
	in := routeInput()
	in.SpendLimit = 2_500
	in.Tune.MinProfit = 0
	got := rankRoutes(in)
	require.NotEmpty(t, got)
	assert.Equal(t, 25, got[0].Units)
}

func TestRankRoutesFromDestinationInTransit(t *testing.T) {
	in := routeInput()
	in.Trader = ship(named("T-1"), inTransit(F6, t0.Add(time.Hour)), func(s *fleet.Ship) { s.Cargo.Capacity = 80 })
	best := rankRoutes(in)[0]
	from, _ := waypoint(Snapshot{Waypoints: in.Waypoints}, F6)
	sell, _ := waypoint(Snapshot{Waypoints: in.Waypoints}, G7)
	_, f1 := world.Travel(1, 30, "CRUISE") // F6 to F6: the minimum distance
	_, f2 := world.Travel(world.Distance(from, sell), 30, "CRUISE")
	assert.Equal(t, int64(3000)-int64(math.Ceil(float64(f1+f2)/100))*70, best.Profit)
}

func TestFuelPrice(t *testing.T) {
	wps := tradeWaypoints()
	from, _ := waypoint(Snapshot{Waypoints: wps}, F6)
	now := t0.Add(time.Minute)
	maxAge := 15 * time.Minute

	assert.Equal(t, int64(72), fuelPrice(from, wps, tradeMarkets(), now, maxAge), "F6 itself is nearest")

	ms := tradeMarkets()
	ms[2].PricedAt = t0.Add(-time.Hour) // F6 stale
	assert.Equal(t, int64(75), fuelPrice(from, wps, ms, now, maxAge), "B2 is the nearest fresh seller")

	for i := range ms {
		ms[i].PricedAt = t0.Add(-time.Duration(i+1) * time.Hour)
	}
	assert.Equal(t, int64(70), fuelPrice(from, wps, ms, now, maxAge), "none fresh: the newest-priced seller (A1)")

	assert.Equal(t, int64(100), fuelPrice(from, wps, []world.Market{tradeMarkets()[3]}, now, maxAge), "no seller known")
}

func TestContractGoods(t *testing.T) {
	future := t0.Add(time.Hour)
	cs := []fleet.Contract{
		{ID: "a", Accepted: true, Deadline: future, Deliver: []fleet.Delivery{
			{Good: "IRON_ORE", Required: 10, Fulfilled: 3}, {Good: "COPPER", Required: 5, Fulfilled: 5},
		}},
		{ID: "b", Accepted: false, Deadline: future, Deliver: []fleet.Delivery{{Good: "ALUMINUM", Required: 1}}},
		{ID: "c", Accepted: true, Fulfilled: true, Deadline: future, Deliver: []fleet.Delivery{{Good: "QUARTZ", Required: 1}}},
		{ID: "d", Accepted: true, Deadline: t0.Add(-time.Hour), Deliver: []fleet.Delivery{{Good: "ICE", Required: 1}}},
	}
	assert.Equal(t, map[string]bool{"IRON_ORE": true}, contractGoods(cs, t0))
}

func TestFuelPriceStaysInSystem(t *testing.T) {
	wps := append(tradeWaypoints(), world.Waypoint{Symbol: "X1-OTHER-A1", System: "X1-OTHER", X: 50, Y: 11})
	from, _ := waypoint(Snapshot{Waypoints: wps}, F6)
	ms := append(tradeMarkets(), pricedMarket("X1-OTHER-A1", t0.Add(time.Minute), tg("FUEL", "EXPORT", 5, 4, 100)))
	ms[2].PricedAt = t0.Add(-time.Hour) // F6 stale: B2 (75) is the nearest fresh seller in the system
	assert.Equal(t, int64(75), fuelPrice(from, wps, ms, t0.Add(time.Minute), 15*time.Minute))
}

func TestMaxPriceKeepsMargin(t *testing.T) {
	for _, m := range []int{0, 10, 35, 100} {
		in := routeInput()
		in.Tune.MinMargin, in.Tune.MinProfit = m, 0
		in.Markets[3].Goods[0].Sell = 400
		for _, r := range rankRoutes(in) {
			assert.GreaterOrEqual(t, r.MaxPrice, r.Purchase, "margin %d: today's price is payable", m)
			assert.GreaterOrEqual(t, (r.Sell-r.MaxPrice)*100, int64(m)*r.MaxPrice, "margin %d: buying at MaxPrice still makes the margin", m)
		}
	}
}
