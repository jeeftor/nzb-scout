package headerarchive

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

// Status describes the latest pilot run for a provider and group.
type Status struct {
	State     string `json:"state"`
	ElapsedMs int64  `json:"elapsedMs"`
	Scheduled bool   `json:"scheduled,omitempty"`
	Note      string `json:"note,omitempty"`
	Progress
	Error string `json:"error,omitempty"`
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
	started         time.Time
	timeline        timelineCache
}

// NewPilot creates an idle pilot using the server lifetime for cancellation.
func NewPilot(ctx context.Context, root string, logger *slog.Logger) *Pilot {
	return &Pilot{ctx: ctx, root: root, logger: logger}
}

// Status returns the latest status for the selected dataset.
func (p *Pilot) Status(provider, group string) Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.provider != provider || p.group != group {
		return Status{State: "idle"}
	}
	return p.snapshot()
}

// Start begins an archive run unless another is active.
func (p *Pilot) Start(name, group string, options RunOptions, provider *nntp.Provider) (Status, bool) {
	status, _, started := p.start(name, group, options, provider)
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
	if options.All {
		ctx, cancel = context.WithCancel(p.ctx)
	} else {
		ctx, cancel = context.WithTimeout(p.ctx, time.Hour)
	}
	p.provider, p.group = name, group
	p.status = Status{State: "running", Scheduled: options.catchup}
	p.started = time.Now()
	p.cancel = cancel
	p.done = make(chan struct{})
	go p.run(ctx, name, group, options, provider)
	return p.status, p.done, true
}

func (p *Pilot) run(ctx context.Context, name, group string, options RunOptions, provider *nntp.Provider) {
	if p.onChunkSaved != nil {
		options.onChunkSaved = func(batch bounds) { p.onChunkSaved(indexDataset{name, group}, batch) }
	}
	err := Run(ctx, p.root, name, group, options, provider, func(progress Progress) {
		p.mu.Lock()
		p.status.Progress = progress
		if progress.retentionGap {
			p.status.Note = "Some new positions expired before this run. The archive starts from the oldest position still available."
		}
		p.mu.Unlock()
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.cancel()
	defer close(p.done)
	p.status.ElapsedMs = time.Since(p.started).Milliseconds()
	p.cancel = nil
	switch {
	case err == nil:
		p.status.State = "complete"
	case errors.Is(ctx.Err(), context.Canceled):
		p.status.State = "cancelled"
	case options.catchup && errors.Is(err, errNoSavedRange):
		p.status.State = "complete"
		p.status.Note = "Save a batch with Archive recent to start scheduled catch-up."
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
		p.status.Error = "The header archive stopped. Check the provider connection and server logs. Run again to reuse completed ranges."
	}
	if err != nil && p.status.State == "failed" {
		p.logger.Warn("Header archive run stopped", "provider", name, "group", group, "scheduled", options.catchup, "error", err)
	}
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
		status.ElapsedMs = time.Since(p.started).Milliseconds()
	}
	return status
}
