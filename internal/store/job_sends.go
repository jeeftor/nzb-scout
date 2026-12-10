package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

// JobSends lists confirmed sends for the exact job, newest first.
func (s *Store) JobSends(ctx context.Context, jobID string) ([]domain.SendRecord, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin job sends read: %w", err)
	}
	defer tx.Rollback()
	var exists int
	err = tx.QueryRowContext(ctx, "SELECT 1 FROM jobs WHERE id = ?", jobID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find job for sends: %w", err)
	}
	sends, err := historySends(ctx, tx, jobID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("finish job sends read: %w", err)
	}
	return sends, nil
}
