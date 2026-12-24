package automation

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
)

const (
	F6 = "X1-TEST-F6"
	G7 = "X1-TEST-G7"
)

func newJobs(t *testing.T) (*Jobs, context.Context) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "jobs.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	return NewJobs(st), ctx
}

func aluJob(ship string) Job {
	return Job{
		Ship: ship, Kind: JobTrade, Phase: PhaseBuy, Good: "ALUMINUM", BuyMarket: F6, SellMarket: G7, Target: G7,
		MaxPrice: 135, SpendLimit: 50_000, StartedAt: t0,
	}
}

func tx(units int, price int64) fleet.Transaction {
	return fleet.Transaction{Units: units, PricePerUnit: price, Total: int64(units) * price, At: t0}
}

func TestJobsStartClaims(t *testing.T) {
	j, ctx := newJobs(t)
	require.NoError(t, j.Start(ctx, aluJob("T-1")))
	other := aluJob("T-2")
	other.SellMarket, other.Target = B2, B2
	assert.ErrorIs(t, j.Start(ctx, other), ErrClaimed)

	got, ok, err := j.Get(ctx, "T-1")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, aluJob("T-1"), got)
	_, ok, err = j.Get(ctx, "T-2")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestJobsRecordAndFinish(t *testing.T) {
	j, ctx := newJobs(t)
	require.NoError(t, j.Start(ctx, aluJob("T-1")))
	require.NoError(t, j.Record(ctx, "T-1", OpBuy, tx(20, 100)))
	require.NoError(t, j.Record(ctx, "T-1", OpBuy, tx(20, 105)))
	require.NoError(t, j.Record(ctx, "T-1", OpRefuel, fleet.Transaction{Total: 140}))
	require.NoError(t, j.EndBuying(ctx, "T-1"))
	require.NoError(t, j.Record(ctx, "T-1", OpSell, tx(20, 150)))
	require.NoError(t, j.Record(ctx, "T-1", OpSell, tx(20, 142)))
	require.NoError(t, j.Record(ctx, "NOBODY", OpSell, tx(1, 1)), "a ship with no job is not an error")

	mid, _, err := j.Get(ctx, "T-1")
	require.NoError(t, err)
	assert.Equal(t, PhaseSell, mid.Phase)
	assert.Equal(t, int64(142), mid.LastSellPrice)
	assert.Equal(t, int64(105), mid.LastBuyPrice)

	end := t0.Add(20 * time.Minute)
	r, wrote, err := j.Finish(ctx, "T-1", OutcomeDone, end)
	require.NoError(t, err)
	require.True(t, wrote)
	assert.Equal(t, TradeResult{
		Ship: "T-1", Kind: JobTrade, Good: "ALUMINUM", BuyMarket: F6, SellMarkets: []string{G7},
		UnitsBought: 40, UnitsSold: 40, SpentGoods: 4100, SpentFuel: 140, Earned: 5840,
		StartedAt: t0, EndedAt: end, Outcome: OutcomeDone,
	}, r)
	assert.Equal(t, int64(5840-4100-140), r.Profit())

	_, ok, err := j.Get(ctx, "T-1")
	require.NoError(t, err)
	assert.False(t, ok, "the job is gone")
	require.NoError(t, j.Start(ctx, aluJob("T-2")), "and its claims with it")
}

func TestJobsFinishRetargeted(t *testing.T) {
	j, ctx := newJobs(t)
	require.NoError(t, j.Start(ctx, aluJob("T-1")))
	require.NoError(t, j.Record(ctx, "T-1", OpBuy, tx(20, 100)))
	require.NoError(t, j.Retarget(ctx, "T-1", B2))
	got, _, err := j.Get(ctx, "T-1")
	require.NoError(t, err)
	assert.True(t, got.Retargeted)
	assert.Equal(t, B2, got.Target)
	r, _, err := j.Finish(ctx, "T-1", OutcomeDone, t0)
	require.NoError(t, err)
	assert.Equal(t, []string{G7, B2}, r.SellMarkets)
}

func TestJobsSellOffResult(t *testing.T) {
	j, ctx := newJobs(t)
	require.NoError(t, j.Start(ctx, Job{Ship: "T-1", Kind: JobSellOff, Phase: PhaseSell, StartedAt: t0}))
	require.NoError(t, j.Start(ctx, Job{Ship: "T-2", Kind: JobSellOff, Phase: PhaseSell, StartedAt: t0}), "sell-offs claim nothing")
	require.NoError(t, j.Record(ctx, "T-1", OpSell, fleet.Transaction{Good: "IRON_ORE", Units: 10, PricePerUnit: 40, Total: 400}))
	r, wrote, err := j.Finish(ctx, "T-1", OutcomeSellOff, t0)
	require.NoError(t, err)
	require.True(t, wrote)
	assert.Equal(t, JobSellOff, r.Kind)
	assert.Equal(t, int64(400), r.Earned)
}

func TestJobsInterruptedEmptyWritesNothing(t *testing.T) {
	j, ctx := newJobs(t)
	require.NoError(t, j.Start(ctx, aluJob("T-1")))
	_, wrote, err := j.Finish(ctx, "T-1", OutcomeInterrupted, t0)
	require.NoError(t, err)
	assert.False(t, wrote)
	_, ok, err := j.Get(ctx, "T-1")
	require.NoError(t, err)
	assert.False(t, ok, "the job is gone all the same")

	require.NoError(t, j.Start(ctx, aluJob("T-2")))
	require.NoError(t, j.Record(ctx, "T-2", OpBuy, tx(20, 100)))
	r, wrote, err := j.Finish(ctx, "T-2", OutcomeInterrupted, t0)
	require.NoError(t, err)
	assert.True(t, wrote)
	assert.Equal(t, 20, r.UnitsBought)
	assert.Equal(t, int64(-2000), r.Profit())
}

func TestJobsFinishWithoutJob(t *testing.T) {
	j, ctx := newJobs(t)
	_, wrote, err := j.Finish(ctx, "T-9", OutcomeDone, t0)
	require.NoError(t, err)
	assert.False(t, wrote)
}

// finishWith starts a job on route F6 → G7 for ship, buys 20 at 100 and
// sells 20 at sell, then finishes it at end.
func finishWith(t *testing.T, j *Jobs, ctx context.Context, ship string, sell int64, outcome string, end time.Time) {
	t.Helper()
	require.NoError(t, j.Start(ctx, aluJob(ship)))
	if outcome != OutcomeFailed {
		require.NoError(t, j.Record(ctx, ship, OpBuy, tx(20, 100)))
		require.NoError(t, j.Record(ctx, ship, OpSell, tx(20, sell)))
	}
	_, _, err := j.Finish(ctx, ship, outcome, end)
	require.NoError(t, err)
}

func TestJobsCooling(t *testing.T) {
	route := Route{Good: "ALUMINUM", Buy: F6, Sell: G7}
	now := t0.Add(time.Hour)
	cases := []struct {
		name    string
		sell    int64
		outcome string
		ago     time.Duration
		cool    bool
	}{
		{"loss 29m ago", 90, OutcomeDone, 29 * time.Minute, true},
		{"loss 30m ago", 90, OutcomeDone, 30 * time.Minute, false},
		{"failed", 0, OutcomeFailed, 5 * time.Minute, true},
		{"profit", 150, OutcomeDone, 5 * time.Minute, false},
		{"interrupted loss", 90, OutcomeInterrupted, 5 * time.Minute, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			j, ctx := newJobs(t)
			finishWith(t, j, ctx, "T-1", c.sell, c.outcome, now.Add(-c.ago))
			cool, err := j.Cooling(ctx, now)
			require.NoError(t, err)
			assert.Equal(t, c.cool, cool[route])
		})
	}

	t.Run("a newer profit clears an older loss", func(t *testing.T) {
		j, ctx := newJobs(t)
		finishWith(t, j, ctx, "T-1", 90, OutcomeDone, now.Add(-20*time.Minute))
		finishWith(t, j, ctx, "T-1", 150, OutcomeDone, now.Add(-10*time.Minute))
		cool, err := j.Cooling(ctx, now)
		require.NoError(t, err)
		assert.False(t, cool[route])
	})
}

func TestJobHold(t *testing.T) {
	j := Job{Kind: JobTrade, Phase: PhaseBuy, SpendLimit: 10_000, SpentGoods: 4_000}
	assert.Equal(t, int64(6_000), j.Hold())
	j.Phase = PhaseSell
	assert.Equal(t, int64(0), j.Hold())
	assert.Equal(t, int64(0), Job{Kind: JobSellOff, Phase: PhaseSell, SpendLimit: 5}.Hold())
	assert.Equal(t, int64(0), Job{Kind: JobTrade, Phase: PhaseBuy, SpendLimit: 1_000, SpentGoods: 1_200}.Hold())
	assert.Equal(t, int64(16_000), holds(map[string]Job{
		"A": {Kind: JobTrade, Phase: PhaseBuy, SpendLimit: 10_000, SpentGoods: 4_000},
		"B": {Kind: JobTrade, Phase: PhaseBuy, SpendLimit: 10_000},
		"C": {Kind: JobTrade, Phase: PhaseSell, SpendLimit: 10_000},
	}))
}

func TestJobAvgCost(t *testing.T) {
	assert.Equal(t, int64(0), Job{}.AvgCost())
	assert.Equal(t, int64(103), Job{UnitsBought: 3, SpentGoods: 307}.AvgCost(), "rounded up")
}

func TestJobsTotals(t *testing.T) {
	j, ctx := newJobs(t)
	finishWith(t, j, ctx, "T-1", 150, OutcomeDone, t0)
	finishWith(t, j, ctx, "T-1", 140, OutcomeDone, t0.Add(time.Minute))
	tot, err := j.Totals(ctx)
	require.NoError(t, err)
	require.Len(t, tot, 1)
	assert.Equal(t, RouteTotal{
		Route: Route{Good: "ALUMINUM", Buy: F6, Sell: G7},
		Jobs:  2, Units: 40, Spent: 4000, Earned: 5800, Profit: 1800,
	}, tot[0])
}

func TestJobsTotalsFuel(t *testing.T) {
	j, ctx := newJobs(t)
	require.NoError(t, j.Start(ctx, aluJob("T-1")))
	require.NoError(t, j.Record(ctx, "T-1", OpBuy, tx(20, 100)))
	require.NoError(t, j.Record(ctx, "T-1", OpRefuel, fleet.Transaction{Total: 140}))
	require.NoError(t, j.Record(ctx, "T-1", OpSell, tx(20, 150)))
	_, _, err := j.Finish(ctx, "T-1", OutcomeDone, t0)
	require.NoError(t, err)
	tot, err := j.Totals(ctx)
	require.NoError(t, err)
	require.Len(t, tot, 1)
	assert.Equal(t, int64(140), tot[0].Fuel)
	assert.Equal(t, int64(2140), tot[0].Spent)
	assert.Equal(t, int64(860), tot[0].Profit)
}

func TestEngineServesJobs(t *testing.T) {
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "e.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	e := New(Options{Store: st})
	require.NotNil(t, e.Jobs())
	all, err := e.Jobs().All(context.Background())
	require.NoError(t, err)
	assert.Empty(t, all)
}
