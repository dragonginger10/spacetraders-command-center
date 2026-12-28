package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// openAt opens a fresh database migrated only up to version.
func openAt(t *testing.T, version int64) *sql.DB {
	t.Helper()
	sdb, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "old.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sdb.Close() })
	gooseTo(t, sdb, version, true)
	return sdb
}

// gooseTo migrates sdb up (or down) to version.
func gooseTo(t *testing.T, sdb *sql.DB, version int64, up bool) {
	t.Helper()
	gooseMu.Lock()
	defer gooseMu.Unlock()
	goose.SetLogger(goose.NopLogger())
	goose.SetBaseFS(migrations)
	require.NoError(t, goose.SetDialect("sqlite3"))
	if up {
		require.NoError(t, goose.UpToContext(context.Background(), sdb, "migrations", version))
	} else {
		require.NoError(t, goose.DownToContext(context.Background(), sdb, "migrations", version))
	}
}

func TestMigrationBackfillsPricedAt(t *testing.T) {
	sdb := openAt(t, 6)
	fetched := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	for _, q := range []string{
		`INSERT INTO markets (waypoint, fetched_at) VALUES ('X1-A-1', ?)`,
		`INSERT INTO markets (waypoint, fetched_at) VALUES ('X1-A-2', ?)`,
	} {
		_, err := sdb.Exec(q, fetched)
		require.NoError(t, err)
	}
	_, err := sdb.Exec(`INSERT INTO market_goods (waypoint, good, kind, purchase, sell) VALUES ('X1-A-1', 'FUEL', 'EXCHANGE', 70, 68)`)
	require.NoError(t, err)
	_, err = sdb.Exec(`INSERT INTO market_goods (waypoint, good, kind) VALUES ('X1-A-2', 'FUEL', 'EXCHANGE')`)
	require.NoError(t, err)

	require.NoError(t, migrate(context.Background(), sdb))

	q := db.New(sdb)
	priced, err := q.GetMarketFetch(context.Background(), "X1-A-1")
	require.NoError(t, err)
	require.True(t, priced.PricedAt.Valid)
	assert.True(t, priced.PricedAt.Time.Equal(fetched))
	unpriced, err := q.GetMarketFetch(context.Background(), "X1-A-2")
	require.NoError(t, err)
	assert.False(t, unpriced.PricedAt.Valid)
}

func TestMigrationAddsWaypointConstructionAndClearsFetches(t *testing.T) {
	sdb := openAt(t, 11)
	ctx := context.Background()
	_, err := sdb.Exec(`INSERT INTO waypoints (symbol, system, type, x, y) VALUES ('X1-A-1', 'X1-A', 'PLANET', 0, 0)`)
	require.NoError(t, err)
	_, err = sdb.Exec(`INSERT INTO system_fetches (system, fetched_at) VALUES ('X1-A', ?)`, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)

	require.NoError(t, migrate(ctx, sdb))
	q := db.New(sdb)
	wp, err := q.GetWaypoint(ctx, "X1-A-1")
	require.NoError(t, err)
	assert.Zero(t, wp.UnderConstruction)
	_, err = q.GetSystemFetch(ctx, "X1-A")
	assert.ErrorIs(t, err, sql.ErrNoRows, "old system fetches are cleared so waypoints are fetched again")
}

func TestProbePostWaypointUnique(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	at := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	require.NoError(t, s.Q.PutProbePost(ctx, db.PutProbePostParams{Ship: "Z-2", Waypoint: "X1-A-1", AssignedAt: at}))
	err := s.Q.PutProbePost(ctx, db.PutProbePostParams{Ship: "Z-3", Waypoint: "X1-A-1", AssignedAt: at})
	assert.Error(t, err, "two probes may not share a waypoint")

	require.NoError(t, s.Q.PutProbePost(ctx, db.PutProbePostParams{Ship: "Z-2", Waypoint: "X1-A-2", AssignedAt: at}))
	posts, err := s.Q.ListProbePosts(ctx)
	require.NoError(t, err)
	require.Len(t, posts, 1)
	assert.Equal(t, "Z-2", posts[0].Ship)
	assert.Equal(t, "X1-A-2", posts[0].Waypoint)

	require.NoError(t, s.Q.DeleteProbePost(ctx, "Z-2"))
	posts, err = s.Q.ListProbePosts(ctx)
	require.NoError(t, err)
	assert.Empty(t, posts)
}
