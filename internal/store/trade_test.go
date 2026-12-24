package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

var tradeAt = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func nt(t time.Time) sql.NullTime { return sql.NullTime{Time: t, Valid: true} }

func tradeJob(ship, kind, good, buy, sell string) db.InsertTradeJobParams {
	return db.InsertTradeJobParams{
		Ship: ship, Kind: kind, Phase: "buy", Good: good, BuyMarket: buy, SellMarket: sell, Target: sell,
		MaxPrice: 135, SpendLimit: 50_000, StartedAt: tradeAt,
	}
}

func TestTradeJobClaims(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	q := s.Q
	require.NoError(t, q.InsertTradeJob(ctx, tradeJob("Z-1", "trade", "ALUMINUM", "X1-F6", "X1-G7")))
	assert.Error(t, q.InsertTradeJob(ctx, tradeJob("Z-2", "trade", "ALUMINUM", "X1-F6", "X1-B2")), "two buying ALUMINUM at F6")
	assert.Error(t, q.InsertTradeJob(ctx, tradeJob("Z-3", "trade", "ALUMINUM", "X1-B2", "X1-G7")), "two selling ALUMINUM at G7")
	require.NoError(t, q.InsertTradeJob(ctx, tradeJob("Z-4", "trade", "IRON", "X1-F6", "X1-G7")), "another good is free")

	off := func(ship string) db.InsertTradeJobParams {
		p := tradeJob(ship, "sell-off", "", "", "")
		p.Phase = "sell"
		return p
	}
	require.NoError(t, q.InsertTradeJob(ctx, off("Z-5")))
	require.NoError(t, q.InsertTradeJob(ctx, off("Z-6")), "sell-off jobs claim nothing")

	jobs, err := q.ListTradeJobs(ctx)
	require.NoError(t, err)
	assert.Len(t, jobs, 4)
}

func TestTradeJobBuyClaimFreesOtherMarkets(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	require.NoError(t, s.Q.InsertTradeJob(ctx, tradeJob("Z-1", "trade", "ALUMINUM", "X1-F6", "X1-G7")))
	require.NoError(t, s.Q.InsertTradeJob(ctx, tradeJob("Z-2", "trade", "ALUMINUM", "X1-B2", "X1-A1")))
}

func TestTradeJobTotals(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	q := s.Q
	require.NoError(t, q.InsertTradeJob(ctx, tradeJob("Z-1", "trade", "ALUMINUM", "X1-F6", "X1-G7")))
	require.NoError(t, q.InsertTradeJob(ctx, tradeJob("Z-2", "trade", "IRON", "X1-F6", "X1-G7")))

	later := tradeAt.Add(time.Minute)
	require.NoError(t, q.AddTradeBuy(ctx, db.AddTradeBuyParams{Ship: "Z-1", Units: 20, Total: 2000, Price: 100, At: nt(tradeAt)}))
	require.NoError(t, q.AddTradeBuy(ctx, db.AddTradeBuyParams{Ship: "Z-1", Units: 20, Total: 2100, Price: 105, At: nt(later)}))
	require.NoError(t, q.AddTradeFuel(ctx, db.AddTradeFuelParams{Ship: "Z-1", Total: 72}))
	require.NoError(t, q.AddTradeSell(ctx, db.AddTradeSellParams{Ship: "Z-1", Units: 10, Total: 1500, Price: 150, At: nt(later)}))
	require.NoError(t, q.EndTradeBuying(ctx, "Z-1"))
	require.NoError(t, q.RetargetTradeJob(ctx, db.RetargetTradeJobParams{Ship: "Z-1", Target: "X1-B2"}))

	jobs, err := q.ListTradeJobs(ctx)
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	j, other := jobs[0], jobs[1]
	assert.Equal(t, "Z-1", j.Ship)
	assert.Equal(t, int64(40), j.UnitsBought)
	assert.Equal(t, int64(4100), j.SpentGoods)
	assert.Equal(t, int64(105), j.LastBuyPrice)
	assert.Equal(t, int64(72), j.SpentFuel)
	assert.Equal(t, int64(10), j.UnitsSold)
	assert.Equal(t, int64(1500), j.Earned)
	assert.Equal(t, int64(150), j.LastSellPrice)
	require.True(t, j.LastTradeAt.Valid)
	assert.True(t, j.LastTradeAt.Time.Equal(later))
	assert.Equal(t, "sell", j.Phase)
	assert.Equal(t, "X1-B2", j.Target)
	assert.True(t, j.Retargeted)

	assert.Equal(t, int64(0), other.UnitsBought, "only Z-1 changed")
	assert.Equal(t, int64(0), other.SpentFuel)
	assert.False(t, other.LastTradeAt.Valid)

	require.NoError(t, q.DeleteTradeJob(ctx, "Z-1"))
	jobs, err = q.ListTradeJobs(ctx)
	require.NoError(t, err)
	assert.Len(t, jobs, 1)
}

func tradeResult(good, buy, sell, outcome string, ended time.Time, earned int64) db.InsertTradeResultParams {
	return db.InsertTradeResultParams{
		Ship: "Z-1", Kind: "trade", Good: good, BuyMarket: buy, SellMarket: sell, SellMarkets: sell,
		UnitsBought: 20, UnitsSold: 20, SpentGoods: 2000, SpentFuel: 0, Earned: earned,
		StartedAt: ended.Add(-10 * time.Minute), EndedAt: ended, Outcome: outcome,
	}
}

func TestLatestRouteResults(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	q := s.Q
	for _, r := range []db.InsertTradeResultParams{
		tradeResult("ALUMINUM", "X1-F6", "X1-G7", "done", tradeAt.Add(-20*time.Minute), 1000),
		tradeResult("ALUMINUM", "X1-F6", "X1-G7", "done", tradeAt.Add(-5*time.Minute), 3000),
		tradeResult("ALUMINUM", "X1-F6", "X1-G7", "interrupted", tradeAt.Add(-time.Minute), 0),
		tradeResult("ALUMINUM", "X1-F6", "X1-B2", "failed", tradeAt.Add(-2*time.Hour), 0),
		tradeResult("IRON", "X1-F6", "X1-G7", "failed", tradeAt.Add(-3*time.Minute), 0),
	} {
		_, err := q.InsertTradeResult(ctx, r)
		require.NoError(t, err)
	}
	rows, err := q.LatestRouteResults(ctx, tradeAt.Add(-time.Hour))
	require.NoError(t, err)
	got := map[string]db.TradeResult{}
	for _, r := range rows {
		got[r.Good+" "+r.BuyMarket+" "+r.SellMarket] = r
	}
	require.Len(t, got, 2)
	assert.Equal(t, int64(3000), got["ALUMINUM X1-F6 X1-G7"].Earned, "the newest done/failed row wins")
	assert.Equal(t, "failed", got["IRON X1-F6 X1-G7"].Outcome)
}

func TestRouteResults(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	q := s.Q
	off := tradeResult("ALUMINUM", "X1-F6", "X1-G7", "sell-off", tradeAt.Add(-4*time.Minute), 500)
	off.Kind = "sell-off"
	for _, r := range []db.InsertTradeResultParams{
		tradeResult("ALUMINUM", "X1-F6", "X1-G7", "done", tradeAt.Add(-20*time.Minute), 1000),
		tradeResult("ALUMINUM", "X1-F6", "X1-G7", "failed", tradeAt.Add(-5*time.Minute), 0),
		tradeResult("ALUMINUM", "X1-F6", "X1-G7", "interrupted", tradeAt.Add(-10*time.Minute), 0),
		tradeResult("IRON", "X1-F6", "X1-G7", "done", tradeAt.Add(-15*time.Minute), 0),
		tradeResult("ALUMINUM", "X1-B2", "X1-G7", "done", tradeAt.Add(-12*time.Minute), 0),
		tradeResult("ALUMINUM", "X1-F6", "X1-B2", "done", tradeAt.Add(-8*time.Minute), 0),
		off,
	} {
		_, err := q.InsertTradeResult(ctx, r)
		require.NoError(t, err)
	}
	rows, err := q.RouteResults(ctx, db.RouteResultsParams{
		Good: "ALUMINUM", BuyMarket: "X1-F6", SellMarket: "X1-G7",
	})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "done", rows[0].Outcome)
	assert.Equal(t, int64(1000), rows[0].Earned)
	assert.Equal(t, "failed", rows[1].Outcome)
	assert.True(t, rows[0].EndedAt.Before(rows[1].EndedAt), "oldest first")
}

func TestRouteTotals(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	q := s.Q
	off := tradeResult("IRON_ORE", "", "X1-A1", "sell-off", tradeAt, 500)
	off.Kind = "sell-off"
	first := tradeResult("ALUMINUM", "X1-F6", "X1-G7", "done", tradeAt.Add(-20*time.Minute), 3000)
	first.SpentFuel = 25
	second := tradeResult("ALUMINUM", "X1-F6", "X1-G7", "done", tradeAt.Add(-15*time.Minute), 2500)
	second.SpentFuel = 50
	for _, r := range []db.InsertTradeResultParams{
		first,
		second,
		// Taken in hand mid-route: its goods are sold under a sell-off row, so
		// counting it would show the route at a loss.
		tradeResult("ALUMINUM", "X1-F6", "X1-G7", "interrupted", tradeAt.Add(-10*time.Minute), 0),
		tradeResult("ALUMINUM", "X1-F6", "X1-B2", "done", tradeAt.Add(-5*time.Minute), 2200),
		off,
	} {
		_, err := q.InsertTradeResult(ctx, r)
		require.NoError(t, err)
	}
	rows, err := q.RouteTotals(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "X1-B2", rows[0].SellMarket, "newest activity first")
	assert.Equal(t, "X1-G7", rows[1].SellMarket)
	assert.Equal(t, int64(2), rows[1].Jobs)
	assert.Equal(t, int64(40), rows[1].Units)
	assert.Equal(t, int64(4075), rows[1].Spent)
	assert.Equal(t, int64(75), rows[1].Fuel)
	assert.Equal(t, int64(5500), rows[1].Earned)
}
