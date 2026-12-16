// Package store opens and migrates the application's SQLite database.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

//go:embed migrations/001_initial.sql
var initialMigration string

//go:embed migrations/002_job_outcomes.sql
var jobOutcomesMigration string

//go:embed migrations/003_result_dedupe.sql
var resultDedupeMigration string

//go:embed migrations/004_check_reports.sql
var checkReportsMigration string

//go:embed migrations/005_send_password.sql
var sendPasswordMigration string

// Store holds the connection pool for the application's state database.
type Store struct {
	db *sql.DB
}

// Open prepares the NZB cache directory and applies pending migrations.
func Open(ctx context.Context, dataDir string) (*Store, error) {
	cacheDir := filepath.Join(dataDir, "nzb")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, fmt.Errorf("create NZB cache: %w", err)
	}

	path, err := filepath.Abs(filepath.Join(dataDir, "nzb-scout.db"))
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	// Job data can include archive passwords. Apply private permissions at creation.
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open database file: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("close database file: %w", err)
	}

	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	dsn.RawQuery = url.Values{
		"_pragma": {"busy_timeout(5000)", "foreign_keys(ON)", "journal_mode(WAL)"},
		"_txlock": {"immediate"},
	}.Encode()
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite database %q: %w", path, err)
	}

	if err := migrate(ctx, db, []string{initialMigration, jobOutcomesMigration, resultDedupeMigration, checkReportsMigration, sendPasswordMigration}); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate database %q: %w", path, err)
	}
	return &Store{db: db}, nil
}

// Ping checks that the connection pool can reach the database.
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Close releases the database connections.
func (s *Store) Close() error {
	return s.db.Close()
}

func migrate(ctx context.Context, db *sql.DB, migrations []string) error {
	// Acquire the SQLite writer lock before reading user_version so concurrent
	// starts do not both attempt to apply the same migration.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration transaction: %w", err)
	}
	defer tx.Rollback()

	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version < 0 || version > len(migrations) {
		return fmt.Errorf("unsupported schema version %d, expected 0 through %d", version, len(migrations))
	}
	for i, migration := range migrations[version:] {
		nextVersion := version + i + 1
		if _, err := tx.ExecContext(ctx, migration); err != nil {
			return fmt.Errorf("apply migration %d: %w", nextVersion, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", nextVersion)); err != nil {
			return fmt.Errorf("set schema version %d: %w", nextVersion, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migrations: %w", err)
	}
	return nil
}
