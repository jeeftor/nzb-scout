package headerarchive

import (
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

const timelineChunksPerRequest = 32

// Timeline describes the dates observed in the archived rows read so far.
type Timeline struct {
	EarliestObservedAt time.Time       `json:"earliestObservedAt,omitzero"`
	NewestObservedAt   time.Time       `json:"newestObservedAt,omitzero"`
	Months             []TimelineMonth `json:"months"`
	IndexedChunks      int             `json:"indexedChunks"`
	TotalChunks        int             `json:"totalChunks"`
}

// TimelineMonth counts the saved overview records observed in a UTC month.
type TimelineMonth struct {
	Month       string `json:"month"`
	HeaderCount int64  `json:"headerCount"`
}

type timelineCache struct {
	mu       sync.Mutex
	datasets map[string]map[string]chunkTimeline
}

type chunkTimeline struct {
	file     fs.FileInfo
	earliest time.Time
	newest   time.Time
	months   map[string]int64
}

// Timeline reads existing archive chunks without using NNTP or changing the
// archive. Repeated requests resume after the validated chunks in memory.
func (p *Pilot) Timeline(ctx context.Context, provider, group string) (Timeline, error) {
	var result Timeline
	if !providerPath.MatchString(provider) {
		return result, errors.New("invalid archive provider name")
	}
	if len(group) > 255 || !groupPath.MatchString(group) {
		return result, nntp.ErrInvalidGroup
	}

	p.timeline.mu.Lock()
	defer p.timeline.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	archive, err := os.OpenRoot(p.root)
	if err != nil {
		return result, fmt.Errorf("%w: open archive root: %w", ErrArchiveUnavailable, err)
	}
	defer archive.Close()
	if err := validateMarker(archive); err != nil {
		return result, err
	}

	result.Months = []TimelineMonth{}
	datasetPath := filepath.Join("pilot-v1", provider, group)
	dataset, err := archive.OpenRoot(datasetPath)
	if errors.Is(err, fs.ErrNotExist) {
		delete(p.timeline.datasets, datasetPath)
		return result, nil
	}
	if err != nil {
		return result, fmt.Errorf("open archive group: %w", err)
	}
	defer dataset.Close()
	entries, err := fs.ReadDir(dataset.FS(), ".")
	if err != nil {
		return result, fmt.Errorf("list archive chunks: %w", err)
	}

	cache := p.timeline.datasets[datasetPath]
	if cache == nil {
		cache = make(map[string]chunkTimeline)
		if p.timeline.datasets == nil {
			p.timeline.datasets = make(map[string]map[string]chunkTimeline)
		}
		p.timeline.datasets[datasetPath] = cache
	}

	current := make(map[string]chunkTimeline, len(cache))
	months := make(map[string]int64)
	read := 0
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return Timeline{}, err
		}
		name := entry.Name()
		rangeBounds, ok := parseChunkName(name)
		if !ok {
			continue
		}
		result.TotalChunks++
		if !entry.Type().IsRegular() {
			return Timeline{}, fmt.Errorf("archive chunk %s is not a regular file", name)
		}
		cached, indexed := cache[name]
		if !indexed && read == timelineChunksPerRequest {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return Timeline{}, fmt.Errorf("inspect archive chunk %s: %w", name, err)
		}
		if !indexed || !sameTimelineFile(cached.file, info) {
			if read == timelineChunksPerRequest {
				continue
			}
			header := chunkHeader{Version: 1, Provider: provider, Group: group, bounds: rangeBounds}
			cached, err = readChunkTimeline(ctx, dataset, name, header, info)
			if err != nil {
				return Timeline{}, fmt.Errorf("read dates from archive chunk %s: %w", name, err)
			}
			cache[name] = cached
			read++
		}
		current[name] = cached
		result.IndexedChunks++
		result.EarliestObservedAt = earliestObserved(result.EarliestObservedAt, cached.earliest)
		if cached.newest.After(result.NewestObservedAt) {
			result.NewestObservedAt = cached.newest
		}
		for month, count := range cached.months {
			months[month] += count
		}
	}
	p.timeline.datasets[datasetPath] = current

	for month, count := range months {
		result.Months = append(result.Months, TimelineMonth{Month: month, HeaderCount: count})
	}
	slices.SortFunc(result.Months, func(a, b TimelineMonth) int { return cmp.Compare(a.Month, b.Month) })
	return result, nil
}

func sameTimelineFile(a, b fs.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func earliestObserved(existing, date time.Time) time.Time {
	if !date.IsZero() && (existing.IsZero() || date.Before(existing)) {
		return date
	}
	return existing
}

func readChunkTimeline(ctx context.Context, dataset *os.Root, name string, expected chunkHeader, info fs.FileInfo) (chunkTimeline, error) {
	file, err := dataset.Open(name)
	if err != nil {
		return chunkTimeline{}, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return chunkTimeline{}, err
	}
	if !sameTimelineFile(opened, info) {
		return chunkTimeline{}, errors.New("archive chunk changed before it could be read")
	}
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return chunkTimeline{}, err
	}
	defer compressed.Close()

	decoder := json.NewDecoder(compressed)
	var header chunkHeader
	if err := decoder.Decode(&header); err != nil {
		return chunkTimeline{}, err
	}
	if header != expected {
		return chunkTimeline{}, errors.New("chunk metadata does not match its archive path")
	}
	result := chunkTimeline{file: info, months: make(map[string]int64)}
	previous := header.First - 1
	for {
		if err := ctx.Err(); err != nil {
			return chunkTimeline{}, err
		}
		var article struct {
			Number int64
			Date   time.Time
		}
		err := decoder.Decode(&article)
		if errors.Is(err, io.EOF) {
			// Reading through EOF verifies the checksum before caching these dates.
			return result, nil
		}
		if err != nil {
			return chunkTimeline{}, err
		}
		if article.Number <= previous || article.Number > header.Last || article.Date.IsZero() {
			return chunkTimeline{}, errors.New("invalid overview record in archive chunk")
		}
		previous = article.Number
		date := article.Date.UTC()
		result.earliest = earliestObserved(result.earliest, date)
		if date.After(result.newest) {
			result.newest = date
		}
		result.months[date.Format("2006-01")]++
	}
}
