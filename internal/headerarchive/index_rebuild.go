package headerarchive

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// RebuildProgress counts verified batches in the rebuild snapshot.
type RebuildProgress struct {
	RebuildBatches      int64 `json:"rebuildBatches,omitempty"`
	RebuildTotalBatches int64 `json:"rebuildTotalBatches,omitempty"`
}

type oldIndexBatch struct {
	stamp chunkStamp
	rows  int64
}

type rebuildDataset struct {
	indexDataset
	chunks []indexChunk
	old    map[string]oldIndexBatch
}

// Rebuild creates a verified compact index without writing to the legacy database.
func (i *ArchiveIndex) Rebuild(ctx context.Context, progress func(RebuildProgress)) error {
	if !i.importMu.TryLock() {
		return ErrIndexBusy
	}
	defer i.importMu.Unlock()

	old, err := i.open(ctx, false)
	if err != nil {
		return err
	}
	if old == nil {
		return ErrIndexNotLegacy
	}
	defer old.Close()
	if old.format != legacyIndexFormat {
		return ErrIndexNotLegacy
	}
	prior, err := legacyRebuildLedger(ctx, old)
	if err != nil {
		return err
	}

	archive, err := os.OpenRoot(i.archiveRoot)
	if err != nil {
		return fmt.Errorf("%w: open archive root: %w", ErrArchiveUnavailable, err)
	}
	defer archive.Close()
	if err := validateMarker(archive); err != nil {
		return err
	}
	plan, err := planCompactRebuild(ctx, archive, prior)
	if err != nil {
		return err
	}
	var status RebuildProgress
	for _, dataset := range plan {
		status.RebuildTotalBatches += int64(len(dataset.chunks))
	}
	if progress != nil {
		progress(status)
	}

	// A private local directory keeps SQLite journals out of the active index
	// paths. A restart ignores staged files from an interrupted process.
	staging, err := os.MkdirTemp(i.dataDir, ".header-index-build-")
	if err != nil {
		return fmt.Errorf("stage compact header index: %w", err)
	}
	defer os.RemoveAll(staging)
	staged := filepath.Join(staging, compactIndexFilename)
	compact, err := openIndex(ctx, staged, compactIndexFormat, true, false)
	if err != nil {
		return err
	}
	defer compact.Close()
	for _, dataset := range plan {
		if err := rebuildGroup(ctx, archive, compact, dataset, func() {
			status.RebuildBatches++
			if progress != nil {
				progress(status)
			}
		}); err != nil {
			return err
		}
	}
	var check string
	if err := compact.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&check); err != nil {
		return fmt.Errorf("check compact header index: %w", err)
	}
	if check != "ok" {
		return fmt.Errorf("compact header index integrity check: %s", check)
	}

	// Check the archive once more before publishing. New batches are fine and
	// will be picked up by the next import, but the snapshot cannot lose files.
	if err := validateRebuildSnapshot(ctx, i.archiveRoot, archive, plan); err != nil {
		return err
	}
	// Keep the copy and publication serialized with live ledger operations.
	if i.archiveRanges != nil {
		i.archiveRanges.mu.Lock()
		defer i.archiveRanges.mu.Unlock()
	}
	if err := preserveRangeLedger(ctx, old, compact); err != nil {
		return err
	}
	if err := compact.Close(); err != nil {
		return fmt.Errorf("close compact header index: %w", err)
	}
	return publishCompactIndex(ctx, staged, i.dataDir)
}

func legacyRebuildLedger(ctx context.Context, db *indexDatabase) (map[indexDataset]map[string]oldIndexBatch, error) {
	rows, err := db.QueryContext(ctx, `
SELECT provider, newsgroup, filename, size, modified_ns, header_count FROM indexed_chunks`)
	if err != nil {
		return nil, fmt.Errorf("read legacy header ledger: %w", err)
	}
	defer rows.Close()
	ledger := make(map[indexDataset]map[string]oldIndexBatch)
	for rows.Next() {
		var dataset indexDataset
		var filename string
		var chunk oldIndexBatch
		if err := rows.Scan(&dataset.provider, &dataset.group, &filename, &chunk.stamp.size, &chunk.stamp.modifiedNS, &chunk.rows); err != nil {
			return nil, fmt.Errorf("read legacy header batch: %w", err)
		}
		if ledger[dataset] == nil {
			ledger[dataset] = make(map[string]oldIndexBatch)
		}
		ledger[dataset][filename] = chunk
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read legacy header ledger: %w", err)
	}
	return ledger, nil
}

func planCompactRebuild(ctx context.Context, archive *os.Root, prior map[indexDataset]map[string]oldIndexBatch) ([]rebuildDataset, error) {
	var plan []rebuildDataset
	err := eachArchiveDataset(ctx, archive.FS(), func(key indexDataset) error {
		dataset, err := archive.OpenRoot(archiveDatasetPath(key.provider, key.group))
		if err != nil {
			return fmt.Errorf("open group during rebuild: %w", err)
		}
		defer dataset.Close()
		chunks, err := listIndexChunks(ctx, dataset)
		if err != nil {
			return err
		}
		old := prior[key]
		var accounted int
		for _, chunk := range chunks {
			if previous, ok := old[chunk.name]; ok {
				if previous.stamp != indexChunkStamp(chunk.info) {
					return fmt.Errorf("%w: previously indexed batch %s changed", ErrIndexDiverged, chunk.name)
				}
				accounted++
			}
		}
		if accounted != len(old) {
			return fmt.Errorf("%w: %d indexed batches missing from %s/%s", ErrIndexDiverged, len(old)-accounted, key.group, key.provider)
		}
		delete(prior, key)
		if len(chunks) != 0 {
			plan = append(plan, rebuildDataset{indexDataset: key, chunks: chunks, old: old})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for key := range prior {
		return nil, fmt.Errorf("%w: indexed dataset %s/%s missing from archive", ErrIndexDiverged, key.group, key.provider)
	}
	return plan, nil
}

func rebuildGroup(ctx context.Context, archive *os.Root, db *indexDatabase, source rebuildDataset, update func()) error {
	dataset, err := archive.OpenRoot(archiveDatasetPath(source.provider, source.group))
	if err != nil {
		return fmt.Errorf("open group during rebuild: %w", err)
	}
	defer dataset.Close()
	for _, chunk := range source.chunks {
		header := chunkHeader{Version: 1, Provider: source.provider, Group: source.group, bounds: chunk.bounds}
		count, err := insertIndexChunk(ctx, db, dataset, chunk, header)
		if err != nil {
			return fmt.Errorf("rebuild archive chunk %s: %w", chunk.name, err)
		}
		if old, ok := source.old[chunk.name]; ok && old.rows != count {
			return fmt.Errorf("%w: indexed row count changed in %s", ErrIndexDiverged, chunk.name)
		}
		update()
	}
	return nil
}

func validateRebuildSnapshot(ctx context.Context, archivePath string, archive *os.Root, plan []rebuildDataset) error {
	active, err := os.Stat(archivePath)
	if err != nil {
		return fmt.Errorf("%w: inspect archive mount: %w", ErrArchiveUnavailable, err)
	}
	original, err := archive.Stat(".")
	if err != nil || !os.SameFile(active, original) {
		return fmt.Errorf("%w: archive mount changed during rebuild", ErrArchiveUnavailable)
	}
	if err := validateMarker(archive); err != nil {
		return err
	}
	for _, source := range plan {
		dir := archiveDatasetPath(source.provider, source.group)
		for _, chunk := range source.chunks {
			if err := ctx.Err(); err != nil {
				return err
			}
			current, err := archive.Lstat(filepath.Join(dir, chunk.name))
			if err != nil {
				return fmt.Errorf("%w: verify rebuilt chunk %s: %w", ErrIndexDiverged, chunk.name, err)
			}
			if !sameTimelineFile(current, chunk.info) {
				return fmt.Errorf("%w: chunk %s changed before publication", ErrIndexDiverged, chunk.name)
			}
		}
	}
	return nil
}

// The staged SQLite connection is closed and used rollback journaling, so
// the whole database lives in this file. A hard link publishes it without
// ever replacing an existing file. Losing the link after a machine failure
// leaves the separate original index available.
func publishCompactIndex(ctx context.Context, staged, dataDir string) error {
	file, err := os.OpenFile(staged, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open rebuilt header index: %w", err)
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return fmt.Errorf("sync rebuilt header index: %w", err)
	}
	dir, err := os.Open(dataDir)
	if err != nil {
		return fmt.Errorf("open index directory: %w", err)
	}
	defer dir.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Link(staged, filepath.Join(dataDir, compactIndexFilename)); err != nil {
		return fmt.Errorf("publish compact header index: %w", err)
	}
	// Publication committed at the link. A directory sync failure must not
	// report a rollback or remove the file readers can already see.
	_ = dir.Sync()
	return nil
}
