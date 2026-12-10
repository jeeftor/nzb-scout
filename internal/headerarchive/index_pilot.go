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
	State           string `json:"state"`
	ElapsedMs       int64  `json:"elapsedMs"`
	AutomaticPaused bool   `json:"automaticPaused,omitempty"`
	IndexStats
	RebuildProgress
	Operation string `json:"operation,omitempty"`
	Error     string `json:"error,omitempty"`
}

// IndexPilot owns the server's archive import and lookup operations.
type IndexPilot struct {
	ctx       context.Context
	index     *ArchiveIndex
	logger    *slog.Logger
	automatic *automaticIndex

	mu       sync.Mutex
	dataset  indexDataset
	started  time.Time
	status   IndexStatus
	done     chan struct{}
	finished map[indexDataset]IndexStatus
}

// NewIndexPilot creates a controller for the local SQLite header index.
func NewIndexPilot(ctx context.Context, archiveRoot, dataDir string, logger *slog.Logger) *IndexPilot {
	return &IndexPilot{
		ctx: ctx, index: NewArchiveIndex(archiveRoot, dataDir), logger: logger,
		finished: make(map[indexDataset]IndexStatus),
	}
}

// CoordinateArchive switches the archive to the compact ledger on publication.
func (p *IndexPilot) CoordinateArchive(archive *Pilot) {
	p.index.archiveRanges = archive.index
}

// Status reads the latest job state for the requested group.
func (p *IndexPilot) Status(ctx context.Context, provider, group string) (IndexStatus, error) {
	dataset := indexDataset{provider, group}
	p.mu.Lock()
	status := p.snapshot(dataset)
	p.mu.Unlock()
	if p.automatic != nil {
		status.AutomaticPaused = p.automatic.isPaused(dataset)
	}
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
	status, _, started := p.start(indexDataset{provider, group}, nil)
	return status, started
}

// StartRebuild reserves the index writer slot and starts a global rebuild.
func (p *IndexPilot) StartRebuild(provider, group string) (IndexStatus, bool) {
	status, _, started := p.startJob(indexDataset{provider, group}, nil, true)
	return status, started
}

func (p *IndexPilot) start(dataset indexDataset, automatic *indexImportRequest) (IndexStatus, <-chan struct{}, bool) {
	return p.startJob(dataset, automatic, false)
}

func (p *IndexPilot) startJob(dataset indexDataset, automatic *indexImportRequest, rebuild bool) (IndexStatus, <-chan struct{}, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.status.State == "running" {
		return IndexStatus{}, p.done, false
	}
	p.dataset = dataset
	p.started = time.Now()
	p.status = IndexStatus{State: "running"}
	p.done = make(chan struct{})
	if rebuild {
		p.status.Operation = "rebuild"
		go p.runRebuild(dataset)
	} else {
		go p.run(dataset, automatic)
	}
	return p.status, p.done, true
}

func (p *IndexPilot) runRebuild(dataset indexDataset) {
	err := p.index.Rebuild(p.ctx, func(progress RebuildProgress) {
		p.mu.Lock()
		p.status.RebuildProgress = progress
		p.mu.Unlock()
	})

	p.mu.Lock()
	defer p.mu.Unlock()
	defer close(p.done)
	defer func() { p.finished[dataset] = p.status }()
	p.status.ElapsedMs = time.Since(p.started).Milliseconds()
	if err != nil {
		p.status.State = "failed"
		switch {
		case errors.Is(err, ErrIndexDiverged):
			p.status.Error = "Indexed archive batches are missing or changed. Restore them before rebuilding."
		case errors.Is(err, ErrArchiveUnavailable):
			p.status.Error = "The archive is unavailable. Check the mount and marker, then retry."
		case errors.Is(err, ErrIndexNotLegacy):
			p.status.Error = "Only an existing format 1 index can be rebuilt."
		default:
			p.status.Error = "Could not rebuild the compact index. Check the archive, local disk space, and server logs."
		}
		if p.ctx.Err() == nil {
			p.logger.Warn("Header index rebuild stopped", "error", err)
		}
		return
	}
	p.status.State = "complete"
	if p.automatic != nil {
		for target := range p.automatic.targets {
			p.automatic.resume(target)
		}
	}
}

func (p *IndexPilot) run(dataset indexDataset, automatic *indexImportRequest) {
	var selection []bounds
	if automatic != nil {
		selection = automatic.selection()
	}
	err := p.index.importBatches(p.ctx, dataset.provider, dataset.group, selection, func(stats IndexStats) {
		p.mu.Lock()
		p.status.IndexStats = stats
		p.mu.Unlock()
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	defer close(p.done)
	defer func() { p.finished[dataset] = p.status }()
	p.status.ElapsedMs = time.Since(p.started).Milliseconds()
	if err != nil {
		p.status.State = "failed"
		switch {
		case errors.Is(err, ErrIndexDiverged):
			p.status.Error = "Indexed archive batches are missing or changed. Restore the original batches before retrying."
		case errors.Is(err, ErrArchiveUnavailable):
			p.status.Error = "The archive is unavailable. Check the mount and marker, then retry."
		default:
			p.status.Error = "Could not import saved headers. Check the archive and local data directory, then review the server logs."
		}
		if p.ctx.Err() == nil {
			if automatic != nil {
				p.automatic.failure(dataset, *automatic, err)
			}
			p.logger.Warn("Header index import stopped", "provider", dataset.provider, "group", dataset.group, "automatic", automatic != nil, "error", err)
		}
		return
	}
	p.status.State = "complete"
	if automatic == nil && p.automatic != nil {
		p.automatic.resume(dataset)
	}
}

func (p *IndexPilot) snapshot(dataset indexDataset) IndexStatus {
	if p.dataset != dataset && !(p.status.State == "running" && p.status.Operation == "rebuild") {
		if finished, ok := p.finished[dataset]; ok {
			return finished
		}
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
