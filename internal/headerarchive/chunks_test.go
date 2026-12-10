package headerarchive

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/nntp"
)

func TestArchiveContinuesAcrossFailedBatchesAndMovingTail(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".nzb-scout-header-archive"), []byte("nzb-scout-header-archive-v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	provider := testProvider(t, []exchange{
		{"GROUP alt.binaries.fixture", "211 15000 1 15000 alt.binaries.fixture\r\n"},
		{"OVER 5001-5001", "423 empty\r\n"},
		{"OVER 5001-15000", "224 overview\r\n9876\tFixture\tPoster\tMon, 7 Dec 2026 18:00:00 +0000\t<one@example.test>\t\t200\r\n.\r\n"},
		{"OVER 1-5000", "412 request failed\r\n"},
	}, []exchange{
		{"GROUP alt.binaries.fixture", "211 15003 1 15003 alt.binaries.fixture\r\n"},
		{"OVER 15001-15003", "423 empty\r\n"},
		{"OVER 1-5000", "423 empty\r\n"},
	}, []exchange{
		{"GROUP alt.binaries.fixture", "211 15003 1 15003 alt.binaries.fixture\r\n"},
	})
	var measured Progress
	update := func(progress Progress) { measured = progress }
	run := func() error {
		return Run(t.Context(), root, "fixture", "alt.binaries.fixture", RunOptions{Positions: 15_003}, provider, update)
	}
	if err := run(); err == nil {
		t.Fatal("an incomplete range was reported as complete")
	}
	if measured.TargetPositions != 15000 || measured.ScannedPositions != 10000 || measured.FetchedHeaders != 1 || measured.StoredBytes <= 0 {
		t.Fatalf("incorrect partial progress: %+v", measured)
	}
	groupDir := filepath.Join(root, "alt.binaries.fixture", "fixture")
	files, err := os.ReadDir(groupDir)
	if err != nil || len(files) != 1 || files[0].Name() != "5001-15000.jsonl.gz" {
		t.Fatalf("published files = %v (%v)", files, err)
	}
	firstChunk := filepath.Join(groupDir, files[0].Name())
	original, err := os.ReadFile(firstChunk)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(original))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var metadata chunkHeader
	var article nntp.Overview
	decoder := json.NewDecoder(reader)
	if err := decoder.Decode(&metadata); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&article); err != nil {
		t.Fatal(err)
	}
	if metadata.Provider != "fixture" || metadata.Group != "alt.binaries.fixture" ||
		metadata.Version != 1 || metadata.First != 5001 || metadata.Last != 15000 ||
		article.Number != 9876 || article.MessageID != "one@example.test" ||
		article.Subject != "Fixture" || article.From != "Poster" || article.Bytes != 200 || article.Date.IsZero() {
		t.Fatalf("stored metadata or overview had incorrect fields: %+v %+v", metadata, article)
	}

	if err := run(); err != nil {
		t.Fatal(err)
	}
	if measured.TargetPositions != 15003 || measured.ScannedPositions != 5003 ||
		measured.ReusedPositions != 10000 || measured.FetchedHeaders != 0 || measured.StoredBytes <= 0 ||
		len(measured.ActiveRanges) != 0 {
		t.Fatalf("incorrect resumed progress: %+v", measured)
	}
	retained, err := os.ReadFile(firstChunk)
	if err != nil || string(retained) != string(original) {
		t.Fatalf("resuming changed the existing chunk (%v)", err)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if measured.TargetPositions != 15003 || measured.ScannedPositions != 0 ||
		measured.ReusedPositions != 15003 || measured.FetchedHeaders != 0 || measured.StoredBytes != 0 ||
		len(measured.ActiveRanges) != 0 {
		t.Fatalf("empty ranges should also be reusable: %+v", measured)
	}
}

func TestArchiveReportsActiveRangePerChunkAndClearsWhenDone(t *testing.T) {
	const group = "alt.binaries.fixture"
	root := t.TempDir()
	writeArchiveFixture(t, root, ".nzb-scout-header-archive", "nzb-scout-header-archive-v1")
	provider := testProvider(t, []exchange{
		{"GROUP " + group, "211 25000 1 25000 " + group + "\r\n"},
		{"OVER 15001-15001", "423 empty\r\n"},
		{"OVER 15001-25000", "423 empty\r\n"},
		{"OVER 5001-15000", "423 empty\r\n"},
		{"OVER 1-5000", "423 empty\r\n"},
	})
	var updates []Progress
	err := Run(t.Context(), root, "fixture", group, RunOptions{Positions: 25000}, provider, func(progress Progress) {
		updates = append(updates, progress)
	})
	if err != nil {
		t.Fatal(err)
	}
	// Bounded runs fetch newest first in batches of at most BatchPositions.
	want := []bounds{{15001, 25000}, {5001, 15000}, {1, 5000}}
	var seen []bounds
	for _, progress := range updates {
		for _, active := range progress.ActiveRanges {
			first, _ := strconv.ParseInt(active.First, 10, 64)
			last, _ := strconv.ParseInt(active.Last, 10, 64)
			batch := bounds{first, last}
			if len(seen) > 0 && seen[len(seen)-1] == batch {
				continue
			}
			seen = append(seen, batch)
		}
	}
	if len(seen) != len(want) {
		t.Fatalf("active range sequence = %+v, want %+v", seen, want)
	}
	for index, batch := range want {
		if seen[index] != batch {
			t.Fatalf("active range %d = %+v, want %+v (all: %+v)", index, seen[index], batch, seen)
		}
	}
	final := updates[len(updates)-1]
	if final.ScannedPositions != 25000 || len(final.ActiveRanges) != 0 || final.Workers != 0 {
		t.Fatalf("final progress kept an active range: %+v", final)
	}
}

func TestArchiveClearsActiveRangeOnCancel(t *testing.T) {
	const group = "alt.binaries.fixture"
	root := t.TempDir()
	writeArchiveFixture(t, root, ".nzb-scout-header-archive", "nzb-scout-header-archive-v1")
	provider := testProvider(t, []exchange{
		{"GROUP " + group, "211 25000 1 25000 " + group + "\r\n"},
		{"OVER 15001-15001", "423 empty\r\n"},
		{"OVER 15001-25000", "423 empty\r\n"},
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var updates []Progress
	err := Run(ctx, root, "fixture", group, RunOptions{Positions: 25000}, provider, func(progress Progress) {
		updates = append(updates, progress)
		if progress.ScannedPositions == 10000 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation after the first completed batch, got %v", err)
	}
	var sawActive bool
	for _, progress := range updates {
		for _, active := range progress.ActiveRanges {
			if active.First == "15001" && active.Last == "25000" {
				sawActive = true
			}
		}
	}
	if !sawActive {
		t.Fatalf("run never reported its in-flight range: %+v", updates)
	}
	final := updates[len(updates)-1]
	if len(final.ActiveRanges) != 0 {
		t.Fatalf("cancelled run kept its active range: %+v", final)
	}
}

func TestArchiveOlderResumesFromSavedBatchesAndFillsGap(t *testing.T) {
	const group = "alt.binaries.fixture"
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".nzb-scout-header-archive"), []byte("nzb-scout-header-archive-v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	groupBounds := exchange{"GROUP " + group, "211 40000 10001 50000 " + group + "\r\n"}
	provider := testProvider(t, []exchange{
		groupBounds,
		{"OVER 40001-40001", "423 empty\r\n"},
		{"OVER 40001-50000", "423 empty\r\n"},
	}, []exchange{
		groupBounds,
		{"OVER 30001-40000", "423 empty\r\n"},
	}, []exchange{
		{"GROUP " + group, "211 40010 10001 50010 " + group + "\r\n"},
		{"OVER 20001-30000", "423 empty\r\n"},
		{"OVER 10001-15000", "423 empty\r\n"},
	}, []exchange{groupBounds})
	if err := Run(t.Context(), root, "fixture", group, RunOptions{Positions: 10000}, provider, nil); err != nil {
		t.Fatal(err)
	}
	dataset, err := os.OpenRoot(filepath.Join(root, group, "fixture"))
	if err != nil {
		t.Fatal(err)
	}
	defer dataset.Close()
	header := chunkHeader{Version: 1, Provider: "fixture", Group: group, bounds: bounds{15001, 20000}}
	if _, _, err := publishChunk(t.Context(), dataset, header, func(int64, int64, func(nntp.Overview) error) error { return nil }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = Run(ctx, root, "fixture", group, RunOptions{Positions: 20000, Older: true}, provider, func(progress Progress) {
		if progress.ScannedPositions == 10000 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation after the first completed batch, got %v", err)
	}

	var final Progress
	update := func(progress Progress) { final = progress }
	if err := Run(t.Context(), root, "fixture", group, RunOptions{Positions: 20000, Older: true}, provider, update); err != nil {
		t.Fatal(err)
	}
	if final.TargetPositions != 20000 || final.ScannedPositions != 15000 || final.ReusedPositions != 5000 {
		t.Fatalf("incorrect continued progress: %+v", final)
	}
	if err := Run(t.Context(), root, "fixture", group, RunOptions{Positions: 20000, Older: true}, provider, update); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(final, Progress{}) {
		t.Fatalf("expected no work at the retention limit: %+v", final)
	}
}

func TestArchiveAllStartsAtOldestAndReusesCompletedBatches(t *testing.T) {
	const group = "alt.binaries.fixture"
	const last = 1_010_000
	root := t.TempDir()
	writeArchiveFixture(t, root, ".nzb-scout-header-archive", "nzb-scout-header-archive-v1")
	firstRun := []exchange{
		{"GROUP " + group, "211 1010000 1 1010000 " + group + "\r\n"},
		{"OVER 1-1", "423 empty\r\n"},
		{"OVER 1-10000", "423 empty\r\n"},
	}
	// Resume after retention advances and the provider adds two newer positions.
	secondRun := []exchange{{"GROUP " + group, "211 1009992 11 1010002 " + group + "\r\n"}}
	for first := 10001; first <= last; first += BatchPositions {
		secondRun = append(secondRun, exchange{fmt.Sprintf("OVER %d-%d", first, first+BatchPositions-1), "423 empty\r\n"})
	}
	secondRun = append(secondRun, exchange{"OVER 1010001-1010002", "423 empty\r\n"})
	provider := testProvider(t, firstRun, secondRun)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	options := RunOptions{All: true}
	var partial Progress
	err := Run(ctx, root, "fixture", group, options, provider, func(progress Progress) {
		partial = progress
		if progress.ScannedPositions == BatchPositions {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || partial.TargetPositions != last || partial.ScannedPositions != BatchPositions {
		t.Fatalf("full archive did not stop after its oldest completed batch: %+v, %v", partial, err)
	}

	var final Progress
	var verifiedReuse bool
	err = Run(t.Context(), root, "fixture", group, options, provider, func(progress Progress) {
		final = progress
		if progress.CheckingSaved && progress.ReusedPositions == 9990 && progress.ScannedPositions == 0 {
			verifiedReuse = true
		}
	})
	if err != nil || !verifiedReuse || final.TargetPositions != 1009992 ||
		final.ReusedPositions != 9990 || final.ScannedPositions != 1000002 || final.CheckingSaved {
		t.Fatalf("full archive did not resume at the next uncovered position: %+v, %v", final, err)
	}
}

func TestOlderTargetRequiresAndVerifiesAnInRetentionBoundary(t *testing.T) {
	dataset, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dataset.Close()
	header := chunkHeader{Version: 1, Provider: "fixture", Group: "alt.binaries.fixture", bounds: bounds{10000, 19999}}
	if err := dataset.WriteFile(chunkName(header.bounds), []byte("invalid gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = olderTarget(t.Context(), dataset, header, bounds{20000, 30000}, 10000)
	if !errors.Is(err, errNoSavedRange) {
		t.Fatalf("expired ranges should leave no starting point: %v", err)
	}
	_, err = olderTarget(t.Context(), dataset, header, bounds{500, 30000}, 10000)
	if err == nil || errors.Is(err, errNoSavedRange) {
		t.Fatalf("the corrupt boundary should prevent planning: %v", err)
	}
}

func TestArchiveRejectsInvalidMarkerBeforeWriting(t *testing.T) {
	for _, marker := range []string{"", "different-header-archive\n", "nzb-scout-header-archive-v1\nextra"} {
		root := t.TempDir()
		if marker != "" {
			if err := os.WriteFile(filepath.Join(root, ".nzb-scout-header-archive"), []byte(marker), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		err := Run(t.Context(), root, "fixture", "alt.binaries.fixture", RunOptions{Positions: 1}, nntp.New(config.Provider{}), nil)
		if !errors.Is(err, ErrArchiveUnavailable) {
			t.Fatalf("unexpected error for %q: %v", marker, err)
		}
		if _, err := os.Stat(filepath.Join(root, "alt.binaries.fixture")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unverified archive root was written to: %v", err)
		}
	}
}

func TestArchiveChecksChecksumBeforeTrustingCoverage(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	header := chunkHeader{Version: 1, Provider: "fixture", Group: "alt.binaries.fixture", bounds: bounds{1, 100}}
	if _, _, err := publishChunk(t.Context(), root, header, func(int64, int64, func(nntp.Overview) error) error { return nil }); err != nil {
		t.Fatal(err)
	}
	name := chunkName(header.bounds)
	data, err := root.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(name, data[:len(data)-1], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := coveredRanges(t.Context(), root, header, header.bounds, func(int64) {}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated archive was considered available: %v", err)
	}
}

type exchange struct {
	command  string
	response string
}

func testProvider(t *testing.T, calls ...[]exchange) *nntp.Provider {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var serve sync.WaitGroup
	serve.Go(func() {
		for _, commands := range calls {
			conn, err := listener.Accept()
			if err != nil {
				if !errors.Is(err, net.ErrClosed) {
					t.Error(err)
				}
				return
			}
			func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				_, _ = io.WriteString(conn, "200 fixture\r\n")
				reader := bufio.NewReader(conn)
				authenticated := append([]exchange{
					{"AUTHINFO USER fixture", "381 password required\r\n"},
					{"AUTHINFO PASS fixture", "281 authenticated\r\n"},
				}, commands...)
				for _, step := range authenticated {
					_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
					command, err := reader.ReadString('\n')
					if err != nil || strings.TrimSpace(command) != step.command {
						t.Errorf("command = %q (%v), want %q", command, err, step.command)
						return
					}
					_, _ = io.WriteString(conn, step.response)
				}
				// Read through EOF so an unexpected repeated command fails the test.
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				if unexpected, err := reader.ReadString('\n'); !errors.Is(err, io.EOF) {
					t.Errorf("expected session shutdown, got %q (%v)", unexpected, err)
				}
			}()
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		serve.Wait()
	})
	return nntp.New(config.Provider{
		Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		Username: "fixture", Password: "fixture", Connections: 1,
	})
}

func shrinkChunkRetry(t *testing.T) {
	t.Helper()
	budget, min, max := chunkRetryBudget, chunkRetryMinBackoff, chunkRetryMaxBackoff
	chunkRetryBudget, chunkRetryMinBackoff, chunkRetryMaxBackoff = 200*time.Millisecond, time.Millisecond, 4*time.Millisecond
	t.Cleanup(func() {
		chunkRetryBudget, chunkRetryMinBackoff, chunkRetryMaxBackoff = budget, min, max
	})
}

func TestArchiveRunRetriesTransientNNTPFailure(t *testing.T) {
	shrinkChunkRetry(t)
	const group = "alt.binaries.fixture"
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".nzb-scout-header-archive"), []byte("nzb-scout-header-archive-v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	provider := testProvider(t,
		[]exchange{
			{"GROUP " + group, "211 50000 10001 50000 " + group + "\r\n"},
			{"OVER 40001-40001", "423 empty\r\n"},
			{"OVER 40001-50000", "503 service unavailable\r\n"},
		},
		[]exchange{
			{"GROUP " + group, "211 50000 10001 50000 " + group + "\r\n"},
			{"OVER 40001-50000", "423 empty\r\n"},
		},
	)
	if err := Run(t.Context(), root, "fixture", group, RunOptions{Positions: 10000}, provider, nil); err != nil {
		t.Fatalf("transient NNTP failure was not retried: %v", err)
	}
}

func TestArchiveRunFailsAfterRetryBudget(t *testing.T) {
	shrinkChunkRetry(t)
	disableSubdivide(t)
	const group = "alt.binaries.fixture"
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".nzb-scout-header-archive"), []byte("nzb-scout-header-archive-v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := [][]exchange{
		{
			{"GROUP " + group, "211 50000 10001 50000 " + group + "\r\n"},
			{"OVER 40001-40001", "423 empty\r\n"},
			{"OVER 40001-50000", "503 service unavailable\r\n"},
		},
	}
	for i := 0; i < 300; i++ {
		calls = append(calls, []exchange{
			{"GROUP " + group, "211 50000 10001 50000 " + group + "\r\n"},
			{"OVER 40001-50000", "503 service unavailable\r\n"},
		})
	}
	provider := testProvider(t, calls...)
	var progress Progress
	err := Run(t.Context(), root, "fixture", group, RunOptions{Positions: 10000}, provider, func(p Progress) { progress = p })
	// The dead batch exhausts its budget and fails its range, but with no
	// other work left the run itself completes.
	if err != nil {
		t.Fatalf("a single dead batch should not abort the run: %v", err)
	}
	// The failed batch reports its attempt count and terminal error once.
	var failed []ArchiveEvent
	for _, event := range progress.Events {
		if event.Kind == eventFailed {
			failed = append(failed, event)
		}
	}
	if len(failed) != 1 || failed[0].Attempts < 2 || !strings.Contains(failed[0].Error, "stayed unavailable") || failed[0].First != "40001" || failed[0].Last != "50000" {
		t.Fatalf("failed events = %+v", failed)
	}
}

func TestArchiveRunDoesNotRetryPermanentNNTPFailure(t *testing.T) {
	shrinkChunkRetry(t)
	const group = "alt.binaries.fixture"
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".nzb-scout-header-archive"), []byte("nzb-scout-header-archive-v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	provider := testProvider(t, []exchange{
		{"GROUP " + group, "211 50000 10001 50000 " + group + "\r\n"},
		{"OVER 40001-40001", "423 empty\r\n"},
		{"OVER 40001-50000", "430 no such article\r\n"},
	})
	err := Run(t.Context(), root, "fixture", group, RunOptions{Positions: 10000}, provider, nil)
	if err == nil || strings.Contains(err.Error(), "stayed unavailable") {
		t.Fatalf("permanent NNTP failure should stop immediately, got %v", err)
	}
}

func TestArchiveRunRemembersFailedRangesAndSkipsThem(t *testing.T) {
	disableSubdivide(t)
	// A longer first backoff keeps the session order deterministic: the dead
	// batch parks for 30ms, so the worker certainly fetches the healthy batch
	// on the next session before the deferred retry loop starts.
	budget, min, max := chunkRetryBudget, chunkRetryMinBackoff, chunkRetryMaxBackoff
	chunkRetryBudget, chunkRetryMinBackoff, chunkRetryMaxBackoff = 400*time.Millisecond, 30*time.Millisecond, 80*time.Millisecond
	t.Cleanup(func() {
		chunkRetryBudget, chunkRetryMinBackoff, chunkRetryMaxBackoff = budget, min, max
	})
	const group = "alt.binaries.fixture"
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".nzb-scout-header-archive"), []byte("nzb-scout-header-archive-v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	index, err := OpenRangeIndex(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	groupBounds := exchange{"GROUP " + group, "211 15000 1 15000 " + group + "\r\n"}
	// Batches fetch newest first: 5001-15000 dies on every attempt while
	// 1-5000 saves on the second session. The first session probes overview
	// support with a one-article OVER; the cached method then serves the
	// batch request on every retried session.
	failing := []exchange{
		groupBounds,
		{"OVER 5001-5001", "423 empty\r\n"},
		{"OVER 5001-15000", "503 service unavailable\r\n"},
	}
	// The second session saves 1-5000 and stays open on the worker, so the
	// deferred batch's first retry reuses it before its own session drops.
	saved := []exchange{
		groupBounds,
		{"OVER 1-5000", "423 empty\r\n"},
		{"OVER 5001-15000", "503 service unavailable\r\n"},
	}
	retry := []exchange{
		groupBounds,
		{"OVER 5001-15000", "503 service unavailable\r\n"},
	}
	calls := [][]exchange{failing, saved}
	for i := 0; i < 40; i++ {
		calls = append(calls, retry)
	}
	// The retried batch fails until its budget is spent; the run marks the
	// range failed, saves the healthy batch, and completes.
	provider := testProvider(t, calls...)
	options := RunOptions{Positions: 15000, index: index}
	err = Run(t.Context(), root, "fixture", group, options, provider, nil)
	if err != nil {
		t.Fatalf("the dead batch should fail its range without aborting the run: %v", err)
	}
	failed, err := index.ListFailed(t.Context(), "fixture", group)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 1 || failed[0].First != 5001 || failed[0].Last != 15000 || failed[0].Attempts < 1 {
		t.Fatalf("expected one failed range for 5001-15000, got %+v", failed)
	}

	// The next run reuses the saved batch, skips the failed range, and
	// reports the skip without fetching anything.
	provider = testProvider(t, []exchange{groupBounds})
	var progress Progress
	err = Run(t.Context(), root, "fixture", group, options, provider, func(p Progress) { progress = p })
	if err != nil {
		t.Fatal(err)
	}
	if progress.SkippedFailedPositions != 10000 || progress.FailedPositions != 0 || progress.ScannedPositions != 0 || progress.ReusedPositions != 5000 || progress.ProcessedPositions() != progress.TargetPositions {
		t.Fatalf("run did not skip the failed range: %+v", progress)
	}
	failed, err = index.ListFailed(t.Context(), "fixture", group)
	if err != nil || len(failed) != 1 {
		t.Fatalf("the skipped range lost its failed mark: %+v %v", failed, err)
	}

	// Clearing the mark lets a later run retry the range.
	cleared, err := index.ClearFailed(t.Context(), "fixture", group)
	if err != nil || cleared != 1 {
		t.Fatalf("clear failed = %d, %v", cleared, err)
	}
	provider = testProvider(t, []exchange{
		groupBounds,
		{"OVER 5001-5001", "423 empty\r\n"},
		{"OVER 5001-15000", "423 empty\r\n"},
	})
	progress = Progress{}
	err = Run(t.Context(), root, "fixture", group, options, provider, func(p Progress) { progress = p })
	if err != nil {
		t.Fatal(err)
	}
	if progress.SkippedFailedPositions != 0 || progress.ScannedPositions != 10000 || progress.ReusedPositions != 5000 {
		t.Fatalf("cleared range was not retried: %+v", progress)
	}
}

func TestArchiveRetryDownloadsOnlyRetainedFailedPositions(t *testing.T) {
	const providerName, group = "fixture", "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	index, _ := openTestRangeIndex(t)
	groupBounds := exchange{"GROUP " + group, "211 51 50 100 " + group + "\r\n"}
	provider := testProvider(t, []exchange{
		groupBounds,
		{"OVER 80-80", "423 empty\r\n"},
		{"OVER 80-100", "423 empty\r\n"},
	})
	if err := Run(t.Context(), root, providerName, group, RunOptions{Positions: 21, index: index}, provider, nil); err != nil {
		t.Fatal(err)
	}
	cause := errors.New("NNTP unavailable")
	for _, batch := range []bounds{{10, 60}, {55, 65}, {75, 90}, {110, 120}} {
		if err := index.MarkFailed(t.Context(), providerName, group, batch, cause); err != nil {
			t.Fatal(err)
		}
	}

	provider = testProvider(t, []exchange{
		groupBounds,
		{"OVER 50-50", "423 empty\r\n"},
		{"OVER 50-65", "423 empty\r\n"},
		{"OVER 75-79", "423 empty\r\n"},
	})
	var progress Progress
	options := RunOptions{RetryFailed: true, Workers: 1, index: index}
	if err := Run(t.Context(), root, providerName, group, options, provider, func(p Progress) { progress = p }); err != nil {
		t.Fatal(err)
	}
	if progress.TargetPositions != 32 || progress.ScannedPositions != 21 || progress.ReusedPositions != 11 || progress.SkippedFailedPositions != 0 {
		t.Fatalf("unexpected retry progress: %+v", progress)
	}
	failed, err := index.ListFailed(t.Context(), providerName, group)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 2 || failed[0].First != 10 || failed[0].Last != 49 ||
		failed[1].First != 110 || failed[1].Last != 120 ||
		failed[0].Attempts != 1 || failed[0].LastError != cause.Error() {
		t.Fatalf("retry did not preserve expired failure coverage: %+v", failed)
	}

	provider = testProvider(t, []exchange{groupBounds})
	if err := Run(t.Context(), root, providerName, group, options, provider, nil); !errors.Is(err, errNoFailedPositions) {
		t.Fatalf("retry with failures outside retention got %v", err)
	}
}

func TestArchiveRetryKeepsFailedMarkWhenSameRangeChunkIsCorrupt(t *testing.T) {
	const providerName, group = "fixture", "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	index, _ := openTestRangeIndex(t)
	batch := bounds{First: 1, Last: 100}
	datasetPath := filepath.Join(root, archiveDatasetPath(providerName, group))
	if err := os.MkdirAll(datasetPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(datasetPath, chunkName(batch)), []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := index.MarkFailed(t.Context(), providerName, group, batch, errors.New("NNTP unavailable")); err != nil {
		t.Fatal(err)
	}

	provider := testProvider(t, []exchange{{"GROUP " + group, "211 100 1 100 " + group + "\r\n"}})
	options := RunOptions{RetryFailed: true, Workers: 1, index: index}
	if err := Run(t.Context(), root, providerName, group, options, provider, nil); err == nil {
		t.Fatal("retry accepted a corrupt chunk")
	}
	failed, err := index.ListFailed(t.Context(), providerName, group)
	if err != nil || len(failed) != 1 || failed[0].First != batch.First || failed[0].Last != batch.Last {
		t.Fatalf("corrupt chunk displaced its failed mark: %+v (%v)", failed, err)
	}
}

func TestArchiveRetryCancellationPreservesUnresolvedFailedPositions(t *testing.T) {
	const providerName, group = "fixture", "alt.binaries.fixture"
	root := archiveFixtureRoot(t)
	index, _ := openTestRangeIndex(t)
	cause := errors.New("NNTP unavailable")
	if err := index.MarkFailed(t.Context(), providerName, group, bounds{First: 1, Last: 20000}, cause); err != nil {
		t.Fatal(err)
	}
	provider, _ := startPoolProvider(t, 1, group, 1, 20000, 0, 0, 0)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	options := RunOptions{RetryFailed: true, Workers: 1, index: index}
	err := Run(ctx, root, providerName, group, options, provider, func(p Progress) {
		if p.ScannedPositions == 10000 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("retry cancellation returned %v", err)
	}
	failed, err := index.ListFailed(t.Context(), providerName, group)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 1 || failed[0].First != 10001 || failed[0].Last != 20000 ||
		failed[0].Attempts != 1 || failed[0].LastError != cause.Error() {
		t.Fatalf("retry cancellation lost its unresolved mark: %+v", failed)
	}
}

func TestArchiveCoverageFromIndexMatchesFilenameScan(t *testing.T) {
	const provider, group = "fixture", "alt.binaries.fixture"
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	identity := chunkHeader{Version: 1, Provider: provider, Group: group}
	for _, batch := range []bounds{{First: 1, Last: 100}, {First: 101, Last: 200}, {First: 301, Last: 400}} {
		header := identity
		header.bounds = batch
		if _, _, err := publishChunk(t.Context(), root, header, func(int64, int64, func(nntp.Overview) error) error {
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	index, err := OpenRangeIndex(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	files, err := datasetChunkFiles(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := index.Reconcile(t.Context(), provider, group, files); err != nil {
		t.Fatal(err)
	}
	target := bounds{First: 1, Last: 500}
	var scanned, indexed int64
	scanMerged, err := coveredRanges(t.Context(), root, identity, target, func(n int64) { scanned += n })
	if err != nil {
		t.Fatal(err)
	}
	indexMerged, err := coveredRangesIndexed(t.Context(), root, index, provider, group, identity, target, func(n int64) { indexed += n })
	if err != nil {
		t.Fatal(err)
	}
	if scanned != indexed || len(scanMerged) != len(indexMerged) {
		t.Fatalf("index coverage diverged: scan %+v (%d), index %+v (%d)", scanMerged, scanned, indexMerged, indexed)
	}
	for i := range scanMerged {
		if scanMerged[i] != indexMerged[i] {
			t.Fatalf("index coverage diverged: scan %+v, index %+v", scanMerged, indexMerged)
		}
	}
	if indexed != 300 {
		t.Fatalf("expected 300 reused positions, got %d", indexed)
	}
	// A second indexed pass trusts validated chunks without re-verifying them.
	rows, err := index.SavedRanges(t.Context(), provider, group, target)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if !row.validated {
			t.Fatalf("chunk %d-%d was not marked validated", row.First, row.Last)
		}
	}
}
