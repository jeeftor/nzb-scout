package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/oklog/ulid/v2"
)

// ErrInvalidHistoryCursor indicates that a history cursor is not a ULID.
var ErrInvalidHistoryCursor = errors.New("invalid history cursor")

// History lists the newest matching jobs and their confirmed sends. The next
// cursor is the last returned job ID when an older match exists.
func (s *Store) History(ctx context.Context, limit int, cursor, query string) (domain.HistoryPage, error) {
	if limit <= 0 || limit == math.MaxInt {
		return domain.HistoryPage{}, errors.New("invalid history limit")
	}
	if cursor != "" {
		id, err := ulid.ParseStrict(cursor)
		if err != nil {
			return domain.HistoryPage{}, ErrInvalidHistoryCursor
		}
		cursor = id.String()
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.HistoryPage{}, fmt.Errorf("begin history read: %w", err)
	}
	defer tx.Rollback()

	ids, err := historyIDs(ctx, tx, limit+1, cursor, query)
	if err != nil {
		return domain.HistoryPage{}, err
	}
	page := domain.HistoryPage{}
	if len(ids) > limit {
		ids = ids[:limit]
		page.NextCursor = ids[len(ids)-1]
	}
	page.Items = make([]domain.HistoryItem, 0, len(ids))
	for _, id := range ids {
		job, err := readJob(ctx, tx, id)
		if err != nil {
			return domain.HistoryPage{}, err
		}
		sends, err := historySends(ctx, tx, id)
		if err != nil {
			return domain.HistoryPage{}, err
		}
		page.Items = append(page.Items, domain.HistoryItem{Job: job, Sends: sends})
	}
	if err := tx.Commit(); err != nil {
		return domain.HistoryPage{}, fmt.Errorf("finish history read: %w", err)
	}
	return page, nil
}

func historyIDs(ctx context.Context, tx *sql.Tx, limit int, cursor, query string) ([]string, error) {
	// ULIDs sort by creation time. A cursor still works when its job was pruned.
	rows, err := tx.QueryContext(ctx, `SELECT id FROM jobs
		WHERE (?1 = '' OR id < ?1)
		  AND (?2 = '' OR instr(lower(json_extract(query_json, '$.header')), lower(?2)) > 0
		              OR instr(lower(json_extract(query_json, '$.title')), lower(?2)) > 0)
		ORDER BY id DESC LIMIT ?3`, cursor, query, limit)
	if err != nil {
		return nil, fmt.Errorf("list history jobs: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read history job ID: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate history job IDs: %w", err)
	}
	return ids, nil
}

func historySends(ctx context.Context, tx *sql.Tx, jobID string) ([]domain.SendRecord, error) {
	// An aliased result remains a result row so an older send retains its result ID.
	rows, err := tx.QueryContext(ctx, `SELECT sends.id, sends.result_id, sends.nzo_id, sends.category,
		sends.priority, sends.paused, sends.name, sends.user, sends.password, sends.sent_at, sends.last_status
		FROM sends JOIN results ON sends.result_id = results.id
		WHERE results.job_id = ? ORDER BY rtrim(sends.sent_at, 'Z') DESC, sends.id DESC`, jobID)
	if err != nil {
		return nil, fmt.Errorf("list history sends: %w", err)
	}
	defer rows.Close()
	sends := []domain.SendRecord{}
	for rows.Next() {
		var send domain.SendRecord
		var sentAt string
		if err := rows.Scan(&send.ID, &send.ResultID, &send.NzoID, &send.Category, &send.Priority, &send.Paused,
			&send.Name, &send.User, &send.Password, &sentAt, &send.Status); err != nil {
			return nil, fmt.Errorf("read history send: %w", err)
		}
		send.SentAt, err = time.Parse(time.RFC3339Nano, sentAt)
		if err != nil {
			return nil, fmt.Errorf("decode history send time: %w", err)
		}
		sends = append(sends, send)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate history sends: %w", err)
	}
	return sends, nil
}

// PruneHistory removes jobs finished before the cutoff. It returns cache
// hashes that no remaining result referenced when the transaction committed.
func (s *Store) PruneHistory(ctx context.Context, before time.Time) ([]string, error) {
	// UTC timestamps have optional fractional seconds. Remove the suffix so a
	// timestamp on an exact second sorts before its fractional continuations.
	cutoff := strings.TrimSuffix(formatTime(before), "Z")
	return s.deleteHistory(ctx, "SELECT id FROM jobs WHERE status <> 'running' AND rtrim(finished_at, 'Z') < ?", cutoff)
}

// ClearHistory removes finished jobs and returns their unreferenced NZB cache hashes.
func (s *Store) ClearHistory(ctx context.Context) ([]string, error) {
	return s.deleteHistory(ctx, "SELECT id FROM jobs WHERE status <> 'running'")
}

func (s *Store) deleteHistory(ctx context.Context, jobs string, args ...any) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin history deletion: %w", err)
	}
	defer tx.Rollback()

	hashes, err := unreferencedCacheHashes(ctx, tx, jobs, args...)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM jobs WHERE id IN (`+jobs+`)`, args...); err != nil {
		return nil, fmt.Errorf("delete history jobs: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit history deletion: %w", err)
	}
	return hashes, nil
}

// cacheReferences includes the hash in a Direct result's fetch reference even
// when saving its normalized cache metadata did not finish.
const cacheReferences = `
	SELECT job_id, nzb_sha256 AS sha FROM results WHERE nzb_sha256 <> ''
	UNION
	SELECT job_id, json_extract(ref_json, '$') AS sha FROM results
	WHERE json_extract(engines_json, '$[0]') = 'directsearch'
	  AND length(json_extract(ref_json, '$')) = 64
	  AND json_extract(ref_json, '$') NOT GLOB '*[^0-9a-f]*'`

// NZBCacheReferences lists hashes still needed by saved results.
func (s *Store) NZBCacheReferences(ctx context.Context) (map[string]struct{}, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT sha FROM (`+cacheReferences+`)`)
	if err != nil {
		return nil, fmt.Errorf("list NZB cache references: %w", err)
	}
	defer rows.Close()
	hashes := make(map[string]struct{})
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, fmt.Errorf("read NZB cache reference: %w", err)
		}
		hashes[sha] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate NZB cache references: %w", err)
	}
	return hashes, nil
}

func unreferencedCacheHashes(ctx context.Context, tx *sql.Tx, jobs string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `WITH deleted_jobs AS (`+jobs+`), refs AS (`+cacheReferences+`)
		SELECT DISTINCT removed.sha FROM refs AS removed
		WHERE removed.job_id IN (SELECT id FROM deleted_jobs)
		  AND NOT EXISTS (
		    SELECT 1 FROM refs AS retained WHERE retained.sha = removed.sha
		      AND retained.job_id NOT IN (SELECT id FROM deleted_jobs)
		  )`, args...)
	if err != nil {
		return nil, fmt.Errorf("list unreferenced NZB cache hashes: %w", err)
	}
	defer rows.Close()
	var hashes []string
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, fmt.Errorf("read unreferenced NZB cache hash: %w", err)
		}
		hashes = append(hashes, sha)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate unreferenced NZB cache hashes: %w", err)
	}
	return hashes, nil
}
