package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

const resultSelect = `SELECT id, job_id, engines_json, subject, poster, posted_at, size, files,
	groups_json, ref_json, COALESCE(nzb_sha256, ''), COALESCE(msgset_hash, ''), complete FROM results`

// GetResult loads public metadata and the private reference and cache hashes.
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
		&result.Size, &result.Files, &groups, &reference, &result.SHA256, &result.MsgsetHash, &complete)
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
	_, err = tx.ExecContext(ctx, `INSERT INTO results (id, job_id, engines_json, subject, poster, posted_at,
		size, files, groups_json, ref_json, nzb_sha256, msgset_hash, complete, position)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		result.ID, jobID, string(engines), result.Subject, result.Poster, formatTime(result.PostedAt),
		result.Size, result.Files, string(groups), string(reference), result.SHA256, result.MsgsetHash, result.Complete, position)
	if err != nil {
		return fmt.Errorf("insert result: %w", err)
	}
	return nil
}

// SaveResultCache records the normalized NZB hash and sorted message-ID set hash.
func (s *Store) SaveResultCache(ctx context.Context, resultID, sha, msgsetHash string) error {
	changed, err := s.db.ExecContext(ctx, `UPDATE results SET nzb_sha256 = ?, msgset_hash = ? WHERE id = ?`,
		sha, msgsetHash, resultID)
	if err != nil {
		return fmt.Errorf("update result cache metadata: %w", err)
	}
	affected, err := changed.RowsAffected()
	if err != nil {
		return fmt.Errorf("check result cache update: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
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
		paused, name, user, sent_at, last_status) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		record.ID, record.ResultID, record.NzoID, record.Category, record.Priority, record.Paused, record.Name,
		record.User, formatTime(record.SentAt), record.Status)
	if err != nil {
		return fmt.Errorf("insert confirmed send: %w", err)
	}
	return nil
}
