package headerarchive

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
)

func TestScheduledCatchupResumesAtNextUnsavedPosition(t *testing.T) {
	const group = "alt.binaries.fixture"
	pilot, dataset := timelineFixture(t)
	writeTimelineChunk(t, dataset, bounds{First: 1, Last: 100})
	provider := testProvider(t, []exchange{
		{"GROUP " + group, "211 20200 1 20200 " + group + "\r\n"},
		{"OVER 101-101", "423 empty\r\n"},
		{"OVER 101-10100", "423 empty\r\n"},
	}, []exchange{
		{"GROUP " + group, "211 20400 1 20400 " + group + "\r\n"},
		{"OVER 10101-20100", "423 empty\r\n"},
		{"OVER 20101-20400", "423 empty\r\n"},
	}, []exchange{
		{"GROUP " + group, "211 20400 1 20400 " + group + "\r\n"},
	})
	options := RunOptions{CatchUp: true, scheduled: true}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := Run(ctx, pilot.root, "fixture", group, options, provider, func(progress Progress) {
		if progress.ScannedPositions == BatchPositions {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation after the first saved batch, got %v", err)
	}

	var progress Progress
	update := func(state Progress) { progress = state }
	if err := Run(t.Context(), pilot.root, "fixture", group, options, provider, update); err != nil {
		t.Fatal(err)
	}
	if progress.TargetPositions != 10300 || progress.ScannedPositions != 10300 || progress.ReusedPositions != 0 {
		t.Fatalf("resumed progress = %+v", progress)
	}
	if err := Run(t.Context(), pilot.root, "fixture", group, options, provider, update); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(progress, Progress{}) {
		t.Fatalf("archive was up to date, got %+v", progress)
	}
}

func TestCatchupTargetRequiresSavedBatchAndClampsToRetention(t *testing.T) {
	_, dataset := timelineFixture(t)
	identity := chunkHeader{Version: 1, Provider: "fixture", Group: "alt.binaries.fixture"}
	if _, _, err := catchupTarget(t.Context(), dataset, identity, bounds{1, 100}); !errors.Is(err, errNoSavedRange) {
		t.Fatalf("expected no baseline, got %v", err)
	}
	writeTimelineChunk(t, dataset, bounds{1, 100})
	for _, check := range []struct {
		available    bounds
		target       bounds
		retentionGap bool
		err          error
	}{
		{available: bounds{1, 2000000}, target: bounds{101, 1000100}},
		{available: bounds{200, 300}, target: bounds{200, 300}, retentionGap: true},
		{available: bounds{1, 99}, err: errProviderBehindArchive},
	} {
		target, retentionGap, err := catchupTarget(t.Context(), dataset, identity, check.available)
		if target != check.target || retentionGap != check.retentionGap || !errors.Is(err, check.err) {
			t.Fatalf("bounds %+v produced target %+v, gap %v, error %v", check.available, target, retentionGap, err)
		}
	}
}

func TestScheduledCatchupSharesManualRunLease(t *testing.T) {
	const group = "alt.binaries.fixture"
	fixture, _ := timelineFixture(t)
	provider := testProvider(t, nil, []exchange{
		{"GROUP " + group, "211 100 1 100 " + group + "\r\n"},
	})
	// Hold the provider's only connection so the manual run remains active.
	session, err := provider.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	pilot := NewPilot(t.Context(), fixture.root, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, done, started := pilot.start("fixture", group, RunOptions{Positions: 10}, provider)
	if !started {
		t.Fatal("could not start manual run")
	}
	if _, wait, started := pilot.start("fixture", group, RunOptions{CatchUp: true, scheduled: true}, provider); started || wait != done {
		t.Fatal("scheduled run did not receive the active manual run's completion")
	}
	pilot.Cancel("fixture", group)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("manual run did not stop")
	}
	session.Close()
	if !pilot.catchupGroup("fixture", group, provider) {
		t.Fatal("catch-up did not finish")
	}
	status := pilot.Status("fixture", group)
	if !status.Scheduled || status.State != "complete" || status.TargetPositions != 0 || status.Note == "" {
		t.Fatalf("missing baseline status = %+v", status)
	}
}

func TestNextCatchupUsesUTCAndSkipsMissedTicks(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 20, 0, 0, time.FixedZone("test", -7*3600))
	nightly := config.ArchiveSchedule{Cadence: "nightly", Location: time.UTC}
	if next, want := nextCatchup(nightly, now, time.Time{}), time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC); !next.Equal(want) {
		t.Fatalf("next nightly run = %v, want %v", next, want)
	}
	interval := config.ArchiveSchedule{Cadence: "30m"}
	first := nextCatchup(interval, now, time.Time{})
	if !first.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("first interval = %v, want %v", first, now.Add(30*time.Minute))
	}
	later := first.Add(63 * time.Minute)
	if next := nextCatchup(interval, later, first); !next.Equal(first.Add(90 * time.Minute)) {
		t.Fatalf("next interval = %v, want %v", next, first.Add(90*time.Minute))
	}
}

func TestCalendarCatchupUsesLocalTimeAcrossOffsetChanges(t *testing.T) {
	loc, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Fatal(err)
	}
	local := func(month time.Month, day, hour, minute int) time.Time {
		return time.Date(2026, month, day, hour, minute, 0, 0, loc)
	}
	for _, test := range []struct {
		name, cadence string
		hour, minute  int
		day           time.Weekday
		now, want     time.Time
	}{
		{"nightly later today", "nightly", 23, 15, 0, local(time.December, 8, 22, 0), local(time.December, 8, 23, 15)},
		{"nightly after offset change", "nightly", 3, 15, 0, local(time.March, 7, 4, 0), local(time.March, 8, 3, 15)},
		{"nightly skips missing clock time", "nightly", 2, 30, 0, local(time.March, 7, 3, 0), local(time.March, 9, 2, 30)},
		{"weekly uses selected day and time", "weekly", 1, 15, time.Monday, local(time.March, 7, 0, 0), local(time.March, 9, 1, 15)},
		{"weekly waits a week after missing clock time", "weekly", 2, 30, time.Sunday, local(time.March, 7, 3, 0), local(time.March, 15, 2, 30)},
	} {
		t.Run(test.name, func(t *testing.T) {
			schedule := config.ArchiveSchedule{Cadence: test.cadence, Hour: test.hour, Minute: test.minute, Weekday: test.day, Location: loc}
			if got := nextCatchup(schedule, test.now, time.Time{}); !got.Equal(test.want) {
				t.Fatalf("next run = %v, want %v", got, test.want)
			}
		})
	}
	overnight := config.ArchiveSchedule{Cadence: "nightly", Hour: 1, Minute: 30, Location: loc}
	first := nextCatchup(overnight, local(time.October, 31, 23, 0), time.Time{})
	if first.Day() != 1 || first.Hour() != 1 || first.Minute() != 30 {
		t.Fatalf("ambiguous clock time was missed: %v", first)
	}
	if got, want := nextCatchup(overnight, first.Add(time.Minute), first), local(time.November, 2, 1, 30); !got.Equal(want) {
		t.Fatalf("next run after fall-back = %v, want %v", got, want)
	}
}
