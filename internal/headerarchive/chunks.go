// Package headerarchive stores reusable NNTP overview records.
package headerarchive

import (
	"cmp"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

const (
	// MaxPositions is the maximum article count for a recent or older run.
	MaxPositions = 1_000_000
	// BatchPositions bounds the size of one independently published chunk.
	BatchPositions = 10_000
)

// ErrArchiveUnavailable means the configured archive root or its marker is unavailable.
var ErrArchiveUnavailable = errors.New("header archive mount or marker is unavailable")

var (
	errNoSavedRange = errors.New("no saved archive range overlaps current provider retention")
	providerPath    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	groupPath       = regexp.MustCompile(`^[A-Za-z0-9_+-]+(\.[A-Za-z0-9_+-]+)*$`)
	active          sync.Map
)

// Progress counts positions and bytes after each durable chunk or reused range.
type Progress struct {
	ScannedPositions int64 `json:"scannedPositions"`
	TargetPositions  int64 `json:"targetPositions"`
	FetchedHeaders   int64 `json:"fetchedHeaders"`
	ReusedPositions  int64 `json:"reusedPositions"`
	StoredBytes      int64 `json:"storedBytes"`
	CheckingSaved    bool  `json:"checkingSaved,omitempty"`
	FetchElapsedMs   int64 `json:"fetchElapsedMs,omitempty"`
	// SkippedFailedPositions counts uncovered positions skipped because an
	// earlier run exhausted its retry budget on them.
	SkippedFailedPositions int64 `json:"skippedFailedPositions,omitempty"`
	// ActiveFirst and ActiveLast bound the article range of the chunk
	// currently being fetched, serialized as strings because article
	// positions can exceed JavaScript's safe integer range. Both are zero
	// when no fetch is in flight.
	ActiveFirst  int64 `json:"activeFirst,omitempty,string"`
	ActiveLast   int64 `json:"activeLast,omitempty,string"`
	retentionGap bool
}

// RunOptions selects a recent or older window, or the full range reported by the provider.
type RunOptions struct {
	Positions    int
	Older        bool
	All          bool
	catchup      bool
	onChunkSaved func(bounds)
	index        *RangeIndex
}

// Validate ensures the run selects one kind of archive range.
func (o RunOptions) Validate() error {
	if o.catchup {
		return nil
	}
	if o.All {
		if o.Older || o.Positions != 0 {
			return errors.New("Choose either Archive all or a bounded archive run.")
		}
		return nil
	}
	if o.Positions < 1 || o.Positions > MaxPositions {
		return errors.New("Choose between 1 and 1,000,000 article positions.")
	}
	return nil
}

type bounds struct {
	First int64 `json:"first"`
	Last  int64 `json:"last"`
}

type chunkHeader struct {
	Version  int    `json:"version"`
	Provider string `json:"provider"`
	Group    string `json:"group"`
	bounds
}

// Run archives a range of the selected group, bounded by the provider snapshot
// taken at start. Completed batches survive failures.
func Run(ctx context.Context, root, providerName, group string, options RunOptions, provider *nntp.Provider, update func(Progress)) error {
	if err := options.Validate(); err != nil {
		return err
	}
	if len(group) > 255 || !groupPath.MatchString(group) {
		return nntp.ErrInvalidGroup
	}
	if !providerPath.MatchString(providerName) {
		return errors.New("invalid archive provider name")
	}

	if provider == nil {
		return errors.New("header archive requires an NNTP provider")
	}
	if update == nil {
		update = func(Progress) {}
	}
	if root == "" {
		return ErrArchiveUnavailable
	}
	archive, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("%w: open archive root: %w", ErrArchiveUnavailable, err)
	}
	defer archive.Close()
	if err := validateMarker(archive); err != nil {
		return err
	}
	datasetPath := archiveDatasetPath(providerName, group)
	key := filepath.Join(root, datasetPath)
	if _, loaded := active.LoadOrStore(key, struct{}{}); loaded {
		return errors.New("a header archive run is already active for this provider and group")
	}
	defer active.Delete(key)

	session, err := provider.Open(ctx)
	if err != nil {
		return fmt.Errorf("open NNTP session: %w", err)
	}
	defer session.Close()
	first, last, err := session.Group(group)
	if err != nil {
		return fmt.Errorf("read newsgroup bounds: %w", err)
	}
	if first == 0 {
		update(Progress{})
		return nil
	}
	needsSaved := options.Older || options.catchup
	if !needsSaved {
		if err := archive.MkdirAll(datasetPath, 0o700); err != nil {
			return fmt.Errorf("prepare header archive group: %w", err)
		}
	}
	dataset, err := archive.OpenRoot(datasetPath)
	if needsSaved && errors.Is(err, fs.ErrNotExist) {
		return errNoSavedRange
	}
	if err != nil {
		return fmt.Errorf("open header archive group: %w", err)
	}
	defer dataset.Close()

	// The range index is a derived cache on local storage. Reconcile it with
	// this dataset's chunk files and remember which ranges exhausted retries.
	var failed []bounds
	if options.index != nil {
		files, err := datasetChunkFiles(ctx, dataset)
		if err != nil {
			return err
		}
		if err := options.index.Reconcile(ctx, providerName, group, files); err != nil {
			return fmt.Errorf("reconcile header archive index: %w", err)
		}
		failed, err = options.index.FailedRanges(ctx, providerName, group, bounds{First: 1, Last: math.MaxInt64})
		if err != nil {
			return fmt.Errorf("read failed archive ranges: %w", err)
		}
	}

	header := chunkHeader{Version: 1, Provider: providerName, Group: group}
	target := bounds{First: first, Last: last}
	var retentionGap bool
	switch {
	case options.catchup:
		target, retentionGap, err = catchupTarget(ctx, dataset, header, target)
	case options.Older:
		target, err = olderTarget(ctx, dataset, header, target, int64(options.Positions))
	case !options.All:
		target.First = max(first, last-int64(options.Positions)+1)
	}
	if err != nil {
		return err
	}
	if target.First == 0 {
		update(Progress{})
		return nil
	}

	progress := Progress{TargetPositions: target.Last - target.First + 1, retentionGap: retentionGap}
	var covered []bounds
	if !options.catchup {
		progress.CheckingSaved = true
		update(progress)
		verified := func(reused int64) {
			progress.ReusedPositions += reused
			update(progress)
		}
		if options.index != nil {
			covered, err = coveredRangesIndexed(ctx, dataset, options.index, providerName, group, header, target, verified)
		} else {
			covered, err = coveredRanges(ctx, dataset, header, target, verified)
		}
		progress.CheckingSaved = false
	}
	update(progress)
	if err != nil {
		return err
	}

	ascending := options.All || options.catchup
	gaps := uncoveredRanges(target, covered)
	if len(failed) > 0 {
		gaps, progress.SkippedFailedPositions = subtractFailed(gaps, failed)
	}
	if !ascending {
		slices.Reverse(gaps)
	}
	update(progress)
	fetchStarted := time.Now()
	overview := func(first, last int64, visit func(nntp.Overview) error) error {
		return session.Overview(first, last, visit)
	}
	// The deferred clear keeps the reported range accurate when a run ends,
	// cancels, or fails, including while a chunk is retrying in place.
	err = func() error {
		defer func() {
			if progress.ActiveFirst != 0 || progress.ActiveLast != 0 {
				progress.ActiveFirst, progress.ActiveLast = 0, 0
				update(progress)
			}
		}()
		for _, gap := range gaps {
			for {
				if err := ctx.Err(); err != nil {
					return err
				}
				header.bounds = gap
				if ascending {
					header.Last = gap.First + min(BatchPositions-1, gap.Last-gap.First)
				} else {
					header.First = max(gap.First, gap.Last-BatchPositions+1)
				}
				progress.ActiveFirst, progress.ActiveLast = header.First, header.Last
				update(progress)
				count, size, err := fetchChunk(ctx, dataset, header, provider, &session, overview)
				if err != nil {
					if options.index != nil && errors.Is(err, errChunkRetriesExhausted) {
						if markErr := options.index.MarkFailed(ctx, providerName, group, header.bounds, err); markErr != nil {
							return fmt.Errorf("%w (also failed to record the range in the archive index: %v)", err, markErr)
						}
					}
					return err
				}
				if options.index != nil {
					if info, statErr := dataset.Stat(chunkName(header.bounds)); statErr == nil {
						if markErr := options.index.MarkSaved(ctx, providerName, group, header.bounds, info.Size(), info.ModTime().UnixNano()); markErr != nil {
							return fmt.Errorf("record saved archive range: %w", markErr)
						}
					}
				}
				if options.onChunkSaved != nil {
					options.onChunkSaved(header.bounds)
				}
				progress.ScannedPositions += header.Last - header.First + 1
				progress.FetchedHeaders += count
				progress.StoredBytes += size
				progress.FetchElapsedMs = time.Since(fetchStarted).Milliseconds()
				update(progress)
				if header.bounds == gap {
					break
				}
				if ascending {
					gap.First = header.Last + 1
				} else {
					gap.Last = header.First - 1
				}
			}
		}
		return nil
	}()
	return err
}

func uncoveredRanges(target bounds, covered []bounds) []bounds {
	var gaps []bounds
	coveredThrough := target.First - 1
	for _, batch := range covered {
		if batch.First-1 > coveredThrough {
			gaps = append(gaps, bounds{First: coveredThrough + 1, Last: batch.First - 1})
		}
		coveredThrough = min(batch.Last, target.Last)
	}
	if coveredThrough < target.Last {
		gaps = append(gaps, bounds{First: coveredThrough + 1, Last: target.Last})
	}
	return gaps
}

func archiveDatasetPath(provider, group string) string {
	return path.Join(group, provider)
}

func validateMarker(archive *os.Root) error {
	const (
		name     = ".nzb-scout-header-archive"
		expected = "nzb-scout-header-archive-v1"
	)
	info, err := archive.Lstat(name)
	if err != nil {
		return fmt.Errorf("%w: inspect archive marker: %w", ErrArchiveUnavailable, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: archive marker must be a regular file", ErrArchiveUnavailable)
	}
	marker, err := archive.Open(name)
	if err != nil {
		return fmt.Errorf("%w: open archive marker: %w", ErrArchiveUnavailable, err)
	}
	defer marker.Close()
	value, err := io.ReadAll(io.LimitReader(marker, int64(len(expected)+2)))
	if err != nil {
		return fmt.Errorf("%w: read archive marker: %w", ErrArchiveUnavailable, err)
	}
	if string(value) != expected && string(value) != expected+"\n" {
		return fmt.Errorf("%w: invalid archive marker", ErrArchiveUnavailable)
	}
	return nil
}

type savedRange struct {
	bounds
	name      string
	validated bool
}

func savedRanges(ctx context.Context, dataset *os.Root, target bounds) ([]savedRange, error) {
	entries, err := fs.ReadDir(dataset.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("list archived ranges: %w", err)
	}
	var saved []savedRange
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, ok := parseChunkName(entry.Name())
		if ok && batch.Last >= target.First && batch.First <= target.Last {
			saved = append(saved, savedRange{bounds: batch, name: entry.Name()})
		}
	}
	return saved, nil
}

func olderTarget(ctx context.Context, dataset *os.Root, identity chunkHeader, available bounds, positions int64) (bounds, error) {
	saved, err := savedRanges(ctx, dataset, available)
	if err != nil {
		return bounds{}, err
	}
	if len(saved) == 0 {
		return bounds{}, errNoSavedRange
	}
	slices.SortFunc(saved, func(left, right savedRange) int { return cmp.Compare(right.Last, left.Last) })
	boundary := saved[0]
	for _, batch := range saved[1:] {
		if batch.Last < boundary.First-1 {
			break
		}
		if batch.First < boundary.First {
			boundary = batch
		}
	}
	// Completed names locate the boundary without decompressing the entire
	// archive. Check the boundary itself and batches reused in the new window.
	if err := validateSavedRange(dataset, identity, boundary.name, boundary.bounds); err != nil {
		return bounds{}, err
	}
	if boundary.First <= available.First {
		return bounds{}, nil
	}
	return bounds{First: max(available.First, boundary.First-positions), Last: boundary.First - 1}, nil
}

func coveredRanges(ctx context.Context, dataset *os.Root, identity chunkHeader, target bounds, verified func(int64)) ([]bounds, error) {
	saved, err := savedRanges(ctx, dataset, target)
	if err != nil {
		return nil, err
	}
	return mergeSavedRanges(ctx, dataset, nil, "", "", identity, saved, target, verified)
}

// coveredRangesIndexed plans coverage from the range index. Chunks the index
// already validated are trusted without decompressing them again.
func coveredRangesIndexed(ctx context.Context, dataset *os.Root, index *RangeIndex, provider, group string, identity chunkHeader, target bounds, verified func(int64)) ([]bounds, error) {
	rows, err := index.SavedRanges(ctx, provider, group, target)
	if err != nil {
		return nil, err
	}
	saved := make([]savedRange, 0, len(rows))
	for _, row := range rows {
		saved = append(saved, savedRange{bounds: row.bounds, name: row.file, validated: row.validated})
	}
	return mergeSavedRanges(ctx, dataset, index, provider, group, identity, saved, target, verified)
}

func mergeSavedRanges(ctx context.Context, dataset *os.Root, index *RangeIndex, provider, group string, identity chunkHeader, saved []savedRange, target bounds, verified func(int64)) ([]bounds, error) {
	slices.SortFunc(saved, func(left, right savedRange) int { return cmp.Compare(left.First, right.First) })
	var merged []bounds
	coveredThrough := target.First - 1
	for _, batch := range saved {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !batch.validated {
			if err := validateSavedRange(dataset, identity, batch.name, batch.bounds); err != nil {
				return nil, err
			}
			if index != nil {
				if err := index.MarkValidated(ctx, provider, group, batch.bounds); err != nil {
					return nil, err
				}
			}
		}
		if len(merged) > 0 && batch.First-1 <= merged[len(merged)-1].Last {
			merged[len(merged)-1].Last = max(merged[len(merged)-1].Last, batch.Last)
		} else {
			merged = append(merged, batch.bounds)
		}
		last := min(batch.Last, target.Last)
		if last > coveredThrough {
			verified(last - max(coveredThrough, batch.First-1))
			coveredThrough = last
		}
	}
	return merged, nil
}

func validateSavedRange(dataset *os.Root, identity chunkHeader, name string, batch bounds) error {
	info, err := dataset.Lstat(name)
	if err != nil {
		return fmt.Errorf("inspect archive chunk %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("archive chunk %s is not a regular file", name)
	}
	identity.bounds = batch
	if err := verifyChunk(dataset, name, identity); err != nil {
		return fmt.Errorf("validate archive chunk %s: %w", name, err)
	}
	return nil
}

func chunkName(batch bounds) string {
	return fmt.Sprintf("%d-%d.jsonl.gz", batch.First, batch.Last)
}

func parseChunkName(name string) (bounds, bool) {
	stem, hasSuffix := strings.CutSuffix(name, ".jsonl.gz")
	firstText, lastText, hasSeparator := strings.Cut(stem, "-")
	first, firstErr := strconv.ParseInt(firstText, 10, 64)
	last, lastErr := strconv.ParseInt(lastText, 10, 64)
	batch := bounds{First: first, Last: last}
	return batch, hasSuffix && hasSeparator && firstErr == nil && lastErr == nil &&
		first > 0 && last >= first && last-first < BatchPositions && chunkName(batch) == name
}

func verifyChunk(dataset *os.Root, name string, expected chunkHeader) error {
	file, err := dataset.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer compressed.Close()
	var header chunkHeader
	if err := json.NewDecoder(compressed).Decode(&header); err != nil {
		return err
	}
	if header != expected {
		return errors.New("chunk metadata does not match its archive path")
	}
	// Reaching EOF checks the gzip checksum, including the metadata record.
	_, err = io.Copy(io.Discard, compressed)
	return err
}

// errChunkRetriesExhausted marks a batch that spent its whole NNTP retry budget.
// The run records the range as failed so later runs skip it.
var errChunkRetriesExhausted = errors.New("NNTP retry budget exhausted")

// Transient NNTP failures retry a batch on a fresh session with exponential
// backoff. These bounds keep a flapping provider from killing a long run while
// still failing a dead one in bounded time. Tests shrink them.
var (
	chunkRetryBudget     = 30 * time.Minute
	chunkRetryMinBackoff = 10 * time.Second
	chunkRetryMaxBackoff = 5 * time.Minute
)

// fetchChunk publishes one batch, retrying transient NNTP failures on a fresh
// session until the retry budget is spent. Non-transient errors return wrapped
// with the batch bounds.
func fetchChunk(ctx context.Context, dataset *os.Root, header chunkHeader, provider *nntp.Provider, session **nntp.Session, read func(int64, int64, func(nntp.Overview) error) error) (int64, int64, error) {
	deadline := time.Now().Add(chunkRetryBudget)
	backoff := chunkRetryMinBackoff
	sessionLive := true
	for {
		var count, size int64
		var err error
		if sessionLive {
			count, size, err = publishChunk(ctx, dataset, header, read)
		} else {
			(*session).Close()
			next, openErr := provider.Open(ctx)
			if openErr == nil {
				_, _, openErr = next.Group(header.Group)
				if openErr == nil {
					*session = next
					sessionLive = true
					continue
				}
				next.Close()
			}
			err = openErr
		}
		if err == nil {
			return count, size, nil
		}
		wrapped := fmt.Errorf("archive article positions %d to %d: %w", header.First, header.Last, err)
		if ctx.Err() != nil || !nntp.IsTransient(err) {
			return 0, 0, wrapped
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0, 0, fmt.Errorf("archive article positions %d to %d: %w: NNTP stayed unavailable for %s: %w", header.First, header.Last, errChunkRetriesExhausted, chunkRetryBudget, err)
		}
		sessionLive = false
		select {
		case <-ctx.Done():
			return 0, 0, ctx.Err()
		case <-time.After(min(backoff, remaining)):
		}
		backoff = min(backoff*2, chunkRetryMaxBackoff)
	}
}

func publishChunk(ctx context.Context, dataset *os.Root, header chunkHeader, read func(int64, int64, func(nntp.Overview) error) error) (int64, int64, error) {
	temporary := ".pending-" + rand.Text()
	file, err := dataset.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, 0, err
	}
	defer dataset.Remove(temporary)
	defer file.Close()

	compressed := gzip.NewWriter(file)
	encoder := json.NewEncoder(compressed)
	if err := encoder.Encode(header); err != nil {
		return 0, 0, err
	}
	var count int64
	if err := read(header.First, header.Last, func(article nntp.Overview) error {
		if err := encoder.Encode(article); err != nil {
			return err
		}
		count++
		return nil
	}); err != nil {
		return 0, 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	if err := compressed.Close(); err != nil {
		return 0, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		return 0, 0, err
	}
	if err := file.Sync(); err != nil {
		return 0, 0, err
	}
	if err := file.Close(); err != nil {
		return 0, 0, err
	}

	// A hard link publishes a complete inode and cannot replace an existing chunk.
	if err := dataset.Link(temporary, chunkName(header.bounds)); err != nil {
		return 0, 0, err
	}
	directory, err := dataset.Open(".")
	if err != nil {
		return 0, 0, err
	}
	defer directory.Close()
	if err := directory.Sync(); err != nil {
		return 0, 0, err
	}
	return count, info.Size(), nil
}
