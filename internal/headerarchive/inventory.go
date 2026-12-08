package headerarchive

import (
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"os"
	"slices"
)

// Inventory describes the validated archive mount and its saved datasets.
type Inventory struct {
	State          string             `json:"state"`
	AvailableBytes *uint64            `json:"availableBytes,omitempty"`
	TotalBytes     *uint64            `json:"totalBytes,omitempty"`
	Datasets       []DatasetInventory `json:"datasets"`
}

// DatasetInventory summarizes the completed chunks on disk for one provider and group.
type DatasetInventory struct {
	Provider         string `json:"provider"`
	Group            string `json:"group"`
	ChunkCount       int64  `json:"chunkCount"`
	CoveredPositions int64  `json:"coveredPositions"`
	StoredBytes      int64  `json:"storedBytes"`
}

// Inventory reads filesystem metadata without opening or validating chunk contents.
func (p *Pilot) Inventory(ctx context.Context) (Inventory, error) {
	if err := ctx.Err(); err != nil {
		return Inventory{}, err
	}
	archive, err := os.OpenRoot(p.root)
	if err != nil {
		return Inventory{}, fmt.Errorf("%w: open archive root: %w", ErrArchiveUnavailable, err)
	}
	defer archive.Close()
	if err := validateMarker(archive); err != nil {
		return Inventory{}, err
	}

	inventory := Inventory{State: "ready", Datasets: []DatasetInventory{}}
	inventory.TotalBytes, inventory.AvailableBytes = inventoryDiskBytes(archive)
	filesystem := archive.FS()
	groups, err := fs.ReadDir(filesystem, ".")
	if err != nil {
		return Inventory{}, fmt.Errorf("list archive groups: %w", err)
	}
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return Inventory{}, err
		}
		if !group.IsDir() || len(group.Name()) > 255 || !groupPath.MatchString(group.Name()) {
			continue
		}
		providers, err := fs.ReadDir(filesystem, group.Name())
		if err != nil {
			return Inventory{}, fmt.Errorf("list archive providers: %w", err)
		}
		for _, provider := range providers {
			if !provider.IsDir() || !providerPath.MatchString(provider.Name()) {
				continue
			}
			dataset := DatasetInventory{Provider: provider.Name(), Group: group.Name()}
			if err := inventoryDataset(ctx, filesystem, archiveDatasetPath(dataset.Provider, dataset.Group), &dataset); err != nil {
				return Inventory{}, err
			}
			if dataset.ChunkCount > 0 {
				inventory.Datasets = append(inventory.Datasets, dataset)
			}
		}
	}
	return inventory, nil
}

func inventoryDataset(ctx context.Context, filesystem fs.FS, dir string, dataset *DatasetInventory) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := fs.ReadDir(filesystem, dir)
	if err != nil {
		return fmt.Errorf("list archive chunks: %w", err)
	}
	var ranges []bounds
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch, ok := parseChunkName(entry.Name())
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("inspect archive chunk: %w", err)
		}
		ranges = append(ranges, batch)
		dataset.ChunkCount++
		dataset.StoredBytes += info.Size()
	}

	slices.SortFunc(ranges, func(left, right bounds) int { return cmp.Compare(left.First, right.First) })
	var coveredThrough int64
	for _, batch := range ranges {
		if batch.Last > coveredThrough {
			dataset.CoveredPositions += batch.Last - max(batch.First-1, coveredThrough)
			coveredThrough = batch.Last
		}
	}
	return nil
}
