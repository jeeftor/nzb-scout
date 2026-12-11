package headerarchive

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nntp"
)

func TestVisitMatchingOverviewReadsCommittedLegacyAndCompactHeaders(t *testing.T) {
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
			index := NewIndexPilot(ctx, pilot.root, dir, nil)
			if groups, err := index.SearchableGroups(ctx, indexTestProvider); err != nil || len(groups) != 0 {
				t.Fatalf("searchability without an index = %v, %v", groups, err)
			}

			db, err := openIndex(ctx, filepath.Join(dir, format.file), format.version, true, true)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			when := time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)
			newer := indexArticle(2, when, "café %_ followup")
			older := indexArticle(3, when.Add(-time.Hour), "=?UTF-8?Q?CAF=C3=89_=25=5F?=")
			unmatched := indexArticle(1, when, "café but no wildcard characters")
			writeTimelineChunk(t, dataset, bounds{1, 2}, unmatched, newer)
			writeTimelineChunk(t, dataset, bounds{3, 9}, older)
			groups := []string{indexTestGroup}
			if err := index.index.Import(ctx, indexTestProvider, indexTestGroup, nil); err != nil {
				t.Fatal(err)
			}
			if groups, err := index.SearchableGroups(ctx, indexTestProvider); err != nil || !slices.Equal(groups, []string{indexTestGroup}) {
				t.Fatalf("searchable groups = %v, %v", groups, err)
			}
			var matches []nntp.Overview
			add := func(_ string, item nntp.Overview) error { matches = append(matches, item); return nil }
			var progress domain.ArchiveScanProgress
			count, err := index.VisitMatchingOverview(ctx, indexTestProvider, groups, "CAFÉ %_", 2, domain.DefaultDirectWorkers, add, func(state domain.ArchiveScanProgress) {
				progress = state
				if state.Scanned == 0 {
					// A fresh commit is searchable in the next search, across all workers.
					writeTimelineChunk(t, dataset, bounds{10, 10}, indexArticle(10, when, "café %_ new"))
					if err := index.index.Import(ctx, indexTestProvider, indexTestGroup, nil); err != nil {
						t.Fatal(err)
					}
				}
			})
			slices.SortFunc(matches, func(a, b nntp.Overview) int { return a.Date.Compare(b.Date) })
			if progress.Scanned != 3 || progress.Total != 3 || len(progress.Workers) != 2 || progress.Workers[1].Scanned != 1 {
				t.Fatalf("scan progress counts header rows and skips missing positions: %+v", progress)
			}
			if err != nil || count != 2 || !slices.Equal(matches, []nntp.Overview{older, newer}) {
				t.Fatalf("full overview = %+v, %d, %v", matches, count, err)
			}
			matches = nil
			count, err = index.VisitMatchingOverview(ctx, indexTestProvider, groups, "CAFÉ %_", 1, domain.DefaultDirectWorkers, add, nil)
			if !errors.Is(err, ErrTooManyIndexMatches) || count != 1 || len(matches) != 1 {
				t.Fatalf("bound overview lookup = %+v, %d, %v", matches, count, err)
			}
			cancellable, cancel := context.WithCancel(ctx)
			defer cancel()
			count, err = index.VisitMatchingOverview(cancellable, indexTestProvider, groups, "CAFÉ %_", 10, domain.DefaultDirectWorkers, func(string, nntp.Overview) error {
				cancel()
				return nil
			}, nil)
			if !errors.Is(err, context.Canceled) || count != 1 {
				t.Fatalf("cancelled overview lookup = %d, %v", count, err)
			}
		})
	}
}
