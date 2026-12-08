package headerarchive

import (
	"cmp"
	"context"
	"errors"
	"math"
	"os"
	"slices"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

const catchupInterval = 30 * time.Minute

var errProviderBehindArchive = errors.New("provider's newest article position precedes the archive")

// RunSchedule catches up saved groups one at a time until the server stops.
func (p *Pilot) RunSchedule(cadence, name string, groups []string, provider *nntp.Provider) {
	if cadence != "30m" && cadence != "nightly" {
		return
	}
	seen := make(map[string]bool, len(groups))
	var targets []string
	for _, group := range groups {
		if !seen[group] {
			seen[group] = true
			targets = append(targets, group)
		}
	}
	var due time.Time
	for {
		due = nextCatchup(cadence, time.Now(), due)
		select {
		case <-p.ctx.Done():
			return
		case <-time.After(time.Until(due)):
		}
		for _, group := range targets {
			if !p.catchupGroup(name, group, provider) {
				return
			}
		}
	}
}

func nextCatchup(cadence string, now, previous time.Time) time.Time {
	if cadence == "nightly" {
		return now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	}
	if previous.IsZero() {
		return now.Add(catchupInterval)
	}
	return now.Add(catchupInterval - now.Sub(previous)%catchupInterval)
}

func (p *Pilot) catchupGroup(name, group string, provider *nntp.Provider) bool {
	for p.ctx.Err() == nil {
		_, done, started := p.start(name, group, RunOptions{catchup: true}, provider)
		select {
		case <-p.ctx.Done():
			return false
		case <-done:
			if started {
				return true
			}
		}
	}
	return false
}

func catchupTarget(ctx context.Context, dataset *os.Root, identity chunkHeader, available bounds) (target bounds, retentionGap bool, err error) {
	saved, err := savedRanges(ctx, dataset, bounds{First: 1, Last: math.MaxInt64})
	if err != nil {
		return bounds{}, false, err
	}
	if len(saved) == 0 {
		return bounds{}, false, errNoSavedRange
	}
	latest := slices.MaxFunc(saved, func(left, right savedRange) int { return cmp.Compare(left.Last, right.Last) })
	if err := validateSavedRange(dataset, identity, latest.entry, latest.bounds); err != nil {
		return bounds{}, false, err
	}
	if latest.Last > available.Last {
		return bounds{}, false, errProviderBehindArchive
	}
	if latest.Last == available.Last {
		return bounds{}, false, nil
	}
	next := latest.Last + 1
	first := max(next, available.First)
	count := min(MaxPositions, available.Last-first+1)
	return bounds{First: first, Last: first + (count - 1)}, next < available.First, nil
}
