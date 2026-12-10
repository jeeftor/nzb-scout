package headerarchive

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
	"modernc.org/sqlite"
	sqliteCode "modernc.org/sqlite/lib"
)

func seedLegacyIndex(t testing.TB, index *ArchiveIndex, ctx context.Context) {
	t.Helper()
	old, err := openIndex(ctx, filepath.Join(index.dataDir, legacyIndexFilename), legacyIndexFormat, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveIndexCompactRebuildKeepsLegacySearchAvailable(t *testing.T) {
	pilot, dataset := timelineFixture(t)
	ctx := t.Context()
	index := NewArchiveIndex(pilot.root, t.TempDir())
	seedLegacyIndex(t, index, ctx)
	date := time.Date(2026, time.December, 8, 14, 0, 0, 0, time.UTC)
	const encoded = "=?UTF-8?Q?CAF=C3=89_=25=5F?="
	first := indexArticle(1, date, encoded)
	second := indexArticle(2, date.Add(time.Hour), "café %_ other")
	second.From = "Case preserved"
	second.MessageID = "Part-Two@Example"
	second.Bytes = 205
	writeTimelineChunk(t, dataset, bounds{1, 2}, first, second)
	if err := index.Import(ctx, indexTestProvider, indexTestGroup, nil); err != nil {
		t.Fatal(err)
	}
	before, err := index.Search(ctx, indexTestProvider, indexTestGroup, "CAFÉ %_")
	if err != nil || len(before.Matches) != 2 {
		t.Fatalf("legacy results = %+v, %v", before, err)
	}
	legacyPath := filepath.Join(index.dataDir, legacyIndexFilename)
	oldBytes, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}

	saveOther := filepath.Join(pilot.root, "alt.binaries.older", "former-provider")
	if err := os.MkdirAll(saveOther, 0o700); err != nil {
		t.Fatal(err)
	}
	older, err := os.OpenRoot(saveOther)
	if err != nil {
		t.Fatal(err)
	}
	defer older.Close()
	olderHeader := chunkHeader{Version: 1, Provider: "former-provider", Group: "alt.binaries.older", bounds: bounds{1, 1}}
	if _, _, err := publishChunk(ctx, older, olderHeader, func(_, _ int64, visit func(nntp.Overview) error) error {
		return visit(indexArticle(1, date, "previous provider archive"))
	}); err != nil {
		t.Fatal(err)
	}

	shadowed := false
	err = index.Rebuild(ctx, func(progress RebuildProgress) {
		if progress.RebuildBatches == 1 {
			stats, err := index.Stats(ctx, indexTestProvider, indexTestGroup)
			if err != nil || stats.FormatVersion != legacyIndexFormat || stats.IndexedHeaders != 2 {
				t.Fatalf("active index while rebuilding = %+v, %v", stats, err)
			}
			got, err := index.Search(ctx, indexTestProvider, indexTestGroup, "CAFÉ %_")
			if err != nil || !reflect.DeepEqual(got.Matches, before.Matches) {
				t.Fatalf("search while rebuilding = %+v, %v", got, err)
			}
			if err := index.Import(ctx, indexTestProvider, indexTestGroup, nil); !errors.Is(err, ErrIndexBusy) {
				t.Fatalf("import during rebuild = %v", err)
			}
			// The rebuild snapshot predates this published file. The next
			// import must discover it, even after changing active formats.
			writeTimelineChunk(t, dataset, bounds{3, 3}, indexArticle(3, date, "published while rebuilding"))
			shadowed = true
		}
	})
	if err != nil || !shadowed {
		t.Fatalf("rebuild failed at checkpoint: %v", err)
	}
	retained, err := os.ReadFile(legacyPath)
	if err != nil || !bytes.Equal(retained, oldBytes) {
		t.Fatalf("legacy database changed: %v", err)
	}

	// Reopening the controller must discover the published index.
	index = NewArchiveIndex(pilot.root, index.dataDir)
	stats, err := index.Stats(ctx, indexTestProvider, indexTestGroup)
	if err != nil || stats.FormatVersion != compactIndexFormat || stats.IndexedHeaders != 2 {
		t.Fatalf("new active index = %+v, %v", stats, err)
	}
	after, err := index.Search(ctx, indexTestProvider, indexTestGroup, "CAFÉ %_")
	if err != nil || !reflect.DeepEqual(before.Matches, after.Matches) {
		t.Fatalf("search changed: before %+v, after %+v, %v", before, after, err)
	}
	olderRows, err := index.Search(ctx, olderHeader.Provider, olderHeader.Group, "previous")
	if err != nil || len(olderRows.Matches) != 1 {
		t.Fatalf("saved dataset outside the current selection = %+v, %v", olderRows, err)
	}

	db, err := index.open(ctx, false)
	if err != nil || db == nil {
		t.Fatal(err)
	}
	var id string
	var size int64
	var normalizedMissing bool
	err = db.QueryRowContext(ctx, `
SELECT message_id, bytes, subject_normalized IS NULL FROM indexed_headers h
JOIN index_datasets d ON d.id = h.dataset_id
WHERE d.provider = ? AND d.newsgroup = ? AND h.number = 2`, indexTestProvider, indexTestGroup).Scan(&id, &size, &normalizedMissing)
	db.Close()
	if err != nil || id != second.MessageID || size != second.Bytes || !normalizedMissing {
		t.Fatalf("compact row = ID %q, bytes %d, normalized missing %t, error %v", id, size, normalizedMissing, err)
	}
	if err := index.Import(ctx, indexTestProvider, indexTestGroup, nil); err != nil {
		t.Fatal(err)
	}
	stats, err = index.Stats(ctx, indexTestProvider, indexTestGroup)
	if err != nil || stats.IndexedHeaders != 3 || stats.IndexedBatches != 2 {
		t.Fatalf("continued import = %+v, %v", stats, err)
	}
	if err := index.Rebuild(ctx, nil); !errors.Is(err, ErrIndexNotLegacy) {
		t.Fatalf("rebuilt an already compact index: %v", err)
	}
}

func TestArchiveIndexCompactRebuildFailureKeepsLegacy(t *testing.T) {
	for _, scenario := range []string{"missing legacy batch", "changed legacy batch", "corrupt new batch", "cancel", "lost batch during rebuild", "missing archive mount"} {
		t.Run(scenario, func(t *testing.T) {
			pilot, dataset := timelineFixture(t)
			index := NewArchiveIndex(pilot.root, t.TempDir())
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			seedLegacyIndex(t, index, ctx)
			date := time.Now().UTC()
			writeTimelineChunk(t, dataset, bounds{1, 1}, indexArticle(1, date, "legacy saved"))
			if err := index.Import(ctx, indexTestProvider, indexTestGroup, nil); err != nil {
				t.Fatal(err)
			}
			writeTimelineChunk(t, dataset, bounds{2, 2}, indexArticle(2, date, "new"))
			var want error
			var onProgress func(RebuildProgress)
			switch scenario {
			case "missing legacy batch":
				want = ErrIndexDiverged
				if err := dataset.Remove("1-1.jsonl.gz"); err != nil {
					t.Fatal(err)
				}
			case "changed legacy batch":
				want = ErrIndexDiverged
				if err := dataset.WriteFile("1-1.jsonl.gz", []byte("replaced"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "corrupt new batch":
				want = gzip.ErrChecksum
				data, err := dataset.ReadFile("2-2.jsonl.gz")
				if err != nil {
					t.Fatal(err)
				}
				data[len(data)-8] ^= 1
				if err := dataset.WriteFile("2-2.jsonl.gz", data, 0o600); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				want = context.Canceled
				onProgress = func(p RebuildProgress) {
					if p.RebuildBatches == 1 {
						cancel()
					}
				}
			case "lost batch during rebuild":
				want = ErrIndexDiverged
				onProgress = func(p RebuildProgress) {
					if p.RebuildBatches == p.RebuildTotalBatches {
						if err := dataset.Remove("1-1.jsonl.gz"); err != nil {
							t.Fatal(err)
						}
					}
				}
			case "missing archive mount":
				want = ErrArchiveUnavailable
				writeArchiveFixture(t, pilot.root, ".nzb-scout-header-archive", "invalid mount marker")
			}
			if err := index.Rebuild(ctx, onProgress); !errors.Is(err, want) {
				t.Fatalf("rebuild error = %v, want %v", err, want)
			}
			if _, err := os.Stat(filepath.Join(index.dataDir, compactIndexFilename)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("failure published a compact index: %v", err)
			}
			files, err := filepath.Glob(filepath.Join(index.dataDir, ".header-index-build-*"))
			if err != nil || len(files) != 0 {
				t.Fatalf("rebuild did not clean its own staging directory: %v, %v", files, err)
			}
			index = NewArchiveIndex(pilot.root, index.dataDir)
			stats, err := index.Stats(t.Context(), indexTestProvider, indexTestGroup)
			if err != nil || stats.FormatVersion != legacyIndexFormat || stats.IndexedHeaders != 1 {
				t.Fatalf("old index state = %+v, %v", stats, err)
			}
			results, err := index.Search(t.Context(), indexTestProvider, indexTestGroup, "legacy saved")
			if err != nil || len(results.Matches) != 1 {
				t.Fatalf("original search unavailable after failed rebuild: %+v, %v", results, err)
			}
		})
	}
}

// A tiny page budget makes SQLite return the same SQLITE_FULL error as an
// exhausted local disk, without affecting files outside this test.
func TestCompactIndexDiskFullDoesNotCommitABatch(t *testing.T) {
	_, dataset := timelineFixture(t)
	ctx := t.Context()
	compact, err := openIndex(ctx, filepath.Join(t.TempDir(), compactIndexFilename), compactIndexFormat, true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer compact.Close()
	var pages int
	if err := compact.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if _, err := compact.ExecContext(ctx, fmt.Sprintf("PRAGMA max_page_count=%d", pages)); err != nil {
		t.Fatal(err)
	}
	batch := bounds{1, 2}
	date := time.Now().UTC()
	writeTimelineChunk(t, dataset, batch,
		indexArticle(1, date, "otherwise valid"),
		indexArticle(2, date, strings.Repeat("large subject ", 2048)),
	)
	archive, err := listIndexChunks(ctx, dataset)
	if err != nil {
		t.Fatal(err)
	}
	_, err = insertIndexChunk(ctx, compact, dataset, archive[0], chunkHeader{
		Version: 1, Provider: indexTestProvider, Group: indexTestGroup, bounds: batch,
	})
	var sqliteError *sqlite.Error
	if !errors.As(err, &sqliteError) || sqliteError.Code() != sqliteCode.SQLITE_FULL {
		t.Fatalf("expected SQLITE_FULL, got %v", err)
	}
	var rows int
	if err := compact.QueryRowContext(ctx, "SELECT count(*) FROM indexed_headers").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("staged batch left %d rows, error %v", rows, err)
	}
	stats, err := compact.stats(ctx, indexTestProvider, indexTestGroup)
	if err != nil || stats.IndexedBatches != 0 {
		t.Fatalf("staged batch left a ledger entry: %+v, %v", stats, err)
	}
}

func TestPublishCompactIndexDoesNotReplaceDestination(t *testing.T) {
	dir := t.TempDir()
	staged := filepath.Join(t.TempDir(), compactIndexFilename)
	final := filepath.Join(dir, compactIndexFilename)
	if err := os.WriteFile(staged, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(final, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishCompactIndex(t.Context(), staged, dir); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("publication did not refuse the existing path: %v", err)
	}
	data, err := os.ReadFile(final)
	if err != nil || string(data) != "existing" {
		t.Fatalf("publication changed the destination: %q, %v", data, err)
	}
}

func TestCompactRebuildSwitchesLiveArchiveLedger(t *testing.T) {
	fixture, dataset := timelineFixture(t)
	ctx := t.Context()
	dataDir := t.TempDir()
	pilot := NewPilot(ctx, fixture.root, dataDir, nil)
	index := NewIndexPilot(ctx, fixture.root, dataDir, nil)
	index.CoordinateArchive(pilot)
	seedLegacyIndex(t, index.index, ctx)
	writeTimelineChunk(t, dataset, bounds{1, 1}, indexArticle(1, time.Now().UTC(), "retained"))

	ledger, err := pilot.rangeIndex(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ledger.Close() })
	mark := func(batch bounds) {
		t.Helper()
		if err := ledger.MarkFailed(ctx, indexTestProvider, indexTestGroup, batch, errors.New("fixture retry exhausted")); err != nil {
			t.Fatal(err)
		}
	}
	mark(bounds{2, 2})
	if err := index.index.Rebuild(ctx, func(progress RebuildProgress) {
		if progress.RebuildBatches == 1 {
			mark(bounds{3, 3})
		}
	}); err != nil {
		t.Fatal(err)
	}
	cleared, err := pilot.ClearFailed(indexTestProvider, indexTestGroup)
	if err != nil || cleared != 2 {
		t.Fatalf("clear after rebuild = %d, %v, want 2", cleared, err)
	}
	mark(bounds{4, 4})

	restarted := NewPilot(ctx, fixture.root, dataDir, nil)
	t.Cleanup(func() { _ = restarted.index.Close() })
	status := restarted.Status(indexTestProvider, indexTestGroup)
	if status.FailedRangesError != "" || len(status.FailedRanges) != 1 || status.FailedRanges[0].First != 4 {
		t.Fatalf("restarted archive must only see the new mark: %+v", status)
	}
}

func TestArchiveStatusRetriesUnavailableLedger(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(dataDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pilot := NewPilot(t.Context(), t.TempDir(), dataDir, nil)
	t.Cleanup(func() { _ = pilot.index.Close() })
	if got := pilot.Status(indexTestProvider, indexTestGroup); got.FailedRangesError == "" {
		t.Fatalf("status silently hid the ledger failure: %+v", got)
	}
	if err := os.Remove(dataDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := pilot.Status(indexTestProvider, indexTestGroup); got.FailedRangesError != "" {
		t.Fatalf("status could not recover from the path failure: %+v", got)
	}
	if _, err := pilot.ClearFailed(indexTestProvider, indexTestGroup); err != nil {
		t.Fatalf("ledger still unavailable after path recovery: %v", err)
	}
}
