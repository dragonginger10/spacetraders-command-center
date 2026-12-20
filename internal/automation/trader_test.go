package automation

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

// tsnap is a Trader's snapshot in the fake's four-market system, a minute
// after the markets were priced, with job (nil for none).
func tsnap(sh fleet.Ship, job *Job, opts ...snapOpt) Snapshot {
	s := snap(sh, append([]snapOpt{waypoints(tradeWaypoints()...), markets(tradeMarkets()...)}, opts...)...)
	s.Now = t0.Add(time.Minute)
	s.Agent.Credits = 175_000
	s.Job = job
	return s
}

// hauler is an empty light hauler in orbit at wp.
func hauler(wp string, opts ...shipOpt) fleet.Ship {
	return ship(append([]shipOpt{named("T-1"), at(wp), hold(80), fuel(600, 600)}, opts...)...)
}

func buyJob() *Job {
	j := aluJob("T-1")
	j.MaxPrice = 136
	return &j
}

func sellJob(bought int, spent int64) *Job {
	j := buyJob()
	j.Phase, j.UnitsBought, j.SpentGoods = PhaseSell, bought, spent
	return j
}

func wantMove(t *testing.T, got Move, want Move) {
	t.Helper()
	got.Until = time.Time{}
	assert.Equal(t, want, got)
}

func TestTraderNoJobIdles(t *testing.T) {
	m := Plan(control.RoleTrader, tsnap(hauler(A1), nil))
	assert.Equal(t, Move{Op: OpIdle, Step: "await-route", Detail: "Awaiting a route."}, m)
}

func TestTraderFliesToBuyMarket(t *testing.T) {
	m := planTrader(tsnap(hauler(A1), buyJob()))
	wantMove(t, m, Move{Op: OpNavigate, Step: "to-buy", Waypoint: F6, Detail: "Bound for " + F6 + "."})
}

func TestTraderDocksToBuy(t *testing.T) {
	m := planTrader(tsnap(hauler(F6), buyJob()))
	wantMove(t, m, Move{Op: OpDock, Step: "buy", Waypoint: F6, Detail: "Buying ALUMINUM at " + F6 + "."})
}

func TestTraderReadsStaleMarket(t *testing.T) {
	s := tsnap(hauler(F6, docked()), buyJob())
	s.Now = t0.Add(2 * time.Minute)
	m := planTrader(s)
	wantMove(t, m, Move{Op: OpMarket, Step: "buy", Waypoint: F6, Detail: "Buying ALUMINUM at " + F6 + "."})
}

func TestTraderBuysBatch(t *testing.T) {
	m := planTrader(tsnap(hauler(F6, docked()), buyJob()))
	wantMove(t, m, Move{Op: OpBuy, Step: "buy", Waypoint: F6, Good: "ALUMINUM", Units: 20, Price: 100, Detail: "Buying ALUMINUM at " + F6 + "."})
}

func TestTraderBuyCappedBySpendLimit(t *testing.T) {
	j := buyJob()
	j.SpentGoods = 50_000 - 1_500
	m := planTrader(tsnap(hauler(F6, docked()), j))
	assert.Equal(t, OpBuy, m.Op)
	assert.Equal(t, 13, m.Units, "1,500 at 100 plus the rise a batch can bring (110)")
}

func TestTraderBatchKeepsReserve(t *testing.T) {
	s := tsnap(hauler(F6, docked()), buyJob())
	s.Agent.Credits = 31_000
	m := planTrader(s)
	assert.Equal(t, OpBuy, m.Op)
	assert.Equal(t, 9, m.Units, "1,000 above the reserve at 110, the price a rise can bring")

	s.Agent.Credits = 30_050
	assert.Equal(t, OpEndJob, planTrader(s).Op, "nothing bought and nothing affordable")

	j := buyJob()
	j.UnitsBought, j.SpentGoods = 20, 2_000
	s = tsnap(hauler(F6, docked(), hold(80, item("ALUMINUM", 20))), j)
	s.Agent.Credits = 30_050
	assert.Equal(t, OpEndBuy, planTrader(s).Op)
}

func TestTraderUsesTransactionPrice(t *testing.T) {
	j := buyJob()
	j.MaxPrice = 135
	j.UnitsBought, j.SpentGoods, j.LastBuyPrice, j.LastTradeAt = 20, 2_000, 140, t0.Add(30*time.Second)
	sh := hauler(F6, docked(), hold(80, item("ALUMINUM", 20)))
	m := planTrader(tsnap(sh, j))
	assert.Equal(t, OpEndBuy, m.Op, "the market copy (100) is older than the last buy (140)")

	s := tsnap(sh, j)
	s.Markets[2].FetchedAt, s.Markets[2].PricedAt = t0.Add(45*time.Second), t0.Add(45*time.Second)
	assert.Equal(t, OpBuy, planTrader(s).Op, "a copy read after the last buy wins")
}

func TestTraderBoughtNothingFails(t *testing.T) {
	j := buyJob()
	j.MaxPrice = 99
	m := planTrader(tsnap(hauler(F6, docked()), j))
	wantMove(t, m, Move{Op: OpEndJob, Step: "end-job", Waypoint: F6, Outcome: OutcomeFailed,
		Detail: "Buying ALUMINUM at " + F6 + "."})
}

func TestTraderFullHoldEndsBuying(t *testing.T) {
	j := buyJob()
	j.UnitsBought, j.SpentGoods = 80, 8_000
	m := planTrader(tsnap(hauler(F6, docked(), hold(80, item("ALUMINUM", 80))), j))
	assert.Equal(t, OpEndBuy, m.Op)
	assert.Equal(t, "end-buy", m.Step)
}

func TestTraderTransitDetail(t *testing.T) {
	sh := hauler(F6, hold(80, item("ALUMINUM", 40)), inTransit(G7, t0.Add(time.Hour)))
	m := Plan(control.RoleTrader, tsnap(sh, sellJob(40, 4_000)))
	assert.Equal(t, OpWait, m.Op)
	assert.Equal(t, "Bound for X1-TEST-G7 with 40 ALUMINUM.", m.Detail)

	m = Plan(control.RoleTrader, tsnap(sh, buyJob()))
	assert.Equal(t, "Bound for X1-TEST-G7.", m.Detail, "still buying: the plain copy")
}

func TestTraderFliesToSellWithCargoDetail(t *testing.T) {
	sh := hauler(F6, hold(80, item("ALUMINUM", 40)))
	m := planTrader(tsnap(sh, sellJob(40, 4_000)))
	wantMove(t, m, Move{Op: OpNavigate, Step: "to-sell", Waypoint: G7, Detail: "Bound for X1-TEST-G7 with 40 ALUMINUM."})
}

func TestTraderSellsAtOrAboveCost(t *testing.T) {
	sh := hauler(G7, docked(), hold(80, item("ALUMINUM", 40)))
	m := planTrader(tsnap(sh, sellJob(40, 4_000)))
	wantMove(t, m, Move{Op: OpSell, Step: "sell", Waypoint: G7, Good: "ALUMINUM", Units: 20, Detail: "Selling ALUMINUM at " + G7 + "."})
}

func TestTraderRetargetsWhenBelowCost(t *testing.T) {
	sh := hauler(G7, docked(), hold(80, item("ALUMINUM", 40)))
	s := tsnap(sh, sellJob(40, 4_000))
	s.Markets[3].Goods[0].Sell = 90
	wantMove(t, planTrader(s), Move{Op: OpRetarget, Step: "retarget", Waypoint: B2, Detail: "Selling ALUMINUM at " + G7 + "."})

	s.Markets[1].PricedAt = t0.Add(-time.Hour) // B2 stale
	m := planTrader(s)
	assert.Equal(t, OpSell, m.Op, "no fresh market pays cost: sell at a loss")
	assert.Equal(t, G7, m.Waypoint)
}

func TestTraderSellsAtLossAfterRetarget(t *testing.T) {
	j := sellJob(40, 4_000)
	j.Target, j.Retargeted = B2, true
	s := tsnap(hauler(B2, docked(), hold(80, item("ALUMINUM", 40))), j)
	s.Markets[1].Goods[2].Sell = 90
	m := planTrader(s)
	assert.Equal(t, OpSell, m.Op)
	assert.Equal(t, B2, m.Waypoint)
}

func TestTraderTargetBuysNothing(t *testing.T) {
	j := sellJob(40, 4_000)
	j.Target, j.Retargeted = F6, true // F6 only exports ALUMINUM
	s := tsnap(hauler(F6, docked(), hold(80, item("ALUMINUM", 40))), j)
	m := planTrader(s)
	assert.Equal(t, OpRetarget, m.Op)
	assert.Equal(t, G7, m.Waypoint, "the market paying most, at any age")
}

func TestTraderSoldOutEndsDone(t *testing.T) {
	j := sellJob(40, 4_000)
	j.UnitsSold, j.Earned = 40, 6_000
	m := planTrader(tsnap(hauler(G7, docked()), j))
	wantMove(t, m, Move{Op: OpEndJob, Step: "end-job", Waypoint: G7, Outcome: OutcomeDone, Detail: "Selling ALUMINUM at " + G7 + "."})
}

func TestTraderSellOff(t *testing.T) {
	job := &Job{Ship: "T-1", Kind: JobSellOff, Phase: PhaseSell}
	sh := hauler(B2, docked(), hold(80, item("IRON_ORE", 10))) // B2 pays most for IRON_ORE
	m := planTrader(tsnap(sh, job))
	assert.Equal(t, OpSell, m.Op)
	assert.Equal(t, "IRON_ORE", m.Good)

	m = planTrader(tsnap(hauler(A1, docked()), job))
	assert.Equal(t, OpEndJob, m.Op)
	assert.Equal(t, OutcomeSellOff, m.Outcome)
}

func TestTraderHeldGoodsCountAsBought(t *testing.T) {
	// The batch landed but its record was lost: the goods aboard still count.
	s := tsnap(hauler(F6, docked(), hold(80, item("ALUMINUM", 20))), buyJob())
	s.Agent.Credits = 30_050
	assert.Equal(t, OpEndBuy, planTrader(s).Op)
}

func TestTraderShortOfCreditsIsNotTheRoutesFault(t *testing.T) {
	s := tsnap(hauler(F6, docked()), buyJob())
	s.Agent.Credits = 30_050
	m := planTrader(s)
	assert.Equal(t, OpEndJob, m.Op)
	assert.Equal(t, OutcomeInterrupted, m.Outcome, "no cool-off for a route the fleet could not pay for")
}

func TestTraderBuyCarriesPrice(t *testing.T) {
	m := planTrader(tsnap(hauler(F6, docked()), buyJob()))
	assert.Equal(t, int64(100), m.Price)
}

func TestTraderStopsBeforeARiseWouldPassMaxPrice(t *testing.T) {
	j := buyJob() // MaxPrice 136
	j.UnitsBought, j.SpentGoods = 20, 2_400
	j.LastBuyPrice, j.LastTradeAt = 125, t0.Add(30*time.Second) // newer than the market copy
	m := planTrader(tsnap(hauler(F6, docked(), hold(80, item("ALUMINUM", 20))), j))
	assert.Equal(t, OpEndBuy, m.Op, "125 rising 10% would pass 136")
}
