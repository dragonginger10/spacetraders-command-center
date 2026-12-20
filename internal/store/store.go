// Package store opens the SQLite database and applies migrations.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"sync"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // pure-Go SQLite driver ("sqlite")

	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

//go:embed migrations/*.sql
var migrations embed.FS

// gooseMu guards goose's package-level FS, logger and dialect settings.
var gooseMu sync.Mutex

// Store bundles the database handle and the generated queries.
type Store struct {
	DB *sql.DB
	Q  *db.Queries
	// writer serves Tx only. Its transactions take the write lock at BEGIN
	// (_txlock=immediate), waiting out busy_timeout: a deferred one that
	// reads and then writes fails at once with SQLITE_BUSY when another
	// connection committed in between. DB stays deferred, so a read-only
	// transaction never queues behind a writer.
	writer *sql.DB
}

// Open opens (creating if needed) the database at path and runs migrations.
// The PRAGMAs are set in the DSN so every pooled connection gets them.
func Open(ctx context.Context, path string) (*Store, error) {
	dsn := "file:" + url.PathEscape(path) +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)"
	sdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := sdb.PingContext(ctx); err != nil {
		_ = sdb.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := migrate(ctx, sdb); err != nil {
		_ = sdb.Close()
		return nil, err
	}
	writer, err := sql.Open("sqlite", dsn+"&_txlock=immediate")
	if err != nil {
		_ = sdb.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	return &Store{DB: sdb, Q: db.New(sdb), writer: writer}, nil
}

func migrate(ctx context.Context, sdb *sql.DB) error {
	gooseMu.Lock()
	defer gooseMu.Unlock()
	goose.SetLogger(goose.NopLogger())
	goose.SetBaseFS(migrations)
	if err := goose.SetDialect("sqlite3"); err != nil {
		return fmt.Errorf("set dialect: %w", err)
	}
	if err := goose.UpContext(ctx, sdb, "migrations"); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}
	return nil
}

// Close closes the underlying database.
func (s *Store) Close() error {
	err := s.DB.Close()
	if s.writer != nil {
		err = errors.Join(err, s.writer.Close())
	}
	return err
}
