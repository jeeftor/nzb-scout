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

// ErrNotFound indicates that a requested job or result does not exist.
var ErrNotFound = errors.New("resource not found")

// ErrJobState indicates that a job is no longer running and cannot be changed.
var ErrJobState = errors.New("job is not running")

// storedQuery keeps the archive password in storage while the public Query omits it.
type storedQuery struct {
	domain.Query
	Password string `json:"password,omitempty"`
}

type storedOutcome struct {
	Hit              *domain.Hit         `json:"hit,omitempty"`
	Send             *domain.SendOutcome `json:"send,omitempty"`
	Error            *domain.Problem     `json:"error,omitempty"`
	ResultsTruncated bool                `json:"resultsTruncated,omitempty"`
}

// CreateJob saves the initial job before it starts. SaveJob adds any results.
func (s *Store) CreateJob(ctx context.Context, job *domain.Job) error {
	query, err := json.Marshal(storedQuery{Query: job.Query, Password: job.Query.Password})
	if err != nil {
		return fmt.Errorf("encode job query: %w", err)
	}
	engines, outcome, err := encodeJobState(job)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO jobs (
		id, query_json, status, engines_json, created_at, finished_at, outcome_json
	) VALUES (?, ?, ?, ?, ?, ?, ?)`, job.ID, string(query), job.Status, engines, formatTime(job.CreatedAt), nullableTime(job.FinishedAt), outcome)
	if err != nil {
		return fmt.Errorf("create job: %w", err)
	}
	return nil
}

// GetJob loads a job and its results from the same database snapshot.
func (s *Store) GetJob(ctx context.Context, id string) (*domain.Job, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin job read: %w", err)
	}
	defer tx.Rollback()
	job, err := readJob(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("finish job read: %w", err)
	}
	return job, nil
}

func readJob(ctx context.Context, tx *sql.Tx, id string) (*domain.Job, error) {
	job := domain.Job{ID: id, Results: []domain.Result{}}
	var queryJSON, enginesJSON, createdAt, outcomeJSON string
	var finishedAt sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT query_json, status, engines_json, created_at, finished_at, outcome_json
		FROM jobs WHERE id = ?`, id).Scan(&queryJSON, &job.Status, &enginesJSON, &createdAt, &finishedAt, &outcomeJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read job: %w", err)
	}

	var query storedQuery
	if err := json.Unmarshal([]byte(queryJSON), &query); err != nil {
		return nil, fmt.Errorf("decode job query: %w", err)
	}
	job.Query = query.Query
	job.Query.Password = query.Password
	if err := json.Unmarshal([]byte(enginesJSON), &job.Engines); err != nil {
		return nil, fmt.Errorf("decode job engines: %w", err)
	}
	var outcome storedOutcome
	if err := json.Unmarshal([]byte(outcomeJSON), &outcome); err != nil {
		return nil, fmt.Errorf("decode job outcome: %w", err)
	}
	job.Hit, job.Send, job.Error = outcome.Hit, outcome.Send, outcome.Error
	job.ResultsTruncated = outcome.ResultsTruncated
	job.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return nil, fmt.Errorf("decode job creation time: %w", err)
	}
	if finishedAt.Valid {
		finished, err := time.Parse(time.RFC3339Nano, finishedAt.String)
		if err != nil {
			return nil, fmt.Errorf("decode job finish time: %w", err)
		}
		job.FinishedAt = &finished
	}

	rows, err := tx.QueryContext(ctx, resultSelect+` WHERE job_id = ? AND canonical_id IS NULL ORDER BY position, id`, id)
	if err != nil {
		return nil, fmt.Errorf("list job results: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		result, err := scanResult(rows)
		if err != nil {
			return nil, err
		}
		job.Results = append(job.Results, *result)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate job results: %w", err)
	}
	return &job, nil
}

// SaveJob updates a running job, adds its results, and records a confirmed one-shot send atomically.
func (s *Store) SaveJob(ctx context.Context, job *domain.Job) error {
	engines, outcome, err := encodeJobState(job)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin job update: %w", err)
	}
	defer tx.Rollback()

	changed, err := tx.ExecContext(ctx, `UPDATE jobs SET status = ?, engines_json = ?, finished_at = ?, outcome_json = ?
		WHERE id = ? AND status = 'running'`, job.Status, engines, nullableTime(job.FinishedAt), outcome, job.ID)
	if err != nil {
		return fmt.Errorf("update job: %w", err)
	}
	affected, err := changed.RowsAffected()
	if err != nil {
		return fmt.Errorf("check job update: %w", err)
	}
	if affected == 0 {
		return ErrJobState
	}
	for position, result := range job.Results {
		if err := insertResult(ctx, tx, job.ID, position, result); err != nil {
			return err
		}
	}
	if job.Send != nil && job.Send.Status == "sent" && job.Send.Record != nil {
		if err := insertSend(ctx, tx, job.Send.Record); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit job update: %w", err)
	}
	return nil
}

// FailJob records a terminal error without rewriting previously saved results.
func (s *Store) FailJob(ctx context.Context, job *domain.Job) error {
	engines, outcome, err := encodeJobState(job)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE jobs SET status = 'failed', engines_json = ?, finished_at = ?, outcome_json = ?
		WHERE id = ? AND status = 'running'`, engines, nullableTime(job.FinishedAt), outcome, job.ID)
	if err != nil {
		return fmt.Errorf("save terminal job error: %w", err)
	}
	return nil
}

// RecoverJobs marks unfinished jobs after a restart, preserving any confirmed send.
func (s *Store) RecoverJobs(ctx context.Context) error {
	const interrupted = `{"code":"interrupted_by_restart","message":"interrupted by restart"}`
	const unknownSend = `{"status":"unknown","error":{"code":"sab_send_unknown","message":"The download client may have accepted the interrupted upload. Check its queue before sending again."}}`
	_, err := s.db.ExecContext(ctx, `UPDATE jobs
		SET status = 'failed', finished_at = ?1,
		outcome_json = CASE json_extract(outcome_json, '$.send.status')
			WHEN 'pending' THEN json_set(outcome_json, '$.error', json(?2), '$.send', json('{"status":"skipped"}'))
			WHEN 'sending' THEN json_set(outcome_json, '$.error', json(?2), '$.send', json(?3))
			ELSE json_set(outcome_json, '$.error', json(?2))
		END
		WHERE status = 'running'`, formatTime(time.Now()), interrupted, unknownSend)
	if err != nil {
		return fmt.Errorf("recover interrupted jobs: %w", err)
	}
	return nil
}

func encodeJobState(job *domain.Job) (string, string, error) {
	engines, err := json.Marshal(job.Engines)
	if err != nil {
		return "", "", fmt.Errorf("encode job engines: %w", err)
	}
	outcome, err := json.Marshal(storedOutcome{Hit: job.Hit, Send: job.Send, Error: job.Error, ResultsTruncated: job.ResultsTruncated})
	if err != nil {
		return "", "", fmt.Errorf("encode job outcome: %w", err)
	}
	return string(engines), string(outcome), nil
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatTime(*value)
}
