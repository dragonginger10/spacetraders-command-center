package automation

import (
	"database/sql"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const (
	trader1 = "EXISTING-3"
	trader2 = "EXISTING-4"
)

func traderFake(sym, wp string, items ...fakest.Item) fakest.Ship {
	return fakest.Ship{Symbol: sym, Role: "HAULER", Status: "IN_ORBIT", Waypoint: wp,
		Departure: t0, Arrival: t0, FuelCurrent: 600, FuelMax: 600, CargoMax: 80, Items: items}
}

// newTradeEnv is the fixture with the given traders bound as auto Traders
// and every market of the system priced now.
func newTradeEnv(t *testing.T, credits int64, traders ...fakest.Ship) *cenv {
	t.Helper()
	e := newCenv(t, both(withCredits(credits), withShips(traders...)))
	for _, sh := range traders {
		e.setRole(sh.Symbol, control.RoleTrader, control.ModeAuto)
	}
	e.seedMarkets(e.clk.Now(), nil)
	return e
}

// seedMarkets stores the fake's markets as priced at at, with change
// applied first when set.
func (e *renv) seedMarkets(at time.Time, change func(m *world.Market)) {
	e.t.Helper()
	for _, m := range tradeMarkets() {
		if change != nil {
			change(&m)
		}
		e.seedMarket(m, at)
	}
}

func (e *renv) seedMarket(m world.Market, at time.Time) {
	e.t.Helper()
	q := e.st.Q
	require.NoError(e.t, q.PutMarketFetch(e.ctx, db.PutMarketFetchParams{Waypoint: m.Waypoint, FetchedAt: at}))
	require.NoError(e.t, q.PutMarketPricedAt(e.ctx, db.PutMarketPricedAtParams{PricedAt: sql.NullTime{Time: at, Valid: true}, Waypoint: m.Waypoint}))
	for _, g := range m.Goods {
		require.NoError(e.t, q.UpsertGoodPriced(e.ctx, db.UpsertGoodPricedParams{
			Waypoint: m.Waypoint, Good: g.Symbol, Kind: g.Kind,
			Purchase: sql.NullInt64{Int64: g.Purchase, Valid: true}, Sell: sql.NullInt64{Int64: g.Sell, Valid: true},
			Supply: sql.NullString{String: "MODERATE", Valid: true}, Activity: sql.NullString{String: "WEAK", Valid: true},
			Volume: sql.NullInt64{Int64: g.Volume, Valid: true},
		}))
	}
}

func (e *cenv) trade(credits int64) {
	e.t.Helper()
	tune, err := e.d.Tunables.Load(e.ctx)
	require.NoError(e.t, err)
	acted, err := e.c.trade(e.ctx, tune, credits)
	require.NoError(e.t, err)
	assert.False(e.t, acted, "the trade step never ends the pass")
	e.noSharedClaims()
}

func (e *cenv) jobs() map[string]Job {
	e.t.Helper()
	all, err := e.d.Jobs.All(e.ctx)
	require.NoError(e.t, err)
	return all
}

// noSharedClaims checks no two trade jobs buy, or sell, one good at one
// market.
func (e *cenv) noSharedClaims() {
	e.t.Helper()
	buys, sells := map[[2]string]string{}, map[[2]string]string{}
	for sym, j := range e.jobs() {
		if j.Kind != JobTrade {
			continue
		}
		b, s := [2]string{j.Good, j.BuyMarket}, [2]string{j.Good, j.SellMarket}
		assert.Empty(e.t, buys[b], "%s and %s both buy %v", sym, buys[b], b)
		assert.Empty(e.t, sells[s], "%s and %s both sell %v", sym, sells[s], s)
		buys[b], sells[s] = sym, sym
	}
}

// drain returns the job changes and trade results published so far.
func drain(ch <-chan bus.Event) (changes []string, results []TradeResult) {
	for {
		select {
		case ev := <-ch:
			switch p := ev.Payload.(type) {
			case JobChange:
				if ev.Type == EventJob {
					changes = append(changes, p.Ship)
				}
			case TradeResult:
				if ev.Type == EventTrade {
					results = append(results, p)
				}
			}
		default:
			return
		}
	}
}

func TestTradeAssignsBestRoute(t *testing.T) {
	e := newTradeEnv(t, 175_000, traderFake(trader1, A1))
	ch, unsub := e.d.Bus.Subscribe(64)
	defer unsub()
	e.trade(175_000)
	j, ok := e.jobs()[trader1]
	require.True(t, ok)
	assert.Equal(t, Route{Good: "ALUMINUM", Buy: F6, Sell: G7}, j.Route())
	assert.Equal(t, JobTrade, j.Kind)
	assert.Equal(t, PhaseBuy, j.Phase)
	assert.Equal(t, G7, j.Target)
	assert.EqualValues(t, 136, j.MaxPrice, "150 × 100 / 110")
	assert.EqualValues(t, 50_000, j.SpendLimit, "min(50,000, 175,000 − 30,000)")
	changes, _ := drain(ch)
	assert.Equal(t, []string{trader1}, changes)

	e.trade(175_000)
	changes, _ = drain(ch)
	assert.Empty(t, changes, "a kept job publishes nothing")

	e = newTradeEnv(t, 60_000, traderFake(trader1, A1))
	e.trade(60_000)
	assert.EqualValues(t, 30_000, e.jobs()[trader1].SpendLimit, "min(50,000, 60,000 − 30,000)")
}

func TestTradeClaimsSpreadTraders(t *testing.T) {
	e := newTradeEnv(t, 175_000, traderFake(trader1, A1), traderFake(trader2, A1))
	e.trade(175_000)
	jobs := e.jobs()
	assert.Equal(t, Route{Good: "ALUMINUM", Buy: F6, Sell: G7}, jobs[trader1].Route())
	assert.NotContains(t, jobs, trader2, "every other route shares F6's buy or G7's sell")

	e.seedMarkets(e.clk.Now(), func(m *world.Market) {
		if m.Waypoint == B2 {
			for i := range m.Goods {
				if m.Goods[i].Symbol == "ALUMINUM" {
					m.Goods[i].Sell = 200
				}
			}
		}
	})
	e.trade(175_000)
	assert.NotContains(t, e.jobs(), trader2, "B2 now pays well, but only F6 sells cheaper, and F6 is claimed")

	e.setRole(trader1, control.RoleTrader, control.ModeManual)
	e.trade(175_000)
	jobs = e.jobs()
	assert.NotContains(t, jobs, trader1)
	require.Contains(t, jobs, trader2, "the freed route goes to the second trader at the same check")
	assert.Equal(t, F6, jobs[trader2].BuyMarket)
}

func TestTradeSkipsContractGood(t *testing.T) {
	e := newTradeEnv(t, 175_000, traderFake(trader1, A1))
	e.srv.PutContract(agentSym, fakest.Contract{ID: "EXISTING-contract-9", Faction: "COSMIC", Type: "PROCUREMENT",
		Accepted: true, Deadline: t0.Add(48 * time.Hour), TradeSymbol: "ALUMINUM", Destination: G7,
		UnitsRequired: 50, OnAccepted: 1000, OnFulfilled: 9000})
	e.loadContracts()
	e.trade(175_000)
	assert.NotContains(t, e.jobs(), trader1, "every route carries the contract's good")
}

func TestTradeCoolOff(t *testing.T) {
	for _, c := range []struct {
		ago  time.Duration
		want string
	}{{10 * time.Minute, B2}, {31 * time.Minute, G7}} {
		e := newTradeEnv(t, 175_000, traderFake(trader1, A1))
		finishWith(t, e.d.Jobs, e.ctx, "GHOST", 90, OutcomeDone, e.clk.Now().Add(-c.ago))
		e.trade(175_000)
		j := e.jobs()[trader1]
		assert.Equal(t, F6, j.BuyMarket, "ended %s ago", c.ago)
		assert.Equal(t, c.want, j.SellMarket, "ended %s ago", c.ago)
	}
}

// ironJob holds spend for ship on a route that claims nothing ALUMINUM.
func ironJob(ship string, limit int64) Job {
	return Job{Ship: ship, Kind: JobTrade, Phase: PhaseBuy, Good: "IRON", BuyMarket: A1, SellMarket: B2, Target: B2,
		MaxPrice: 300, SpendLimit: limit, StartedAt: t0}
}

func TestTradeSpendLimitFromHolds(t *testing.T) {
	e := newTradeEnv(t, 80_000, traderFake(trader1, A1), traderFake(trader2, A1))
	require.NoError(t, e.d.Jobs.Start(e.ctx, ironJob(trader1, 30_000)))
	e.trade(80_000)
	assert.EqualValues(t, 20_000, e.jobs()[trader2].SpendLimit, "80,000 − 30,000 reserve − 30,000 held")

	e = newTradeEnv(t, 40_000, traderFake(trader1, A1), traderFake(trader2, A1))
	require.NoError(t, e.d.Jobs.Start(e.ctx, ironJob(trader1, 30_000)))
	e.trade(40_000)
	assert.NotContains(t, e.jobs(), trader2, "nothing left above the reserve and the hold")
}

func buyHauler(t *testing.T, credits int64, held int64) *cenv {
	t.Helper()
	e := newCenv(t, withCredits(credits))
	e.tune(func(tu *tunables.Tunables) {
		tu.Targets = map[string]int{"PROBE": 0, "TRADER": 1, "MINER": 0, "HAULER": 0}
	})
	if held > 0 {
		require.NoError(t, e.d.Jobs.Start(e.ctx, ironJob("GHOST", held)))
	}
	tune, err := e.d.Tunables.Load(e.ctx)
	require.NoError(t, err)
	_, err = e.c.buy(e.ctx, tune, credits)
	require.NoError(t, err)
	return e
}

func TestBuyCountsHolds(t *testing.T) {
	e := buyHauler(t, 160_000, 50_000)
	assert.Zero(t, e.count(http.MethodPost, buyPath), "160,000 − 50,000 held − 100,000 leaves less than the reserve")
	e = buyHauler(t, 160_000, 0)
	assert.Equal(t, 1, e.count(http.MethodPost, buyPath))
}

func TestPurchaseRechecksLiveCredits(t *testing.T) {
	e := newCenv(t, withCredits(110_000))
	e.tune(func(tu *tunables.Tunables) {
		tu.Targets = map[string]int{"PROBE": 0, "TRADER": 1, "MINER": 0, "HAULER": 0}
	})
	tune, err := e.d.Tunables.Load(e.ctx)
	require.NoError(t, err)
	_, err = e.c.buy(e.ctx, tune, 1_000_000) // credits read before a trader spent them
	require.NoError(t, err)
	assert.Zero(t, e.count(http.MethodPost, buyPath), "the live 110,000 pays 100,000 but not the 30,000 reserve too")
}

func TestHotWaypointsFromJobs(t *testing.T) {
	e := newCenv(t, nil)
	e.setRole(probeShip, control.RoleProbe, control.ModeAuto)
	j := aluJob("GHOST")
	j.Target = B2
	require.NoError(t, e.d.Jobs.Start(e.ctx, j))
	assert.Equal(t, map[string]bool{F6: true, G7: true, B2: true}, e.c.hotWaypoints())
	e.postProbes()
	post := e.posts()[probeShip]
	assert.Contains(t, []string{F6, G7, B2}, post, "a job's market comes before the HQ")
}

func TestManualTraderInterrupted(t *testing.T) {
	for _, how := range []string{"manual", "stuck", "role", "gone"} {
		t.Run(how, func(t *testing.T) {
			e := newTradeEnv(t, 175_000, traderFake(trader1, A1), traderFake(trader2, A1))
			j := aluJob(trader1)
			j.MaxPrice = 136
			require.NoError(t, e.d.Jobs.Start(e.ctx, j))
			require.NoError(t, e.d.Jobs.Record(e.ctx, trader1, OpBuy, tx(40, 100)))
			switch how {
			case "manual":
				e.setRole(trader1, control.RoleTrader, control.ModeManual)
			case "stuck":
				_, err := e.d.Control.SetMode(e.ctx, trader1, control.ModeManual)
				require.NoError(t, err)
			case "role":
				e.setRole(trader1, control.RoleHauler, control.ModeAuto)
			case "gone":
				e.d.State.RemoveShip(trader1, e.clk.Now())
			}
			ch, unsub := e.d.Bus.Subscribe(64)
			defer unsub()
			e.trade(175_000)

			jobs := e.jobs()
			assert.NotContains(t, jobs, trader1)
			_, results := drain(ch)
			require.Len(t, results, 1)
			assert.Equal(t, OutcomeInterrupted, results[0].Outcome)
			assert.Equal(t, 40, results[0].UnitsBought)
			assert.EqualValues(t, 4000, results[0].SpentGoods)
			require.Contains(t, jobs, trader2)
			assert.Equal(t, Route{Good: "ALUMINUM", Buy: F6, Sell: G7}, jobs[trader2].Route(),
				"the route is free at the same check, and an interruption does not cool it")
		})
	}
}

func TestHandBackSellsOff(t *testing.T) {
	e := newTradeEnv(t, 175_000, traderFake(trader1, A1, fakest.Item{Symbol: "ALUMINUM", Units: 40}))
	e.trade(175_000)
	j, ok := e.jobs()[trader1]
	require.True(t, ok)
	assert.Equal(t, JobSellOff, j.Kind)
	assert.Equal(t, PhaseSell, j.Phase)
}

func TestStaleUnstartedJobReplanned(t *testing.T) {
	e := newTradeEnv(t, 175_000, traderFake(trader1, A1), traderFake(trader2, A1))
	unstarted := ironJob(trader1, 20_000)
	unstarted.BuyMarket, unstarted.SellMarket, unstarted.Target = B2, A1, A1 // trader1 waits at A1
	require.NoError(t, e.d.Jobs.Start(e.ctx, unstarted))
	bought := ironJob(trader2, 20_000)
	bought.Good = "IRON_ORE"
	require.NoError(t, e.d.Jobs.Start(e.ctx, bought))
	require.NoError(t, e.d.Jobs.Record(e.ctx, trader2, OpBuy, tx(10, 80)))

	e.clk.Advance(16 * time.Minute) // past PriceMaxAge: B2 is stale now
	e.seedMarkets(e.clk.Now(), func(m *world.Market) {
		if m.Waypoint == B2 {
			*m = world.Market{Waypoint: "X1-TEST-NONE"}
		}
	})
	ch, unsub := e.d.Bus.Subscribe(64)
	defer unsub()
	e.trade(175_000)

	jobs := e.jobs()
	assert.NotEqual(t, "IRON", jobs[trader1].Good, "the unstarted job was dropped and re-planned")
	assert.Equal(t, "IRON_ORE", jobs[trader2].Good, "a job that bought something is kept")
	_, results := drain(ch)
	assert.Empty(t, results, "a dropped unstarted job leaves no result")
}

func TestJobChangeKicksCommander(t *testing.T) {
	e := newEenv(t, nil, true, nil)
	e.tune(quietTune)
	require.NoError(t, e.eng.Start(e.ctx))
	e.settleAll()
	evals := func() int {
		p := &e.eng.current().cmd.probe
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.evals
	}
	before := evals()
	e.d.Bus.Publish(bus.Event{Type: EventJob, Payload: JobChange{Ship: cmdShip}})
	e.waitFor("a commander pass", func() bool { return evals() > before })
}

func TestStaleJobKeptOnTheWay(t *testing.T) {
	inFlight := traderFake(trader1, A1)
	inFlight.Status, inFlight.Origin, inFlight.Waypoint = "IN_TRANSIT", A1, F6
	inFlight.Departure, inFlight.Arrival = t0, t0.Add(time.Hour)
	e := newTradeEnv(t, 175_000, inFlight)
	j := aluJob(trader1)
	j.MaxPrice = 136
	require.NoError(t, e.d.Jobs.Start(e.ctx, j))
	e.clk.Advance(16 * time.Minute) // F6's prices are stale now
	e.trade(175_000)
	assert.Contains(t, e.jobs(), trader1, "the runner re-reads F6 on arrival; the job stands")
}

func TestTradeWaitsForState(t *testing.T) {
	e := newTradeEnv(t, 175_000, traderFake(trader1, A1))
	j := aluJob(trader1)
	j.MaxPrice = 136
	require.NoError(t, e.d.Jobs.Start(e.ctx, j))
	e.d.State.Reset()
	e.trade(175_000)
	assert.Contains(t, e.jobs(), trader1, "an unloaded State is no reason to end a job")
}

func TestEmptyHoldGetsNoSellOff(t *testing.T) {
	sh := traderFake(trader1, A1)
	sh.CargoUnits = 0
	e := newTradeEnv(t, 175_000, sh)
	e.d.State.UpdateShip(trader1, e.clk.Now(), func(s *fleet.Ship) { s.Cargo.Current = 5 }) // a stale gauge, no items
	e.trade(175_000)
	assert.Equal(t, JobTrade, e.jobs()[trader1].Kind)
}
