package headerarchive

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

// Status describes the latest pilot run for a provider and group.
type Status struct {
	State     string    `json:"state"`
	StartedAt time.Time `json:"startedAt,omitzero"`
	ElapsedMs int64     `json:"elapsedMs"`
	Scheduled bool      `json:"scheduled,omitempty"`
	Note      string    `json:"note,omitempty"`
	Progress
	FailedRanges      []FailedRange `json:"failedRanges,omitempty"`
	FailedRangesError string        `json:"failedRangesError,omitempty"`
	Error             string        `json:"error,omitempty"`
}

// Pilot manages one archive run at a time.
type Pilot struct {
	ctx          context.Context
	root         string
	logger       *slog.Logger
	onChunkSaved func(indexDataset, bounds)

	mu              sync.Mutex
	provider, group string
	status          Status
	cancel          context.CancelFunc
	done            chan struct{}
	speed           *FetchSpeed
	timeline        timelineCache

	index *RangeIndex
}

// NewPilot creates an idle pilot using the server lifetime for cancellation.
// dataDir holds the local SQLite range index; pass "" to plan coverage from
// chunk filenames only.
func NewPilot(ctx context.Context, root, dataDir string, logger *slog.Logger) *Pilot {
	pilot := &Pilot{ctx: ctx, root: root, logger: logger}
	if dataDir != "" {
		pilot.index = &RangeIndex{dataDir: dataDir}
	}
	return pilot
}

// rangeIndex checks the local range ledger before an archive run starts.
func (p *Pilot) rangeIndex(ctx context.Context) (*RangeIndex, error) {
	if p.index == nil {
		return nil, nil
	}
	_, release, err := p.index.acquireDB(ctx)
	if err != nil {
		return nil, err
	}
	release()
	return p.index, nil
}

// Status returns the latest status for the selected dataset, including any
// failed ranges the index remembers for it.
func (p *Pilot) Status(provider, group string) Status {
	p.mu.Lock()
	status := Status{State: "idle"}
	if p.provider == provider && p.group == group {
		status = p.snapshot()
	}
	p.mu.Unlock()
	return p.withFailedRanges(provider, group, status)
}

func (p *Pilot) withFailedRanges(provider, group string, status Status) Status {
	if p.index == nil {
		return status
	}
	failed, err := p.index.ListFailed(p.ctx, provider, group)
	if err != nil {
		status.FailedRangesError = "Could not read failed archive ranges. Check the local data directory and retry."
		return status
	}
	status.FailedRanges = failed
	return status
}

// ClearFailed removes failed range marks for the dataset so later runs retry
// them, and returns how many marks were cleared.
func (p *Pilot) ClearFailed(provider, group string) (int64, error) {
	if p.index == nil {
		return 0, errors.New("the header archive index is unavailable")
	}
	return p.index.ClearFailed(p.ctx, provider, group)
}

// Start begins an archive run unless another is active.
func (p *Pilot) Start(name, group string, options RunOptions, provider *nntp.Provider) (Status, bool) {
	status, _, started := p.start(name, group, options, provider)
	if started && options.RetryFailed {
		status = p.withFailedRanges(name, group, status)
	}
	return status, started
}

func (p *Pilot) start(name, group string, options RunOptions, provider *nntp.Provider) (Status, <-chan struct{}, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel != nil {
		return Status{}, p.done, false
	}
	var ctx context.Context
	var cancel context.CancelFunc
	if options.All || options.RetryFailed {
		ctx, cancel = context.WithCancel(p.ctx)
	} else {
		ctx, cancel = context.WithTimeout(p.ctx, time.Hour)
	}
	p.provider, p.group = name, group
	p.status = Status{State: "running", Scheduled: options.scheduled, StartedAt: time.Now()}
	options.speed = newFetchSpeed(options.Workers)
	p.speed = options.speed
	p.cancel = cancel
	p.done = make(chan struct{})
	go p.run(ctx, name, group, options, provider)
	return p.status, p.done, true
}

func (p *Pilot) run(ctx context.Context, name, group string, options RunOptions, provider *nntp.Provider) {
	if p.onChunkSaved != nil {
		options.onChunkSaved = func(batch bounds) { p.onChunkSaved(indexDataset{name, group}, batch) }
	}
	index, indexErr := p.rangeIndex(ctx)
	var err error
	if indexErr != nil {
		err = fmt.Errorf("open archive range index: %w", indexErr)
	} else {
		options.index = index
		options.logger = p.logger
		err = Run(ctx, p.root, name, group, options, provider, func(progress Progress) {
			p.mu.Lock()
			p.status.Progress = progress
			if progress.retentionGap {
				p.status.Note = "Some new positions expired before this run. The archive starts from the oldest position still available."
			}
			p.mu.Unlock()
		})
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.cancel()
	defer close(p.done)
	p.status.ElapsedMs = time.Since(p.status.StartedAt).Milliseconds()
	p.cancel = nil
	switch {
	case err == nil:
		p.status.State = "complete"
	case errors.Is(ctx.Err(), context.Canceled):
		p.status.State = "cancelled"
	case errors.Is(err, errNoFailedPositions):
		p.status.State = "complete"
		p.status.Note = "No failed positions are within the provider’s current retention."
	case options.scheduled && errors.Is(err, errNoSavedRange):
		p.status.State = "complete"
		p.status.Note = "Save a batch with Archive recent to start scheduled catch-up."
	case options.CatchUp && errors.Is(err, errNoSavedRange):
		p.status.State = "failed"
		p.status.Error = "No saved batch is available for catch-up. Refresh coverage before starting another run."
	case errors.Is(err, errNoSavedRange):
		p.status.State = "failed"
		p.status.Error = "Use Archive recent to start a saved range within the provider’s current retention."
	case errors.Is(err, errProviderBehindArchive):
		p.status.State = "failed"
		p.status.Error = "The provider reports positions older than the archive. Check that this provider uses the same server that created the archive."
	case errors.Is(err, ErrArchiveUnavailable):
		p.status.State = "failed"
		p.status.Error = "Check the archive mount, its marker file, and write permissions."
	default:
		p.status.State = "failed"
		p.status.Error = fmt.Sprintf("The header archive stopped: %v. Completed ranges are kept; run again to resume.", err)
	}
	if err != nil && p.status.State == "failed" {
		p.logger.Warn("Header archive run stopped", "provider", name, "group", group, "scheduled", options.scheduled, "error", err)
	}
}

// SetSpeed changes the fetch speed of the active run on the selected dataset.
// Auto selects adaptive concurrency; otherwise Workers is the fixed session
// count. It reports false when no run is active for the provider and group.
func (p *Pilot) SetSpeed(provider, group string, workers int, auto bool) (Status, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.provider != provider || p.group != group || p.cancel == nil || p.speed == nil {
		return Status{}, false
	}
	p.speed.Set(workers, auto)
	// Reflect the request immediately; progress updates keep it current once
	// the fetch pool applies the change.
	p.status.Progress.Speed = speedLabel(workers, auto)
	return p.snapshot(), true
}

// Cancel requests cancellation for the active run on the selected dataset.
func (p *Pilot) Cancel(provider, group string) Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.provider != provider || p.group != group {
		return Status{State: "idle"}
	}
	if p.cancel != nil {
		p.cancel()
	}
	return p.snapshot()
}

// ActiveProgress returns a consistent snapshot of progress and whether a run is active.
func (p *Pilot) ActiveProgress() (Progress, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status.Progress, p.cancel != nil
}

func (p *Pilot) snapshot() Status {
	status := p.status
	if status.State == "running" {
		status.ElapsedMs = time.Since(p.status.StartedAt).Milliseconds()
	}
	return status
}
