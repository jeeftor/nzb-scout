package headerarchive

import (
	"cmp"
	"context"
	"errors"
	"math"
	"os"
	"slices"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/nntp"
)

const catchupInterval = 30 * time.Minute

var errProviderBehindArchive = errors.New("provider's newest article position precedes the archive")

// RunSchedule catches up saved groups one at a time until the server stops.
func (p *Pilot) RunSchedule(schedule config.ArchiveSchedule, name string, groups []string, provider *nntp.Provider) {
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
		due = nextCatchup(schedule, time.Now(), due)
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

func nextCatchup(schedule config.ArchiveSchedule, now, previous time.Time) time.Time {
	if schedule.Cadence == "30m" {
		if previous.IsZero() {
			return now.Add(catchupInterval)
		}
		return now.Add(catchupInterval - now.Sub(previous)%catchupInterval)
	}
	local := now.In(schedule.Location)
	// Advance calendar dates in UTC so an offset change cannot move the date iterator.
	date := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	for ; ; date = date.AddDate(0, 0, 1) {
		if schedule.Cadence == "weekly" && date.Weekday() != schedule.Weekday {
			continue
		}
		due := time.Date(date.Year(), date.Month(), date.Day(), schedule.Hour, schedule.Minute, 0, 0, schedule.Location)
		// A spring-forward gap can normalize to a different local time or date.
		if due.Day() == date.Day() && due.Hour() == schedule.Hour && due.Minute() == schedule.Minute && due.After(now) && due.After(previous) {
			return due
		}
	}
}

func (p *Pilot) catchupGroup(name, group string, provider *nntp.Provider) bool {
	for p.ctx.Err() == nil {
		_, done, started := p.start(name, group, RunOptions{CatchUp: true, scheduled: true, Workers: 2}, provider)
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
	if err := validateSavedRange(dataset, identity, latest.name, latest.bounds); err != nil {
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
