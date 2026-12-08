package headerarchive

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestInventoryReportsSavedRangesAndFileBytes(t *testing.T) {
	root := t.TempDir()
	writeArchiveFixture(t, root, ".nzb-scout-header-archive", "nzb-scout-header-archive-v1\n")
	writeArchiveFixture(t, root, "alt.binaries.example/primary/1-3.jsonl.gz", "marker")
	writeArchiveFixture(t, root, "alt.binaries.example/primary/3-5.jsonl.gz", "second")
	writeArchiveFixture(t, root, "alt.binaries.example/primary/10-12.jsonl.gz", "third")
	writeArchiveFixture(t, root, "alt.binaries.example/primary/.pending-write", "temporary")
	writeArchiveFixture(t, root, "alt.binaries.example/primary/1-10001.jsonl.gz", "oversized range")
	writeArchiveFixture(t, root, "alt.binaries.empty/primary/.pending-write", "temporary")
	writeArchiveFixture(t, root, "alt.binaries.example/secondary/9-9.jsonl.gz", "other provider")

	writeArchiveFixture(t, root, "pilot-v1/primary/alt.binaries.example/15-16.jsonl.gz", "old layout")

	inventory, err := (&Pilot{root: root}).Inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []DatasetInventory{
		{Provider: "primary", Group: "alt.binaries.example", ChunkCount: 3, CoveredPositions: 8, StoredBytes: 17, SavedRanges: []SavedRange{{First: 1, Last: 5}, {First: 10, Last: 12}}},
		{Provider: "secondary", Group: "alt.binaries.example", ChunkCount: 1, CoveredPositions: 1, StoredBytes: 14, SavedRanges: []SavedRange{{First: 9, Last: 9}}},
	}
	if inventory.State != "ready" || !reflect.DeepEqual(inventory.Datasets, want) {
		t.Fatalf("inventory = %+v, want ready with %+v", inventory, want)
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		if inventory.TotalBytes == nil || *inventory.TotalBytes == 0 || inventory.AvailableBytes == nil {
			t.Fatalf("archive filesystem bytes unavailable: %+v", inventory)
		}
	}
}

func TestInventoryRequiresArchiveMarker(t *testing.T) {
	root := t.TempDir()
	pilot := &Pilot{root: root}
	if _, err := pilot.Inventory(t.Context()); !errors.Is(err, ErrArchiveUnavailable) {
		t.Fatalf("inventory without marker: %v", err)
	}
	writeArchiveFixture(t, root, ".nzb-scout-header-archive", "nzb-scout-header-archive-v1")
	inventory, err := pilot.Inventory(t.Context())
	if err != nil || inventory.State != "ready" || inventory.Datasets == nil || len(inventory.Datasets) != 0 {
		t.Fatalf("empty archive inventory = %+v, %v", inventory, err)
	}
}

func writeArchiveFixture(t *testing.T, root, relativePath, data string) {
	t.Helper()
	filename := filepath.Join(root, filepath.FromSlash(relativePath))
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}
