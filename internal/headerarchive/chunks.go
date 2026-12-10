// Package headerarchive stores reusable NNTP overview records.
package headerarchive

import (
	"cmp"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

const (
	// MaxPositions is the maximum article count for a recent or older run.
	MaxPositions = 1_000_000
	// BatchPositions bounds the size of one independently published chunk.
	BatchPositions = 10_000
)

// ErrArchiveUnavailable means the configured archive root or its marker is unavailable.
var ErrArchiveUnavailable = errors.New("header archive mount or marker is unavailable")

var (
	errNoSavedRange = errors.New("no saved archive range overlaps current provider retention")
	providerPath    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	groupPath       = regexp.MustCompile(`^[A-Za-z0-9_+-]+(\.[A-Za-z0-9_+-]+)*$`)
	active          sync.Map
)

// Progress counts positions and bytes after each durable chunk or reused range.
type Progress struct {
	ScannedPositions int64 `json:"scannedPositions"`
	TargetPositions  int64 `json:"targetPositions"`
	FetchedHeaders   int64 `json:"fetchedHeaders"`
	ReusedPositions  int64 `json:"reusedPositions"`
	StoredBytes      int64 `json:"storedBytes"`
	CheckingSaved    bool  `json:"checkingSaved,omitempty"`
	FetchElapsedMs   int64 `json:"fetchElapsedMs,omitempty"`
	// SkippedFailedPositions counts uncovered positions skipped because an
	// earlier run exhausted its retry budget on them.
	SkippedFailedPositions int64 `json:"skippedFailedPositions,omitempty"`
	// FailedPositions counts positions in leaf batches that exhausted retries in this run.
	FailedPositions int64 `json:"failedPositions,omitempty"`
	// ActiveRanges bounds each chunk currently being fetched, sorted by first
	// position. Positions serialize as strings because article positions can
	// exceed JavaScript's safe integer range. Empty when no fetch is in flight.
	ActiveRanges []ActiveRange `json:"activeRanges,omitempty"`
	// Workers reports the effective concurrent NNTP session count while a run
	// is active. It is zero when no fetch is in flight.
	Workers int `json:"workers,omitempty"`
	// Speed is the requested fetch speed: "auto" or a fixed worker count.
	// Workers remains the effective session count, which can differ while a
	// live speed change drains or ramps the pool.
	Speed string `json:"speed,omitempty"`
	// Events is a bounded feed of the most recent chunk lifecycle
	// transitions during the fetch phase, oldest first. It clears when a new
	// run starts and stays small enough for the status payload.
	Events []ArchiveEvent `json:"events,omitempty"`
	// WorkerStates reports each fetch worker's current stage while the pool
	// is active, one entry per worker capped at MaxFetchWorkers. It empties
	// once no fetch pool is running.
	WorkerStates []WorkerState `json:"workerStates,omitempty"`
	// DeferredCount is the number of batches parked in the deferred retry
	// queue while a run is active. DeferredPositions sums their article
	// positions. Both clear when no deferred work remains.
	DeferredCount     int   `json:"deferredCount,omitempty"`
	DeferredPositions int64 `json:"deferredPositions,omitempty"`
	// Phase names the run's lifecycle stage while a run is active:
	// connecting, reconciling, checkingSaved, fetching, or finishing.
	Phase        string `json:"phase,omitempty"`
	retentionGap bool
}

// ProcessedPositions counts positions settled by this run, including failures.
func (p Progress) ProcessedPositions() int64 {
	return p.ScannedPositions + p.ReusedPositions + p.SkippedFailedPositions + p.FailedPositions
}

// archiveEventLimit caps the run event feed so status stays small; older
// events roll off.
const archiveEventLimit = 100

// Archive event kinds reported in Progress.Events.
const (
	eventStarted    = "started"
	eventCompleted  = "completed"
	eventDeferred   = "deferred"
	eventFailed     = "failed"
	eventSubdivided = "subdivided"
)

// ArchiveEvent is one chunk lifecycle transition during an archive run.
// Article positions are strings because they can exceed JavaScript's safe
// integer range and to keep MCP tool output schemas honest.
type ArchiveEvent struct {
	At    time.Time `json:"at"`
	Kind  string    `json:"kind"`
	First string    `json:"first"`
	Last  string    `json:"last"`
	// Attempt is the upcoming fetch attempt on deferred events.
	Attempt int `json:"attempt,omitempty"`
	// Attempts counts every fetch try on a failed batch.
	Attempts int    `json:"attempts,omitempty"`
	Error    string `json:"error,omitempty"`
	// BackoffMs is the wait before the batch is eligible again on deferred
	// events.
	BackoffMs  int64 `json:"backoffMs,omitempty"`
	Headers    int64 `json:"headers,omitempty"`
	Bytes      int64 `json:"bytes,omitempty"`
	DurationMs int64 `json:"durationMs,omitempty"`
	// Halves lists the two child batches on subdivided events, in claim
	// order. Empty on every other kind.
	Halves []ArchiveSpan `json:"halves,omitempty"`
}

// ArchiveSpan is one inclusive article range whose positions serialize as
// strings, matching ArchiveEvent.First and ArchiveEvent.Last.
type ArchiveSpan struct {
	First string `json:"first"`
	Last  string `json:"last"`
}

// recordEvent appends a lifecycle event, keeping only the newest
// archiveEventLimit entries. Callers must serialize access to Progress.
func (p *Progress) recordEvent(event ArchiveEvent) {
	event.At = time.Now()
	p.Events = append(p.Events, event)
	if len(p.Events) > archiveEventLimit {
		p.Events = append([]ArchiveEvent(nil), p.Events[len(p.Events)-archiveEventLimit:]...)
	}
}

// ActiveRange is one in-flight chunk's inclusive article bounds. Positions
// are strings because they can exceed JavaScript's safe integer range.
type ActiveRange struct {
	First string `json:"first"`
	Last  string `json:"last"`
	// Attempt is the current fetch attempt, where 1 is the first try.
	Attempt int `json:"attempt,omitempty"`
	// LastError is the transient error that deferred the chunk's previous
	// attempt, when it is being retried from the deferred queue.
	LastError string `json:"lastError,omitempty"`
	// ElapsedMs is how long the chunk has been in flight.
	ElapsedMs int64 `json:"elapsedMs,omitempty"`
	// Worker identifies the fetch worker handling this chunk, matching a
	// WorkerStates entry id.
	Worker string `json:"worker,omitempty"`
}

// Worker stage kinds reported in Progress.WorkerStates.
const (
	workerWaiting    = "waiting"
	workerConnecting = "connecting"
	workerFetching   = "fetching"
	workerWriting    = "writing"
	workerRetiring   = "retiring"
)

// WorkerState is one fetch worker's current stage while a run is in the
// fetch phase. A worker holding a chunk carries that chunk's bounds and the
// same attempt and last-error detail as its ActiveRange entry. Positions are
// strings for the same reason as ActiveRange.
type WorkerState struct {
	// ID is the worker's stable identifier for the run.
	ID    string `json:"id"`
	Stage string `json:"stage"`
	First string `json:"first,omitempty"`
	Last  string `json:"last,omitempty"`
	// Attempt is the chunk's current fetch attempt, including attempts made
	// before the chunk entered the deferred queue.
	Attempt int `json:"attempt,omitempty"`
	// LastError is the transient error that deferred the chunk's previous
	// attempt, when it is being retried from the deferred queue.
	LastError string `json:"lastError,omitempty"`
	// ElapsedMs is how long the worker has been in its current stage.
	ElapsedMs int64 `json:"elapsedMs,omitempty"`
}

// activeChunk tracks one in-flight batch's observability state while the
// fetch pool holds it. Guarded by the pool's mu.
type activeChunk struct {
	started   time.Time
	attempt   int
	lastError string
	worker    int
}

// workerLiveState tracks one pool worker's reported stage. Guarded by the
// pool's mu; entries live exactly as long as their worker.
type workerLiveState struct {
	stage    string
	since    time.Time
	batch    bounds
	attached bool
}

// chunkRetryState carries one batch's cumulative NNTP retry state across
// deferred-queue activations. The deadline is fixed at the first attempt so
// time spent parked in the deferred queue counts against the same budget the
// in-place retry loop used to spend sleeping.
type chunkRetryState struct {
	deadline time.Time
	backoff  time.Duration
	attempts int
	lastErr  error
}

// deferredChunk is a batch parked in the fetch pool's deferred queue after a
// transient NNTP failure. It becomes eligible for another worker once nextAt
// passes and is resolved — saved or marked failed — before the run drains.
type deferredChunk struct {
	batch  bounds
	state  *chunkRetryState
	nextAt time.Time
}

const (
	// MaxFetchWorkers caps the concurrent NNTP sessions one archive run may
	// use, for both fixed and Auto fetch speeds.
	MaxFetchWorkers = 8
	// autoRampStreak is the number of consecutive saved chunks after which
	// Auto mode adds one worker.
	autoRampStreak = 3
	// deferredAbortConsecutive is the number of consecutive batches that may
	// exhaust their cumulative retry budgets before the run treats the
	// failures as a provider outage and aborts. Four exhausted budgets means
	// hours of consecutive NNTP silence at the default budget — far beyond
	// what a few dead article ranges explains — while staying high enough
	// that a corrupt stretch of the archive cannot trip it alone. Only a
	// saved batch resets the count; deferrals leave it alone.
	deferredAbortConsecutive = 4
	// subdivisionFloor is the smallest batch size that still splits after
	// exhausting its retry budget. Single-article batches sit at the floor:
	// they cannot split, so an exhausted one marks its one position failed,
	// giving position-precise failure marks.
	subdivisionFloor = 1
)

// subdivisionSplitLimit caps how many times one run may split an exhausted
// batch into halves. Each split adds one extra fetch task, so the bound
// keeps a large dead region from generating unbounded single-article
// requests; past it, exhausted batches mark failed at their current size.
// 512 splits cover several fully-dead ten-thousand-article batches down to
// single articles while staying far below what the consecutive-exhaustion
// outage guard would ever need to see through. Tests shrink it.
var subdivisionSplitLimit = 512

var errNoFailedPositions = errors.New("no failed archive positions within retention")

// RunOptions selects a window, full retention, or marked failures to archive.
type RunOptions struct {
	Positions   int
	Older       bool
	All         bool
	RetryFailed bool
	// Workers selects a fixed fetch worker count from 1 to MaxFetchWorkers.
	// Zero selects Auto mode, which ramps concurrency between one worker and
	// the ceiling as batches succeed and transient failures appear.
	Workers      int
	CatchUp      bool
	scheduled    bool
	onChunkSaved func(bounds)
	index        *RangeIndex
	// speed carries live fetch-speed changes into the fetch pool. Nil keeps
	// the pool on the speed chosen by Workers for the whole run.
	speed *FetchSpeed
	// logger receives one line per chunk retry attempt and per completed or
	// failed batch. Nil discards run diagnostics.
	logger *slog.Logger
}

// FetchSpeed carries live fetch-speed changes into a running fetch pool.
// Auto selects adaptive concurrency; Workers selects a fixed session count.
type FetchSpeed struct {
	mu      sync.Mutex
	workers int
	auto    bool
	changed chan struct{}
}

// newFetchSpeed records the starting speed: Auto when workers is 0.
func newFetchSpeed(workers int) *FetchSpeed {
	speed := &FetchSpeed{changed: make(chan struct{}, 1)}
	speed.workers, speed.auto = workers, workers == 0
	return speed
}

// Set records the requested speed and wakes the fetch pool. Workers is the
// fixed session count and is ignored when Auto is true.
func (s *FetchSpeed) Set(workers int, auto bool) {
	s.mu.Lock()
	s.workers, s.auto = workers, auto
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// current returns the latest requested speed.
func (s *FetchSpeed) current() (workers int, auto bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workers, s.auto
}

// speedLabel renders the requested fetch speed for status: "auto" or the
// fixed worker count the operator chose, unclamped by the provider limit.
// Workers remains the effective session count.
func speedLabel(workers int, auto bool) string {
	if auto {
		return "auto"
	}
	return strconv.Itoa(max(workers, 1))
}

// Validate ensures the run selects one kind of archive range.
func (o RunOptions) Validate() error {
	if o.Workers < 0 || o.Workers > MaxFetchWorkers {
		return fmt.Errorf("Choose Auto or a fixed fetch speed from 1 to %d workers.", MaxFetchWorkers)
	}
	if o.CatchUp {
		if o.All || o.Older || o.RetryFailed || o.Positions != 0 {
			return errors.New("Choose catch-up without another archive run mode.")
		}
		return nil
	}
	if o.RetryFailed {
		if o.All || o.Older || o.Positions != 0 {
			return errors.New("Choose Retry failed ranges without another archive run mode.")
		}
		return nil
	}
	if o.All {
		if o.Older || o.Positions != 0 {
			return errors.New("Choose either Archive all or a bounded archive run.")
		}
		return nil
	}
	if o.Positions < 1 || o.Positions > MaxPositions {
		return errors.New("Choose between 1 and 1,000,000 article positions.")
	}
	return nil
}

type bounds struct {
	First int64 `json:"first"`
	Last  int64 `json:"last"`
}

type chunkHeader struct {
	Version  int    `json:"version"`
	Provider string `json:"provider"`
	Group    string `json:"group"`
	bounds
}

// Run archives a range of the selected group, bounded by the provider snapshot
// taken at start. Completed batches survive failures.
func Run(ctx context.Context, root, providerName, group string, options RunOptions, provider *nntp.Provider, update func(Progress)) error {
	if err := options.Validate(); err != nil {
		return err
	}
	if len(group) > 255 || !groupPath.MatchString(group) {
		return nntp.ErrInvalidGroup
	}
	if !providerPath.MatchString(providerName) {
		return errors.New("invalid archive provider name")
	}

	if provider == nil {
		return errors.New("header archive requires an NNTP provider")
	}
	if update == nil {
		update = func(Progress) {}
	}
	if root == "" {
		return ErrArchiveUnavailable
	}
	archive, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("%w: open archive root: %w", ErrArchiveUnavailable, err)
	}
	defer archive.Close()
	if err := validateMarker(archive); err != nil {
		return err
	}
	datasetPath := archiveDatasetPath(providerName, group)
	key := filepath.Join(root, datasetPath)
	if _, loaded := active.LoadOrStore(key, struct{}{}); loaded {
		return errors.New("a header archive run is already active for this provider and group")
	}
	defer active.Delete(key)

	update(Progress{Phase: "connecting"})
	session, err := provider.Open(ctx)
	if err != nil {
		return fmt.Errorf("open NNTP session: %w", err)
	}
	defer session.Close()
	first, last, err := session.Group(group)
	if err != nil {
		return fmt.Errorf("read newsgroup bounds: %w", err)
	}
	if first == 0 {
		if options.RetryFailed {
			return errNoFailedPositions
		}
		update(Progress{})
		return nil
	}
	needsSaved := options.Older || options.CatchUp
	if !needsSaved {
		if err := archive.MkdirAll(datasetPath, 0o700); err != nil {
			return fmt.Errorf("prepare header archive group: %w", err)
		}
	}
	dataset, err := archive.OpenRoot(datasetPath)
	if needsSaved && errors.Is(err, fs.ErrNotExist) {
		return errNoSavedRange
	}
	if err != nil {
		return fmt.Errorf("open header archive group: %w", err)
	}
	defer dataset.Close()

	update(Progress{Phase: "reconciling"})
	// The range index is a derived cache on local storage. Reconcile it with
	// this dataset's chunk files and remember which ranges exhausted retries.
	header := chunkHeader{Version: 1, Provider: providerName, Group: group}
	var failed []bounds
	if options.index != nil {
		failed, err = options.index.FailedRanges(ctx, providerName, group, bounds{First: 1, Last: math.MaxInt64})
		if err != nil {
			return fmt.Errorf("read failed archive ranges: %w", err)
		}
		files, err := datasetChunkFiles(ctx, dataset)
		if err != nil {
			return err
		}
		// A chunk published just before a cancellation can share the exact
		// ledger key of a failed mark. Verify it before reconciliation can
		// replace the mark.
		failedKeys := make(map[bounds]struct{}, len(failed))
		for _, batch := range failed {
			failedKeys[batch] = struct{}{}
		}
		for _, file := range files {
			if _, exists := failedKeys[file.bounds]; exists {
				if err := validateSavedRange(dataset, header, file.Name, file.bounds); err != nil {
					return err
				}
			}
		}
		if err := options.index.Reconcile(ctx, providerName, group, files); err != nil {
			return fmt.Errorf("reconcile header archive index: %w", err)
		}
	} else if options.RetryFailed {
		return errors.New("the header archive index is unavailable")
	}

	target := bounds{First: first, Last: last}
	var retentionGap bool
	switch {
	case options.CatchUp:
		target, retentionGap, err = catchupTarget(ctx, dataset, header, target)
	case options.Older:
		target, err = olderTarget(ctx, dataset, header, target, int64(options.Positions))
	case !options.All && !options.RetryFailed:
		target.First = max(first, last-int64(options.Positions)+1)
	}
	if err != nil {
		return err
	}
	if target.First == 0 {
		update(Progress{})
		return nil
	}

	targets := []bounds{target}
	if options.RetryFailed {
		targets = retryTargets(target, failed)
		if len(targets) == 0 {
			return errNoFailedPositions
		}
	}
	progress := Progress{retentionGap: retentionGap, Phase: "reconciling"}
	for _, target := range targets {
		progress.TargetPositions += target.Last - target.First + 1
	}
	// Report the requested speed while saved-range verification runs; the
	// fetch pool keeps it current through live speed changes.
	emitProgress := func() {
		requestedWorkers, requestedAuto := options.Workers, options.Workers == 0
		if options.speed != nil {
			requestedWorkers, requestedAuto = options.speed.current()
		}
		progress.Speed = speedLabel(requestedWorkers, requestedAuto)
		update(progress)
	}
	var gaps []bounds
	if !options.CatchUp {
		progress.CheckingSaved = true
		progress.Phase = "checkingSaved"
		emitProgress()
	}
	verified := func(reused int64) {
		progress.ReusedPositions += reused
		emitProgress()
	}
	for _, target := range targets {
		var covered []bounds
		if !options.CatchUp {
			if options.index != nil {
				covered, err = coveredRangesIndexed(ctx, dataset, options.index, providerName, group, header, target, verified)
			} else {
				covered, err = coveredRanges(ctx, dataset, header, target, verified)
			}
			if err != nil {
				return err
			}
		}
		if options.RetryFailed {
			for _, batch := range covered {
				verifiedRange := bounds{First: max(batch.First, target.First), Last: min(batch.Last, target.Last)}
				if err := options.index.resolveFailed(ctx, providerName, group, verifiedRange); err != nil {
					return err
				}
			}
		}
		gaps = append(gaps, uncoveredRanges(target, covered)...)
	}
	progress.CheckingSaved = false
	progress.Phase = "reconciling"

	ascending := options.All || options.CatchUp || options.RetryFailed
	if !options.RetryFailed && len(failed) > 0 {
		gaps, progress.SkippedFailedPositions = subtractFailed(gaps, failed)
	}
	if !ascending {
		slices.Reverse(gaps)
	}
	emitProgress()
	tasks := chunkTasks(gaps, ascending)
	if len(tasks) == 0 {
		return nil
	}
	progress.Phase = "fetching"
	return runFetchPool(ctx, dataset, provider, providerName, group, tasks, options, &progress, update, session, time.Now())
}

// retryTargets clips ordered failed ranges to retention and merges overlaps.
func retryTargets(retained bounds, failed []bounds) []bounds {
	var targets []bounds
	for _, batch := range failed {
		batch = bounds{First: max(batch.First, retained.First), Last: min(batch.Last, retained.Last)}
		if batch.First > batch.Last {
			continue
		}
		if last := len(targets) - 1; last >= 0 && batch.First <= targets[last].Last {
			targets[last].Last = max(targets[last].Last, batch.Last)
		} else {
			targets = append(targets, batch)
		}
	}
	return targets
}

// chunkTasks splits uncovered gaps into independently publishable batches in
// fetch order: newest first for bounded runs, oldest first for full runs.
func chunkTasks(gaps []bounds, ascending bool) []bounds {
	var tasks []bounds
	for _, gap := range gaps {
		for gap.First <= gap.Last {
			var batch bounds
			if ascending {
				batch = bounds{First: gap.First, Last: gap.First + min(BatchPositions-1, gap.Last-gap.First)}
				gap.First = batch.Last + 1
			} else {
				batch = bounds{First: max(gap.First, gap.Last-BatchPositions+1), Last: gap.Last}
				gap.Last = batch.First - 1
			}
			tasks = append(tasks, batch)
		}
	}
	return tasks
}

// runFetchPool publishes every task through a pool of NNTP workers. Workers
// pull batches from a shared queue, so completion order does not matter.
// Auto mode starts at one worker, adds one after autoRampStreak consecutive
// saved chunks, and halves the target on transient NNTP failures; a fixed
// RunOptions.Workers count skips the adaptation. A live FetchSpeed change
// grows the pool immediately for unclaimed batches and drains excess workers
// after their current batch. The pool never exceeds MaxFetchWorkers or the
// provider's connection limit.
func runFetchPool(ctx context.Context, dataset *os.Root, provider *nntp.Provider, providerName, group string, tasks []bounds, options RunOptions, progress *Progress, update func(Progress), initial *nntp.Session, fetchStarted time.Time) error {
	logger := options.logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	ceiling := min(MaxFetchWorkers, provider.ConnectionLimit())
	speed := options.speed
	auto := options.Workers == 0
	modeWorkers := options.Workers
	if speed != nil {
		modeWorkers, auto = speed.current()
	}
	target := 1
	if !auto {
		target = min(max(modeWorkers, 1), ceiling)
	}
	target = min(target, ceiling)

	runCtx, cancelRun := context.WithCancelCause(ctx)
	defer cancelRun(nil)

	var (
		mu       sync.Mutex // guards every field below
		cursor   int        // next unconsumed task index
		pending  []bounds   // batches requeued by retired workers
		inflight int        // pulled batches not yet resolved
		workers  = map[int]context.CancelFunc{}
		// retiring marks workers draining after a live speed decrease. They
		// finish their current batch, then exit without pulling new work.
		retiring = map[int]bool{}
		active   = map[bounds]*activeChunk{}
		// deferred holds batches parked after transient NNTP failures. Each
		// entry keeps its cumulative retry state; the batch is handed out
		// again once nextAt passes. deferredPositions sums their sizes for
		// status.
		deferred          []deferredChunk
		deferredPositions int64
		// consecutiveExhausted counts batches in a row that spent their whole
		// retry budget; deferredAbortConsecutive trips the provider-outage
		// guard. deferredPoisoned latches once the guard fires so no further
		// ranges are marked failed during the abort.
		consecutiveExhausted int
		deferredPoisoned     bool
		// subdivisions counts batch splits performed this run against
		// subdivisionSplitLimit.
		subdivisions int
		// workerStates tracks each worker's reported stage for status,
		// keyed like workers. Entries are created in spawn and removed when
		// the worker exits, so the list never outlives the pool.
		workerStates = map[int]*workerLiveState{}
		streak       int
		seq          int
		wg           sync.WaitGroup
	)

	// liveWorkers counts workers still allowed to pull new batches.
	liveWorkers := func() int {
		count := 0
		for id := range workers {
			if !retiring[id] {
				count++
			}
		}
		return count
	}

	// emitMu serializes update callbacks, which workers on different
	// goroutines invoke concurrently.
	var emitMu sync.Mutex

	// emit reports a consistent progress snapshot. ActiveRanges is rebuilt on
	// every call so concurrent updates never share a mutable slice, and the
	// event feed is cloned so later appends cannot reach stored snapshots.
	emit := func() {
		mu.Lock()
		batches := make([]bounds, 0, len(active))
		for batch := range active {
			batches = append(batches, batch)
		}
		slices.SortFunc(batches, func(left, right bounds) int { return cmp.Compare(left.First, right.First) })
		ranges := make([]ActiveRange, 0, len(batches))
		for _, batch := range batches {
			chunk := active[batch]
			ranges = append(ranges, ActiveRange{
				First:     strconv.FormatInt(batch.First, 10),
				Last:      strconv.FormatInt(batch.Last, 10),
				Attempt:   chunk.attempt,
				LastError: chunk.lastError,
				ElapsedMs: time.Since(chunk.started).Milliseconds(),
				Worker:    strconv.Itoa(chunk.worker),
			})
		}
		// WorkerStates is rebuilt in worker-id order so the status payload
		// is stable between polls.
		ids := make([]int, 0, len(workerStates))
		for id := range workerStates {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		now := time.Now()
		states := make([]WorkerState, 0, len(ids))
		for _, id := range ids {
			live := workerStates[id]
			entry := WorkerState{
				ID:        strconv.Itoa(id),
				Stage:     live.stage,
				ElapsedMs: now.Sub(live.since).Milliseconds(),
			}
			if live.attached {
				entry.First = strconv.FormatInt(live.batch.First, 10)
				entry.Last = strconv.FormatInt(live.batch.Last, 10)
				if chunk := active[live.batch]; chunk != nil {
					entry.Attempt = chunk.attempt
					entry.LastError = chunk.lastError
				}
			}
			states = append(states, entry)
		}
		snapshot := *progress
		snapshot.ActiveRanges = ranges
		snapshot.WorkerStates = states
		snapshot.Events = slices.Clone(progress.Events)
		snapshot.DeferredCount = len(deferred)
		snapshot.DeferredPositions = deferredPositions
		snapshot.Workers = len(workers)
		snapshot.Speed = speedLabel(modeWorkers, auto)
		mu.Unlock()
		emitMu.Lock()
		update(snapshot)
		emitMu.Unlock()
	}

	// record appends a chunk lifecycle event to the bounded feed. The status
	// emit that follows publishes it on the next status read.
	record := func(event ArchiveEvent) {
		mu.Lock()
		progress.recordEvent(event)
		mu.Unlock()
		emit()
	}

	// setWorkerStage records a worker's stage for status. The waiting stage
	// also drops any finished chunk attachment. Workers marked retiring keep
	// their draining stage so a live speed decrease stays visible.
	setWorkerStage := func(id int, stage string) {
		mu.Lock()
		defer mu.Unlock()
		live := workerStates[id]
		if live == nil || retiring[id] {
			return
		}
		live.stage = stage
		live.since = time.Now()
		if stage == workerWaiting {
			live.attached = false
			live.batch = bounds{}
		}
	}

	// spawn and runWorker reference each other, so both are declared before
	// either is assigned. The session opened for the group bounds check is
	// handed to the first worker so single-connection providers keep one
	// session for the whole run.
	var spawn func()
	var runWorker func(id int, wctx context.Context, stop context.CancelFunc, first *nntp.Session)
	initialSession := initial

	// pull hands out the next batch. Requeued work wins first, then deferred
	// batches whose backoff has elapsed — checked before fresh tasks so a
	// flaky batch cannot starve behind a long queue — then new tasks. When no
	// work is eligible it returns the earliest deferred eligibility time so
	// the worker can wait for it instead of exiting while deferred work
	// remains. A worker marked retiring stops pulling so a live speed
	// decrease drains instead of killing its in-flight chunk.
	pull := func(id int) (batch bounds, state *chunkRetryState, waitUntil time.Time, ok bool) {
		mu.Lock()
		defer mu.Unlock()
		if retiring[id] {
			return bounds{}, nil, time.Time{}, false
		}
		if n := len(pending); n > 0 {
			batch = pending[n-1]
			pending = pending[:n-1]
			state = &chunkRetryState{}
		} else {
			now := time.Now()
			eligible := -1
			for i := range deferred {
				if deferred[i].nextAt.After(now) {
					if waitUntil.IsZero() || deferred[i].nextAt.Before(waitUntil) {
						waitUntil = deferred[i].nextAt
					}
					continue
				}
				eligible = i
				break
			}
			if eligible >= 0 {
				entry := deferred[eligible]
				deferred = append(deferred[:eligible], deferred[eligible+1:]...)
				deferredPositions -= entry.batch.Last - entry.batch.First + 1
				batch, state = entry.batch, entry.state
			} else if cursor < len(tasks) {
				batch = tasks[cursor]
				cursor++
				state = &chunkRetryState{}
			} else {
				// waitUntil is the earliest deferred eligibility, or zero
				// when the deferred queue is empty and the pool drained.
				return bounds{}, nil, waitUntil, false
			}
		}
		inflight++
		// Once every batch is claimed and work is already being saved or
		// several batches publish together, the run is in its finishing tail.
		if cursor >= len(tasks) && len(pending) == 0 && len(deferred) == 0 && (inflight > 1 || progress.ScannedPositions > 0) {
			progress.Phase = "finishing"
		}
		return batch, state, time.Time{}, true
	}

	// release resolves a pulled batch. Requeued batches return to pending so a
	// retired worker never abandons its chunk. When the pool drains, cancel
	// runCtx so workers still waiting on a provider slot can exit.
	release := func(batch bounds, requeue bool) {
		mu.Lock()
		delete(active, batch)
		inflight--
		if requeue {
			pending = append(pending, batch)
		}
		drained := cursor >= len(tasks) && len(pending) == 0 && len(deferred) == 0 && inflight == 0
		mu.Unlock()
		if drained {
			cancelRun(nil)
		}
	}

	// park moves a transiently failed batch into the deferred retry queue
	// with its cumulative retry state and reports the transition. The worker
	// is free to pull other work; the batch is handed out again once its
	// backoff elapses.
	park := func(batch bounds, state *chunkRetryState, wait time.Duration, attemptErr error, attempts int) {
		mu.Lock()
		deferred = append(deferred, deferredChunk{batch: batch, state: state, nextAt: time.Now().Add(wait)})
		deferredPositions += batch.Last - batch.First + 1
		delete(active, batch)
		inflight--
		mu.Unlock()
		record(ArchiveEvent{
			Kind:  eventDeferred,
			First: strconv.FormatInt(batch.First, 10), Last: strconv.FormatInt(batch.Last, 10),
			Attempt: attempts + 1, Error: attemptErr.Error(), BackoffMs: wait.Milliseconds(),
		})
		logger.Warn("Header archive chunk deferred",
			"provider", providerName, "group", group,
			"first", batch.First, "last", batch.Last,
			"attempts", attempts, "retryInMs", wait.Milliseconds(), "error", attemptErr)
		emit()
	}

	// subdivide splits an exhausted batch into two halves that re-enter the
	// fetch queue through pending with fresh retry budgets. Batches at the
	// subdivisionFloor cannot split, and once the run's subdivision split
	// budget is spent exhausted batches mark failed at their current size.
	// Halves are ordinary tasks, so active ranges, worker states, deferred
	// retries, and progress accounting treat them like any other batch. The
	// first half is claimed before the second.
	subdivide := func(batch bounds) ([]bounds, bool) {
		if batch.Last-batch.First+1 <= subdivisionFloor {
			return nil, false
		}
		mu.Lock()
		defer mu.Unlock()
		if subdivisions >= subdivisionSplitLimit {
			return nil, false
		}
		subdivisions++
		mid := batch.First + (batch.Last-batch.First)/2
		halves := []bounds{{First: batch.First, Last: mid}, {First: mid + 1, Last: batch.Last}}
		// pending pops from the end, so append the second half first.
		pending = append(pending, halves[1], halves[0])
		return halves, true
	}

	// noteTransient backs Auto mode off after a chunk reports a transient
	// NNTP failure. The caller's own worker is kept when another can retire.
	noteTransient := func(self int) {
		mu.Lock()
		streak = 0
		if auto && target > 1 {
			target = max(1, target/2)
			for liveWorkers() > target {
				victim, stop := -1, context.CancelFunc(nil)
				for id := range workers {
					if id != self && !retiring[id] {
						victim = id
						break
					}
				}
				if victim < 0 {
					for id := range workers {
						if !retiring[id] {
							victim = id
							break
						}
					}
				}
				if victim < 0 {
					break
				}
				stop = workers[victim]
				delete(workers, victim)
				delete(retiring, victim)
				if live := workerStates[victim]; live != nil {
					live.stage = workerRetiring
					live.since = time.Now()
				}
				stop()
			}
		}
		mu.Unlock()
		emit()
	}

	// acquireSession opens and selects the group on a worker session,
	// retrying transient failures on the chunk retry budget like fetchChunk.
	acquireSession := func(id int, wctx context.Context) (*nntp.Session, bool) {
		backoff := chunkRetryMinBackoff
		deadline := time.Now().Add(chunkRetryBudget)
		signaled := false
		for {
			candidate, err := provider.Open(wctx)
			if err == nil {
				if _, _, err = candidate.Group(group); err == nil {
					return candidate, true
				}
				candidate.Close()
			}
			if wctx.Err() != nil {
				return nil, false
			}
			if !nntp.IsTransient(err) {
				cancelRun(fmt.Errorf("open NNTP session for archive worker: %w", err))
				return nil, false
			}
			if !signaled {
				signaled = true
				noteTransient(id)
			}
			remaining := time.Until(deadline)
			if remaining <= 0 {
				cancelRun(fmt.Errorf("NNTP stayed unavailable while opening an archive session: %w", err))
				return nil, false
			}
			select {
			case <-wctx.Done():
				return nil, false
			case <-time.After(min(backoff, remaining)):
			}
			backoff = min(backoff*2, chunkRetryMaxBackoff)
		}
	}

	runWorker = func(id int, wctx context.Context, stop context.CancelFunc, first *nntp.Session) {
		defer stop()
		defer func() {
			mu.Lock()
			delete(workers, id)
			delete(retiring, id)
			delete(workerStates, id)
			mu.Unlock()
		}()
		session := first
		defer func() {
			if session != nil {
				session.Close()
			}
		}()
		for wctx.Err() == nil {
			setWorkerStage(id, workerWaiting)
			batch, state, waitUntil, ok := pull(id)
			if !ok {
				if waitUntil.IsZero() {
					return
				}
				// Deferred work remains but nothing is eligible yet; wait for
				// the earliest backoff instead of spinning or abandoning it.
				timer := time.NewTimer(time.Until(waitUntil))
				select {
				case <-wctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
				continue
			}
			if session == nil {
				setWorkerStage(id, workerConnecting)
				next, ok := acquireSession(id, wctx)
				if !ok {
					release(batch, runCtx.Err() == nil && wctx.Err() != nil)
					return
				}
				mu.Lock()
				retire := retiring[id]
				mu.Unlock()
				if retire {
					// A live speed decrease landed while the session was
					// being opened; hand the batch back and drain.
					next.Close()
					release(batch, true)
					emit()
					return
				}
				session = next
			}
			header := chunkHeader{Version: 1, Provider: providerName, Group: group, bounds: batch}
			started := time.Now()
			mu.Lock()
			active[batch] = &activeChunk{started: started, attempt: state.attempts + 1, worker: id}
			if state.lastErr != nil {
				active[batch].lastError = state.lastErr.Error()
			}
			if live := workerStates[id]; live != nil {
				// Attach the chunk even for a retiring worker so the status
				// strip keeps naming what it is draining.
				live.batch = batch
				live.attached = true
				if !retiring[id] {
					live.stage = workerFetching
					live.since = started
				}
			}
			mu.Unlock()
			record(ArchiveEvent{Kind: eventStarted, First: strconv.FormatInt(batch.First, 10), Last: strconv.FormatInt(batch.Last, 10)})
			transientSeen := false
			// stage keeps the worker's reported stage in step with the chunk
			// lifecycle inside fetchChunk and publishChunk.
			stage := func(kind string) {
				mu.Lock()
				if live := workerStates[id]; live != nil && !retiring[id] {
					live.stage = kind
					live.since = time.Now()
				}
				mu.Unlock()
			}
			count, size, attempts, wait, err := fetchChunk(wctx, dataset, header, provider, &session,
				func(first, last int64, visit func(nntp.Overview) error) error {
					return session.Overview(first, last, visit)
				}, stage, state)
			if wait > 0 {
				// Transient NNTP failure with retry budget left: park the
				// batch and keep pulling other work instead of blocking.
				if !transientSeen {
					transientSeen = true
					noteTransient(id)
				}
				park(batch, state, wait, err, attempts)
				continue
			}
			if err != nil {
				switch {
				case runCtx.Err() != nil:
					release(batch, false)
					return
				case wctx.Err() != nil:
					release(batch, true)
					emit()
					return
				}
				exhausted := errors.Is(err, errChunkRetriesExhausted)
				if exhausted {
					// Adaptive subdivision: a batch above the floor splits
					// into halves that re-enter the fetch queue with fresh
					// retry budgets, so dead articles poison only their own
					// small range while neighboring live positions still
					// save. Only a batch at the floor — or past the run's
					// split budget — falls through to be marked failed at
					// its current size.
					if halves, ok := subdivide(batch); ok {
						spans := make([]ArchiveSpan, 0, len(halves))
						for _, half := range halves {
							spans = append(spans, ArchiveSpan{
								First: strconv.FormatInt(half.First, 10),
								Last:  strconv.FormatInt(half.Last, 10),
							})
						}
						record(ArchiveEvent{
							Kind:  eventSubdivided,
							First: strconv.FormatInt(batch.First, 10), Last: strconv.FormatInt(batch.Last, 10),
							Error: err.Error(), Halves: spans,
						})
						logger.Info("Header archive chunk subdivided",
							"provider", providerName, "group", group,
							"first", batch.First, "last", batch.Last,
							"attempts", attempts, "error", err,
							"leftFirst", halves[0].First, "leftLast", halves[0].Last,
							"rightFirst", halves[1].First, "rightLast", halves[1].Last)
						release(batch, false)
						continue
					}
				}
				record(ArchiveEvent{
					Kind:  eventFailed,
					First: strconv.FormatInt(batch.First, 10), Last: strconv.FormatInt(batch.Last, 10),
					Attempts: attempts, Error: err.Error(),
				})
				logger.Warn("Header archive chunk failed",
					"provider", providerName, "group", group,
					"first", batch.First, "last", batch.Last,
					"attempts", attempts, "error", err)
				if !exhausted {
					// Non-transient failures still abort the run.
					cancelRun(err)
					release(batch, false)
					return
				}
				// The batch spent its cumulative retry budget: mark the range
				// failed and let the run continue with the remaining work.
				mu.Lock()
				skipMark := deferredPoisoned
				consecutiveExhausted++
				exhaustedCount := consecutiveExhausted
				trip := !deferredPoisoned && exhaustedCount >= deferredAbortConsecutive
				if trip {
					deferredPoisoned = true
				}
				mu.Unlock()
				if !skipMark && options.index != nil {
					if markErr := options.index.markFailed(ctx, providerName, group, batch, err, options.RetryFailed); markErr != nil {
						cancelRun(fmt.Errorf("record failed archive range: %w", markErr))
						release(batch, false)
						return
					}
				}
				if !skipMark {
					mu.Lock()
					progress.FailedPositions += batch.Last - batch.First + 1
					mu.Unlock()
				}
				if trip {
					// Consecutive exhausted budgets point at a provider outage,
					// not dead ranges; stop marking ranges and abort the run.
					cancelRun(fmt.Errorf("NNTP provider appears unavailable: %d consecutive archive batches exhausted their retry budgets", exhaustedCount))
				}
				release(batch, false)
				emit()
				if trip {
					return
				}
				continue
			}
			record(ArchiveEvent{
				Kind:  eventCompleted,
				First: strconv.FormatInt(batch.First, 10), Last: strconv.FormatInt(batch.Last, 10),
				Headers: count, Bytes: size, DurationMs: time.Since(started).Milliseconds(),
			})
			logger.Info("Header archive chunk saved",
				"provider", providerName, "group", group,
				"first", batch.First, "last", batch.Last,
				"headers", count, "bytes", size,
				"durationMs", time.Since(started).Milliseconds())
			if options.index != nil {
				if info, statErr := dataset.Stat(chunkName(batch)); statErr == nil {
					if markErr := options.index.markSaved(ctx, providerName, group, batch, info.Size(), info.ModTime().UnixNano(), options.RetryFailed); markErr != nil {
						cancelRun(fmt.Errorf("record saved archive range: %w", markErr))
						release(batch, false)
						return
					}
				}
			}
			if options.onChunkSaved != nil {
				options.onChunkSaved(batch)
			}
			mu.Lock()
			progress.ScannedPositions += batch.Last - batch.First + 1
			progress.FetchedHeaders += count
			progress.StoredBytes += size
			progress.FetchElapsedMs = time.Since(fetchStarted).Milliseconds()
			streak++
			consecutiveExhausted = 0
			if streak >= autoRampStreak {
				streak = 0
				if auto && target < ceiling {
					target++
					if liveWorkers() < target {
						spawn()
					}
				}
			}
			mu.Unlock()
			release(batch, false)
			emit()
		}
	}

	// spawn adds one worker. Callers must hold mu. The first worker reuses the
	// session that already selected the group.
	spawn = func() {
		seq++
		id := seq
		wctx, stop := context.WithCancel(runCtx)
		workers[id] = stop
		workerStates[id] = &workerLiveState{stage: workerWaiting, since: time.Now()}
		var first *nntp.Session
		if initialSession != nil {
			first, initialSession = initialSession, nil
		}
		wg.Go(func() { runWorker(id, wctx, stop, first) })
	}

	// applySpeed reconciles the pool with the latest requested speed. Growing
	// spawns workers immediately for unclaimed batches; shrinking marks the
	// excess workers retiring so they finish their current batch and then
	// exit. Switching to Auto resumes adapting from the live worker count.
	applySpeed := func() {
		if speed == nil {
			return
		}
		requested, wantAuto := speed.current()
		mu.Lock()
		auto = wantAuto
		modeWorkers = requested
		if wantAuto {
			target = min(max(liveWorkers(), 1), ceiling)
		} else {
			target = min(max(modeWorkers, 1), ceiling)
		}
		for liveWorkers() < target {
			spawn()
		}
		for id := range workers {
			if liveWorkers() <= target {
				break
			}
			if !retiring[id] {
				retiring[id] = true
				if live := workerStates[id]; live != nil {
					live.stage = workerRetiring
					live.since = time.Now()
				}
			}
		}
		mu.Unlock()
		emit()
	}

	mu.Lock()
	for range target {
		spawn()
	}
	mu.Unlock()
	emit()

	// A watcher applies live speed changes between chunk assignments.
	watcher := sync.WaitGroup{}
	if speed != nil {
		watcher.Add(1)
		go func() {
			defer watcher.Done()
			for {
				select {
				case <-runCtx.Done():
					return
				case <-speed.changed:
					applySpeed()
				}
			}
		}()
	}
	wg.Wait()
	watcher.Wait()
	// The pool is done; parked deferred batches drop with it so the final
	// status snapshot does not report work nobody will retry.
	mu.Lock()
	deferred = nil
	deferredPositions = 0
	// Cancellation can release a claimed batch without saving it.
	processed := progress.ScannedPositions + progress.ReusedPositions + progress.SkippedFailedPositions + progress.FailedPositions
	complete := processed == progress.TargetPositions
	mu.Unlock()
	emit()

	if cause := context.Cause(runCtx); cause != nil {
		if complete && (errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded)) {
			return nil
		}
		return cause
	}
	return ctx.Err()
}

func uncoveredRanges(target bounds, covered []bounds) []bounds {
	var gaps []bounds
	coveredThrough := target.First - 1
	for _, batch := range covered {
		if batch.First-1 > coveredThrough {
			gaps = append(gaps, bounds{First: coveredThrough + 1, Last: batch.First - 1})
		}
		coveredThrough = min(batch.Last, target.Last)
	}
	if coveredThrough < target.Last {
		gaps = append(gaps, bounds{First: coveredThrough + 1, Last: target.Last})
	}
	return gaps
}

func archiveDatasetPath(provider, group string) string {
	return path.Join(group, provider)
}

func validateMarker(archive *os.Root) error {
	const (
		name     = ".nzb-scout-header-archive"
		expected = "nzb-scout-header-archive-v1"
	)
	info, err := archive.Lstat(name)
	if err != nil {
		return fmt.Errorf("%w: inspect archive marker: %w", ErrArchiveUnavailable, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: archive marker must be a regular file", ErrArchiveUnavailable)
	}
	marker, err := archive.Open(name)
	if err != nil {
		return fmt.Errorf("%w: open archive marker: %w", ErrArchiveUnavailable, err)
	}
	defer marker.Close()
	value, err := io.ReadAll(io.LimitReader(marker, int64(len(expected)+2)))
	if err != nil {
		return fmt.Errorf("%w: read archive marker: %w", ErrArchiveUnavailable, err)
	}
	if string(value) != expected && string(value) != expected+"\n" {
		return fmt.Errorf("%w: invalid archive marker", ErrArchiveUnavailable)
	}
	return nil
}

type savedRange struct {
	bounds
	name      string
	validated bool
}

func savedRanges(ctx context.Context, dataset *os.Root, target bounds) ([]savedRange, error) {
	entries, err := fs.ReadDir(dataset.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("list archived ranges: %w", err)
	}
	var saved []savedRange
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, ok := parseChunkName(entry.Name())
		if ok && batch.Last >= target.First && batch.First <= target.Last {
			saved = append(saved, savedRange{bounds: batch, name: entry.Name()})
		}
	}
	return saved, nil
}

func olderTarget(ctx context.Context, dataset *os.Root, identity chunkHeader, available bounds, positions int64) (bounds, error) {
	saved, err := savedRanges(ctx, dataset, available)
	if err != nil {
		return bounds{}, err
	}
	if len(saved) == 0 {
		return bounds{}, errNoSavedRange
	}
	slices.SortFunc(saved, func(left, right savedRange) int { return cmp.Compare(right.Last, left.Last) })
	boundary := saved[0]
	for _, batch := range saved[1:] {
		if batch.Last < boundary.First-1 {
			break
		}
		if batch.First < boundary.First {
			boundary = batch
		}
	}
	// Completed names locate the boundary without decompressing the entire
	// archive. Check the boundary itself and batches reused in the new window.
	if err := validateSavedRange(dataset, identity, boundary.name, boundary.bounds); err != nil {
		return bounds{}, err
	}
	if boundary.First <= available.First {
		return bounds{}, nil
	}
	return bounds{First: max(available.First, boundary.First-positions), Last: boundary.First - 1}, nil
}

func coveredRanges(ctx context.Context, dataset *os.Root, identity chunkHeader, target bounds, verified func(int64)) ([]bounds, error) {
	saved, err := savedRanges(ctx, dataset, target)
	if err != nil {
		return nil, err
	}
	return mergeSavedRanges(ctx, dataset, nil, "", "", identity, saved, target, verified)
}

// coveredRangesIndexed plans coverage from the range index. Chunks the index
// already validated are trusted without decompressing them again.
func coveredRangesIndexed(ctx context.Context, dataset *os.Root, index *RangeIndex, provider, group string, identity chunkHeader, target bounds, verified func(int64)) ([]bounds, error) {
	rows, err := index.SavedRanges(ctx, provider, group, target)
	if err != nil {
		return nil, err
	}
	saved := make([]savedRange, 0, len(rows))
	for _, row := range rows {
		saved = append(saved, savedRange{bounds: row.bounds, name: row.file, validated: row.validated})
	}
	return mergeSavedRanges(ctx, dataset, index, provider, group, identity, saved, target, verified)
}

func mergeSavedRanges(ctx context.Context, dataset *os.Root, index *RangeIndex, provider, group string, identity chunkHeader, saved []savedRange, target bounds, verified func(int64)) ([]bounds, error) {
	slices.SortFunc(saved, func(left, right savedRange) int { return cmp.Compare(left.First, right.First) })
	var merged []bounds
	coveredThrough := target.First - 1
	for _, batch := range saved {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !batch.validated {
			if err := validateSavedRange(dataset, identity, batch.name, batch.bounds); err != nil {
				return nil, err
			}
			if index != nil {
				if err := index.MarkValidated(ctx, provider, group, batch.bounds); err != nil {
					return nil, err
				}
			}
		}
		if len(merged) > 0 && batch.First-1 <= merged[len(merged)-1].Last {
			merged[len(merged)-1].Last = max(merged[len(merged)-1].Last, batch.Last)
		} else {
			merged = append(merged, batch.bounds)
		}
		last := min(batch.Last, target.Last)
		if last > coveredThrough {
			verified(last - max(coveredThrough, batch.First-1))
			coveredThrough = last
		}
	}
	return merged, nil
}

func validateSavedRange(dataset *os.Root, identity chunkHeader, name string, batch bounds) error {
	info, err := dataset.Lstat(name)
	if err != nil {
		return fmt.Errorf("inspect archive chunk %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("archive chunk %s is not a regular file", name)
	}
	identity.bounds = batch
	if err := verifyChunk(dataset, name, identity); err != nil {
		return fmt.Errorf("validate archive chunk %s: %w", name, err)
	}
	return nil
}

func chunkName(batch bounds) string {
	return fmt.Sprintf("%d-%d.jsonl.gz", batch.First, batch.Last)
}

func parseChunkName(name string) (bounds, bool) {
	stem, hasSuffix := strings.CutSuffix(name, ".jsonl.gz")
	firstText, lastText, hasSeparator := strings.Cut(stem, "-")
	first, firstErr := strconv.ParseInt(firstText, 10, 64)
	last, lastErr := strconv.ParseInt(lastText, 10, 64)
	batch := bounds{First: first, Last: last}
	return batch, hasSuffix && hasSeparator && firstErr == nil && lastErr == nil &&
		first > 0 && last >= first && last-first < BatchPositions && chunkName(batch) == name
}

func verifyChunk(dataset *os.Root, name string, expected chunkHeader) error {
	file, err := dataset.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer compressed.Close()
	var header chunkHeader
	if err := json.NewDecoder(compressed).Decode(&header); err != nil {
		return err
	}
	if header != expected {
		return errors.New("chunk metadata does not match its archive path")
	}
	// Reaching EOF checks the gzip checksum, including the metadata record.
	_, err = io.Copy(io.Discard, compressed)
	return err
}

// errChunkRetriesExhausted marks a batch that spent its whole NNTP retry budget.
// The run records the range as failed so later runs skip it.
var errChunkRetriesExhausted = errors.New("NNTP retry budget exhausted")

// Transient NNTP failures retry a batch on a fresh session with exponential
// backoff. These bounds keep a flapping provider from killing a long run while
// still failing a dead one in bounded time. Tests shrink them.
var (
	chunkRetryBudget     = 30 * time.Minute
	chunkRetryMinBackoff = 10 * time.Second
	chunkRetryMaxBackoff = 5 * time.Minute
)

// fetchChunk makes one fetch attempt for a batch — reusing the worker's live
// session or opening a fresh one — and reports the outcome. A transient NNTP
// failure with retry budget remaining returns wait > 0 so the caller can park
// the batch in the deferred queue; err then carries the raw transient error.
// Terminal outcomes — success, non-transient errors, cancellation, local
// failures, or an exhausted retry budget — return wait == 0. state carries
// the batch's cumulative retry deadline, attempt count, and backoff across
// deferred activations; a nil state starts a fresh budget. On a deferral the
// session is closed and cleared so the next attempt opens a fresh one,
// matching the old in-place retry behavior.
func fetchChunk(ctx context.Context, dataset *os.Root, header chunkHeader, provider *nntp.Provider, session **nntp.Session, read func(int64, int64, func(nntp.Overview) error) error, stage func(string), state *chunkRetryState) (count, size int64, attempts int, wait time.Duration, err error) {
	if state == nil {
		state = &chunkRetryState{}
	}
	if state.deadline.IsZero() {
		state.deadline = time.Now().Add(chunkRetryBudget)
	}
	backoff := state.backoff
	if backoff <= 0 {
		backoff = chunkRetryMinBackoff
	}
	var attemptErr error
	if *session != nil {
		count, size, attemptErr = publishChunkStage(ctx, dataset, header, read, stage)
	} else {
		if stage != nil {
			stage(workerConnecting)
		}
		next, openErr := provider.Open(ctx)
		if openErr == nil {
			_, _, openErr = next.Group(header.Group)
			if openErr == nil {
				*session = next
				count, size, attemptErr = publishChunkStage(ctx, dataset, header, read, stage)
			} else {
				next.Close()
			}
		}
		if attemptErr == nil && openErr != nil {
			attemptErr = openErr
		}
	}
	state.attempts++
	attempts = state.attempts
	if attemptErr == nil {
		return count, size, attempts, 0, nil
	}
	wrapped := fmt.Errorf("archive article positions %d to %d: %w", header.First, header.Last, attemptErr)
	if ctx.Err() != nil || !nntp.IsTransient(attemptErr) {
		return 0, 0, attempts, 0, wrapped
	}
	remaining := time.Until(state.deadline)
	if remaining <= 0 {
		return 0, 0, attempts, 0, fmt.Errorf("archive article positions %d to %d: %w: NNTP stayed unavailable for %s: %w", header.First, header.Last, errChunkRetriesExhausted, chunkRetryBudget, attemptErr)
	}
	wait = min(backoff, remaining)
	state.backoff = min(backoff*2, chunkRetryMaxBackoff)
	state.lastErr = attemptErr
	if *session != nil {
		(*session).Close()
		*session = nil
	}
	return 0, 0, attempts, wait, attemptErr
}

func publishChunk(ctx context.Context, dataset *os.Root, header chunkHeader, read func(int64, int64, func(nntp.Overview) error) error) (int64, int64, error) {
	return publishChunkStage(ctx, dataset, header, read, nil)
}

// publishChunkStage is publishChunk with a stage reporter: writing while the
// batch file is created and finalized, fetching while headers stream in.
func publishChunkStage(ctx context.Context, dataset *os.Root, header chunkHeader, read func(int64, int64, func(nntp.Overview) error) error, stage func(string)) (int64, int64, error) {
	if stage != nil {
		stage(workerWriting)
	}
	temporary := ".pending-" + rand.Text()
	file, err := dataset.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, 0, err
	}
	defer dataset.Remove(temporary)
	defer file.Close()

	compressed := gzip.NewWriter(file)
	encoder := json.NewEncoder(compressed)
	if err := encoder.Encode(header); err != nil {
		return 0, 0, err
	}
	if stage != nil {
		stage(workerFetching)
	}
	var count int64
	if err := read(header.First, header.Last, func(article nntp.Overview) error {
		if err := encoder.Encode(article); err != nil {
			return err
		}
		count++
		return nil
	}); err != nil {
		return 0, 0, err
	}
	if stage != nil {
		stage(workerWriting)
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	if err := compressed.Close(); err != nil {
		return 0, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		return 0, 0, err
	}
	if err := file.Sync(); err != nil {
		return 0, 0, err
	}
	if err := file.Close(); err != nil {
		return 0, 0, err
	}

	// A hard link publishes a complete inode and cannot replace an existing chunk.
	if err := dataset.Link(temporary, chunkName(header.bounds)); err != nil {
		return 0, 0, err
	}
	directory, err := dataset.Open(".")
	if err != nil {
		return 0, 0, err
	}
	defer directory.Close()
	if err := directory.Sync(); err != nil {
		return 0, 0, err
	}
	return count, info.Size(), nil
}
