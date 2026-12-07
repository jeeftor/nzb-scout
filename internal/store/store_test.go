package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenMigratesAndReopensDatabase(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "state # files")
	database, err := Open(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	if info, err := os.Stat(filepath.Join(dataDir, "nzb")); err != nil || !info.IsDir() {
		t.Fatalf("NZB cache directory was not created: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dataDir, "nzb-scout.db")); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("database file was not created: %v", err)
	}
	var mode string
	if err := database.db.QueryRowContext(t.Context(), "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal mode = %q, error = %v", mode, err)
	}
	var tableCount int
	query := "SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name IN ('jobs', 'results', 'checks', 'sends')"
	if err := database.db.QueryRowContext(t.Context(), query).Scan(&tableCount); err != nil || tableCount != 4 {
		t.Fatalf("created %d of the 4 milestone tables, error = %v", tableCount, err)
	}
	_, err = database.db.ExecContext(t.Context(), `INSERT INTO jobs (id, query_json, status, engines_json, created_at)
		VALUES ('fixture', '{}', 'done', '{}', '2024-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	database, err = Open(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var version int
	if err := database.db.QueryRowContext(t.Context(), "PRAGMA user_version").Scan(&version); err != nil || version != 3 {
		t.Fatalf("schema version = %d, error = %v", version, err)
	}
	var status string
	if err := database.db.QueryRowContext(t.Context(), "SELECT status FROM jobs WHERE id = 'fixture'").Scan(&status); err != nil || status != "done" {
		t.Fatalf("reopened job status = %q, error = %v", status, err)
	}
}

func TestOpenRejectsFutureSchema(t *testing.T) {
	dataDir := t.TempDir()
	database, err := Open(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.db.ExecContext(t.Context(), "PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(t.Context(), dataDir)
	if err == nil {
		_ = reopened.Close()
		t.Fatal("expected opening a newer schema to fail")
	}
	if !strings.Contains(err.Error(), "unsupported schema version 99") {
		t.Fatalf("unexpected error: %v", err)
	}
}
