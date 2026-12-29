package store

import (
	"context"
	"fmt"

	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// Tx runs fn in one transaction: it commits if fn returns nil and rolls back
// otherwise.
func (s *Store) Tx(ctx context.Context, fn func(q *db.Queries) error) error {
	t, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	if err := fn(s.Q.WithTx(t)); err != nil {
		_ = t.Rollback()
		return err
	}
	if err := t.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// ClearPerReset deletes everything that belongs to one server reset, using q
// so it can run inside the caller's transaction. Permanent data stays: the
// settings (pause, defaults, tunables), the account token, reset_history and
// goose's table. A new per-reset table must be added here; the store test
// fails until it is.
func (s *Store) ClearPerReset(ctx context.Context, q *db.Queries) error {
	steps := []struct {
		name string
		fn   func(context.Context) error
	}{
		{"agent", q.DeleteAgent},
		{"events", q.ClearEvents},
		{"agent events", q.ClearAgentEvents},
		{"credit samples", q.ClearCreditSamples},
		{"waypoints", q.ClearWaypoints},
		{"system fetches", q.ClearSystemFetches},
		{"systems", q.ClearSystems},
		{"markets", q.ClearMarkets},
		{"market goods", q.ClearMarketGoods},
		{"market prices", q.ClearMarketPrices},
		{"shipyard prices", q.ClearShipyardPrices},
		{"ship specs", q.ClearShipSpecs},
		{"probe posts", q.ClearProbePosts},
		{"trade jobs", q.ClearTradeJobs},
		{"trade results", q.ClearTradeResults},
		{"shipyards", q.ClearShipyards},
		{"shipyard ships", q.ClearShipyardShips},
		{"jump gates", q.ClearJumpGates},
		{"surveys", q.ClearSurveys},
		{"transactions", q.ClearTransactions},
		{"ship control", q.ClearShipControl},
		{"ship runner", q.ClearShipRunner},
		{"api calls", q.ResetAPICalls},
		{"agent token", func(ctx context.Context) error { return q.DeleteToken(ctx, "agent") }},
	}
	for _, st := range steps {
		if err := st.fn(ctx); err != nil {
			return fmt.Errorf("clear %s: %w", st.name, err)
		}
	}
	for _, key := range []string{"credit_milestone", "agent_token_refused", "reset_failed", "galaxy_next", "galaxy_total"} {
		if err := q.DeleteSetting(ctx, key); err != nil {
			return fmt.Errorf("clear setting %s: %w", key, err)
		}
	}
	return nil
}
