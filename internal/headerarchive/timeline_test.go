package headerarchive

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

func TestTimelineReadsSavedUTCMonths(t *testing.T) {
	pilot, dataset := timelineFixture(t)
	first := time.Date(2009, time.January, 31, 20, 0, 0, 0, time.FixedZone("fixture", -6*60*60))
	latest := time.Date(2026, time.December, 8, 16, 0, 0, 0, time.UTC)
	writeTimelineChunk(t, dataset, bounds{1, 10}, nntp.Overview{Number: 5, Date: first}, nntp.Overview{Number: 9, Date: first.Add(time.Hour)})
	writeTimelineChunk(t, dataset, bounds{11, 20}, nntp.Overview{Number: 13, Date: latest})
	writeTimelineChunk(t, dataset, bounds{21, 30})
	if err := dataset.WriteFile(".pending-fixture", []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := pilot.Timeline(t.Context(), "fixture", "alt.binaries.fixture")
	want := Timeline{
		EarliestObservedAt: first.UTC(), NewestObservedAt: latest,
		Months:        []TimelineMonth{{Month: "2009-02", HeaderCount: 2}, {Month: "2026-12", HeaderCount: 1}},
		IndexedChunks: 3, TotalChunks: 3,
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("timeline = %+v, %v, want %+v", got, err, want)
	}
}

func TestTimelineResumesOnNextRequestAndTracksRemovedChunks(t *testing.T) {
	pilot, dataset := timelineFixture(t)
	date := time.Date(2026, time.December, 8, 16, 0, 0, 0, time.UTC)
	chunks := timelineChunksPerRequest + 1
	for i := range chunks {
		position := int64(i + 1)
		writeTimelineChunk(t, dataset, bounds{position, position}, nntp.Overview{Number: position, Date: date})
	}

	for _, want := range []int{timelineChunksPerRequest, chunks} {
		got, err := pilot.Timeline(t.Context(), "fixture", "alt.binaries.fixture")
		if err != nil || got.TotalChunks != chunks || got.IndexedChunks != want ||
			!reflect.DeepEqual(got.Months, []TimelineMonth{{Month: "2026-12", HeaderCount: int64(want)}}) {
			t.Fatalf("timeline progress = %+v, %v, want %d of %d", got, err, want, chunks)
		}
	}

	if err := dataset.Remove("1-1.jsonl.gz"); err != nil {
		t.Fatal(err)
	}
	remaining, err := pilot.Timeline(t.Context(), "fixture", "alt.binaries.fixture")
	if err != nil || remaining.TotalChunks != chunks-1 || remaining.IndexedChunks != chunks-1 ||
		!reflect.DeepEqual(remaining.Months, []TimelineMonth{{Month: "2026-12", HeaderCount: int64(chunks - 1)}}) {
		t.Fatalf("timeline after removing a chunk = %+v, %v", remaining, err)
	}
}

func TestTimelineRejectsChangedTruncatedChunk(t *testing.T) {
	pilot, dataset := timelineFixture(t)
	writeTimelineChunk(t, dataset, bounds{1, 10})
	if _, err := pilot.Timeline(t.Context(), "fixture", "alt.binaries.fixture"); err != nil {
		t.Fatal(err)
	}
	name := "1-10.jsonl.gz"
	data, err := dataset.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := dataset.WriteFile(name, data[:len(data)-1], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pilot.Timeline(t.Context(), "fixture", "alt.binaries.fixture"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("timeline trusted damaged chunk: %v", err)
	}
}

func timelineFixture(t *testing.T) (*Pilot, *os.Root) {
	t.Helper()
	root := t.TempDir()
	writeArchiveFixture(t, root, ".nzb-scout-header-archive", "nzb-scout-header-archive-v1\n")
	path := filepath.Join(root, "pilot-v1", "fixture", "alt.binaries.fixture")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	dataset, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dataset.Close() })
	return &Pilot{root: root}, dataset
}

func writeTimelineChunk(t *testing.T, dataset *os.Root, articleRange bounds, articles ...nntp.Overview) {
	t.Helper()
	header := chunkHeader{Version: 1, Provider: "fixture", Group: "alt.binaries.fixture", bounds: articleRange}
	if _, _, err := publishChunk(t.Context(), dataset, header, func(_, _ int64, visit func(nntp.Overview) error) error {
		for _, article := range articles {
			if err := visit(article); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
