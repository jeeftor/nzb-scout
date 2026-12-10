package headerarchive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The range ledger shares the local header-index database. It resolves the
// same file ArchiveIndex uses: the compact index when present, the legacy
// index otherwise, or a new compact file. The archive mount and the app store
// database never hold it.

const rangeIndexSchemaVersion = "1"

const rangeIndexSchema = `
CREATE TABLE IF NOT EXISTS archive_index_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS archive_ranges (
	provider TEXT NOT NULL,
	group_name TEXT NOT NULL,
	first_pos INTEGER NOT NULL,
	last_pos INTEGER NOT NULL,
	chunk_file TEXT NOT NULL DEFAULT '',
	state TEXT NOT NULL,
	size INTEGER NOT NULL DEFAULT 0,
	modified_ns INTEGER NOT NULL DEFAULT 0,
	validated INTEGER NOT NULL DEFAULT 0,
	attempts INTEGER NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT '',
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (provider, group_name, first_pos, last_pos)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS archive_ranges_lookup
	ON archive_ranges (provider, group_name, state, first_pos);
`

// ChunkFile describes one saved chunk observed in a dataset directory.
type ChunkFile struct {
	Name string
	bounds
	Size       int64
	ModifiedNs int64
}

// FailedRange reports one article range whose fetches exhausted the retry budget.
type FailedRange struct {
	First     int64     `json:"first"`
	Last      int64     `json:"last"`
	Attempts  int       `json:"attempts"`
	LastError string    `json:"lastError,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// MarshalJSON includes decimal positions for consumers with limited integer precision.
func (r FailedRange) MarshalJSON() ([]byte, error) {
	type failedRange FailedRange
	return json.Marshal(struct {
		failedRange
		FirstPosition int64 `json:"firstPosition,string"`
		LastPosition  int64 `json:"lastPosition,string"`
	}{failedRange(r), r.First, r.Last})
}

// RangeIndex is a derived cache of saved and failed article ranges. Chunk files
// remain the source of truth; Reconcile syncs the index with a dataset listing.
type RangeIndex struct {
	mu      sync.Mutex
	db      *sql.DB
	path    string
	dataDir string
}

// OpenRangeIndex opens the range ledger inside the local header-index
// database, creating the compact index file when no index exists yet. An
// unreadable database is reported rather than deleted because it also holds
// the header search index.
func OpenRangeIndex(ctx context.Context, dataDir string) (*RangeIndex, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := rangeIndexLocation(dataDir)
	if err != nil {
		return nil, err
	}
	return openRangeIndex(ctx, path)
}

// rangeIndexLocation picks the header-index file the ledger lives in, matching
// ArchiveIndex's preference for the compact format.
func rangeIndexLocation(dataDir string) (string, error) {
	absolute, err := filepath.Abs(dataDir)
	if err != nil {
		return "", fmt.Errorf("resolve archive index directory: %w", err)
	}
	compact := filepath.Join(absolute, compactIndexFilename)
	if _, err := os.Stat(compact); err == nil {
		return compact, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("stat compact archive index: %w", err)
	}
	legacy := filepath.Join(absolute, legacyIndexFilename)
	if _, err := os.Stat(legacy); err == nil {
		return legacy, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("stat legacy archive index: %w", err)
	}
	return compact, nil
}

func (r *RangeIndex) acquireDB(ctx context.Context) (*sql.DB, func(), error) {
	r.mu.Lock()
	db, err := r.activeDB(ctx)
	if err != nil {
		r.mu.Unlock()
		return nil, nil, err
	}
	return db, r.mu.Unlock, nil
}

// The caller holds mu through the database operation so publication cannot
// copy and switch the ledger between resolution and a write.
func (r *RangeIndex) activeDB(ctx context.Context) (*sql.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.dataDir == "" {
		return r.db, nil
	}
	path, err := rangeIndexLocation(r.dataDir)
	if err != nil {
		return nil, err
	}
	if r.db != nil && r.path == path {
		return r.db, nil
	}
	opened, err := openRangeIndex(ctx, path)
	if err != nil {
		return nil, err
	}
	if r.db != nil {
		_ = r.db.Close()
	}
	r.db, r.path = opened.db, opened.path
	return r.db, nil
}

func openRangeIndex(ctx context.Context, path string) (*RangeIndex, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve archive index path: %w", err)
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create archive index: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("close archive index file: %w", err)
	}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	dsn.RawQuery = url.Values{
		"_pragma": {"busy_timeout(5000)", "foreign_keys(ON)", "journal_mode(WAL)"},
		"_txlock": {"immediate"},
	}.Encode()
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open archive index: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := initRangeIndex(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &RangeIndex{db: db, path: path}, nil
}

func initRangeIndex(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin archive index setup: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, rangeIndexSchema); err != nil {
		return fmt.Errorf("initialize archive index: %w", err)
	}
	var version string
	err = tx.QueryRowContext(ctx, "SELECT value FROM archive_index_meta WHERE key = 'schema_version'").Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO archive_index_meta (key, value) VALUES ('schema_version', ?)", rangeIndexSchemaVersion); err != nil {
			return fmt.Errorf("record archive index schema: %w", err)
		}
	case err != nil:
		return fmt.Errorf("check archive index schema: %w", err)
	case version != rangeIndexSchemaVersion:
		return fmt.Errorf("unsupported archive index schema version %q", version)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit archive index setup: %w", err)
	}
	return nil
}

// preserveRangeLedger copies the range tables into a rebuilt index so failed
// marks and validation state survive a header-index migration. Sources
// without the tables are left alone.
func preserveRangeLedger(ctx context.Context, source, target *indexDatabase) error {
	var present string
	err := source.QueryRowContext(ctx,
		"SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'archive_ranges'").Scan(&present)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check range ledger: %w", err)
	}
	if _, err := target.ExecContext(ctx, rangeIndexSchema); err != nil {
		return fmt.Errorf("create range ledger in rebuilt index: %w", err)
	}
	attach := "ATTACH DATABASE '" + strings.ReplaceAll(source.path, "'", "''") + "' AS ledger"
	if _, err := target.ExecContext(ctx, attach); err != nil {
		return fmt.Errorf("attach range ledger source: %w", err)
	}
	defer func() { _, _ = target.ExecContext(context.Background(), "DETACH DATABASE ledger") }()
	for _, table := range []string{"archive_index_meta", "archive_ranges"} {
		var name string
		if err := source.QueryRowContext(ctx,
			"SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&name); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return fmt.Errorf("check range ledger table %s: %w", table, err)
		}
		if _, err := target.ExecContext(ctx,
			fmt.Sprintf("INSERT OR REPLACE INTO %s SELECT * FROM ledger.%s", table, table)); err != nil {
			return fmt.Errorf("copy range ledger table %s: %w", table, err)
		}
	}
	return nil
}

// Close releases the index database.
func (r *RangeIndex) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.db == nil {
		return nil
	}
	return r.db.Close()
}

// Reconcile syncs one dataset's saved rows with the chunk files on disk.
// Files that appeared or changed lose their validation mark; rows whose files
// disappeared are removed. Failed rows survive unless a saved chunk now covers
// the same range.
func (r *RangeIndex) Reconcile(ctx context.Context, provider, group string, files []ChunkFile) error {
	db, release, err := r.acquireDB(ctx)
	if err != nil {
		return err
	}
	defer release()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin archive index reconcile: %w", err)
	}
	defer tx.Rollback()
	now := time.Now().UnixNano()
	// Read the stored saved rows once so unchanged chunks skip the upsert.
	rows, err := tx.QueryContext(ctx,
		"SELECT chunk_file, size, modified_ns FROM archive_ranges WHERE provider = ? AND group_name = ? AND state = 'saved'",
		provider, group)
	if err != nil {
		return fmt.Errorf("list indexed archive chunks: %w", err)
	}
	stored := make(map[string][2]int64)
	for rows.Next() {
		var name string
		var stamp [2]int64
		if err := rows.Scan(&name, &stamp[0], &stamp[1]); err != nil {
			rows.Close()
			return fmt.Errorf("read indexed archive chunk: %w", err)
		}
		stored[name] = stamp
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("read indexed archive chunks: %w", err)
	}
	rows.Close()
	upsert, err := tx.PrepareContext(ctx, `
INSERT INTO archive_ranges
	(provider, group_name, first_pos, last_pos, chunk_file, state, size, modified_ns, validated, attempts, last_error, updated_at)
VALUES (?, ?, ?, ?, ?, 'saved', ?, ?, 0, 0, '', ?)
ON CONFLICT (provider, group_name, first_pos, last_pos) DO UPDATE SET
	chunk_file = excluded.chunk_file,
	state = 'saved',
	size = excluded.size,
	modified_ns = excluded.modified_ns,
	validated = CASE
		WHEN archive_ranges.state = 'saved'
			AND archive_ranges.size = excluded.size
			AND archive_ranges.modified_ns = excluded.modified_ns
		THEN archive_ranges.validated
		ELSE 0
	END,
	attempts = 0,
	last_error = '',
	updated_at = excluded.updated_at`)
	if err != nil {
		return fmt.Errorf("prepare archive index reconcile: %w", err)
	}
	defer upsert.Close()
	present := make(map[string]bool, len(files))
	for _, file := range files {
		present[file.Name] = true
		if stamp, ok := stored[file.Name]; ok && stamp[0] == file.Size && stamp[1] == file.ModifiedNs {
			continue
		}
		if _, err := upsert.ExecContext(ctx, provider, group, file.First, file.Last,
			file.Name, file.Size, file.ModifiedNs, now); err != nil {
			return fmt.Errorf("record archive chunk %s: %w", file.Name, err)
		}
	}
	var stale []string
	for name := range stored {
		if !present[name] {
			stale = append(stale, name)
		}
	}
	remove, err := tx.PrepareContext(ctx,
		"DELETE FROM archive_ranges WHERE provider = ? AND group_name = ? AND state = 'saved' AND chunk_file = ?")
	if err != nil {
		return fmt.Errorf("prepare archive index cleanup: %w", err)
	}
	defer remove.Close()
	for _, name := range stale {
		if _, err := remove.ExecContext(ctx, provider, group, name); err != nil {
			return fmt.Errorf("remove stale archive chunk %s: %w", name, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit archive index reconcile: %w", err)
	}
	return nil
}

type indexedChunk struct {
	bounds
	file      string
	validated bool
}

// SavedRanges returns saved chunks overlapping target, ordered by first position.
func (r *RangeIndex) SavedRanges(ctx context.Context, provider, group string, target bounds) ([]indexedChunk, error) {
	db, release, err := r.acquireDB(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	rows, err := db.QueryContext(ctx, `
SELECT first_pos, last_pos, chunk_file, validated FROM archive_ranges
WHERE provider = ? AND group_name = ? AND state = 'saved'
	AND last_pos >= ? AND first_pos <= ?
ORDER BY first_pos`, provider, group, target.First, target.Last)
	if err != nil {
		return nil, fmt.Errorf("read indexed archive ranges: %w", err)
	}
	defer rows.Close()
	var saved []indexedChunk
	for rows.Next() {
		var chunk indexedChunk
		var validated int
		if err := rows.Scan(&chunk.First, &chunk.Last, &chunk.file, &validated); err != nil {
			return nil, fmt.Errorf("read indexed archive range: %w", err)
		}
		chunk.validated = validated != 0
		saved = append(saved, chunk)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read indexed archive ranges: %w", err)
	}
	return saved, nil
}

// FailedRanges returns failed ranges overlapping target, ordered by first position.
func (r *RangeIndex) FailedRanges(ctx context.Context, provider, group string, target bounds) ([]bounds, error) {
	db, release, err := r.acquireDB(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	rows, err := db.QueryContext(ctx, `
SELECT first_pos, last_pos FROM archive_ranges
WHERE provider = ? AND group_name = ? AND state = 'failed'
	AND last_pos >= ? AND first_pos <= ?
ORDER BY first_pos`, provider, group, target.First, target.Last)
	if err != nil {
		return nil, fmt.Errorf("read failed archive ranges: %w", err)
	}
	defer rows.Close()
	var failed []bounds
	for rows.Next() {
		var batch bounds
		if err := rows.Scan(&batch.First, &batch.Last); err != nil {
			return nil, fmt.Errorf("read failed archive range: %w", err)
		}
		failed = append(failed, batch)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read failed archive ranges: %w", err)
	}
	return failed, nil
}

// ListFailed returns every failed range for a dataset for status reporting.
func (r *RangeIndex) ListFailed(ctx context.Context, provider, group string) ([]FailedRange, error) {
	db, release, err := r.acquireDB(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	rows, err := db.QueryContext(ctx, `
SELECT first_pos, last_pos, attempts, last_error, updated_at FROM archive_ranges
WHERE provider = ? AND group_name = ? AND state = 'failed'
ORDER BY first_pos`, provider, group)
	if err != nil {
		return nil, fmt.Errorf("list failed archive ranges: %w", err)
	}
	defer rows.Close()
	failed := []FailedRange{}
	for rows.Next() {
		var item FailedRange
		var updated int64
		if err := rows.Scan(&item.First, &item.Last, &item.Attempts, &item.LastError, &updated); err != nil {
			return nil, fmt.Errorf("read failed archive range: %w", err)
		}
		item.UpdatedAt = time.Unix(0, updated).UTC()
		failed = append(failed, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list failed archive ranges: %w", err)
	}
	return failed, nil
}

// removeFailedCoverage preserves the portions of each failed mark outside
// batch. The caller owns the transaction with the corresponding state change.
func removeFailedCoverage(ctx context.Context, tx *sql.Tx, provider, group string, batch bounds, keepExact bool) error {
	if _, err := tx.ExecContext(ctx, `
INSERT OR IGNORE INTO archive_ranges
	(provider, group_name, first_pos, last_pos, state, attempts, last_error, updated_at)
SELECT provider, group_name, first_pos, ?, 'failed', attempts, last_error, updated_at
FROM archive_ranges
WHERE provider = ? AND group_name = ? AND state = 'failed'
	AND first_pos < ? AND last_pos >= ?`,
		batch.First-1, provider, group, batch.First, batch.First); err != nil {
		return fmt.Errorf("preserve failed positions before %d: %w", batch.First, err)
	}
	if _, err := tx.ExecContext(ctx, `
INSERT OR IGNORE INTO archive_ranges
	(provider, group_name, first_pos, last_pos, state, attempts, last_error, updated_at)
SELECT provider, group_name, ?, last_pos, 'failed', attempts, last_error, updated_at
FROM archive_ranges
WHERE provider = ? AND group_name = ? AND state = 'failed'
	AND first_pos <= ? AND last_pos > ?`,
		batch.Last+1, provider, group, batch.Last, batch.Last); err != nil {
		return fmt.Errorf("preserve failed positions after %d: %w", batch.Last, err)
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM archive_ranges
WHERE provider = ? AND group_name = ? AND state = 'failed'
	AND last_pos >= ? AND first_pos <= ?
	AND (NOT ? OR first_pos <> ? OR last_pos <> ?)`,
		provider, group, batch.First, batch.Last, keepExact, batch.First, batch.Last); err != nil {
		return fmt.Errorf("remove overlapping failure marks: %w", err)
	}
	return nil
}

func (r *RangeIndex) resolveFailed(ctx context.Context, provider, group string, batch bounds) error {
	db, release, err := r.acquireDB(ctx)
	if err != nil {
		return err
	}
	defer release()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin failure reconciliation: %w", err)
	}
	defer tx.Rollback()
	if err := removeFailedCoverage(ctx, tx, provider, group, batch, false); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit failure reconciliation: %w", err)
	}
	return nil
}

type rangeWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// MarkSaved records a freshly published chunk as verified saved state.
func (r *RangeIndex) MarkSaved(ctx context.Context, provider, group string, batch bounds, size, modifiedNs int64) error {
	return r.markSaved(ctx, provider, group, batch, size, modifiedNs, false)
}

func (r *RangeIndex) markSaved(ctx context.Context, provider, group string, batch bounds, size, modifiedNs int64, retry bool) error {
	db, release, err := r.acquireDB(ctx)
	if err != nil {
		return err
	}
	defer release()
	var writer rangeWriter = db
	var tx *sql.Tx
	if retry {
		tx, err = db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin saved range update: %w", err)
		}
		defer tx.Rollback()
		writer = tx
	}
	_, err = writer.ExecContext(ctx, `
INSERT INTO archive_ranges
	(provider, group_name, first_pos, last_pos, chunk_file, state, size, modified_ns, validated, attempts, last_error, updated_at)
VALUES (?, ?, ?, ?, ?, 'saved', ?, ?, 1, 0, '', ?)
ON CONFLICT (provider, group_name, first_pos, last_pos) DO UPDATE SET
	chunk_file = excluded.chunk_file,
	state = 'saved',
	size = excluded.size,
	modified_ns = excluded.modified_ns,
	validated = 1,
	attempts = 0,
	last_error = '',
	updated_at = excluded.updated_at`,
		provider, group, batch.First, batch.Last, chunkName(batch), size, modifiedNs, time.Now().UnixNano())
	if err != nil {
		return fmt.Errorf("record saved archive range %d-%d: %w", batch.First, batch.Last, err)
	}
	if tx != nil {
		if err := removeFailedCoverage(ctx, tx, provider, group, batch, false); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit saved range update: %w", err)
		}
	}
	return nil
}

// MarkValidated records that a saved chunk passed checksum validation.
func (r *RangeIndex) MarkValidated(ctx context.Context, provider, group string, batch bounds) error {
	db, release, err := r.acquireDB(ctx)
	if err != nil {
		return err
	}
	defer release()
	_, err = db.ExecContext(ctx, `
UPDATE archive_ranges SET validated = 1
WHERE provider = ? AND group_name = ? AND first_pos = ? AND last_pos = ? AND state = 'saved'`,
		provider, group, batch.First, batch.Last)
	if err != nil {
		return fmt.Errorf("mark archive range %d-%d validated: %w", batch.First, batch.Last, err)
	}
	return nil
}

// MarkFailed records a range whose fetches exhausted the NNTP retry budget.
// The attempt count grows on each exhaustion; a later saved chunk replaces the
// mark through the shared primary key.
func (r *RangeIndex) MarkFailed(ctx context.Context, provider, group string, batch bounds, cause error) error {
	return r.markFailed(ctx, provider, group, batch, cause, false)
}

func (r *RangeIndex) markFailed(ctx context.Context, provider, group string, batch bounds, cause error, retry bool) error {
	db, release, err := r.acquireDB(ctx)
	if err != nil {
		return err
	}
	defer release()
	var writer rangeWriter = db
	var tx *sql.Tx
	if retry {
		tx, err = db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin failed range update: %w", err)
		}
		defer tx.Rollback()
		if err := removeFailedCoverage(ctx, tx, provider, group, batch, true); err != nil {
			return err
		}
		writer = tx
	}
	message := cause.Error()
	const limit = 500
	if len(message) > limit {
		message = message[:limit]
	}
	_, err = writer.ExecContext(ctx, `
INSERT INTO archive_ranges
	(provider, group_name, first_pos, last_pos, chunk_file, state, attempts, last_error, updated_at)
VALUES (?, ?, ?, ?, '', 'failed', 1, ?, ?)
ON CONFLICT (provider, group_name, first_pos, last_pos) DO UPDATE SET
	state = 'failed',
	chunk_file = '',
	attempts = archive_ranges.attempts + 1,
	last_error = excluded.last_error,
	updated_at = excluded.updated_at
WHERE archive_ranges.state <> 'saved'`,
		provider, group, batch.First, batch.Last, message, time.Now().UnixNano())
	if err != nil {
		return fmt.Errorf("record failed archive range %d-%d: %w", batch.First, batch.Last, err)
	}
	if tx != nil {
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit failed range update: %w", err)
		}
	}
	return nil
}

// ClearFailed removes failed marks so later runs retry those ranges.
// It returns the number of cleared ranges.
func (r *RangeIndex) ClearFailed(ctx context.Context, provider, group string) (int64, error) {
	db, release, err := r.acquireDB(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	result, err := db.ExecContext(ctx, `
DELETE FROM archive_ranges
WHERE provider = ? AND group_name = ? AND state = 'failed'`, provider, group)
	if err != nil {
		return 0, fmt.Errorf("clear failed archive ranges: %w", err)
	}
	cleared, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count cleared archive ranges: %w", err)
	}
	return cleared, nil
}

// datasetChunkFiles lists parseable chunk files in a dataset directory.
func datasetChunkFiles(ctx context.Context, dataset *os.Root) ([]ChunkFile, error) {
	entries, err := fs.ReadDir(dataset.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("list archived ranges: %w", err)
	}
	files := make([]ChunkFile, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, ok := parseChunkName(entry.Name())
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("inspect archived chunk %s: %w", entry.Name(), err)
		}
		files = append(files, ChunkFile{
			Name: entry.Name(), bounds: batch, Size: info.Size(), ModifiedNs: info.ModTime().UnixNano(),
		})
	}
	return files, nil
}

// subtractFailed removes failed ranges from fetch gaps and reports how many
// positions were skipped. The failed ranges must be sorted by first position.
func subtractFailed(gaps, failed []bounds) ([]bounds, int64) {
	if len(failed) == 0 {
		return gaps, 0
	}
	var kept []bounds
	var total int64
	for _, gap := range gaps {
		total += gap.Last - gap.First + 1
		cursor := gap.First
		for _, mark := range failed {
			if mark.Last < cursor {
				continue
			}
			if mark.First > gap.Last {
				break
			}
			start := max(mark.First, gap.First)
			end := min(mark.Last, gap.Last)
			if start > cursor {
				kept = append(kept, bounds{First: cursor, Last: start - 1})
			}
			cursor = max(cursor, end+1)
			if cursor > gap.Last {
				break
			}
		}
		if cursor <= gap.Last {
			kept = append(kept, bounds{First: cursor, Last: gap.Last})
		}
	}
	var keptTotal int64
	for _, piece := range kept {
		keptTotal += piece.Last - piece.First + 1
	}
	return kept, total - keptTotal
}
