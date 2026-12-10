package search

import (
	"context"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

const (
	historyMaintenanceInterval = time.Hour
	historyMaintenanceRetry    = time.Minute
	orphanNZBGrace             = 24 * time.Hour
)

// History lists saved jobs and their confirmed sends.
func (s *Service) History(ctx context.Context, limit int, cursor, query string) (domain.HistoryPage, error) {
	release := s.HoldHistory()
	defer release()
	page, err := s.database.History(ctx, limit, cursor, query)
	if err != nil {
		return page, err
	}
	for i := range page.Items {
		job, err := s.resolveJob(ctx, page.Items[i].Job)
		if err != nil {
			return domain.HistoryPage{}, err
		}
		page.Items[i].Job = job
	}
	return page, nil
}

// MaintainHistory expires old finished jobs and reconciles the NZB cache.
// It reports whether it could run without interrupting any result work.
func (s *Service) MaintainHistory(ctx context.Context, retention time.Duration) (bool, error) {
	if !s.history.TryLock() {
		return false, nil
	}
	defer s.history.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.active) != 0 || len(s.checks) != 0 || s.closed {
		return false, nil
	}
	now := time.Now()
	hashes, err := s.database.PruneHistory(ctx, now.Add(-retention))
	if err != nil {
		return true, err
	}
	for _, hash := range hashes {
		if err := s.cache.Remove(hash); err != nil {
			s.options.Logger.Warn("Could not remove an expired NZB", "error", err)
		}
	}
	referenced, err := s.database.NZBCacheReferences(ctx)
	if err != nil {
		return true, err
	}
	return true, s.cache.RemoveOrphans(ctx, referenced, now.Add(-orphanNZBGrace))
}

// RunHistoryMaintenance checks retention until the server context is cancelled.
func (s *Service) RunHistoryMaintenance(ctx context.Context, retention time.Duration) {
	timer := time.NewTimer(historyMaintenanceInterval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			runCtx, cancel := context.WithTimeout(ctx, time.Minute)
			ran, err := s.MaintainHistory(runCtx, retention)
			cancel()
			if err != nil && ctx.Err() == nil {
				s.options.Logger.Warn("Could not maintain history and NZB cache", "error", err)
			}
			if ran {
				timer.Reset(historyMaintenanceInterval)
			} else {
				timer.Reset(historyMaintenanceRetry)
			}
		}
	}
}

// HoldHistory prevents clearing history until the returned function is called.
func (s *Service) HoldHistory() func() {
	s.history.RLock()
	return s.history.RUnlock
}

// ClearHistory deletes finished searches when no search or result work is active.
func (s *Service) ClearHistory(ctx context.Context) error {
	busy := &domain.Problem{
		Code:    "history_busy",
		Message: "Wait for active searches, checks, downloads, and uploads to finish, then try again.",
	}
	if !s.history.TryLock() {
		return busy
	}
	defer s.history.Unlock()

	// Prevent new searches and checks from writing cache files while clearing.
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.active) != 0 || len(s.checks) != 0 {
		return busy
	}
	s.changes.Lock()
	defer s.changes.Unlock()
	hashes, err := s.database.ClearHistory(ctx)
	if err != nil {
		return err
	}
	s.events.disconnectAll(false)
	for _, hash := range hashes {
		if err := s.cache.Remove(hash); err != nil {
			s.options.Logger.Warn("Could not remove a cleared NZB", "error", err)
		}
	}
	return nil
}
