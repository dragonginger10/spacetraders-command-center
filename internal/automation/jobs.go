package automation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// Job kinds, phases and outcomes.
const (
	JobTrade   = "trade"    // buy a good at one market, sell it at another
	JobSellOff = "sell-off" // sell whatever the hold carries

	PhaseBuy  = "buy"
	PhaseSell = "sell"

	OutcomeDone        = "done"
	OutcomeFailed      = "failed" // bought nothing
	OutcomeSellOff     = "sell-off"
	OutcomeInterrupted = "interrupted" // taken in hand, rebound or gone
)

// EventJob is published when a trader's job starts or ends. Its payload is
// a JobChange.
const EventJob = "job"

// EventTrade is published when a job ends with a result row. Its payload is
// a TradeResult.
const EventTrade = "trade"

// JobChange names the trader whose job changed.
type JobChange struct{ Ship string }

// ErrClaimed means another trade job already buys the good at the buy
// market or sells it at the sell market.
var ErrClaimed = errors.New("route claimed")

// Route is a good bought at Buy and sold at Sell.
type Route struct{ Good, Buy, Sell string }

// Job is one trader's assignment and its running totals.
type Job struct {
	Ship, Kind, Phase             string
	Good, BuyMarket, SellMarket   string
	Target                        string // where it sells now
	Retargeted                    bool
	MaxPrice, SpendLimit          int64
	UnitsBought, UnitsSold        int
	SpentGoods, SpentFuel, Earned int64
	LastBuyPrice, LastSellPrice   int64
	LastTradeAt, StartedAt        time.Time
}

// Hold is what the job still keeps back from other spending: the unspent
// spend limit of a trade job that is still buying.
func (j Job) Hold() int64 {
	if j.Kind != JobTrade || j.Phase != PhaseBuy {
		return 0
	}
	return max(0, j.SpendLimit-j.SpentGoods)
}

// AvgCost is the average price paid per unit, rounded up; 0 before any buy.
func (j Job) AvgCost() int64 {
	if j.UnitsBought <= 0 {
		return 0
	}
	n := int64(j.UnitsBought)
	return (j.SpentGoods + n - 1) / n
}

// Route is the job's route, by its first sell market.
func (j Job) Route() Route { return Route{Good: j.Good, Buy: j.BuyMarket, Sell: j.SellMarket} }

// holds is the credits all jobs keep back.
func holds(jobs map[string]Job) int64 {
	var n int64
	for _, j := range jobs {
		n += j.Hold()
	}
	return n
}

// TradeResult is one finished job.
type TradeResult struct {
	Ship, Kind, Good, BuyMarket   string
	SellMarkets                   []string
	UnitsBought, UnitsSold        int
	SpentGoods, SpentFuel, Earned int64
	StartedAt, EndedAt            time.Time
	Outcome                       string
}

// Profit is earned less spent on goods and fuel.
func (r TradeResult) Profit() int64 { return r.Earned - r.SpentGoods - r.SpentFuel }

// RouteTotal sums the finished trade jobs of one route. Spent counts goods
// and fuel.
type RouteTotal struct {
	Route
	Jobs, Units                 int
	Spent, Fuel, Earned, Profit int64
}

// Jobs stores the traders' jobs and their results.
type Jobs struct{ s *store.Store }

// NewJobs returns Jobs over st.
func NewJobs(st *store.Store) *Jobs { return &Jobs{s: st} }

func toJob(r db.TradeJob) Job {
	j := Job{
		Ship: r.Ship, Kind: r.Kind, Phase: r.Phase, Good: r.Good, BuyMarket: r.BuyMarket, SellMarket: r.SellMarket,
		Target: r.Target, Retargeted: r.Retargeted, MaxPrice: r.MaxPrice, SpendLimit: r.SpendLimit,
		UnitsBought: int(r.UnitsBought), UnitsSold: int(r.UnitsSold),
		SpentGoods: r.SpentGoods, SpentFuel: r.SpentFuel, Earned: r.Earned,
		LastBuyPrice: r.LastBuyPrice, LastSellPrice: r.LastSellPrice, StartedAt: r.StartedAt.UTC(),
	}
	if r.LastTradeAt.Valid {
		j.LastTradeAt = r.LastTradeAt.Time.UTC()
	}
	return j
}

// All returns every active job, by ship.
func (j *Jobs) All(ctx context.Context) (map[string]Job, error) {
	rows, err := j.s.Q.ListTradeJobs(ctx)
	if err != nil {
		return nil, fmt.Errorf("trade jobs: %w", err)
	}
	out := make(map[string]Job, len(rows))
	for _, r := range rows {
		out[r.Ship] = toJob(r)
	}
	return out, nil
}

// Get returns ship's job; ok is false when it has none.
func (j *Jobs) Get(ctx context.Context, ship string) (Job, bool, error) {
	all, err := j.All(ctx)
	if err != nil {
		return Job{}, false, err
	}
	job, ok := all[ship]
	return job, ok, nil
}

// Start saves a new job. It returns ErrClaimed when another trade job
// holds the good at its buy or sell market.
func (j *Jobs) Start(ctx context.Context, job Job) error {
	err := j.s.Q.InsertTradeJob(ctx, db.InsertTradeJobParams{
		Ship: job.Ship, Kind: job.Kind, Phase: job.Phase, Good: job.Good,
		BuyMarket: job.BuyMarket, SellMarket: job.SellMarket, Target: job.Target,
		MaxPrice: job.MaxPrice, SpendLimit: job.SpendLimit, StartedAt: job.StartedAt.UTC(),
	})
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "UNIQUE constraint failed") && !strings.Contains(msg, "trade_jobs.ship") {
		return ErrClaimed
	}
	return fmt.Errorf("start trade job: %w", err)
}

// Record adds a transaction made for ship's job to its totals: a buy, a
// sale or a refuel (op is the move's Op). A ship with no job is left alone.
func (j *Jobs) Record(ctx context.Context, ship, op string, tx fleet.Transaction) error {
	at := sql.NullTime{Time: tx.At.UTC(), Valid: !tx.At.IsZero()}
	var err error
	switch op {
	case OpBuy:
		err = j.s.Q.AddTradeBuy(ctx, db.AddTradeBuyParams{Ship: ship, Units: int64(tx.Units), Total: tx.Total, Price: tx.PricePerUnit, At: at})
	case OpSell:
		err = j.s.Q.AddTradeSell(ctx, db.AddTradeSellParams{Ship: ship, Units: int64(tx.Units), Total: tx.Total, Price: tx.PricePerUnit, At: at})
	case OpRefuel:
		err = j.s.Q.AddTradeFuel(ctx, db.AddTradeFuelParams{Ship: ship, Total: tx.Total})
	default:
		return fmt.Errorf("record trade: unknown op %q", op)
	}
	if err != nil {
		return fmt.Errorf("record trade: %w", err)
	}
	return nil
}

// EndBuying moves ship's job to selling, which ends its credit hold.
func (j *Jobs) EndBuying(ctx context.Context, ship string) error {
	if err := j.s.Q.EndTradeBuying(ctx, ship); err != nil {
		return fmt.Errorf("end trade buying: %w", err)
	}
	return nil
}

// Retarget sends ship's job to sell at waypoint instead.
func (j *Jobs) Retarget(ctx context.Context, ship, waypoint string) error {
	if err := j.s.Q.RetargetTradeJob(ctx, db.RetargetTradeJobParams{Ship: ship, Target: waypoint}); err != nil {
		return fmt.Errorf("retarget trade job: %w", err)
	}
	return nil
}

// Finish ends ship's job with outcome at at: in one transaction it writes
// the result row and deletes the job. An interrupted job that bought and
// sold nothing writes no row; wrote is false then, or when ship had no job.
func (j *Jobs) Finish(ctx context.Context, ship, outcome string, at time.Time) (r TradeResult, wrote bool, err error) {
	err = j.s.Tx(ctx, func(q *db.Queries) error {
		rows, err := q.ListTradeJobs(ctx)
		if err != nil {
			return err
		}
		var job *Job
		for _, row := range rows {
			if row.Ship == ship {
				jb := toJob(row)
				job = &jb
			}
		}
		if job == nil {
			return nil
		}
		if err := q.DeleteTradeJob(ctx, ship); err != nil {
			return err
		}
		if outcome == OutcomeInterrupted && job.UnitsBought == 0 && job.UnitsSold == 0 {
			return nil
		}
		r = resultOf(*job, outcome, at)
		wrote = true
		_, err = q.InsertTradeResult(ctx, db.InsertTradeResultParams{
			Ship: r.Ship, Kind: r.Kind, Good: r.Good, BuyMarket: r.BuyMarket,
			SellMarket: firstOf(r.SellMarkets), SellMarkets: strings.Join(r.SellMarkets, ","),
			UnitsBought: int64(r.UnitsBought), UnitsSold: int64(r.UnitsSold),
			SpentGoods: r.SpentGoods, SpentFuel: r.SpentFuel, Earned: r.Earned,
			StartedAt: r.StartedAt, EndedAt: r.EndedAt, Outcome: r.Outcome,
		})
		return err
	})
	if err != nil {
		return TradeResult{}, false, fmt.Errorf("finish trade job: %w", err)
	}
	return r, wrote, nil
}

func firstOf(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func resultOf(j Job, outcome string, at time.Time) TradeResult {
	var sells []string
	if j.SellMarket != "" {
		sells = append(sells, j.SellMarket)
	}
	if j.Target != "" && j.Target != j.SellMarket {
		sells = append(sells, j.Target)
	}
	return TradeResult{
		Ship: j.Ship, Kind: j.Kind, Good: j.Good, BuyMarket: j.BuyMarket, SellMarkets: sells,
		UnitsBought: j.UnitsBought, UnitsSold: j.UnitsSold,
		SpentGoods: j.SpentGoods, SpentFuel: j.SpentFuel, Earned: j.Earned,
		StartedAt: j.StartedAt, EndedAt: at.UTC(), Outcome: outcome,
	}
}

// coolOff is how long a route that lost money or bought nothing is skipped.
const coolOff = 30 * time.Minute

// Cooling returns the routes cooling off at now: those whose newest done or
// failed result ended less than coolOff ago and lost money or bought
// nothing.
func (j *Jobs) Cooling(ctx context.Context, now time.Time) (map[Route]bool, error) {
	rows, err := j.s.Q.LatestRouteResults(ctx, now.Add(-coolOff).UTC())
	if err != nil {
		return nil, fmt.Errorf("route results: %w", err)
	}
	out := map[Route]bool{}
	for _, r := range rows {
		if !r.EndedAt.After(now.Add(-coolOff)) {
			continue
		}
		if r.Outcome == OutcomeFailed || r.Earned-r.SpentGoods-r.SpentFuel < 0 {
			out[Route{Good: r.Good, Buy: r.BuyMarket, Sell: r.SellMarket}] = true
		}
	}
	return out, nil
}

// Results returns every finished trade job on route, oldest first.
func (j *Jobs) Results(ctx context.Context, route Route) ([]TradeResult, error) {
	rows, err := j.s.Q.RouteResults(ctx, db.RouteResultsParams{
		Good: route.Good, BuyMarket: route.Buy, SellMarket: route.Sell,
	})
	if err != nil {
		return nil, fmt.Errorf("route results: %w", err)
	}
	out := make([]TradeResult, len(rows))
	for i, r := range rows {
		out[i] = toTradeResult(r)
	}
	return out, nil
}

func toTradeResult(r db.TradeResult) TradeResult {
	var sells []string
	if r.SellMarkets != "" {
		sells = strings.Split(r.SellMarkets, ",")
	}
	return TradeResult{
		Ship: r.Ship, Kind: r.Kind, Good: r.Good, BuyMarket: r.BuyMarket, SellMarkets: sells,
		UnitsBought: int(r.UnitsBought), UnitsSold: int(r.UnitsSold),
		SpentGoods: r.SpentGoods, SpentFuel: r.SpentFuel, Earned: r.Earned,
		StartedAt: r.StartedAt.UTC(), EndedAt: r.EndedAt.UTC(), Outcome: r.Outcome,
	}
}

// Totals sums the finished trade jobs per route, newest activity first.
func (j *Jobs) Totals(ctx context.Context) ([]RouteTotal, error) {
	rows, err := j.s.Q.RouteTotals(ctx)
	if err != nil {
		return nil, fmt.Errorf("route totals: %w", err)
	}
	out := make([]RouteTotal, len(rows))
	for i, r := range rows {
		out[i] = RouteTotal{
			Route: Route{Good: r.Good, Buy: r.BuyMarket, Sell: r.SellMarket},
			Jobs:  int(r.Jobs), Units: int(r.Units), Spent: r.Spent, Fuel: r.Fuel, Earned: r.Earned, Profit: r.Earned - r.Spent,
		}
	}
	return out, nil
}
