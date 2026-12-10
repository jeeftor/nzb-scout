package headerarchive

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

func openTestRangeIndex(t *testing.T) (*RangeIndex, string) {
	t.Helper()
	dataDir := t.TempDir()
	index, err := OpenRangeIndex(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = index.Close() })
	return index, dataDir
}

func publishTestChunk(t *testing.T, dataset *os.Root, provider, group string, batch bounds) {
	t.Helper()
	header := chunkHeader{Version: 1, Provider: provider, Group: group, bounds: batch}
	if _, _, err := publishChunk(t.Context(), dataset, header, func(int64, int64, func(nntp.Overview) error) error {
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRangeIndexReconcileTracksDatasetFiles(t *testing.T) {
	index, _ := openTestRangeIndex(t)
	const provider, group = "fixture", "alt.binaries.index"
	dataset, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dataset.Close()
	publishTestChunk(t, dataset, provider, group, bounds{First: 1, Last: 100})
	publishTestChunk(t, dataset, provider, group, bounds{First: 101, Last: 200})

	reconcile := func() {
		files, err := datasetChunkFiles(t.Context(), dataset)
		if err != nil {
			t.Fatal(err)
		}
		if err := index.Reconcile(t.Context(), provider, group, files); err != nil {
			t.Fatal(err)
		}
	}
	target := bounds{First: 1, Last: 1 << 40}
	reconcile()
	saved, err := index.SavedRanges(t.Context(), provider, group, target)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 2 || saved[0].validated || saved[1].validated {
		t.Fatalf("expected two unvalidated saved ranges, got %+v", saved)
	}

	// Deleting a chunk file drops its row on the next reconcile.
	if err := dataset.Remove(chunkName(bounds{First: 1, Last: 100})); err != nil {
		t.Fatal(err)
	}
	reconcile()
	saved, err = index.SavedRanges(t.Context(), provider, group, target)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || saved[0].First != 101 {
		t.Fatalf("stale chunk row survived reconcile: %+v", saved)
	}

	// Rewriting a chunk with different content resets its validation mark.
	publishTestChunk(t, dataset, provider, group, bounds{First: 1, Last: 100})
	reconcile()
	saved, err = index.SavedRanges(t.Context(), provider, group, target)
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range saved {
		if err := index.MarkValidated(t.Context(), provider, group, chunk.bounds); err != nil {
			t.Fatal(err)
		}
	}
	if err := dataset.Remove(chunkName(bounds{First: 101, Last: 200})); err != nil {
		t.Fatal(err)
	}
	publishTestChunk(t, dataset, provider, group, bounds{First: 101, Last: 200})
	reconcile()
	saved, err = index.SavedRanges(t.Context(), provider, group, target)
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range saved {
		if chunk.First == 101 && chunk.validated {
			t.Fatal("a rewritten chunk kept its validation mark")
		}
		if chunk.First == 1 && !chunk.validated {
			t.Fatal("an untouched chunk lost its validation mark")
		}
	}
}

func TestRangeIndexFailedMarksAttemptsAndClear(t *testing.T) {
	index, _ := openTestRangeIndex(t)
	const provider, group = "fixture", "alt.binaries.failed"
	batch := bounds{First: 5001, Last: 15000}
	cause := errors.New("NNTP stayed unavailable for 30m0s")
	for attempt := 1; attempt <= 2; attempt++ {
		if err := index.MarkFailed(t.Context(), provider, group, batch, cause); err != nil {
			t.Fatal(err)
		}
	}
	failed, err := index.ListFailed(t.Context(), provider, group)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 1 || failed[0].First != 5001 || failed[0].Last != 15000 ||
		failed[0].Attempts != 2 || !strings.Contains(failed[0].LastError, "stayed unavailable") || failed[0].UpdatedAt.IsZero() {
		t.Fatalf("unexpected failed range: %+v", failed)
	}
	overlaps, err := index.FailedRanges(t.Context(), provider, group, bounds{First: 14000, Last: 16000})
	if err != nil {
		t.Fatal(err)
	}
	if len(overlaps) != 1 {
		t.Fatalf("failed range overlap query returned %+v", overlaps)
	}
	cleared, err := index.ClearFailed(t.Context(), provider, group)
	if err != nil {
		t.Fatal(err)
	}
	if cleared != 1 {
		t.Fatalf("cleared %d failed ranges, want 1", cleared)
	}
	failed, err = index.ListFailed(t.Context(), provider, group)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 0 {
		t.Fatalf("failed marks survived clear: %+v", failed)
	}
}

func TestRangeIndexSavedChunkReplacesFailedMark(t *testing.T) {
	index, _ := openTestRangeIndex(t)
	const provider, group = "fixture", "alt.binaries.retry"
	batch := bounds{First: 1, Last: 100}
	if err := index.MarkFailed(t.Context(), provider, group, batch, errors.New("boom")); err != nil {
		t.Fatal(err)
	}
	if err := index.MarkSaved(t.Context(), provider, group, batch, 128, 456); err != nil {
		t.Fatal(err)
	}
	failed, err := index.ListFailed(t.Context(), provider, group)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 0 {
		t.Fatalf("saved chunk did not clear the failed mark: %+v", failed)
	}
	saved, err := index.SavedRanges(t.Context(), provider, group, bounds{First: 1, Last: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || !saved[0].validated || saved[0].file != chunkName(batch) {
		t.Fatalf("unexpected saved range: %+v", saved)
	}
}

func TestRangeIndexSharesHeaderIndexDatabase(t *testing.T) {
	index, _ := openTestRangeIndex(t)
	if got := filepath.Base(index.path); got != compactIndexFilename {
		t.Fatalf("range ledger lives in %s, want %s", got, compactIndexFilename)
	}
	const provider, group = "fixture", "alt.binaries.shared"
	if err := index.MarkFailed(t.Context(), provider, group, bounds{First: 1, Last: 10}, errors.New("boom")); err != nil {
		t.Fatal(err)
	}
	// The search-index side can initialize the same file without disturbing
	// the ledger tables.
	search, err := openIndex(t.Context(), index.path, compactIndexFormat, true, true)
	if err != nil {
		t.Fatal(err)
	}
	defer search.Close()
	var table string
	if err := search.QueryRowContext(t.Context(),
		"SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'index_datasets'").Scan(&table); err != nil {
		t.Fatalf("search schema missing from shared index: %v", err)
	}
	failed, err := index.ListFailed(t.Context(), provider, group)
	if err != nil || len(failed) != 1 {
		t.Fatalf("ledger rows lost after search schema init: %v %+v", err, failed)
	}
}

func TestRangeIndexKeepsLegacyLocation(t *testing.T) {
	dataDir := t.TempDir()
	legacy := filepath.Join(dataDir, legacyIndexFilename)
	file, err := os.OpenFile(legacy, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	index, err := OpenRangeIndex(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if index.path != legacy {
		t.Fatalf("ledger went to %s, want the existing legacy index %s", index.path, legacy)
	}
}

func TestPreserveRangeLedgerCopiesRows(t *testing.T) {
	dir := t.TempDir()
	sourceIndex, err := openRangeIndex(t.Context(), filepath.Join(dir, "source-"+compactIndexFilename))
	if err != nil {
		t.Fatal(err)
	}
	defer sourceIndex.Close()
	const provider, group = "fixture", "alt.binaries.preserved"
	if err := sourceIndex.MarkFailed(t.Context(), provider, group, bounds{First: 7, Last: 9}, errors.New("boom")); err != nil {
		t.Fatal(err)
	}
	source := &indexDatabase{DB: sourceIndex.db, path: sourceIndex.path, format: compactIndexFormat}

	target, err := openIndex(t.Context(), filepath.Join(dir, "target-"+compactIndexFilename), compactIndexFormat, true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err := preserveRangeLedger(t.Context(), source, target); err != nil {
		t.Fatal(err)
	}
	var first, last, attempts int64
	var message string
	err = target.QueryRowContext(t.Context(),
		"SELECT first_pos, last_pos, attempts, last_error FROM archive_ranges WHERE provider = ? AND group_name = ?",
		provider, group).Scan(&first, &last, &attempts, &message)
	if err != nil {
		t.Fatalf("range rows were not preserved: %v", err)
	}
	if first != 7 || last != 9 || attempts != 1 || message != "boom" {
		t.Fatalf("preserved row = %d-%d attempts %d %q", first, last, attempts, message)
	}
}

func TestRangeIndexReportsUnreadableDatabase(t *testing.T) {
	index, dataDir := openTestRangeIndex(t)
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dataDir, compactIndexFilename)
	if err := os.WriteFile(path, []byte("this is not a sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The file also holds the search index, so it must not be deleted.
	if _, err := OpenRangeIndex(t.Context(), dataDir); err == nil {
		t.Fatal("an unreadable shared index was not reported")
	}
	if info, err := os.Stat(path); err != nil || info.Size() != int64(len("this is not a sqlite database")) {
		t.Fatalf("the shared index file was removed or replaced: %v", err)
	}
}

func TestRangeIndexRejectsUnsupportedSchema(t *testing.T) {
	index, _ := openTestRangeIndex(t)
	if _, err := index.db.Exec("UPDATE archive_index_meta SET value = '2' WHERE key = 'schema_version'"); err != nil {
		t.Fatal(err)
	}
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Dir(index.path)
	if _, err := OpenRangeIndex(t.Context(), dataDir); err == nil || !strings.Contains(err.Error(), "schema version") {
		t.Fatalf("unsupported schema version was not rejected: %v", err)
	}
}

func TestSubtractFailedRanges(t *testing.T) {
	gaps := []bounds{{First: 1, Last: 100}, {First: 200, Last: 300}}
	failed := []bounds{{First: 50, Last: 60}, {First: 250, Last: 260}, {First: 400, Last: 500}}
	kept, skipped := subtractFailed(gaps, failed)
	want := []bounds{{First: 1, Last: 49}, {First: 61, Last: 100}, {First: 200, Last: 249}, {First: 261, Last: 300}}
	if len(kept) != len(want) {
		t.Fatalf("kept %+v, want %+v", kept, want)
	}
	for i := range want {
		if kept[i] != want[i] {
			t.Fatalf("kept %+v, want %+v", kept, want)
		}
	}
	if skipped != 22 {
		t.Fatalf("skipped %d positions, want 22", skipped)
	}
	kept, skipped = subtractFailed([]bounds{{First: 1, Last: 10}}, []bounds{{First: 1, Last: 10}})
	if len(kept) != 0 || skipped != 10 {
		t.Fatalf("fully failed gap kept %+v skipped %d", kept, skipped)
	}
}

func TestFailedRangeJSONPreservesExactPositions(t *testing.T) {
	const first = 9007199254740993
	const last = 9007199254740997
	encoded, err := json.Marshal(FailedRange{First: first, Last: last})
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		First         int64  `json:"first"`
		Last          int64  `json:"last"`
		FirstPosition string `json:"firstPosition"`
		LastPosition  string `json:"lastPosition"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.First != first || decoded.Last != last || decoded.FirstPosition != "9007199254740993" || decoded.LastPosition != "9007199254740997" {
		t.Fatalf("failed range lost position precision: %s", encoded)
	}
}
