package headerarchive

import (
	"compress/gzip"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

const (
	indexTestProvider = "fixture"
	indexTestGroup    = "alt.binaries.fixture"
)

func TestArchiveIndexImportAndLiteralSearch(t *testing.T) {
	pilot, dataset := timelineFixture(t)
	dir := t.TempDir()
	ctx := t.Context()
	index := NewArchiveIndex(pilot.root, dir)

	if stats, err := index.Stats(ctx, indexTestProvider, indexTestGroup); err != nil || stats != (IndexStats{}) {
		t.Fatalf("empty stats = %+v, %v", stats, err)
	}
	if result, err := index.Search(ctx, indexTestProvider, indexTestGroup, "%_"); err != nil || result.HasMore ||
		result.Matches == nil || len(result.Matches) != 0 {
		t.Fatalf("empty results = %+v, %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(dir, compactIndexFilename)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("lookup created a database: %v", err)
	}

	date := time.Date(2026, time.December, 8, 15, 4, 5, 0, time.UTC)
	const subject = "=?UTF-8?Q?CAF=C3=89_=25=5F?="
	writeTimelineChunk(t, dataset, bounds{1, 3},
		indexArticle(1, date, subject),
		indexArticle(3, date, "A café, but no wildcard characters"))
	writeTimelineChunk(t, dataset, bounds{4, 6}, indexArticle(5, date.Add(time.Hour), "café %_ followup"))

	provider, group := indexTestProvider, indexTestGroup
	var progress []int64
	if err := index.Import(ctx, provider, group, func(stats IndexStats) {
		progress = append(progress, stats.IndexedBatches)
	}); err != nil || len(progress) != 3 || progress[0] != 0 || progress[1] != 1 || progress[2] != 2 {
		t.Fatalf("import progress = %v, %v", progress, err)
	}
	info, err := os.Stat(filepath.Join(dir, compactIndexFilename))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("index permissions = %s, want 0600", info.Mode())
	}

	// Model the documented move of pre-existing batches and their index ledger.
	if err := dataset.Close(); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(pilot.root, group, provider)
	previous := filepath.Join(pilot.root, "pilot-v1", provider, group)
	if err := os.MkdirAll(filepath.Dir(previous), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(current, previous); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(current); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("migration destination should be absent: %v", err)
	}
	if err := os.Rename(previous, current); err != nil {
		t.Fatal(err)
	}

	// Reopen the index as after restarting the application.
	index = NewArchiveIndex(pilot.root, dir)
	progress = nil
	if err := index.Import(ctx, provider, group, func(stats IndexStats) {
		progress = append(progress, stats.IndexedBatches)
	}); err != nil || len(progress) != 1 || progress[0] != 2 {
		t.Fatalf("repeat import progress = %v, %v", progress, err)
	}
	stats, err := index.Stats(ctx, provider, group)
	if err != nil || stats.IndexedBatches != 2 || stats.IndexedHeaders != 3 || stats.DatabaseBytes == 0 {
		t.Fatalf("restored stats = %+v, %v", stats, err)
	}
	result, err := index.Search(ctx, provider, group, "CAFÉ %_")
	if err != nil || result.HasMore || len(result.Matches) != 2 {
		t.Fatalf("literal search = %+v, %v", result, err)
	}
	if first, second := result.Matches[0], result.Matches[1]; first.Number != "5" ||
		second.Number != "1" || second.Subject != subject || second.Poster != "Fixture poster" || !second.PostedAt.Equal(date) {
		t.Fatalf("unexpected row metadata or order: %+v", result.Matches)
	}

	writeArchiveFixture(t, pilot.root, ".nzb-scout-header-archive", "unavailable")
	if err := index.Import(ctx, provider, group, nil); !errors.Is(err, ErrArchiveUnavailable) {
		t.Fatalf("unexpected unavailable mount error: %v", err)
	}
	result, err = index.Search(ctx, provider, group, "CAFÉ %_")
	if err != nil || len(result.Matches) != 2 {
		t.Fatalf("index stopped serving reads after mount loss: %+v, %v", result, err)
	}
}

func TestArchiveIndexRejectsChangedAndMissingChunks(t *testing.T) {
	for _, change := range []string{"changed", "missing"} {
		t.Run(change, func(t *testing.T) {
			pilot, dataset := timelineFixture(t)
			index := NewArchiveIndex(pilot.root, t.TempDir())
			writeTimelineChunk(t, dataset, bounds{1, 3}, indexArticle(1, time.Now(), "saved"))
			if err := index.Import(t.Context(), indexTestProvider, indexTestGroup, nil); err != nil {
				t.Fatal(err)
			}
			name := "1-3.jsonl.gz"
			var err error
			if change == "missing" {
				err = dataset.Remove(name)
			} else {
				err = dataset.WriteFile(name, []byte("changed"), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := index.Import(t.Context(), indexTestProvider, indexTestGroup, nil); !errors.Is(err, ErrIndexDiverged) {
				t.Fatalf("import accepted %s chunk: %v", change, err)
			}
			stats, err := index.Stats(t.Context(), indexTestProvider, indexTestGroup)
			if err != nil || stats.IndexedBatches != 1 || stats.IndexedHeaders != 1 {
				t.Fatalf("divergence changed saved index: %+v, %v", stats, err)
			}
		})
	}
}

func TestArchiveIndexRollsBackCorruptChunk(t *testing.T) {
	pilot, dataset := timelineFixture(t)
	ctx := t.Context()
	index := NewArchiveIndex(pilot.root, t.TempDir())
	date := time.Now().UTC()
	writeTimelineChunk(t, dataset, bounds{1, 3}, indexArticle(1, date, "saved"))
	writeTimelineChunk(t, dataset, bounds{4, 6}, indexArticle(4, date, "corrupt"))
	name := "4-6.jsonl.gz"
	data, err := dataset.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-8] ^= 1 // Tamper with the gzip CRC while leaving records decodable.
	if err := dataset.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := index.Import(ctx, indexTestProvider, indexTestGroup, nil); !errors.Is(err, gzip.ErrChecksum) {
		t.Fatalf("import accepted damaged chunk: %v", err)
	}
	stats, err := index.Stats(ctx, indexTestProvider, indexTestGroup)
	if err != nil || stats.IndexedBatches != 1 || stats.IndexedHeaders != 1 {
		t.Fatalf("partial import stats = %+v, %v", stats, err)
	}
	result, err := index.Search(ctx, indexTestProvider, indexTestGroup, "corrupt")
	if err != nil || len(result.Matches) != 0 {
		t.Fatalf("partial chunk left matching rows: %+v, %v", result, err)
	}
}

func TestArchiveIndexPreviewOrdersByArticlePosition(t *testing.T) {
	for _, format := range []struct {
		name    string
		file    string
		version int
	}{
		{"legacy", legacyIndexFilename, legacyIndexFormat},
		{"compact", compactIndexFilename, compactIndexFormat},
	} {
		t.Run(format.name, func(t *testing.T) {
			pilot, dataset := timelineFixture(t)
			dir := t.TempDir()
			ctx := t.Context()
			db, err := openIndex(ctx, filepath.Join(dir, format.file), format.version, true, true)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			index := NewArchiveIndex(pilot.root, dir)
			oldPost := time.Date(2020, time.January, 2, 0, 0, 0, 0, time.UTC)
			newPost := time.Date(2026, time.December, 18, 0, 0, 0, 0, time.UTC)
			writeTimelineChunk(t, dataset, bounds{1, 2},
				indexArticle(1, newPost, "position preview older article"),
				indexArticle(2, oldPost, "position preview newer article"))
			if err := index.Import(ctx, indexTestProvider, indexTestGroup, nil); err != nil {
				t.Fatal(err)
			}
			result, err := index.Search(ctx, indexTestProvider, indexTestGroup, "position preview")
			if err != nil || len(result.Matches) != 2 {
				t.Fatalf("position preview = %+v, %v", result, err)
			}
			if result.Matches[0].Number != "2" || result.Matches[1].Number != "1" {
				t.Fatalf("preview did not scan backward by article position: %+v", result.Matches)
			}
		})
	}
}

func TestArchiveIndexPreviewLimit(t *testing.T) {
	pilot, dataset := timelineFixture(t)
	index := NewArchiveIndex(pilot.root, t.TempDir())
	date := time.Now().UTC()
	articles := make([]nntp.Overview, indexMatchLimit+1)
	for i := range articles {
		articles[i] = indexArticle(int64(i+1), date, "same subject")
	}
	writeTimelineChunk(t, dataset, bounds{1, int64(len(articles))}, articles...)
	if err := index.Import(t.Context(), indexTestProvider, indexTestGroup, nil); err != nil {
		t.Fatal(err)
	}
	result, err := index.Search(t.Context(), indexTestProvider, indexTestGroup, "same")
	if err != nil || len(result.Matches) != indexMatchLimit || !result.HasMore || result.Matches[0].Number != "51" {
		t.Fatalf("limited row preview = %+v, %v", result, err)
	}
}

func indexArticle(number int64, date time.Time, subject string) nntp.Overview {
	return nntp.Overview{Number: number, Subject: subject, Date: date, From: "Fixture poster", MessageID: "fixture@example", Bytes: 10}
}
