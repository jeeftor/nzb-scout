package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

// CreateCheck replaces the result's previous report with a new check.
func (s *Store) CreateCheck(ctx context.Context, report *domain.CheckReport) error {
	data, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("encode check report: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO check_reports (result_id, id, report_json)
		VALUES (?, ?, ?) ON CONFLICT(result_id) DO UPDATE
		SET id = excluded.id, report_json = excluded.report_json`, report.ResultID, report.ID, string(data))
	if err != nil {
		return fmt.Errorf("create check report: %w", err)
	}
	return nil
}

// SaveCheck updates a report that is still the latest one for its result.
func (s *Store) SaveCheck(ctx context.Context, report *domain.CheckReport) error {
	data, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("encode check report: %w", err)
	}
	update, err := s.db.ExecContext(ctx, `UPDATE check_reports SET report_json = ?
		WHERE result_id = ? AND id = ?`, string(data), report.ResultID, report.ID)
	if err != nil {
		return fmt.Errorf("update check report: %w", err)
	}
	count, err := update.RowsAffected()
	if err != nil {
		return fmt.Errorf("count report updates: %w", err)
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}

// LatestCheck returns the persisted completeness report for a result.
func (s *Store) LatestCheck(ctx context.Context, resultID string) (*domain.CheckReport, error) {
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT report_json FROM check_reports WHERE result_id = ?`, resultID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read check report: %w", err)
	}
	var report domain.CheckReport
	if err := json.Unmarshal([]byte(data), &report); err != nil {
		return nil, fmt.Errorf("decode check report: %w", err)
	}
	return &report, nil
}

// RecoverChecks marks checks interrupted by a restart as failed.
func (s *Store) RecoverChecks(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE check_reports SET report_json = json_set(
		report_json, '$.status', 'failed', '$.providers', (SELECT json_group_array(json(
			CASE WHEN json_extract(row.value, '$.done') THEN row.value
			ELSE json_set(row.value, '$.done', json('true'), '$.error', 'Interrupted by restart.') END
		)) FROM json_each(check_reports.report_json, '$.providers') AS row)
	) WHERE json_extract(report_json, '$.status') = 'running'`)
	if err != nil {
		return fmt.Errorf("recover interrupted check reports: %w", err)
	}
	return nil
}
