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
	Provider         string       `json:"provider"`
	Group            string       `json:"group"`
	ChunkCount       int64        `json:"chunkCount"`
	CoveredPositions int64        `json:"coveredPositions"`
	StoredBytes      int64        `json:"storedBytes"`
	SavedRanges      []SavedRange `json:"savedRanges"`
}

// SavedRange is an inclusive span of provider article positions covered by completed batches.
type SavedRange struct {
	First int64 `json:"first,string"`
	Last  int64 `json:"last,string"`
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
	err = eachArchiveDataset(ctx, filesystem, func(key indexDataset) error {
		dataset := DatasetInventory{Provider: key.provider, Group: key.group}
		if err := inventoryDataset(ctx, filesystem, archiveDatasetPath(dataset.Provider, dataset.Group), &dataset); err != nil {
			return err
		}
		if dataset.ChunkCount > 0 {
			inventory.Datasets = append(inventory.Datasets, dataset)
		}
		return nil
	})
	if err != nil {
		return Inventory{}, err
	}
	return inventory, nil
}

func eachArchiveDataset(ctx context.Context, filesystem fs.FS, visit func(indexDataset) error) error {
	groups, err := fs.ReadDir(filesystem, ".")
	if err != nil {
		return fmt.Errorf("list archive groups: %w", err)
	}
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !group.IsDir() || len(group.Name()) > 255 || !groupPath.MatchString(group.Name()) {
			continue
		}
		providers, err := fs.ReadDir(filesystem, group.Name())
		if err != nil {
			return fmt.Errorf("list archive providers: %w", err)
		}
		for _, provider := range providers {
			if !provider.IsDir() || !providerPath.MatchString(provider.Name()) {
				continue
			}
			if err := visit(indexDataset{provider: provider.Name(), group: group.Name()}); err != nil {
				return err
			}
		}
	}
	return nil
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
	for _, batch := range ranges {
		saved := dataset.SavedRanges
		if len(saved) > 0 && batch.First-1 <= saved[len(saved)-1].Last {
			last := &saved[len(saved)-1]
			last.Last = max(last.Last, batch.Last)
		} else {
			dataset.SavedRanges = append(saved, SavedRange{First: batch.First, Last: batch.Last})
		}
	}
	for _, batch := range dataset.SavedRanges {
		dataset.CoveredPositions += batch.Last - batch.First + 1
	}
	return nil
}
