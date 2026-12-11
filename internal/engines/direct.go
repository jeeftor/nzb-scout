package engines

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/nzb"
)

const maxDirectDateProbes = 256

// Direct searches archived and live overview records and builds NZBs from matching articles.
type Direct struct {
	provider *nntp.Provider
	settings config.Engine
	cache    nzb.Cache
	index    *headerarchive.IndexPilot
}

// NewDirect creates a direct search adapter using a shared provider, NZB cache and optional archive index.
func NewDirect(provider *nntp.Provider, settings config.Engine, cache nzb.Cache, index *headerarchive.IndexPilot) *Direct {
	return &Direct{provider: provider, settings: settings, cache: cache, index: index}
}

// Name returns the engine name exposed through the API.
func (*Direct) Name() string { return "directsearch" }

// Validate reports whether the query supplies the groups and inputs required for Direct search.
func (d *Direct) Validate(query domain.Query) error {
	if len(d.groups(query.Groups)) == 0 {
		return errors.New("direct search needs a newsgroup")
	}
	if strings.TrimSpace(query.Header) == "" {
		return errors.New("direct search needs a header")
	}
	if query.Date == "" {
		if d.index == nil {
			return errors.New("Direct search needs indexed headers or a post date.")
		}
		return nil
	}
	_, _, err := d.window(query.Date)
	return err
}

func (d *Direct) groups(requested []string) []string {
	if len(requested) != 0 {
		return requested
	}
	return d.settings.Groups
}

// Test verifies that the configured provider accepts a connection.
func (d *Direct) Test(ctx context.Context) error { return d.provider.Test(ctx) }

// Search searches selected groups and caches generated NZBs.
func (d *Direct) Search(ctx context.Context, query domain.Query, progress func(int64, int64)) ([]domain.Result, error) {
	if query.Date == "" {
		return d.SearchArchive(ctx, query, func(state domain.ArchiveScanProgress) {
			if progress != nil {
				progress(state.Scanned, state.Total)
			}
		})
	}
	if err := d.Validate(query); err != nil {
		return nil, err
	}
	if d.settings.Step < 1 || d.settings.Connections < 1 {
		return nil, errors.New("direct search requires positive batch and connection limits")
	}
	windowStart, windowEnd, _ := d.window(query.Date)
	ranges, total, err := d.plan(ctx, d.groups(query.Groups), windowStart, windowEnd)
	if err != nil {
		return nil, err
	}
	if len(ranges) == 0 {
		return nil, nil
	}
	var progressMu sync.Mutex
	var scanned int64
	lastEvent := time.Now()
	if progress != nil {
		progress(0, total)
	}
	advance := func(positions int64) {
		if progress == nil {
			return
		}
		progressMu.Lock()
		defer progressMu.Unlock()
		scanned += positions
		if scanned == total || time.Since(lastEvent) >= 150*time.Millisecond {
			lastEvent = time.Now()
			progress(scanned, total)
		}
	}

	header := strings.ToLower(query.Header)
	var postsByGroup [][]*directPost
	budget := nzb.MaxSize / 4
	for _, selected := range ranges {
		matches := directMatches{posts: make(map[directPostKey]*directPost), remaining: budget}
		visit := func(item nntp.Overview) error {
			if item.Date.Before(windowStart) || item.Date.After(windowEnd) {
				return nil
			}
			return matches.add(header, item)
		}
		if err := d.scan(ctx, selected, visit, advance); err != nil {
			return nil, err
		}
		budget = matches.remaining
		postsByGroup = append(postsByGroup, matches.ordered())
	}
	var results []domain.Result
	for index, posts := range postsByGroup {
		candidates, err := d.buildResults(ctx, query, ranges[index].group, posts)
		if err != nil {
			return nil, err
		}
		results = append(results, candidates...)
	}
	return results, nil
}

// FetchNZB loads the descriptor generated during the overview scan.
func (d *Direct) FetchNZB(ctx context.Context, result domain.Result) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return d.cache.Read(result.Ref)
}

func (d *Direct) window(value string) (time.Time, time.Time, error) {
	const maxHours = int64(math.MaxInt64) / int64(time.Hour)
	back, forward := int64(d.settings.HoursBack), int64(d.settings.HoursForward)
	if back < 0 || back > maxHours || forward < 0 || forward > maxHours {
		return time.Time{}, time.Time{}, errors.New("direct search date offsets are out of range")
	}
	for _, layout := range []string{time.DateOnly, "02.01.2006", time.RFC3339} {
		if date, err := time.Parse(layout, value); err == nil {
			end := date
			if layout != time.RFC3339 {
				end = end.AddDate(0, 0, 1)
			}
			return date.Add(-time.Duration(back) * time.Hour), end.Add(time.Duration(forward) * time.Hour), nil
		}
	}
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		date := time.Unix(int64(seconds), 0).UTC()
		return date.Add(-time.Duration(back) * time.Hour), date.Add(time.Duration(forward) * time.Hour), nil
	}
	return time.Time{}, time.Time{}, errors.New("direct search needs a valid post date")
}

type directRange struct {
	group       string
	first, last int64
}

func (r directRange) size() int64 { return r.last - r.first + 1 }

func (d *Direct) plan(ctx context.Context, groups []string, start, end time.Time) ([]directRange, int64, error) {
	session, err := d.provider.Open(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer session.Close()

	var ranges []directRange
	var total int64
	var supported bool
	width := int64(min(d.settings.Step, 64))
	for _, group := range groups {
		first, last, err := session.Group(group)
		if errors.Is(err, nntp.ErrNoGroup) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		supported = true
		if first > 0 {
			remaining := maxDirectDateProbes
			lower, err := directDateBoundary(session, first, last, width, start, false, &remaining)
			if err != nil {
				return nil, 0, err
			}
			if lower > 0 {
				// Adjacent articles can arrive out of date order. Keep one probe's
				// worth of neighboring positions and filter by the actual date.
				lower = max(first, lower-width)
				upper, err := directDateBoundary(session, lower, last, width, end, true, &remaining)
				if err != nil {
					return nil, 0, err
				}
				if upper >= lower {
					upper += min(width, last-upper)
					selected := directRange{group: group, first: lower, last: upper}
					if selected.size() > math.MaxInt64-total {
						return nil, 0, errors.New("direct search article ranges are too large")
					}
					total += selected.size()
					ranges = append(ranges, selected)
				}
			}
		}
		if d.settings.FirstGroupOnly {
			break
		}
	}
	if !supported {
		return nil, 0, errors.New("the provider does not carry any requested newsgroups")
	}
	return ranges, total, nil
}

// directDateBoundary uses article numbers as an approximate date ordering.
// Include the entire probe when it straddles the target, then filter exact dates during the scan.
func directDateBoundary(session *nntp.Session, first, last, width int64, target time.Time, upper bool, remaining *int) (int64, error) {
	var boundary int64
	for first <= last {
		probe, err := directDateProbe(session, first, last, width, remaining)
		if err != nil {
			return 0, err
		}
		if !probe.found {
			break
		}
		if upper {
			if probe.oldest.After(target) {
				last = probe.first - 1
				continue
			}
			boundary = probe.last
			if probe.newest.After(target) || probe.last == last {
				break
			}
			first = probe.last + 1
			continue
		}
		if !probe.newest.Before(target) {
			boundary = probe.first
			if probe.oldest.Before(target) {
				break
			}
			last = probe.first - 1
			continue
		}
		if probe.last == last {
			break
		}
		first = probe.last + 1
	}
	return boundary, nil
}

type datedProbe struct {
	first, last    int64
	oldest, newest time.Time
	found          bool
}

func directDateProbe(session *nntp.Session, first, last, width int64, remaining *int) (datedProbe, error) {
	middle := first + (last-first)/2
	left := max(first, middle-width/2)
	right := left + min(width-1, last-left)
	record := func(a, b int64) (datedProbe, error) {
		if *remaining == 0 {
			return datedProbe{}, errors.New("could not locate the direct search date window within the overview probe limit")
		}
		*remaining -= 1
		probe := datedProbe{first: a, last: b}
		err := session.Overview(a, b, func(item nntp.Overview) error {
			if !probe.found || item.Date.Before(probe.oldest) {
				probe.oldest = item.Date
			}
			if !probe.found || item.Date.After(probe.newest) {
				probe.newest = item.Date
			}
			probe.found = true
			return nil
		})
		return probe, err
	}
	probe, err := record(left, right)
	if err != nil || probe.found {
		return probe, err
	}
	// Expired article numbers leave holes. Search either side with the same bounded probes.
	for left > first || right < last {
		if left > first {
			next := max(first, left-width)
			probe, err := record(next, left-1)
			if err != nil || probe.found {
				return probe, err
			}
			left = next
		}
		if right < last {
			next := right + min(width, last-right)
			probe, err := record(right+1, next)
			if err != nil || probe.found {
				return probe, err
			}
			right = next
		}
	}
	return datedProbe{}, nil
}

func (d *Direct) scan(parent context.Context, selected directRange, visit func(nntp.Overview) error, advance func(int64)) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	step := int64(d.settings.Step)
	chunks := 1 + (selected.size()-1)/step
	workers := min(int64(d.settings.Connections), int64(d.provider.ConnectionLimit()), chunks)
	var work sync.WaitGroup
	for worker := range workers {
		work.Go(func() {
			session, err := d.provider.Open(ctx)
			if err != nil {
				cancel(err)
				return
			}
			defer session.Close()
			if _, _, err := session.Group(selected.group); err != nil {
				cancel(err)
				return
			}
			for chunk := worker; ctx.Err() == nil; chunk += workers {
				first := selected.first + chunk*step
				last := first + min(step-1, selected.last-first)
				if err := session.Overview(first, last, visit); err != nil {
					cancel(err)
					return
				}
				advance(last - first + 1)
				if chunks-chunk <= workers {
					break
				}
			}
		})
	}
	work.Wait()
	if err := context.Cause(ctx); err != nil {
		return fmt.Errorf("scan direct search overview: %w", err)
	}
	return nil
}
