package headerarchive

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

func TestAutomaticIndexCatchesUpAndFollowsActiveArchive(t *testing.T) {
	fixture, dataset := timelineFixture(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	archive := NewPilot(ctx, fixture.root, t.TempDir(), logger)
	index := NewIndexPilot(ctx, fixture.root, t.TempDir(), logger)
	writeTimelineChunk(t, dataset, bounds{1, 1}, indexArticle(1, time.Now(), "old fixture"))
	index.enableAutomaticImport(archive, []string{indexTestProvider}, []string{indexTestGroup}, 5*time.Millisecond, time.Second)

	key := indexDataset{indexTestProvider, indexTestGroup}
	waitIndexStatus(t, index, key, func(status IndexStatus) bool {
		return status.State == "complete" && status.IndexedHeaders == 1
	})

	// Hold the final NNTP response open. The first batch must be searchable
	// before the underlying archive run finishes or is cancelled.
	provider := testProvider(t, []exchange{
		{"GROUP " + indexTestGroup, "211 20001 1 20001 " + indexTestGroup + "\r\n"},
		{"OVER 2-2", "423 empty\r\n"},
		{"OVER 2-10001", "224 overview\r\n2\tlive fixture\tPoster\tMon, 7 Dec 2026 18:00:00 +0000\t<live@example.test>\t\t200\r\n.\r\n"},
		{"OVER 10002-20001", ""},
	})
	if _, started := archive.Start(indexTestProvider, indexTestGroup, RunOptions{All: true}, provider); !started {
		t.Fatal("could not start archive")
	}
	waitIndexStatus(t, index, key, func(status IndexStatus) bool {
		return status.IndexedHeaders == 2 && status.IndexedBatches == 2
	})
	matches, err := index.Search(ctx, indexTestProvider, indexTestGroup, "live fixture")
	progress, running := archive.ActiveProgress()
	if err != nil || len(matches.Matches) != 1 || matches.Matches[0].Number != "2" || !running {
		t.Fatalf("expected a live match before the archive stopped, got matches %+v and error %v", matches, err)
	}
	if progress.TargetPositions != 20001 || progress.ReusedPositions != 1 {
		t.Fatalf("archive activity progress = %+v, want 20001 positions with one reused", progress)
	}
	archive.Cancel(indexTestProvider, indexTestGroup)
}

func TestAutomaticIndexStartupReconcilesConfiguredDatasets(t *testing.T) {
	fixture, _ := timelineFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	archive := NewPilot(ctx, fixture.root, t.TempDir(), logger)
	index := NewIndexPilot(ctx, fixture.root, t.TempDir(), logger)
	groups := []string{"alt.binaries.one", "alt.binaries.two"}
	providers := []string{"Provider", "archive-only"}
	for _, name := range providers {
		for _, group := range groups {
			location := filepath.Join(fixture.root, group, name)
			if err := os.MkdirAll(location, 0o700); err != nil {
				t.Fatal(err)
			}
			dataset, err := os.OpenRoot(location)
			if err != nil {
				t.Fatal(err)
			}
			header := chunkHeader{Version: 1, Provider: name, Group: group, bounds: bounds{1, 10}}
			_, _, err = publishChunk(ctx, dataset, header, func(_, _ int64, visit func(nntp.Overview) error) error {
				return visit(indexArticle(1, time.Now(), group))
			})
			dataset.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	index.enableAutomaticImport(archive, providers, groups, time.Second, time.Second)
	for _, name := range providers {
		for _, group := range groups {
			waitIndexStatus(t, index, indexDataset{name, group}, func(status IndexStatus) bool {
				return status.State == "complete" && status.IndexedBatches == 1 && status.IndexedHeaders == 1
			})
		}
	}
}

func TestAutomaticIndexPausesAfterBoundedRetryAndManualImportResumes(t *testing.T) {
	fixture, dataset := timelineFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	archive := NewPilot(ctx, fixture.root, t.TempDir(), logger)
	index := NewIndexPilot(ctx, fixture.root, t.TempDir(), logger)
	writeTimelineChunk(t, dataset, bounds{1, 10}, indexArticle(1, time.Now(), "first batch"))
	writeArchiveFixture(t, fixture.root, ".nzb-scout-header-archive", "unavailable")
	key := indexDataset{indexTestProvider, indexTestGroup}

	index.enableAutomaticImport(archive, []string{indexTestProvider}, []string{indexTestGroup}, 10*time.Millisecond, 20*time.Millisecond)
	waitIndexStatus(t, index, key, func(status IndexStatus) bool {
		return status.State == "failed" && status.AutomaticPaused && status.IndexedBatches == 0
	})

	writeArchiveFixture(t, fixture.root, ".nzb-scout-header-archive", "nzb-scout-header-archive-v1")
	if _, started := index.Start(indexTestProvider, indexTestGroup); !started {
		t.Fatal("could not retry manually")
	}
	waitIndexStatus(t, index, key, func(status IndexStatus) bool {
		return !status.AutomaticPaused && status.IndexedBatches == 1
	})
	batch := bounds{11, 20}
	writeTimelineChunk(t, dataset, batch, indexArticle(11, time.Now(), "second batch"))
	archive.onChunkSaved(key, batch)
	archive.onChunkSaved(key, batch)
	waitIndexStatus(t, index, key, func(status IndexStatus) bool {
		return status.State == "complete" && status.IndexedBatches == 2 && status.IndexedHeaders == 2
	})
}

func TestLiveIndexImportsReuseLedgerWithoutRescanningExistingChunks(t *testing.T) {
	pilot, dataset := timelineFixture(t)
	index := NewArchiveIndex(pilot.root, t.TempDir())
	ctx := t.Context()
	first, next := bounds{1, 5}, bounds{6, 10}
	writeTimelineChunk(t, dataset, first, indexArticle(1, time.Now(), "indexed earlier"))
	if err := index.Import(ctx, indexTestProvider, indexTestGroup, nil); err != nil {
		t.Fatal(err)
	}

	writeTimelineChunk(t, dataset, next, indexArticle(6, time.Now(), "published now"))
	// A targeted live import must not inspect unrelated source files.
	if err := dataset.Remove(chunkName(first)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := index.importBatches(ctx, indexTestProvider, indexTestGroup, []bounds{next}, nil); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := index.Stats(ctx, indexTestProvider, indexTestGroup)
	if err != nil || stats.IndexedBatches != 2 || stats.IndexedHeaders != 2 {
		t.Fatalf("unexpected counts after replay: %+v (%v)", stats, err)
	}
	if err := index.Import(ctx, indexTestProvider, indexTestGroup, nil); err == nil {
		t.Fatal("full reconciliation accepted a missing indexed file")
	}
}

func TestLiveIndexCancellationKeepsCommittedBatches(t *testing.T) {
	pilot, dataset := timelineFixture(t)
	index := NewArchiveIndex(pilot.root, t.TempDir())
	first, next := bounds{1, 5}, bounds{6, 10}
	writeTimelineChunk(t, dataset, first, indexArticle(1, time.Now(), "first batch"))
	writeTimelineChunk(t, dataset, next, indexArticle(6, time.Now(), "next batch"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := index.importBatches(ctx, indexTestProvider, indexTestGroup, []bounds{first, next}, func(stats IndexStats) {
		if stats.IndexedBatches == 1 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	status, err := index.Stats(t.Context(), indexTestProvider, indexTestGroup)
	if err != nil || status.IndexedBatches != 1 {
		t.Fatalf("committed batch did not survive cancellation: %+v (%v)", status, err)
	}
	if err := index.Import(t.Context(), indexTestProvider, indexTestGroup, nil); err != nil {
		t.Fatal(err)
	}
	status, err = index.Stats(t.Context(), indexTestProvider, indexTestGroup)
	if err != nil || status.IndexedBatches != 2 || status.IndexedHeaders != 2 {
		t.Fatalf("recovery did not import the queued batch: %+v (%v)", status, err)
	}
}

func waitIndexStatus(t *testing.T, index *IndexPilot, key indexDataset, accept func(IndexStatus) bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		status, err := index.Status(ctx, key.provider, key.group)
		if err == nil && accept(status) {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for index status: %+v (%v)", status, err)
		case <-ticker.C:
		}
	}
}
