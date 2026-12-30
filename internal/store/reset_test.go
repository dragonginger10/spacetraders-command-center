package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// permanentTables survive a reset. Any other table must be empty after
// ClearPerReset, which catches a per-reset table nobody added to it.
var permanentTables = map[string]bool{
	"settings": true, "tokens": true, "reset_history": true,
	"api_calls": true, "goose_db_version": true, "sqlite_sequence": true,
}

// fillEveryTable puts one row into each per-reset table and the settings,
// tokens and api_calls the clear must treat specially.
func fillEveryTable(t *testing.T, s *Store) {
	t.Helper()
	stmts := []string{
		`INSERT INTO agent VALUES (1, 'ZED', 'COSMIC', 'X1-A-1', '2026-12-01', CURRENT_TIMESTAMP)`,
		`INSERT INTO events (at, kind, message) VALUES (CURRENT_TIMESTAMP, 'k', 'm')`,
		`INSERT INTO agent_events (id) VALUES ('event-1')`,
		`INSERT INTO credit_samples VALUES (CURRENT_TIMESTAMP, 100)`,
		`INSERT INTO waypoints (symbol, system, type, x, y) VALUES ('X1-A-1', 'X1-A', 'PLANET', 0, 0)`,
		`INSERT INTO system_fetches VALUES ('X1-A', CURRENT_TIMESTAMP)`,
		`INSERT INTO markets (waypoint, fetched_at) VALUES ('X1-A-1', CURRENT_TIMESTAMP)`,
		`INSERT INTO market_prices VALUES ('X1-A-1', 'FUEL', CURRENT_TIMESTAMP, 70, 68, 'MODERATE', 'WEAK', 100)`,
		`INSERT INTO shipyard_prices VALUES ('X1-A-1', 'SHIP_PROBE', CURRENT_TIMESTAMP, 1000, 'MODERATE', 'WEAK')`,
		`INSERT INTO ship_specs VALUES ('SHIP_PROBE', '{}', CURRENT_TIMESTAMP)`,
		`INSERT INTO probe_posts VALUES ('ZED-2', 'X1-A-1', CURRENT_TIMESTAMP)`,
		`INSERT INTO trade_jobs (ship, kind, phase, good, buy_market, sell_market, target, max_price, spend_limit, started_at)
			VALUES ('ZED-3', 'trade', 'buy', 'ALUMINUM', 'X1-A-1', 'X1-A-2', 'X1-A-2', 135, 50000, CURRENT_TIMESTAMP)`,
		`INSERT INTO trade_results (ship, kind, good, buy_market, sell_market, sell_markets, units_bought, units_sold,
			spent_goods, spent_fuel, earned, started_at, ended_at, outcome)
			VALUES ('ZED-3', 'trade', 'ALUMINUM', 'X1-A-1', 'X1-A-2', 'X1-A-2', 20, 20, 2000, 0, 3000,
			CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 'done')`,
		`INSERT INTO market_goods (waypoint, good, kind) VALUES ('X1-A-1', 'FUEL', 'EXPORT')`,
		`INSERT INTO shipyards VALUES ('X1-A-1', CURRENT_TIMESTAMP)`,
		`INSERT INTO shipyard_ships (waypoint, type, name) VALUES ('X1-A-1', 'SHIP_PROBE', 'Probe')`,
		`INSERT INTO jump_gates VALUES ('X1-A-2', '[]', CURRENT_TIMESTAMP)`,
		`INSERT INTO surveys VALUES ('sig', 'X1-A-3', 'SMALL', '[]', CURRENT_TIMESTAMP, '{}')`,
		`INSERT INTO transactions (at, ship, waypoint, good, type, units, price_per_unit, total)
			VALUES (CURRENT_TIMESTAMP, 'ZED-1', 'X1-A-1', 'FUEL', 'BUY', 1, 1, 1)`,
		`INSERT INTO ship_control (symbol, updated_at) VALUES ('ZED-1', CURRENT_TIMESTAMP)`,
		`INSERT INTO ship_runner (symbol, step, detail, updated_at) VALUES ('ZED-1', 's', 'd', CURRENT_TIMESTAMP)`,
		`UPDATE api_calls SET count = 42`,
		`INSERT INTO settings VALUES ('automation_paused', '1')`,
		`INSERT INTO settings VALUES ('default_callsign', 'ZED')`,
		`INSERT INTO settings VALUES ('credit_milestone', '1000')`,
		`INSERT INTO settings VALUES ('agent_token_refused', '1')`,
		`INSERT INTO settings VALUES ('reset_failed', 'x')`,
		`INSERT INTO tokens VALUES ('account', x'01', CURRENT_TIMESTAMP)`,
		`INSERT INTO tokens VALUES ('agent', x'02', CURRENT_TIMESTAMP)`,
		`INSERT INTO reset_history (callsign, faction, reset_date, started_at, ended_at,
			final_credits, peak_credits, ships, contracts_fulfilled, api_calls)
			VALUES ('OLD', 'COSMIC', '2026-11-01', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 1, 2, 3, 4, 5)`,
	}
	for _, q := range stmts {
		_, err := s.DB.Exec(q)
		require.NoError(t, err, q)
	}
}

func countRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	require.NoError(t, s.DB.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&n))
	return n
}

func TestClearPerResetEmptiesPerResetTables(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	fillEveryTable(t, s)

	require.NoError(t, s.Tx(ctx, func(q *db.Queries) error { return s.ClearPerReset(ctx, q) }))

	rows, err := s.DB.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	require.NoError(t, err)
	var tables []string
	for rows.Next() {
		var n string
		require.NoError(t, rows.Scan(&n))
		tables = append(tables, n)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	require.NotEmpty(t, tables)
	for _, n := range tables {
		if !permanentTables[n] {
			assert.Zero(t, countRows(t, s, n), "table %s should be empty", n)
		}
	}

	calls, err := s.Q.GetAPICalls(ctx)
	require.NoError(t, err)
	assert.Zero(t, calls)

	var kinds []string
	trows, err := s.DB.Query(`SELECT kind FROM tokens`)
	require.NoError(t, err)
	for trows.Next() {
		var k string
		require.NoError(t, trows.Scan(&k))
		kinds = append(kinds, k)
	}
	require.NoError(t, trows.Close())
	assert.Equal(t, []string{"account"}, kinds)

	for _, key := range []string{"automation_paused", "default_callsign"} {
		_, err := s.Q.GetSetting(ctx, key)
		assert.NoError(t, err, key)
	}
	for _, key := range []string{"credit_milestone", "agent_token_refused", "reset_failed"} {
		_, err := s.Q.GetSetting(ctx, key)
		assert.Error(t, err, key)
	}
	assert.Equal(t, 1, countRows(t, s, "reset_history"))
}

func TestClearPerResetClearsShipyardTables(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	fillEveryTable(t, s)
	require.NotZero(t, countRows(t, s, "shipyard_prices"))
	require.NotZero(t, countRows(t, s, "ship_specs"))

	require.NoError(t, s.Tx(ctx, func(q *db.Queries) error { return s.ClearPerReset(ctx, q) }))

	assert.Zero(t, countRows(t, s, "shipyard_prices"))
	assert.Zero(t, countRows(t, s, "ship_specs"))
}

func TestClearPerResetRollsBack(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	fillEveryTable(t, s)

	boom := errors.New("boom")
	err := s.Tx(ctx, func(q *db.Queries) error {
		if err := s.ClearPerReset(ctx, q); err != nil {
			return err
		}
		return boom
	})
	require.ErrorIs(t, err, boom)

	for _, n := range []string{"agent", "events", "agent_events", "credit_samples", "waypoints", "markets",
		"transactions", "ship_control", "ship_runner", "tokens", "settings"} {
		assert.NotZero(t, countRows(t, s, n), "table %s should be untouched", n)
	}
	calls, err := s.Q.GetAPICalls(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 42, calls)
}

func TestResetHistoryNewestFirst(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	older := db.InsertResetHistoryParams{
		Callsign: "OLD", Faction: "COSMIC", ResetDate: "2026-11-01",
		StartedAt: t0, EndedAt: t0.Add(24 * time.Hour),
		FinalCredits: 100, PeakCredits: 500, Ships: 3, ContractsFulfilled: 2, ApiCalls: 900,
	}
	newer := db.InsertResetHistoryParams{
		Callsign: "NEW", Faction: "VOID", ResetDate: "2026-12-01",
		StartedAt: t0.Add(48 * time.Hour), EndedAt: t0.Add(72 * time.Hour),
		FinalCredits: 7, PeakCredits: 8, Ships: 9, ContractsFulfilled: 1, ApiCalls: 10,
	}
	// Insert the newer row first so order comes from ended_at, not id.
	require.NoError(t, s.Q.InsertResetHistory(ctx, newer))
	require.NoError(t, s.Q.InsertResetHistory(ctx, older))

	got, err := s.Q.ListResetHistory(ctx)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "NEW", got[0].Callsign)
	assert.Equal(t, "OLD", got[1].Callsign)
	assert.Equal(t, "VOID", got[0].Faction)
	assert.Equal(t, "2026-12-01", got[0].ResetDate)
	assert.True(t, newer.StartedAt.Equal(got[0].StartedAt))
	assert.True(t, newer.EndedAt.Equal(got[0].EndedAt))
	assert.EqualValues(t, 7, got[0].FinalCredits)
	assert.EqualValues(t, 8, got[0].PeakCredits)
	assert.EqualValues(t, 9, got[0].Ships)
	assert.EqualValues(t, 1, got[0].ContractsFulfilled)
	assert.EqualValues(t, 10, got[0].ApiCalls)
}

func TestPeakCreditSample(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	peak, err := s.Q.PeakCreditSample(ctx)
	require.NoError(t, err)
	assert.Zero(t, peak)

	now := time.Now().UTC()
	require.NoError(t, s.Q.InsertCreditSample(ctx, db.InsertCreditSampleParams{At: now, Credits: 50}))
	require.NoError(t, s.Q.InsertCreditSample(ctx, db.InsertCreditSampleParams{At: now.Add(time.Minute), Credits: 900}))
	require.NoError(t, s.Q.InsertCreditSample(ctx, db.InsertCreditSampleParams{At: now.Add(2 * time.Minute), Credits: 300}))
	peak, err = s.Q.PeakCreditSample(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 900, peak)
}
