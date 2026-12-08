package search

import (
	"context"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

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
