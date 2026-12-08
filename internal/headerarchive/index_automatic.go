package headerarchive

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"
)

const (
	autoIndexBatchDelay = 15 * time.Second
	autoIndexRetryDelay = time.Minute
)

type indexDataset struct {
	provider string
	group    string
}

// An archive reconciliation covers all batches published before it starts.
type indexImportRequest struct {
	all     bool
	batches map[bounds]struct{}
	due     time.Time
	retry   bool
}

func (r *indexImportRequest) selection() []bounds {
	if r.all {
		return nil
	}
	batches := slices.Collect(maps.Keys(r.batches))
	slices.SortFunc(batches, func(a, b bounds) int { return cmp.Compare(a.First, b.First) })
	return batches
}

type automaticIndex struct {
	pilot      *IndexPilot
	targets    map[indexDataset]struct{}
	batchDelay time.Duration
	retryDelay time.Duration
	wake       chan struct{}

	mu      sync.Mutex
	pending map[indexDataset]indexImportRequest
	paused  map[indexDataset]bool
}

// EnableAutomaticImport starts background imports for the saved datasets.
// Call it at server startup before starting archive runs or serving requests.
func (p *IndexPilot) EnableAutomaticImport(archive *Pilot, providers, groups []string) {
	p.enableAutomaticImport(archive, providers, groups, autoIndexBatchDelay, autoIndexRetryDelay)
}

func (p *IndexPilot) enableAutomaticImport(archive *Pilot, providers, groups []string, batchDelay, retryDelay time.Duration) {
	a := &automaticIndex{
		pilot: p, targets: make(map[indexDataset]struct{}),
		batchDelay: batchDelay, retryDelay: retryDelay, wake: make(chan struct{}, 1),
		pending: make(map[indexDataset]indexImportRequest), paused: make(map[indexDataset]bool),
	}
	now := time.Now()
	for _, provider := range providers {
		for _, group := range groups {
			dataset := indexDataset{provider, group}
			a.targets[dataset] = struct{}{}
			a.pending[dataset] = indexImportRequest{all: true, due: now}
		}
	}
	p.automatic = a
	archive.onChunkSaved = a.schedule
	go a.run()
}

func (a *automaticIndex) schedule(dataset indexDataset, batch bounds) {
	if _, ok := a.targets[dataset]; !ok || a.pilot.ctx.Err() != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.paused[dataset] {
		return
	}
	request, queued := a.pending[dataset]
	if !queued {
		request = indexImportRequest{batches: make(map[bounds]struct{}), due: time.Now().Add(a.batchDelay)}
	}
	if !request.all {
		request.batches[batch] = struct{}{}
	}
	a.pending[dataset] = request
	a.notify()
}

func (a *automaticIndex) failure(dataset indexDataset, failed indexImportRequest, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if failed.retry || errors.Is(err, ErrIndexDiverged) {
		delete(a.pending, dataset)
		a.paused[dataset] = true
		return
	}
	pending := a.pending[dataset]
	failed.all = failed.all || pending.all
	if !failed.all {
		maps.Copy(failed.batches, pending.batches)
	}
	failed.due = time.Now().Add(a.retryDelay)
	failed.retry = true
	a.pending[dataset] = failed
	a.notify()
}

func (a *automaticIndex) resume(dataset indexDataset) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.paused[dataset] {
		return
	}
	delete(a.paused, dataset)
	// A manual import snapshots the files before reading them, so another
	// reconciliation catches any batches published while it was running.
	a.pending[dataset] = indexImportRequest{all: true, due: time.Now().Add(a.batchDelay)}
	a.notify()
}

func (a *automaticIndex) isPaused(dataset indexDataset) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.paused[dataset]
}

func (a *automaticIndex) notify() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *automaticIndex) next() (indexDataset, indexImportRequest, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var dataset indexDataset
	var request indexImportRequest
	for key, queued := range a.pending {
		if request.due.IsZero() || queued.due.Before(request.due) {
			dataset, request = key, queued
		}
	}
	if request.due.IsZero() || request.due.After(time.Now()) {
		return dataset, request, false
	}
	delete(a.pending, dataset)
	return dataset, request, true
}

func (a *automaticIndex) run() {
	ctx := a.pilot.ctx
	for ctx.Err() == nil {
		dataset, request, ready := a.next()
		if ready {
			a.importWhenAvailable(dataset, &request)
			continue
		}
		var due <-chan time.Time
		var timer *time.Timer
		if !request.due.IsZero() {
			timer = time.NewTimer(time.Until(request.due))
			due = timer.C
		}
		select {
		case <-ctx.Done():
		case <-a.wake:
		case <-due:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func (a *automaticIndex) importWhenAvailable(dataset indexDataset, request *indexImportRequest) {
	ctx := a.pilot.ctx
	for ctx.Err() == nil {
		_, done, started := a.pilot.start(dataset, request)
		select {
		case <-ctx.Done():
			return
		case <-done:
			if started {
				return
			}
		}
	}
}
