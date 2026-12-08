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
	Progress
	Error string `json:"error,omitempty"`
}

// Pilot manages one operator-initiated archive run at a time.
type Pilot struct {
	ctx    context.Context
	root   string
	logger *slog.Logger

	mu              sync.Mutex
	provider, group string
	status          Status
	cancel          context.CancelFunc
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
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel != nil {
		return Status{}, false
	}
	var ctx context.Context
	var cancel context.CancelFunc
	if options.All {
		ctx, cancel = context.WithCancel(p.ctx)
	} else {
		ctx, cancel = context.WithTimeout(p.ctx, time.Hour)
	}
	p.provider, p.group = name, group
	p.status = Status{State: "running"}
	p.started = time.Now()
	p.cancel = cancel
	go p.run(ctx, name, group, options, provider)
	return p.status, true
}

func (p *Pilot) run(ctx context.Context, name, group string, options RunOptions, provider *nntp.Provider) {
	err := Run(ctx, p.root, name, group, options, provider, func(progress Progress) {
		p.mu.Lock()
		p.status.Progress = progress
		p.mu.Unlock()
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.cancel()
	p.status.ElapsedMs = time.Since(p.started).Milliseconds()
	p.cancel = nil
	switch {
	case err == nil:
		p.status.State = "complete"
	case errors.Is(ctx.Err(), context.Canceled):
		p.status.State = "cancelled"
	case errors.Is(err, errNoSavedRange):
		p.status.State = "failed"
		p.status.Error = "Use Archive recent to start a saved range within the provider’s current retention."
	case errors.Is(err, ErrArchiveUnavailable):
		p.status.State = "failed"
		p.status.Error = "Check the archive mount, its marker file, and write permissions."
	default:
		p.status.State = "failed"
		p.status.Error = "The header archive stopped. Check the provider connection and server logs. Run again to reuse completed ranges."
	}
	if err != nil && p.status.State == "failed" {
		p.logger.Warn("Header archive pilot stopped", "provider", name, "group", group, "error", err)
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

// Running reports whether any archive run is active.
func (p *Pilot) Running() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cancel != nil
}

func (p *Pilot) snapshot() Status {
	status := p.status
	if status.State == "running" {
		status.ElapsedMs = time.Since(p.started).Milliseconds()
	}
	return status
}
