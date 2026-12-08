package headerarchive

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// IndexStatus reports the latest import and the amount of local SQLite data.
type IndexStatus struct {
	State     string `json:"state"`
	ElapsedMs int64  `json:"elapsedMs"`
	IndexStats
	Error string `json:"error,omitempty"`
}

// IndexPilot owns the server's manual archive import and lookup operations.
type IndexPilot struct {
	ctx    context.Context
	index  *ArchiveIndex
	logger *slog.Logger

	mu              sync.Mutex
	provider, group string
	started         time.Time
	status          IndexStatus
}

// NewIndexPilot creates a controller for the local SQLite header index.
func NewIndexPilot(ctx context.Context, archiveRoot, dataDir string, logger *slog.Logger) *IndexPilot {
	return &IndexPilot{ctx: ctx, index: NewArchiveIndex(archiveRoot, dataDir), logger: logger}
}

// Status reads the latest job state for the requested group.
func (p *IndexPilot) Status(ctx context.Context, provider, group string) (IndexStatus, error) {
	p.mu.Lock()
	status := p.snapshot(provider, group)
	p.mu.Unlock()
	if status.State == "running" {
		return status, nil
	}
	stats, err := p.index.Stats(ctx, provider, group)
	if err != nil {
		return status, err
	}
	status.IndexStats = stats
	return status, nil
}

// Start begins a single background import for the specified provider and group.
func (p *IndexPilot) Start(provider, group string) (IndexStatus, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.status.State == "running" {
		return IndexStatus{}, false
	}
	p.provider, p.group = provider, group
	p.started = time.Now()
	p.status = IndexStatus{State: "running"}
	go p.run(provider, group)
	return p.status, true
}

func (p *IndexPilot) run(provider, group string) {
	err := p.index.Import(p.ctx, provider, group, func(stats IndexStats) {
		p.mu.Lock()
		p.status.IndexStats = stats
		p.mu.Unlock()
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	p.status.ElapsedMs = time.Since(p.started).Milliseconds()
	if err != nil {
		p.status.State = "failed"
		switch {
		case errors.Is(err, ErrIndexDiverged):
			p.status.Error = "Saved batches changed after they were indexed. The local index needs rebuilding."
		case errors.Is(err, ErrArchiveUnavailable):
			p.status.Error = "The archive is unavailable. Check the mount and marker, then retry."
		default:
			p.status.Error = "Could not import saved headers. Check the archive and local data directory, then review the server logs."
		}
		p.logger.Warn("Header index import stopped", "provider", provider, "group", group, "error", err)
		return
	}
	p.status.State = "complete"
}

func (p *IndexPilot) snapshot(provider, group string) IndexStatus {
	if p.provider != provider || p.group != group {
		return IndexStatus{State: "idle"}
	}
	status := p.status
	if status.State == "running" {
		status.ElapsedMs = time.Since(p.started).Milliseconds()
	}
	return status
}

// Search previews literal subject matches without contacting NNTP.
func (p *IndexPilot) Search(ctx context.Context, provider, group, needle string) (IndexMatches, error) {
	return p.index.Search(ctx, provider, group, needle)
}
