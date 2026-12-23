package automation

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
)

// newTraderEnv is a light hauler (as the fake sells it) in orbit at A1,
// bound as Trader, with job.
func newTraderEnv(t *testing.T, job *Job) *renv {
	t.Helper()
	e := newEnv(t, func(srv *fakest.Server) {
		srv.PutShip("EXISTING", fakest.Ship{Symbol: runShip, Role: "HAULER", Status: "IN_ORBIT", Waypoint: A1,
			FuelCurrent: 600, FuelMax: 600, CargoMax: 80, Departure: t0, Arrival: t0})
	})
	require.NoError(t, e.d.Control.SetRole(e.ctx, runShip, control.RoleTrader))
	if job != nil {
		job.Ship = runShip
		require.NoError(t, e.d.Jobs.Start(e.ctx, *job))
	}
	return e
}

// runRunner starts a runner for runShip and returns a func that stops it
// and waits for it to end.
func (e *renv) runRunner() (stop func()) {
	e.r = newRunner(e.d, runShip)
	done := make(chan struct{})
	e.done = done
	ctx, cancel := context.WithCancel(e.ctx)
	go func() { defer close(done); e.r.run(ctx) }()
	e.t.Cleanup(func() { cancel(); <-done })
	e.settle()
	return func() { cancel(); <-done }
}

func (e *renv) job() (Job, bool) {
	j, ok, err := e.d.Jobs.Get(e.ctx, runShip)
	require.NoError(e.t, err)
	return j, ok
}

// traded sums the recorded transactions of runShip by type.
func (e *renv) traded() (buyUnits int, buyTotal int64, sellUnits int, sellTotal int64) {
	txs, err := e.d.World.Transactions(e.ctx, 1000)
	require.NoError(e.t, err)
	for _, tx := range txs {
		if tx.Ship != runShip || tx.Good != "ALUMINUM" {
			continue
		}
		switch tx.Type {
		case "PURCHASE":
			buyUnits += tx.Units
			buyTotal += tx.Total
		case "SELL":
			sellUnits += tx.Units
			sellTotal += tx.Total
		}
	}
	return
}

func TestTraderRunsAJob(t *testing.T) {
	j := aluJob("")
	j.MaxPrice, j.StartedAt = 136, t0
	e := newTraderEnv(t, &j)
	events, unsub := e.d.Bus.Subscribe(64)
	defer unsub()
	e.runRunner()
	e.until(3*time.Hour, func() bool { _, ok := e.job(); return !ok })

	buyUnits, buyTotal, sellUnits, sellTotal := e.traded()
	require.Positive(t, buyUnits)
	assert.Equal(t, 80, buyUnits, "bought until the hold was full (the price never passed 136)")
	assert.Equal(t, buyUnits, sellUnits, "sold it all")
	assert.Len(t, e.postsTo("purchase"), 4, "four batches of 20")

	var results []TradeResult
	for len(events) > 0 {
		if ev := <-events; ev.Type == EventTrade {
			results = append(results, ev.Payload.(TradeResult))
		}
	}
	require.Len(t, results, 1)
	r := results[0]
	assert.Equal(t, OutcomeDone, r.Outcome)
	assert.Equal(t, buyUnits, r.UnitsBought)
	assert.Equal(t, sellUnits, r.UnitsSold)
	assert.Equal(t, buyTotal, r.SpentGoods)
	assert.Equal(t, sellTotal, r.Earned)
	assert.Equal(t, []string{G7}, r.SellMarkets)
	assert.Positive(t, r.Profit())
	tot, err := e.d.Jobs.Totals(e.ctx)
	require.NoError(t, err)
	require.Len(t, tot, 1)
	assert.Equal(t, r.Profit(), tot[0].Profit)
	assert.Equal(t, "Awaiting a route.", e.status().Detail)
}

func TestTraderRecordsFuel(t *testing.T) {
	j := aluJob("")
	j.MaxPrice, j.StartedAt = 136, t0
	e := newEnv(t, func(srv *fakest.Server) {
		srv.PutShip("EXISTING", fakest.Ship{Symbol: runShip, Role: "HAULER", Status: "DOCKED", Waypoint: A1,
			FuelCurrent: 100, FuelMax: 600, CargoMax: 80, Departure: t0, Arrival: t0})
	})
	require.NoError(t, e.d.Control.SetRole(e.ctx, runShip, control.RoleTrader))
	j.Ship = runShip
	require.NoError(t, e.d.Jobs.Start(e.ctx, j))
	e.runRunner()
	e.until(time.Hour, func() bool { return len(e.postsTo("refuel")) == 1 })
	e.settle()
	got, ok := e.job()
	require.True(t, ok)
	assert.Positive(t, got.SpentFuel, "the refuel before leaving A1 is charged to the job")
}

func TestTraderResumesAfterRestart(t *testing.T) {
	j := aluJob("")
	j.MaxPrice, j.StartedAt = 136, t0
	e := newTraderEnv(t, &j)
	stop := e.runRunner()
	// Stop it in flight to the sell market, after the buys and before any sale.
	e.until(time.Hour, func() bool { got, _ := e.job(); return got.Phase == PhaseSell && e.status().Step == "to-sell" })
	stop()
	mid, ok := e.job()
	require.True(t, ok)
	assert.Equal(t, 80, mid.UnitsBought)
	assert.Zero(t, mid.UnitsSold)

	e.runRunner()
	var last TradeResult
	events, unsub := e.d.Bus.Subscribe(64)
	defer unsub()
	e.until(3*time.Hour, func() bool { _, ok := e.job(); return !ok })
	for len(events) > 0 {
		if ev := <-events; ev.Type == EventTrade {
			last = ev.Payload.(TradeResult)
		}
	}
	buyUnits, buyTotal, _, _ := e.traded()
	assert.Equal(t, 80, buyUnits, "the restart neither repeats nor skips a batch")
	assert.Len(t, e.postsTo("purchase"), 4)
	assert.Equal(t, buyUnits, last.UnitsBought, "the result counts every batch, before and after the restart")
	assert.Equal(t, buyTotal, last.SpentGoods)
}

func TestJobChangeWakesTrader(t *testing.T) {
	const trader = agentSym + "-3"
	e := newEenv(t, func(srv *fakest.Server) {
		srv.PutShip(agentSym, fakest.Ship{Symbol: trader, Role: "HAULER", Status: "IN_ORBIT", Waypoint: A1,
			FuelCurrent: 600, FuelMax: 600, CargoMax: 80, Departure: t0, Arrival: t0})
	}, true, nil)
	e.tune(quietTune)
	require.NoError(t, e.d.Control.SetRole(e.ctx, trader, control.RoleTrader))
	require.NoError(t, e.eng.Start(e.ctx))
	status := func() string {
		st, _, err := e.eng.Statuses().Get(e.ctx, trader)
		require.NoError(t, err)
		return st.Detail
	}
	e.runUntil(30*time.Minute, func() bool { return strings.HasPrefix(status(), "Awaiting a route") })

	// With the markets priced, a kick lets the commander give the trader a
	// route, and the job it starts wakes the trader.
	e.seedMarkets(e.clk.Now(), nil)
	e.d.Bus.Publish(bus.Event{Type: EventJob, Payload: JobChange{Ship: trader}})
	e.waitFor("the trader to leave for the buy market", func() bool { return status() == "Bound for X1-TEST-F6." })
}

func TestTraderBuyRechecksLiveCredits(t *testing.T) {
	e := newEnv(t, func(srv *fakest.Server) {
		srv.PutShip("EXISTING", fakest.Ship{Symbol: runShip, Role: "HAULER", Status: "DOCKED", Waypoint: F6,
			FuelCurrent: 600, FuelMax: 600, CargoMax: 80, Departure: t0, Arrival: t0})
	})
	ag, _ := e.d.State.Agent()
	ag.Credits = 30_500 // reserve 30,000: room for 5 at 100
	e.d.State.SetAgent(ag, t0.Add(time.Second))
	r := newRunner(e.d, runShip)
	err := r.exec(actions.Auto(e.ctx), Move{Op: OpBuy, Good: "ALUMINUM", Units: 20, Price: 100})
	require.NoError(t, err)
	txs, err := e.d.World.Transactions(e.ctx, 10)
	require.NoError(t, err)
	require.Len(t, txs, 1)
	assert.Equal(t, 4, txs[0].Units, "the batch was cut to the live credits, allowing for a rise (500 / 110)")

	ag, _ = e.d.State.Agent()
	ag.Credits = 30_050
	e.d.State.SetAgent(ag, t0.Add(2*time.Second))
	require.NoError(t, r.exec(actions.Auto(e.ctx), Move{Op: OpBuy, Good: "ALUMINUM", Units: 20, Price: 100}))
	assert.Len(t, e.postsTo("purchase"), 1, "nothing affordable: no purchase at all")
}

func TestTraderNeverBuysIntoReserve(t *testing.T) {
	// The fake raises a good's price 5% per purchase, so every batch after
	// the first costs more than the last transaction said.
	j := aluJob("")
	j.MaxPrice, j.StartedAt = 136, t0
	e := newTraderEnv(t, &j)
	ag, _ := e.d.State.Agent()
	ag.Credits = 30_000 + 3_000
	e.srv.SetCredits("EXISTING", ag.Credits)
	e.d.State.SetAgent(ag, t0)
	e.runRunner()
	e.until(3*time.Hour, func() bool { got, _ := e.job(); return got.Phase == PhaseSell })
	assert.GreaterOrEqual(t, e.srv.Credits("EXISTING"), int64(30_000), "no batch went into the reserve")
}
