package headerarchive

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/nntp"
)

// poolStats tracks concurrent OVER handling so tests can prove the fetch
// pool really runs sessions in parallel.
type poolStats struct {
	overs     atomic.Int64
	inflight  atomic.Int32
	maxSeen   atomic.Int32
	maxActive atomic.Int32
}

// startPoolProvider serves scripted-free NNTP sessions: GROUP reports fixed
// bounds and every OVER range succeeds empty, except OVER commands numbered
// (failAfter, failAfter+failCount] which answer 503 to exercise transient
// backoff. overDelay slows each response so workers overlap.
func startPoolProvider(t *testing.T, connections int, group string, first, last int64, overDelay time.Duration, failAfter, failCount int64) (*nntp.Provider, *poolStats) {
	t.Helper()
	return startPoolProviderFail(t, connections, group, first, last, overDelay,
		func(n, _, _ int64) bool { return n > failAfter && n <= failAfter+failCount })
}

// startPoolProviderFail is startPoolProvider with a caller-chosen failure
// predicate: fail reports whether the n-th OVER command fails with 503. The
// predicate also sees the requested article range so tests can fail one
// batch regardless of the order workers request it in.
func startPoolProviderFail(t *testing.T, connections int, group string, first, last int64, overDelay time.Duration, fail func(n, first, last int64) bool) (*nntp.Provider, *poolStats) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stats := &poolStats{}
	var overCount atomic.Int64
	var serve sync.WaitGroup
	serveConnection := func(conn net.Conn) {
		defer conn.Close()
		reader := bufio.NewReader(conn)
		deadline := func() { _ = conn.SetDeadline(time.Now().Add(10 * time.Second)) }
		deadline()
		if _, err := io.WriteString(conn, "200 fixture\r\n"); err != nil {
			return
		}
		for _, command := range []string{"AUTHINFO USER fixture", "AUTHINFO PASS fixture"} {
			deadline()
			line, err := reader.ReadString('\n')
			if err != nil || strings.TrimSpace(line) != command {
				return
			}
			response := "381 password required\r\n"
			if strings.HasSuffix(command, "PASS fixture") {
				response = "281 authenticated\r\n"
			}
			if _, err := io.WriteString(conn, response); err != nil {
				return
			}
		}
		for {
			deadline()
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			command := strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(command, "GROUP "):
				if _, err := io.WriteString(conn, fmt.Sprintf("211 %d %d %d %s\r\n", last-first+1, first, last, group)); err != nil {
					return
				}
			case strings.HasPrefix(command, "OVER "):
				stats.overs.Add(1)
				n := overCount.Add(1)
				current := stats.inflight.Add(1)
				for {
					peak := stats.maxSeen.Load()
					if current <= peak || stats.maxSeen.CompareAndSwap(peak, current) {
						break
					}
				}
				if overDelay > 0 {
					time.Sleep(overDelay)
				}
				stats.inflight.Add(-1)
				response := "423 empty\r\n"
				var rangeFirst, rangeLast int64
				if span, ok := strings.CutPrefix(command, "OVER "); ok {
					if firstText, lastText, ok := strings.Cut(span, "-"); ok {
						rangeFirst, _ = strconv.ParseInt(firstText, 10, 64)
						rangeLast, _ = strconv.ParseInt(lastText, 10, 64)
					}
				}
				if fail(n, rangeFirst, rangeLast) {
					response = "503 service unavailable\r\n"
				}
				if _, err := io.WriteString(conn, response); err != nil {
					return
				}
			default:
				if _, err := io.WriteString(conn, "500 unsupported\r\n"); err != nil {
					return
				}
			}
		}
	}
	serve.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			serve.Go(func() { serveConnection(conn) })
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		serve.Wait()
	})
	return nntp.New(config.Provider{
		Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		Username: "fixture", Password: "fixture", Connections: connections,
	}), stats
}

// progressRecorder collects Progress snapshots from concurrent workers.
type progressRecorder struct {
	mu         sync.Mutex
	updates    []Progress
	maxWorkers int
	maxActive  int
}

func (r *progressRecorder) update(progress Progress) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates = append(r.updates, progress)
	if progress.Workers > r.maxWorkers {
		r.maxWorkers = progress.Workers
	}
	if len(progress.ActiveRanges) > r.maxActive {
		r.maxActive = len(progress.ActiveRanges)
	}
}

func (r *progressRecorder) workers() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	var values []int
	for _, progress := range r.updates {
		if progress.Workers > 0 {
			values = append(values, progress.Workers)
		}
	}
	return values
}

func archiveFixtureRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeArchiveFixture(t, root, ".nzb-scout-header-archive", "nzb-scout-header-archive-v1")
	return root
}

func chunkFileCount(t *testing.T, root, group string) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, group, "fixture"))
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestArchiveRunFetchesChunksConcurrentlyWithFixedWorkers(t *testing.T) {
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	provider, stats := startPoolProvider(t, 4, group, 1, 50000, 40*time.Millisecond, 0, 0)
	index, err := OpenRangeIndex(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	recorder := &progressRecorder{}
	err = Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 50000, Workers: 4, index: index}, provider, recorder.update)
	if err != nil {
		t.Fatal(err)
	}
	if got := chunkFileCount(t, root, group); got != 5 {
		t.Fatalf("expected 5 published chunks, got %d", got)
	}
	if stats.maxSeen.Load() < 2 {
		t.Fatalf("expected overlapping NNTP sessions, peak in-flight OVER = %d", stats.maxSeen.Load())
	}
	if recorder.maxWorkers < 2 || recorder.maxActive < 2 {
		t.Fatalf("run never reported concurrent fetches: workers=%d active=%d", recorder.maxWorkers, recorder.maxActive)
	}
	saved, err := index.SavedRanges(t.Context(), "fixture", group, bounds{First: 1, Last: 50000})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 5 {
		t.Fatalf("expected 5 indexed ranges, got %d", len(saved))
	}
	final := recorder.updates[len(recorder.updates)-1]
	if len(final.ActiveRanges) != 0 || final.Workers != 0 {
		t.Fatalf("final progress kept fetch state: %+v", final)
	}
}

func TestArchiveRetryFetchesFailedChunksInParallel(t *testing.T) {
	const providerName, group = "fixture", "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	index, _ := openTestRangeIndex(t)
	if err := index.MarkFailed(t.Context(), providerName, group, bounds{First: 1, Last: 40000}, errors.New("NNTP unavailable")); err != nil {
		t.Fatal(err)
	}

	provider, stats := startPoolProvider(t, 4, group, 1, 40000, 40*time.Millisecond, 0, 0)
	options := RunOptions{RetryFailed: true, Workers: 4, index: index}
	var progress Progress
	if err := Run(t.Context(), root, providerName, group, options, provider, func(p Progress) { progress = p }); err != nil {
		t.Fatal(err)
	}
	if stats.maxSeen.Load() < 2 || progress.ScannedPositions != 40000 || chunkFileCount(t, root, group) != 4 {
		t.Fatalf("retry did not save all chunks in parallel, peak OVER = %d, progress = %+v", stats.maxSeen.Load(), progress)
	}
	failed, err := index.ListFailed(t.Context(), providerName, group)
	if err != nil || len(failed) != 0 {
		t.Fatalf("successful retry left failed marks: %+v (%v)", failed, err)
	}
}

func TestArchiveRunAutoRampsAndBacksOff(t *testing.T) {
	shrinkChunkRetry(t)
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	// Twelve chunks; transient 503s start after enough successes to ramp.
	provider, _ := startPoolProvider(t, 8, group, 1, 120000, time.Millisecond, 20, 12)
	recorder := &progressRecorder{}
	err := Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 120000}, provider, recorder.update)
	if err != nil {
		t.Fatal(err)
	}
	if got := chunkFileCount(t, root, group); got != 12 {
		t.Fatalf("expected 12 published chunks, got %d", got)
	}
	if recorder.maxWorkers < 2 {
		t.Fatalf("Auto mode never added a worker: %+v", recorder.workers())
	}
	workers := recorder.workers()
	decreased := false
	for i := 1; i < len(workers); i++ {
		if workers[i-1] >= 2 && workers[i] < workers[i-1] {
			decreased = true
		}
	}
	if !decreased {
		t.Fatalf("Auto mode never backed off after transient failures: %v", workers)
	}
	final := recorder.updates[len(recorder.updates)-1]
	if len(final.ActiveRanges) != 0 || final.Workers != 0 {
		t.Fatalf("final progress kept fetch state: %+v", final)
	}
}

func TestArchiveRunLiveSpeedGrowsPool(t *testing.T) {
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	provider, _ := startPoolProvider(t, 8, group, 1, 50000, 60*time.Millisecond, 0, 0)
	speed := newFetchSpeed(1)
	recorder := &progressRecorder{}
	var grew atomic.Bool
	err := Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 50000, Workers: 1, speed: speed}, provider, func(progress Progress) {
			recorder.update(progress)
			if !grew.Load() && progress.ScannedPositions > 0 {
				grew.Store(true)
				speed.Set(4, false)
			}
		})
	if err != nil {
		t.Fatal(err)
	}
	if got := chunkFileCount(t, root, group); got != 5 {
		t.Fatalf("expected 5 published chunks, got %d", got)
	}
	if recorder.maxWorkers < 3 {
		t.Fatalf("live speed increase never added workers: %+v", recorder.workers())
	}
	var sawSpeed bool
	for _, progress := range recorder.updates {
		if progress.Speed == "4" {
			sawSpeed = true
		}
	}
	if !sawSpeed {
		t.Fatalf("status never reported the requested speed: %+v", recorder.updates[len(recorder.updates)-1])
	}
}

func TestArchiveRunLiveSpeedShrinksAndDrains(t *testing.T) {
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	provider, stats := startPoolProvider(t, 8, group, 1, 50000, 80*time.Millisecond, 0, 0)
	speed := newFetchSpeed(4)
	recorder := &progressRecorder{}
	var shrank atomic.Bool
	err := Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 50000, Workers: 4, speed: speed}, provider, func(progress Progress) {
			recorder.update(progress)
			if !shrank.Load() && progress.Workers >= 3 && len(progress.ActiveRanges) >= 2 {
				shrank.Store(true)
				speed.Set(1, false)
			}
		})
	if err != nil {
		t.Fatal(err)
	}
	if got := chunkFileCount(t, root, group); got != 5 {
		t.Fatalf("expected 5 published chunks after drain, got %d", got)
	}
	workers := recorder.workers()
	peak, settled := 0, false
	for _, count := range workers {
		peak = max(peak, count)
		if count == 1 {
			settled = true
		}
	}
	if peak < 3 || !settled {
		t.Fatalf("pool did not grow then drain to one worker: %v", workers)
	}
	// Draining keeps in-flight chunks alive, so overlap may exceed the new
	// target briefly but must never exceed the old one.
	if peak := stats.maxSeen.Load(); peak > 4 {
		t.Fatalf("drain spawned extra sessions: peak %d", peak)
	}
}

func TestArchiveRunLiveSpeedSwitchesToAuto(t *testing.T) {
	shrinkChunkRetry(t)
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	provider, _ := startPoolProvider(t, 8, group, 1, 80000, time.Millisecond, 8, 4)
	speed := newFetchSpeed(1)
	recorder := &progressRecorder{}
	var switched atomic.Bool
	err := Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 80000, Workers: 1, speed: speed}, provider, func(progress Progress) {
			recorder.update(progress)
			if !switched.Load() && progress.ScannedPositions > 0 {
				switched.Store(true)
				speed.Set(0, true)
			}
		})
	if err != nil {
		t.Fatal(err)
	}
	if got := chunkFileCount(t, root, group); got != 8 {
		t.Fatalf("expected 8 published chunks, got %d", got)
	}
	var sawAuto bool
	for _, progress := range recorder.updates {
		if progress.Speed == "auto" {
			sawAuto = true
		}
	}
	if !sawAuto {
		t.Fatalf("status never reported Auto after the live switch")
	}
}

func TestProgressEventFeedStaysBounded(t *testing.T) {
	var progress Progress
	for i := 0; i < archiveEventLimit+30; i++ {
		progress.recordEvent(ArchiveEvent{Kind: eventCompleted, First: fmt.Sprint(i + 1), Last: fmt.Sprint(i + 1)})
	}
	if len(progress.Events) != archiveEventLimit {
		t.Fatalf("event feed kept %d entries, want %d", len(progress.Events), archiveEventLimit)
	}
	// The oldest 30 events rolled off; the feed keeps the newest entries in
	// order with non-decreasing timestamps.
	if progress.Events[0].First != "31" || progress.Events[len(progress.Events)-1].First != fmt.Sprint(archiveEventLimit+30) {
		t.Fatalf("event feed bounds = %s..%s", progress.Events[0].First, progress.Events[len(progress.Events)-1].First)
	}
	for i := 1; i < len(progress.Events); i++ {
		if progress.Events[i].At.Before(progress.Events[i-1].At) {
			t.Fatalf("event feed out of order at %d", i)
		}
	}
}

func TestArchiveRunReportsChunkLifecycle(t *testing.T) {
	shrinkChunkRetry(t)
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	// Two chunks; the first OVER fails once so its batch retries in place.
	provider, _ := startPoolProvider(t, 2, group, 1, 20000, time.Millisecond, 0, 1)
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	recorder := &progressRecorder{}
	err := Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 20000, Workers: 1, logger: logger}, provider, recorder.update)
	if err != nil {
		t.Fatal(err)
	}

	var sawDeferredRetry, sawFirstTry bool
	phases := map[string]bool{}
	for _, progress := range recorder.updates {
		if progress.Phase != "" {
			phases[progress.Phase] = true
		}
		for _, active := range progress.ActiveRanges {
			if active.First != "10001" || active.Last != "20000" {
				continue
			}
			if active.Attempt == 1 && active.LastError == "" && active.ElapsedMs >= 0 {
				sawFirstTry = true
			}
			if active.Attempt > 1 && active.LastError != "" {
				sawDeferredRetry = true
			}
		}
	}
	if !sawFirstTry || !sawDeferredRetry {
		t.Fatalf("active range never reported attempt lifecycle: first=%v deferred=%v", sawFirstTry, sawDeferredRetry)
	}
	// Two chunks on one worker pass through fetching into the finishing tail.
	if !phases["fetching"] || !phases["finishing"] {
		t.Fatalf("run never reported fetching/finishing phases: %v", phases)
	}

	final := recorder.updates[len(recorder.updates)-1]
	kinds := make([]string, 0, len(final.Events))
	for _, event := range final.Events {
		kinds = append(kinds, event.Kind)
		if event.At.IsZero() {
			t.Fatalf("event missing timestamp: %+v", event)
		}
	}
	// The first batch's transient failure parks it in the deferred queue
	// while the worker completes the second batch, then it is retried.
	want := []string{eventStarted, eventDeferred, eventStarted, eventCompleted, eventStarted, eventCompleted}
	if fmt.Sprint(kinds) != fmt.Sprint(want) {
		t.Fatalf("event kinds = %v, want %v", kinds, want)
	}
	deferredEvent := final.Events[1]
	if deferredEvent.Attempt != 2 || deferredEvent.Error == "" || deferredEvent.BackoffMs <= 0 || deferredEvent.First != "10001" || deferredEvent.Last != "20000" {
		t.Fatalf("deferred event = %+v", deferredEvent)
	}
	completed := final.Events[3]
	if completed.Headers != 0 || completed.Bytes <= 0 || completed.DurationMs < 0 {
		t.Fatalf("completed event = %+v", completed)
	}
	// Positions serialize as strings so they survive JavaScript clients.
	encoded, err := json.Marshal(deferredEvent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"first":"10001"`) || !strings.Contains(string(encoded), `"last":"20000"`) {
		t.Fatalf("event positions did not serialize as strings: %s", encoded)
	}

	// Structured logs fire once per deferred batch and once per saved batch.
	var deferredLogs, saved int
	for _, line := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatal(err)
		}
		switch entry["msg"] {
		case "Header archive chunk deferred":
			deferredLogs++
			if entry["attempts"] == nil || entry["error"] == "" || entry["retryInMs"] == nil {
				t.Fatalf("deferred log missing fields: %v", entry)
			}
		case "Header archive chunk saved":
			saved++
			if entry["headers"] == nil || entry["bytes"] == nil || entry["durationMs"] == nil {
				t.Fatalf("saved log missing fields: %v", entry)
			}
		}
	}
	if deferredLogs != 1 || saved != 2 {
		t.Fatalf("log lines: %d deferred, %d saved; want 1 and 2", deferredLogs, saved)
	}
}

func TestArchiveRunCancelStopsAllWorkers(t *testing.T) {
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	provider, _ := startPoolProvider(t, 3, group, 1, 50000, 60*time.Millisecond, 0, 0)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	recorder := &progressRecorder{}
	err := Run(ctx, root, "fixture", group,
		RunOptions{Positions: 50000, Workers: 3}, provider, func(progress Progress) {
			recorder.update(progress)
			if progress.ScannedPositions > 0 {
				cancel()
			}
		})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	final := recorder.updates[len(recorder.updates)-1]
	if len(final.ActiveRanges) != 0 || final.Workers != 0 {
		t.Fatalf("cancelled run kept fetch state: %+v", final)
	}
}

func TestArchiveRunReportsWorkerStates(t *testing.T) {
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	provider, _ := startPoolProvider(t, 4, group, 1, 50000, 40*time.Millisecond, 0, 0)
	recorder := &progressRecorder{}
	err := Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 50000, Workers: 2}, provider, recorder.update)
	if err != nil {
		t.Fatal(err)
	}

	validStages := map[string]bool{
		workerWaiting: true, workerConnecting: true, workerFetching: true,
		workerWriting: true, workerRetiring: true,
	}
	sawFetching := false
	maxStates := 0
	for _, progress := range recorder.updates {
		if len(progress.WorkerStates) > maxStates {
			maxStates = len(progress.WorkerStates)
		}
		if len(progress.WorkerStates) > MaxFetchWorkers {
			t.Fatalf("workerStates exceeded the worker ceiling: %d", len(progress.WorkerStates))
		}
		ids := map[string]bool{}
		previous := ""
		for _, state := range progress.WorkerStates {
			if !validStages[state.Stage] {
				t.Fatalf("worker %s reported unknown stage %q", state.ID, state.Stage)
			}
			if state.ID <= previous {
				t.Fatalf("workerStates not sorted by id: %q after %q", state.ID, previous)
			}
			previous = state.ID
			if ids[state.ID] {
				t.Fatalf("duplicate worker id %q", state.ID)
			}
			ids[state.ID] = true
			if state.Stage == workerFetching || state.Stage == workerWriting {
				sawFetching = true
			}
			if state.First != "" || state.Last != "" {
				if _, err := strconv.ParseInt(state.First, 10, 64); err != nil {
					t.Fatalf("worker %s first position %q: %v", state.ID, state.First, err)
				}
				if _, err := strconv.ParseInt(state.Last, 10, 64); err != nil {
					t.Fatalf("worker %s last position %q: %v", state.ID, state.Last, err)
				}
			}
		}
		// Every in-flight chunk names a worker that workerStates reports.
		for _, active := range progress.ActiveRanges {
			if active.Worker == "" || !ids[active.Worker] {
				t.Fatalf("active range %s-%s names unknown worker %q (states %v)",
					active.First, active.Last, active.Worker, progress.WorkerStates)
			}
		}
	}
	if maxStates != 2 {
		t.Fatalf("expected both workers reported, peak states = %d", maxStates)
	}
	if !sawFetching {
		t.Fatal("no worker ever reported fetching, writing, or retrying")
	}
	final := recorder.updates[len(recorder.updates)-1]
	if len(final.WorkerStates) != 0 {
		t.Fatalf("final progress kept worker states: %+v", final.WorkerStates)
	}
}

func TestArchiveRunParksTransientFailureInDeferredQueue(t *testing.T) {
	shrinkChunkRetry(t)
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	// Two chunks on one worker; the first OVER fails once so its batch is
	// parked in the deferred queue while the worker fetches the next batch.
	provider, _ := startPoolProvider(t, 2, group, 1, 20000, time.Millisecond, 0, 1)
	recorder := &progressRecorder{}
	err := Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 20000, Workers: 1}, provider, recorder.update)
	if err != nil {
		t.Fatal(err)
	}
	if got := chunkFileCount(t, root, group); got != 2 {
		t.Fatalf("expected both chunks published, got %d", got)
	}

	var sawDeferred bool
	for _, progress := range recorder.updates {
		if progress.DeferredCount > 0 {
			sawDeferred = true
			if progress.DeferredCount != 1 || progress.DeferredPositions != 10000 {
				t.Fatalf("deferred status = %d batches / %d positions, want 1 / 10000",
					progress.DeferredCount, progress.DeferredPositions)
			}
		}
	}
	if !sawDeferred {
		t.Fatal("no snapshot reported the parked batch")
	}
	var sawDeferredEvent bool
	for _, progress := range recorder.updates {
		for _, event := range progress.Events {
			if event.Kind == eventDeferred {
				sawDeferredEvent = true
			}
		}
	}
	if !sawDeferredEvent {
		t.Fatal("no deferred event was recorded")
	}
	final := recorder.updates[len(recorder.updates)-1]
	if final.DeferredCount != 0 || final.DeferredPositions != 0 || len(final.ActiveRanges) != 0 || final.Workers != 0 {
		t.Fatalf("final progress kept deferred state: %+v", final)
	}
}

func TestArchiveRunDefersWithoutBlockingOtherWorkers(t *testing.T) {
	shrinkChunkRetry(t)
	disableSubdivide(t)
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	// Four chunks on two workers; the newest batch's OVER always fails so it
	// keeps cycling through the deferred queue while the other batches save.
	provider, _ := startPoolProviderFail(t, 4, group, 1, 40000, time.Millisecond,
		func(_ int64, first, last int64) bool { return first == 30001 && last == 40000 })
	index, err := OpenRangeIndex(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	recorder := &progressRecorder{}
	err = Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 40000, Workers: 2, index: index}, provider, recorder.update)
	if err != nil {
		t.Fatal(err)
	}
	// The dead batch exhausts its budget and is marked failed; the run still
	// saves the three healthy batches.
	if got := chunkFileCount(t, root, group); got != 3 {
		t.Fatalf("expected 3 published chunks, got %d", got)
	}
	failed, err := index.ListFailed(t.Context(), "fixture", group)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 1 || failed[0].First != 30001 || failed[0].Last != 40000 {
		t.Fatalf("expected one failed range for 30001-40000, got %+v", failed)
	}
	var sawDeferred bool
	for _, progress := range recorder.updates {
		if progress.DeferredCount > 0 {
			sawDeferred = true
		}
	}
	if !sawDeferred {
		t.Fatal("the dead batch never entered the deferred queue")
	}
	final := recorder.updates[len(recorder.updates)-1]
	if final.ScannedPositions != 30000 || final.DeferredCount != 0 {
		t.Fatalf("run did not continue past the dead batch: %+v", final)
	}
}

// disableSubdivide turns off adaptive subdivision for tests that exercise
// whole-batch failure marks.
func disableSubdivide(t *testing.T) {
	t.Helper()
	limit := subdivisionSplitLimit
	subdivisionSplitLimit = 0
	t.Cleanup(func() { subdivisionSplitLimit = limit })
}

func TestArchiveRunSubdividesExhaustedBatchAndSavesNeighbors(t *testing.T) {
	shrinkChunkRetry(t)
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	// Article 150 answers 503 inside any overview range covering it, so every
	// ancestor batch exhausts its retry budget until subdivision isolates the
	// single dead position while the live neighbors save.
	provider, _ := startPoolProviderFail(t, 2, group, 1, 300, time.Millisecond,
		func(_ int64, first, last int64) bool { return first <= 150 && last >= 150 })
	index, err := OpenRangeIndex(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	recorder := &progressRecorder{}
	err = Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 300, Workers: 1, index: index}, provider, recorder.update)
	if err != nil {
		t.Fatal(err)
	}
	failed, err := index.ListFailed(t.Context(), "fixture", group)
	if err != nil {
		t.Fatal(err)
	}
	// The dead article marks failed at single-position precision; every
	// other position saved through some subdivided half.
	if len(failed) != 1 || failed[0].First != 150 || failed[0].Last != 150 {
		t.Fatalf("expected one failed mark at position 150, got %+v", failed)
	}
	final := recorder.updates[len(recorder.updates)-1]
	if final.ScannedPositions != 299 || final.FailedPositions != 1 || final.SkippedFailedPositions != 0 || final.ProcessedPositions() != final.TargetPositions {
		t.Fatalf("subdivision did not salvage the live neighbors: %+v", final)
	}
	// The run split the exhausted batch and the halves flowed through the
	// ordinary started/completed lifecycle.
	var sawSubdivided bool
	for _, progress := range recorder.updates {
		for _, event := range progress.Events {
			if event.Kind != eventSubdivided {
				continue
			}
			sawSubdivided = true
			if len(event.Halves) != 2 || event.First == "" || event.Last == "" {
				t.Fatalf("subdivided event missing parent bounds or halves: %+v", event)
			}
			firstHalf, secondHalf := event.Halves[0], event.Halves[1]
			if firstHalf.First != event.First {
				t.Fatalf("subdivided halves do not start at the parent: %+v", event)
			}
			if secondHalf.Last != event.Last {
				t.Fatalf("subdivided halves do not end at the parent: %+v", event)
			}
		}
	}
	if !sawSubdivided {
		t.Fatal("no subdivided event was recorded")
	}
	if got := chunkFileCount(t, root, group); got < 2 {
		t.Fatalf("expected subdivided halves to publish separate chunks, got %d", got)
	}
}

func TestArchiveRunSubdividesDeadRangeToFineMarks(t *testing.T) {
	shrinkChunkRetry(t)
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	// Positions 100-102 are dead: any overview range intersecting them fails,
	// so subdivision marks each dead article separately. Three consecutive
	// leaf exhaustions stay under the outage guard.
	provider, _ := startPoolProviderFail(t, 2, group, 1, 300, time.Millisecond,
		func(_ int64, first, last int64) bool { return first <= 102 && last >= 100 })
	index, err := OpenRangeIndex(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	recorder := &progressRecorder{}
	err = Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 300, Workers: 1, index: index}, provider, recorder.update)
	if err != nil {
		t.Fatal(err)
	}
	failed, err := index.ListFailed(t.Context(), "fixture", group)
	if err != nil {
		t.Fatal(err)
	}
	want := []bounds{{100, 100}, {101, 101}, {102, 102}}
	if len(failed) != len(want) {
		t.Fatalf("expected %d fine-grained failed marks, got %+v", len(want), failed)
	}
	for i, batch := range want {
		if failed[i].First != batch.First || failed[i].Last != batch.Last {
			t.Fatalf("failed mark %d = %d-%d, want %d-%d", i, failed[i].First, failed[i].Last, batch.First, batch.Last)
		}
	}
	final := recorder.updates[len(recorder.updates)-1]
	if final.ScannedPositions != 297 {
		t.Fatalf("dead range did not mark at article precision: %+v", final)
	}
}

func TestArchiveRunSubdivideBoundMarksFailedAtCurrentSize(t *testing.T) {
	shrinkChunkRetry(t)
	limit := subdivisionSplitLimit
	subdivisionSplitLimit = 2
	t.Cleanup(func() { subdivisionSplitLimit = limit })
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	// Every overview fails, but the split budget stops subdivision after two
	// splits; exhausted batches then mark failed at their current size.
	provider, _ := startPoolProviderFail(t, 2, group, 1, 8, time.Millisecond,
		func(_ int64, _, _ int64) bool { return true })
	index, err := OpenRangeIndex(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	archive, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	if err := archive.MkdirAll(archiveDatasetPath("fixture", group), 0o700); err != nil {
		t.Fatal(err)
	}
	dataset, err := archive.OpenRoot(archiveDatasetPath("fixture", group))
	if err != nil {
		t.Fatal(err)
	}
	defer dataset.Close()
	recorder := &progressRecorder{}
	err = runFetchPool(t.Context(), dataset, provider, "fixture", group,
		[]bounds{{First: 1, Last: 8}}, RunOptions{Workers: 1, index: index},
		&Progress{TargetPositions: 8}, recorder.update, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	failed, err := index.ListFailed(t.Context(), "fixture", group)
	if err != nil {
		t.Fatal(err)
	}
	// The subdivided events roll off the bounded feed during the long retry
	// cycles, so collect the distinct parents across every emitted snapshot.
	subdivided := map[string]bool{}
	for _, snapshot := range recorder.updates {
		for _, event := range snapshot.Events {
			if event.Kind == eventSubdivided {
				subdivided[event.First+"-"+event.Last] = true
			}
		}
	}
	// Either half can exhaust its deferred retry budget first and consume
	// the remaining split. The final marks must cover the resulting leaves.
	if len(subdivided) != 2 || !subdivided["1-8"] || (!subdivided["1-4"] && !subdivided["5-8"]) {
		t.Fatalf("subdivided parents = %v, want splits of 1-8 and exactly one half", subdivided)
	}
	want := []bounds{{1, 2}, {3, 4}, {5, 8}}
	if subdivided["5-8"] {
		want = []bounds{{1, 4}, {5, 6}, {7, 8}}
	}
	if len(failed) != len(want) {
		t.Fatalf("expected %d failed marks, got %+v", len(want), failed)
	}
	for i, batch := range want {
		if failed[i].First != batch.First || failed[i].Last != batch.Last {
			t.Fatalf("failed mark %d = %d-%d, want %d-%d", i, failed[i].First, failed[i].Last, batch.First, batch.Last)
		}
		if failed[i].Last-failed[i].First+1 <= subdivisionFloor {
			t.Fatalf("failed mark %d reached the subdivision floor despite the bound", i)
		}
	}
}

func TestArchiveRunAbortsOnConsecutiveExhaustedBatches(t *testing.T) {
	shrinkChunkRetry(t)
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	// Five batches, all answering 503: after deferredAbortConsecutive batches
	// exhaust their budgets the run treats it as a provider outage.
	provider, _ := startPoolProviderFail(t, 2, group, 1, 50000, time.Millisecond,
		func(_ int64, _, _ int64) bool { return true })
	index, err := OpenRangeIndex(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	err = Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 50000, Workers: 1, index: index}, provider, nil)
	if err == nil || !strings.Contains(err.Error(), "provider appears unavailable") {
		t.Fatalf("expected the outage guard to abort the run, got %v", err)
	}
	// Only the batches that exhausted before the guard tripped are marked;
	// the poisoned tail is left unmarked so a sick provider cannot poison
	// the index.
	failed, err := index.ListFailed(t.Context(), "fixture", group)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != deferredAbortConsecutive {
		t.Fatalf("expected %d failed marks before the guard tripped, got %+v", deferredAbortConsecutive, failed)
	}
}

func TestArchiveRunSessionFailureStillAborts(t *testing.T) {
	shrinkChunkRetry(t)
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	// The first session serves the group bounds and fails one batch's OVER so
	// it defers; every later session is accepted and closed immediately, so
	// opening a replacement session keeps failing transiently until the
	// session retry budget aborts the run.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var serve sync.WaitGroup
	serve.Go(func() {
		first := true
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			if !first {
				_ = conn.Close()
				continue
			}
			first = false
			serve.Go(func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
				if _, err := io.WriteString(conn, "200 fixture\r\n"); err != nil {
					return
				}
				reader := bufio.NewReader(conn)
				for _, command := range []string{"AUTHINFO USER fixture", "AUTHINFO PASS fixture", "GROUP " + group} {
					line, err := reader.ReadString('\n')
					if err != nil || strings.TrimSpace(line) != command {
						return
					}
					response := "281 authenticated\r\n"
					if command == "AUTHINFO USER fixture" {
						response = "381 password required\r\n"
					} else if strings.HasPrefix(command, "GROUP ") {
						response = "211 20000 1 20000 " + group + "\r\n"
					}
					if _, err := io.WriteString(conn, response); err != nil {
						return
					}
				}
				// One probe OVER then the batch OVER, both failing transiently
				// so the batch parks and its session is dropped.
				for _, response := range []string{"423 empty\r\n", "503 service unavailable\r\n"} {
					if _, err := reader.ReadString('\n'); err != nil {
						return
					}
					if _, err := io.WriteString(conn, response); err != nil {
						return
					}
				}
				// Keep the connection open until the client closes it.
				_, _ = reader.ReadString('\n')
			})
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		serve.Wait()
	})
	provider := nntp.New(config.Provider{
		Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		Username: "fixture", Password: "fixture", Connections: 2,
	})
	err = Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 20000, Workers: 1}, provider, nil)
	if err == nil || !strings.Contains(err.Error(), "opening an archive session") {
		t.Fatalf("expected session-open exhaustion to abort the run, got %v", err)
	}
}

func TestArchiveRunReportsRetiringWorkers(t *testing.T) {
	const group = "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	provider, _ := startPoolProvider(t, 8, group, 1, 50000, 80*time.Millisecond, 0, 0)
	speed := newFetchSpeed(4)
	recorder := &progressRecorder{}
	var shrank atomic.Bool
	err := Run(t.Context(), root, "fixture", group,
		RunOptions{Positions: 50000, Workers: 4, speed: speed}, provider, func(progress Progress) {
			recorder.update(progress)
			if !shrank.Load() && progress.Workers >= 3 && len(progress.ActiveRanges) >= 2 {
				shrank.Store(true)
				speed.Set(1, false)
			}
		})
	if err != nil {
		t.Fatal(err)
	}

	sawRetiring := false
	for _, progress := range recorder.updates {
		for _, state := range progress.WorkerStates {
			if state.Stage == workerRetiring {
				sawRetiring = true
			}
		}
	}
	if !sawRetiring {
		t.Fatal("live speed decrease never reported a retiring worker")
	}
	final := recorder.updates[len(recorder.updates)-1]
	if len(final.WorkerStates) != 0 {
		t.Fatalf("final progress kept worker states: %+v", final.WorkerStates)
	}
}
