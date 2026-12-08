package headerarchive

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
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
	options := RunOptions{catchup: true}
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
	if progress != (Progress{}) {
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

	pilot := NewPilot(t.Context(), fixture.root, slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, done, started := pilot.start("fixture", group, RunOptions{Positions: 10}, provider)
	if !started {
		t.Fatal("could not start manual run")
	}
	if _, wait, started := pilot.start("fixture", group, RunOptions{catchup: true}, provider); started || wait != done {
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
	if want := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC); !nextCatchup("nightly", now, time.Time{}).Equal(want) {
		t.Fatalf("next nightly run = %v, want %v", nextCatchup("nightly", now, time.Time{}), want)
	}
	first := nextCatchup("30m", now, time.Time{})
	if !first.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("first interval = %v, want %v", first, now.Add(30*time.Minute))
	}
	later := first.Add(63 * time.Minute)
	if next := nextCatchup("30m", later, first); !next.Equal(first.Add(90 * time.Minute)) {
		t.Fatalf("next interval = %v, want %v", next, first.Add(90*time.Minute))
	}
}
