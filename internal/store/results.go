package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

// Leave each source's engine list untouched. Canonical rows project the union,
// with the canonical origin first because its private reference uses that engine.
const resultSelect = `SELECT id, job_id,
	CASE WHEN canonical_id IS NULL AND cache_sequence IS NOT NULL THEN (
		SELECT json_group_array(engine) FROM (
			SELECT item.value AS engine
			FROM results AS member, json_each(member.engines_json) AS item
			WHERE (member.id = result.id OR member.canonical_id = result.id) AND item.type = 'text'
			GROUP BY item.value
			ORDER BY MIN(CASE WHEN member.id = result.id THEN item.key ELSE 2147483647 END), item.value
		)
	) ELSE engines_json END,
	subject, poster, posted_at, size, files, groups_json, ref_json,
	COALESCE(nzb_sha256, ''), COALESCE(msgset_hash, ''), complete, COALESCE(canonical_id, '')
	FROM results AS result`

var ErrInvalidResultCursor = errors.New("invalid result cursor")

func (s *Store) JobResults(ctx context.Context, jobID string, limit int, cursor string) (domain.ResultPage, error) {
	if limit <= 0 || limit == math.MaxInt {
		return domain.ResultPage{}, errors.New("invalid result limit")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.ResultPage{}, fmt.Errorf("begin result page read: %w", err)
	}
	defer tx.Rollback()

	var jobExists int
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE id = ?)`, jobID).Scan(&jobExists)
	if err != nil {
		return domain.ResultPage{}, fmt.Errorf("check result page job: %w", err)
	}
	if jobExists == 0 {
		return domain.ResultPage{}, ErrNotFound
	}

	cursorPosition := -1
	if cursor != "" {
		err = tx.QueryRowContext(ctx, `SELECT position FROM results WHERE job_id = ? AND id = ?`, jobID, cursor).Scan(&cursorPosition)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ResultPage{}, ErrInvalidResultCursor
		}
		if err != nil {
			return domain.ResultPage{}, fmt.Errorf("read result cursor: %w", err)
		}
	}

	page := domain.ResultPage{Results: []domain.Result{}}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM results WHERE job_id = ? AND canonical_id IS NULL`, jobID).Scan(&page.Total); err != nil {
		return domain.ResultPage{}, fmt.Errorf("count job results: %w", err)
	}

	var rows *sql.Rows
	if cursor == "" {
		rows, err = tx.QueryContext(ctx, resultSelect+` WHERE job_id = ? AND canonical_id IS NULL
			ORDER BY position, id LIMIT ?`, jobID, limit+1)
	} else {
		rows, err = tx.QueryContext(ctx, resultSelect+` WHERE job_id = ? AND canonical_id IS NULL
			AND (position > ? OR (position = ? AND id > ?))
			ORDER BY position, id LIMIT ?`, jobID, cursorPosition, cursorPosition, cursor, limit+1)
	}
	if err != nil {
		return domain.ResultPage{}, fmt.Errorf("list job result page: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		result, err := scanResult(rows)
		if err != nil {
			return domain.ResultPage{}, err
		}
		page.Results = append(page.Results, *result)
	}
	if err := rows.Err(); err != nil {
		return domain.ResultPage{}, fmt.Errorf("iterate job result page: %w", err)
	}
	if len(page.Results) > limit {
		page.Results = page.Results[:limit]
		page.NextCursor = page.Results[len(page.Results)-1].ID
	}
	if err := tx.Commit(); err != nil {
		return domain.ResultPage{}, fmt.Errorf("finish result page read: %w", err)
	}
	return page, nil
}

// GetResult loads a result's own metadata, reference and cache, including for a duplicate ID.
func (s *Store) GetResult(ctx context.Context, id string) (*domain.Result, error) {
	return scanResult(s.db.QueryRowContext(ctx, resultSelect+` WHERE id = ?`, id))
}

type resultRow interface {
	Scan(dest ...any) error
}

func scanResult(row resultRow) (*domain.Result, error) {
	var result domain.Result
	var postedAt, engines, groups, reference string
	var complete sql.NullFloat64
	err := row.Scan(&result.ID, &result.JobID, &engines, &result.Subject, &result.Poster, &postedAt,
		&result.Size, &result.Files, &groups, &reference, &result.SHA256, &result.MsgsetHash, &complete, &result.CanonicalID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read result: %w", err)
	}
	result.PostedAt, err = time.Parse(time.RFC3339Nano, postedAt)
	if err != nil {
		return nil, fmt.Errorf("decode result post time: %w", err)
	}
	if err := json.Unmarshal([]byte(engines), &result.Engines); err != nil {
		return nil, fmt.Errorf("decode result engines: %w", err)
	}
	if err := json.Unmarshal([]byte(groups), &result.Groups); err != nil {
		return nil, fmt.Errorf("decode result groups: %w", err)
	}
	if err := json.Unmarshal([]byte(reference), &result.Ref); err != nil {
		return nil, fmt.Errorf("decode result reference: %w", err)
	}
	if complete.Valid {
		result.Complete = &complete.Float64
	}
	result.NZBReady = result.SHA256 != ""
	return &result, nil
}

func insertResult(ctx context.Context, tx *sql.Tx, jobID string, position int, result domain.Result) error {
	engines, err := json.Marshal(result.Engines)
	if err != nil {
		return fmt.Errorf("encode result engines: %w", err)
	}
	groups, err := json.Marshal(result.Groups)
	if err != nil {
		return fmt.Errorf("encode result groups: %w", err)
	}
	reference, err := json.Marshal(result.Ref)
	if err != nil {
		return fmt.Errorf("encode result reference: %w", err)
	}
	// A repeated job snapshot can predate an NZB fetch. Preserve cache metadata
	// already saved for an existing result.
	added, err := tx.ExecContext(ctx, `INSERT INTO results (id, job_id, engines_json, subject, poster, posted_at,
		size, files, groups_json, ref_json, complete, position)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		result.ID, jobID, string(engines), result.Subject, result.Poster, formatTime(result.PostedAt),
		result.Size, result.Files, string(groups), string(reference), result.Complete, position)
	if err != nil {
		return fmt.Errorf("insert result: %w", err)
	}
	if result.SHA256 == "" && result.MsgsetHash == "" {
		return nil
	}
	affected, err := added.RowsAffected()
	if err != nil {
		return fmt.Errorf("check result insert: %w", err)
	}
	if affected != 0 {
		return saveResultCache(ctx, tx, result.ID, result.SHA256, result.MsgsetHash)
	}
	return nil
}

// SaveResultCache records the NZB's hashes and merges exact duplicates in the same job.
func (s *Store) SaveResultCache(ctx context.Context, resultID, sha, msgsetHash string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin result cache update: %w", err)
	}
	defer tx.Rollback()
	if err := saveResultCache(ctx, tx, resultID, sha, msgsetHash); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit result cache update: %w", err)
	}
	return nil
}

func saveResultCache(ctx context.Context, tx *sql.Tx, resultID, sha, msgsetHash string) error {
	var jobID, oldHash string
	var oldCanonical sql.NullString
	var oldSequence sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT job_id, COALESCE(msgset_hash, ''), canonical_id, cache_sequence
		FROM results WHERE id = ?`, resultID).Scan(&jobID, &oldHash, &oldCanonical, &oldSequence)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read result cache metadata: %w", err)
	}
	if oldSequence.Valid && sha != "" && oldHash == msgsetHash {
		// Metadata (including passwords) can change without changing the message set.
		if _, err := tx.ExecContext(ctx, `UPDATE results SET nzb_sha256 = ? WHERE id = ?`, sha, resultID); err != nil {
			return fmt.Errorf("update NZB cache hash: %w", err)
		}
		return nil
	}

	var canonical sql.NullString
	var sequence sql.NullInt64
	if sha != "" && msgsetHash != "" {
		err := tx.QueryRowContext(ctx, `SELECT id FROM results
			WHERE job_id = ? AND msgset_hash = ? AND canonical_id IS NULL AND cache_sequence IS NOT NULL`,
			jobID, msgsetHash).Scan(&canonical)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("find canonical result: %w", err)
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(cache_sequence), 0) + 1
			FROM results WHERE job_id = ?`, jobID).Scan(&sequence); err != nil {
			return fmt.Errorf("advance result cache order: %w", err)
		}
	}

	_, err = tx.ExecContext(ctx, `UPDATE results SET nzb_sha256 = ?, msgset_hash = ?,
		canonical_id = ?, cache_sequence = ? WHERE id = ?`, sha, msgsetHash, canonical, sequence, resultID)
	if err != nil {
		return fmt.Errorf("update result cache metadata: %w", err)
	}
	if oldSequence.Valid && !oldCanonical.Valid {
		// A replacement can change the articles behind an existing canonical result.
		// Promote the first remaining alias for the original message set.
		var replacement string
		err := tx.QueryRowContext(ctx, `SELECT id FROM results WHERE canonical_id = ?
			ORDER BY cache_sequence, id LIMIT 1`, resultID).Scan(&replacement)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("find replacement canonical result: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE results SET canonical_id = NULLIF(?1, id)
			WHERE canonical_id = ?2`, replacement, resultID); err != nil {
			return fmt.Errorf("reassign duplicate results: %w", err)
		}
	}
	return nil
}

type sendWriter interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// RecordSend saves a confirmed manual upload to SABnzbd.
func (s *Store) RecordSend(ctx context.Context, record *domain.SendRecord) error {
	return insertSend(ctx, s.db, record)
}

func insertSend(ctx context.Context, writer sendWriter, record *domain.SendRecord) error {
	_, err := writer.ExecContext(ctx, `INSERT INTO sends (id, result_id, nzo_id, category, priority,
		paused, name, user, password, sent_at, last_status) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		record.ID, record.ResultID, record.NzoID, record.Category, record.Priority, record.Paused, record.Name,
		record.User, record.Password, formatTime(record.SentAt), record.Status)
	if err != nil {
		return fmt.Errorf("insert confirmed send: %w", err)
	}
	return nil
}
