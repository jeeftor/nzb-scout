// Package prowlarr keeps the search engines in step with Prowlarr's indexers.
package prowlarr

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/engines"
	"github.com/jeeftor/nzb-scout/internal/search"
)

// retryInterval applies after a failed sync, such as when Prowlarr starts after nzb-scout.
const retryInterval = time.Minute

// Target receives the synced engines.
type Target interface {
	SetSyncedEngines([]search.Registration)
}

// Syncer replaces the synced engines with Prowlarr's enabled Usenet indexers.
type Syncer struct {
	Client   *engines.Prowlarr
	Target   Target
	Stage    int
	Timeout  time.Duration // for each search and for reading the indexer list
	Interval time.Duration
	Logger   *slog.Logger

	mu      sync.Mutex
	names   string
	failing bool
}

// Sync reads the indexer list once. A failure keeps the previous engines.
func (s *Syncer) Sync(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	indexers, err := s.Client.Indexers(ctx)
	if err != nil {
		s.failing = true
		s.Logger.Warn("Could not sync Prowlarr indexers", "error", err)
		return 0, err
	}
	s.failing = false
	synced := s.Client.Engines(indexers)
	registrations := make([]search.Registration, 0, len(synced))
	names := make([]string, 0, len(synced))
	for _, engine := range synced {
		registrations = append(registrations, search.Registration{Engine: engine, Timeout: s.Timeout, Stage: s.Stage})
		names = append(names, engine.Name())
	}
	s.Target.SetSyncedEngines(registrations)
	slices.Sort(names)
	if joined := strings.Join(names, ","); joined != s.names {
		s.names = joined
		s.Logger.Info("Synced Prowlarr indexers", "engines", names)
	}
	return len(synced), nil
}

// Run syncs on the interval until ctx ends.
func (s *Syncer) Run(ctx context.Context) {
	for {
		s.mu.Lock()
		wait := s.Interval
		if s.failing {
			wait = min(wait, retryInterval)
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		_, _ = s.Sync(ctx)
	}
}
