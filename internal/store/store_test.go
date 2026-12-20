package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "stcc.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOpenMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stcc.db")
	s, err := Open(context.Background(), path)
	require.NoError(t, err)
	require.NoError(t, s.Close())

	s, err = Open(context.Background(), path)
	require.NoError(t, err)
	defer func() { _ = s.Close() }()

	var mode string
	require.NoError(t, s.DB.QueryRow("PRAGMA journal_mode").Scan(&mode))
	assert.Equal(t, "wal", mode)
	var fk int
	require.NoError(t, s.DB.QueryRow("PRAGMA foreign_keys").Scan(&fk))
	assert.Equal(t, 1, fk)
}

func TestSettingsUpsert(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)

	_, err := s.Q.GetSetting(ctx, "k")
	assert.ErrorIs(t, err, sql.ErrNoRows)

	require.NoError(t, s.Q.PutSetting(ctx, db.PutSettingParams{Key: "k", Value: "a"}))
	require.NoError(t, s.Q.PutSetting(ctx, db.PutSettingParams{Key: "k", Value: "b"}))
	v, err := s.Q.GetSetting(ctx, "k")
	require.NoError(t, err)
	assert.Equal(t, "b", v)
}

func TestTokensUpsertAndDelete(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	now := time.Now().UTC()

	require.NoError(t, s.Q.PutToken(ctx, db.PutTokenParams{Kind: "account", Sealed: []byte{1}, UpdatedAt: now}))
	require.NoError(t, s.Q.PutToken(ctx, db.PutTokenParams{Kind: "account", Sealed: []byte{2}, UpdatedAt: now}))
	require.NoError(t, s.Q.PutToken(ctx, db.PutTokenParams{Kind: "agent", Sealed: []byte{3}, UpdatedAt: now}))

	tok, err := s.Q.GetToken(ctx, "account")
	require.NoError(t, err)
	assert.Equal(t, []byte{2}, tok.Sealed)

	err = s.Q.PutToken(ctx, db.PutTokenParams{Kind: "bogus", Sealed: []byte{9}, UpdatedAt: now})
	assert.Error(t, err)

	require.NoError(t, s.Q.DeleteTokens(ctx))
	_, err = s.Q.GetToken(ctx, "agent")
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestAgentUpsertAndDelete(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	p := db.PutAgentParams{Symbol: "ABC", Faction: "COSMIC", Headquarters: "X1-A-B", ResetDate: "2026-12-14", RegisteredAt: time.Now().UTC()}
	require.NoError(t, s.Q.PutAgent(ctx, p))
	p.Symbol = "DEF"
	require.NoError(t, s.Q.PutAgent(ctx, p))
	a, err := s.Q.GetAgent(ctx)
	require.NoError(t, err)
	assert.Equal(t, "DEF", a.Symbol)
	require.NoError(t, s.Q.DeleteAgent(ctx))
	_, err = s.Q.GetAgent(ctx)
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestAPICallsIncrement(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	for i := int64(1); i <= 3; i++ {
		n, err := s.Q.IncrementAPICalls(ctx)
		require.NoError(t, err)
		assert.Equal(t, i, n)
	}
	n, err := s.Q.GetAPICalls(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(3), n)
	require.NoError(t, s.Q.ResetAPICalls(ctx))
	n, err = s.Q.GetAPICalls(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(0), n)
}

// A transaction that reads, then writes after another connection committed,
// must wait for the lock rather than fail with SQLITE_BUSY.
func TestTxReadThenWriteUnderConcurrentWrite(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		other := make(chan error, 1)
		err := s.Tx(ctx, func(q *db.Queries) error {
			if _, err := q.ListTradeJobs(ctx); err != nil {
				return err
			}
			go func() { other <- s.Q.PutSetting(ctx, db.PutSettingParams{Key: "k", Value: "v"}) }()
			time.Sleep(50 * time.Millisecond) // let the other write land, if it can
			return q.PutSetting(ctx, db.PutSettingParams{Key: "mine", Value: "v"})
		})
		require.NoError(t, err)
		require.NoError(t, <-other)
	}
}

// A read-only transaction on DB never waits for a writer: only Tx takes the
// write lock when it begins.
func TestReadTxDoesNotWaitForTx(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	holding, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.Tx(ctx, func(q *db.Queries) error {
			if err := q.PutSetting(ctx, db.PutSettingParams{Key: "k", Value: "v"}); err != nil {
				return err
			}
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding
	start := time.Now()
	tx, err := s.DB.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = s.Q.WithTx(tx).ListTradeJobs(ctx)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	assert.Less(t, time.Since(start), time.Second, "the read waited for the writer")
	close(release)
	require.NoError(t, <-done)
}
