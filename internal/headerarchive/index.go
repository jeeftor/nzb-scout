package headerarchive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
	_ "modernc.org/sqlite"
)

const (
	indexFilename   = "header-index.sqlite"
	indexMatchLimit = 50
)

const indexSchema = `
CREATE TABLE indexed_chunks (
	provider TEXT NOT NULL,
	newsgroup TEXT NOT NULL,
	filename TEXT NOT NULL,
	size INTEGER NOT NULL,
	modified_ns INTEGER NOT NULL,
	header_count INTEGER NOT NULL,
	PRIMARY KEY (provider, newsgroup, filename)
) WITHOUT ROWID;

CREATE TABLE indexed_headers (
	provider TEXT NOT NULL,
	newsgroup TEXT NOT NULL,
	number INTEGER NOT NULL,
	subject TEXT NOT NULL,
	subject_normalized TEXT NOT NULL,
	poster TEXT NOT NULL,
	posted_at INTEGER NOT NULL,
	message_id TEXT NOT NULL,
	bytes INTEGER NOT NULL,
	PRIMARY KEY (provider, newsgroup, number)
) WITHOUT ROWID;

PRAGMA user_version = 1;
`

// ErrIndexDiverged reports that a saved chunk disagrees with the existing index.
var ErrIndexDiverged = errors.New("header archive differs from the local index")

// ErrIndexBusy reports that the local index is already importing saved headers.
var ErrIndexBusy = errors.New("a header index import is already active")

// ArchiveIndex imports saved records into a local SQLite database.
type ArchiveIndex struct {
	archiveRoot string
	path        string
	importMu    sync.Mutex
}

// IndexStats reports committed records by group and the size of the whole index.
type IndexStats struct {
	IndexedHeaders int64 `json:"indexedHeaders"`
	IndexedBatches int64 `json:"indexedBatches"`
	DatabaseBytes  int64 `json:"databaseBytes"`
	WALBytes       int64 `json:"walBytes"`
}

// IndexMatch previews one archived article and its original subject.
type IndexMatch struct {
	Number   string    `json:"number"`
	Subject  string    `json:"subject"`
	PostedAt time.Time `json:"postedAt"`
	Poster   string    `json:"poster"`
}

// IndexMatches reports a bounded preview and the elapsed lookup time.
type IndexMatches struct {
	Matches    []IndexMatch `json:"matches"`
	HasMore    bool         `json:"hasMore"`
	DurationMs int64        `json:"durationMs"`
}

// NewArchiveIndex configures the index without opening or creating its database.
func NewArchiveIndex(archiveRoot, dataDir string) *ArchiveIndex {
	return &ArchiveIndex{archiveRoot: archiveRoot, path: filepath.Join(dataDir, indexFilename)}
}

// Stats reports committed counts and file sizes. A missing index is empty.
func (i *ArchiveIndex) Stats(ctx context.Context, provider, group string) (IndexStats, error) {
	if err := validateIndexDataset(provider, group); err != nil {
		return IndexStats{}, err
	}
	db, err := i.open(ctx, false)
	if err != nil {
		return IndexStats{}, err
	}
	if db == nil {
		return IndexStats{}, nil
	}
	defer db.Close()
	return i.stats(ctx, db, provider, group)
}

// Search returns up to 50 recent rows whose subjects contain the literal query.
func (i *ArchiveIndex) Search(ctx context.Context, provider, group, needle string) (result IndexMatches, err error) {
	started := time.Now()
	result.Matches = []IndexMatch{}
	defer func() { result.DurationMs = time.Since(started).Milliseconds() }()
	if err := validateIndexDataset(provider, group); err != nil {
		return result, err
	}
	needle = strings.ToLower(strings.TrimSpace(needle))
	if needle == "" {
		return result, errors.New("a search header is required")
	}
	db, err := i.open(ctx, false)
	if err != nil || db == nil {
		return result, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `
SELECT number, subject, posted_at, poster
FROM indexed_headers
WHERE provider = ? AND newsgroup = ? AND instr(subject_normalized, ?) > 0
ORDER BY posted_at DESC, number DESC
LIMIT ?`, provider, group, needle, indexMatchLimit+1)
	if err != nil {
		return result, fmt.Errorf("search indexed headers: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		if len(result.Matches) == indexMatchLimit {
			result.HasMore = true
			break
		}
		var match IndexMatch
		var number, postedAt int64
		if err := rows.Scan(&number, &match.Subject, &postedAt, &match.Poster); err != nil {
			return result, fmt.Errorf("read indexed header: %w", err)
		}
		match.Number = strconv.FormatInt(number, 10)
		match.PostedAt = time.Unix(postedAt, 0).UTC()
		result.Matches = append(result.Matches, match)
	}
	if err := rows.Err(); err != nil {
		return result, fmt.Errorf("read indexed headers: %w", err)
	}
	return result, nil
}

func validateIndexDataset(provider, group string) error {
	if !providerPath.MatchString(provider) {
		return errors.New("invalid archive provider name")
	}
	if len(group) > 255 || !groupPath.MatchString(group) {
		return nntp.ErrInvalidGroup
	}
	return nil
}

func (i *ArchiveIndex) open(ctx context.Context, create bool) (*sql.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(i.path)
	if err != nil {
		return nil, fmt.Errorf("resolve header index path: %w", err)
	}
	if create {
		file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, fmt.Errorf("create header index: %w", err)
		}
		if err := file.Close(); err != nil {
			return nil, fmt.Errorf("close header index file: %w", err)
		}
	} else if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("stat header index: %w", err)
	}

	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	options := url.Values{"mode": {"ro"}, "_pragma": {"busy_timeout(5000)"}}
	if create {
		options.Set("mode", "rw")
		options.Add("_pragma", "journal_mode(WAL)")
		options.Set("_txlock", "immediate")
	}
	dsn.RawQuery = options.Encode()
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open header index: %w", err)
	}
	db.SetMaxOpenConns(1)
	if create {
		if err := initIndex(ctx, db); err != nil {
			_ = db.Close()
			return nil, err
		}
	} else {
		version, err := indexVersion(ctx, db)
		if err != nil || version == 0 {
			_ = db.Close()
			return nil, err
		}
	}
	return db, nil
}

type indexQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func indexVersion(ctx context.Context, db indexQuerier) (int, error) {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("check header index schema: %w", err)
	}
	if version != 0 && version != 1 {
		return 0, fmt.Errorf("unsupported header index schema version %d", version)
	}
	return version, nil
}

func initIndex(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin header index setup: %w", err)
	}
	defer tx.Rollback()
	version, err := indexVersion(ctx, tx)
	if err != nil {
		return err
	}
	if version == 0 {
		if _, err := tx.ExecContext(ctx, indexSchema); err != nil {
			return fmt.Errorf("initialize header index: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit header index setup: %w", err)
	}
	return nil
}

func (i *ArchiveIndex) stats(ctx context.Context, db *sql.DB, provider, group string) (IndexStats, error) {
	var result IndexStats
	const counts = `SELECT COUNT(*), COALESCE(SUM(header_count), 0)
FROM indexed_chunks WHERE provider = ? AND newsgroup = ?`
	if err := db.QueryRowContext(ctx, counts, provider, group).Scan(&result.IndexedBatches, &result.IndexedHeaders); err != nil {
		return IndexStats{}, fmt.Errorf("read header index counts: %w", err)
	}
	return i.sizes(result)
}

func (i *ArchiveIndex) sizes(result IndexStats) (IndexStats, error) {
	db, err := os.Stat(i.path)
	if err != nil {
		return IndexStats{}, fmt.Errorf("measure header index: %w", err)
	}
	result.DatabaseBytes = db.Size()
	wal, err := os.Stat(i.path + "-wal")
	if err == nil {
		result.WALBytes = wal.Size()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return IndexStats{}, fmt.Errorf("measure header index WAL: %w", err)
	}
	return result, nil
}
