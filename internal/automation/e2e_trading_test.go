package automation

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
)

type resultRow struct {
	Good, Buy, Sell, Outcome string
	Profit                   int64
	Ended                    time.Time
}

func (e *eenv) results() []resultRow {
	e.t.Helper()
	rows, err := e.st.DB.Query(`SELECT good, buy_market, sell_market, outcome,
		earned - spent_goods - spent_fuel, ended_at FROM trade_results ORDER BY id`)
	require.NoError(e.t, err)
	defer func() { _ = rows.Close() }()
	var out []resultRow
	for rows.Next() {
		var r resultRow
		require.NoError(e.t, rows.Scan(&r.Good, &r.Buy, &r.Sell, &r.Outcome, &r.Profit, &r.Ended))
		out = append(out, r)
	}
	require.NoError(e.t, rows.Err())
	return out
}

// checkClaims fails when two trade jobs buy, or sell, one good at one
// market.
func (e *eenv) checkClaims() {
	e.t.Helper()
	jobs, err := e.d.Jobs.All(e.ctx)
	require.NoError(e.t, err)
	buys, sells := map[[2]string]string{}, map[[2]string]string{}
	for sym, j := range jobs {
		if j.Kind != JobTrade {
			continue
		}
		b, s := [2]string{j.Good, j.BuyMarket}, [2]string{j.Good, j.SellMarket}
		require.Empty(e.t, buys[b], "%s and %s both buy %v", sym, buys[b], b)
		require.Empty(e.t, sells[s], "%s and %s both sell %v", sym, sells[s], s)
		buys[b], sells[s] = sym, sym
	}
}

func TestTradingEndToEnd(t *testing.T) {
	e, _ := newE2EWith(t, withCredits(400_000))
	done := func() int {
		n := 0
		for _, r := range e.results() {
			if r.Outcome == OutcomeDone {
				n++
			}
		}
		return n
	}
	e.runUntil(4*time.Hour, func() bool {
		e.checkClaims()
		return done() >= 4
	})

	results := e.results()
	var first *resultRow
	last := map[Route]resultRow{}
	for i, r := range results {
		if r.Outcome == OutcomeDone && first == nil && r.Good == "ALUMINUM" && r.Buy == F6 && r.Sell == G7 {
			first = &results[i]
		}
		route := Route{Good: r.Good, Buy: r.Buy, Sell: r.Sell}
		losing := r.Outcome == OutcomeFailed || (r.Outcome == OutcomeDone && r.Profit < 0)
		if prev, ok := last[route]; ok && losing {
			assert.GreaterOrEqual(t, r.Ended.Sub(prev.Ended), coolOff, "the cool-off held on %v", route)
		}
		if losing {
			last[route] = r
		}
	}
	require.NotNil(t, first, "ALUMINUM F6 → G7 was traded: %+v", results)
	assert.Positive(t, first.Profit)

	var low int64
	require.NoError(t, e.st.DB.QueryRow(`SELECT MIN(credits) FROM credit_samples`).Scan(&low))
	assert.GreaterOrEqual(t, low, int64(30_000), "credits fell below the reserve")

	settings, err := e.d.Control.All(e.ctx)
	require.NoError(t, err)
	jobs, err := e.d.Jobs.All(e.ctx)
	require.NoError(t, err)
	traders := 0
	for _, sh := range e.d.State.Ships() {
		set := settings[sh.Symbol]
		assert.Equal(t, control.ModeAuto, set.Mode, "%s is not in Auto (stuck?)", sh.Symbol)
		if set.Role != control.RoleTrader {
			continue
		}
		traders++
		if _, ok := jobs[sh.Symbol]; ok {
			continue
		}
		st, _, err := e.eng.Statuses().Get(e.ctx, sh.Symbol)
		require.NoError(t, err)
		assert.Equal(t, "Awaiting a route.", st.Detail, sh.Symbol)
	}
	assert.Positive(t, traders)
}

// Busy-fleet budget, in requests per minute. The figures are the README's.
const (
	busyProbes        = 8
	busyTraders       = 4
	busyMinersHaulers = 8
	// minerPerMinute is the v1 rate of a Miner or Hauler: one extract per
	// cooldown (about a minute) and its share of docking, selling, refuels
	// and transfers, rounded up.
	minerPerMinute = 2.0
	// backgroundPerMinute is the v1 polling (agent, ships, contracts,
	// status) with 20 ships, rounded up.
	backgroundPerMinute = 4.0
	// tradeBatches and callsPerBatch: a leg reads the market, then trades
	// and records about 4 batches of 3 calls (market read, trade, refuel
	// or re-dock); each leg adds navigate, dock and orbit.
	tradeBatches  = 4
	callsPerBatch = 3
)

func TestBusyFleetBudget(t *testing.T) {
	probeInterval := 5 * time.Minute
	probes := busyProbes * (float64(time.Minute)/float64(probeInterval) + 1.0/60) // a market read per interval, a shipyard read an hour

	routes := rankRoutes(routeInput())
	require.NotEmpty(t, routes)
	best := routes[0]
	tripHours := float64(best.Profit) / best.Score
	require.Greater(t, tripHours, 0.0)
	perTrip := 2.0 * (tradeBatches*callsPerBatch + 3)
	traders := busyTraders * perTrip / (tripHours * 60)

	miners := busyMinersHaulers * minerPerMinute
	total := probes + traders + miners + backgroundPerMinute
	perSecond := total / 60
	t.Logf("per minute: probes %.1f, traders %.1f (trip %.0f min, %.0f calls), miners and haulers %.1f, background %.1f; total %.1f (%.2f/s)",
		probes, traders, tripHours*60, perTrip, miners, backgroundPerMinute, total, perSecond)
	assert.Less(t, perSecond, 2.0)
	assert.False(t, math.IsNaN(perSecond))
}
