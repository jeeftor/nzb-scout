package search

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nzb"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/store"
)

func TestConfiguredSearchStagesKeepQueryEligibility(t *testing.T) {
	configured := []config.Engine{
		{Name: "nzbindex", Stage: "last"},
		{Name: "binsearch", Stage: "next"},
		{Name: "easynews", Stage: "first"},
		{Name: "directsearch", Stage: "first"},
		{Name: "nzbking", Stage: "next"},
	}
	const group = "alt.binaries.fixture"
	for _, test := range []struct {
		name  string
		query domain.Query
		calls []string
	}{
		{name: "exhaustive", calls: []string{"easynews", "directsearch", "binsearch", "nzbking", "nzbindex"}},
		{name: "first hit", query: domain.Query{FirstHit: true}, calls: []string{"easynews"}},
		{name: "engine subset", query: domain.Query{Engines: []string{"nzbindex", "directsearch"}}, calls: []string{"directsearch", "nzbindex"}},
		{name: "strict groups", query: domain.Query{LimitGroups: true, Groups: []string{group}}, calls: []string{"directsearch", "binsearch", "nzbindex"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := make(chan string, len(configured))
			var plan []Registration
			for _, engine := range configured {
				adapter := stagedEngine{name: engine.Name, search: func(context.Context) ([]domain.Result, error) {
					calls <- engine.Name
					return []domain.Result{{Ref: engine.Name, Groups: []string{group}}}, nil
				}}
				plan = append(plan, Registration{Engine: adapter, Stage: engine.StageOrder(), Timeout: time.Second})
			}
			database, service := stageFixtureService(t, plan, nil, 1)
			test.query.Header = "fixture"
			job := finishFixtureJob(t, service, database, test.query, nil)
			close(calls)
			var got []string
			for name := range calls {
				got = append(got, name)
			}
			if job.Status != "done" || !slices.Equal(got, test.calls) {
				t.Fatalf("search ended %s after %v, want done after %v", job.Status, got, test.calls)
			}
		})
	}
}

func TestConcurrentStageHonorsLimitAndWaitsBeforeAdvancing(t *testing.T) {
	started := make(chan string, 4)
	gate := make(map[string]chan struct{})
	var plan []Registration
	for i, name := range []string{"nzbindex", "binsearch", "nzbking", "easynews"} {
		release := make(chan struct{})
		gate[name] = release
		engine := stagedEngine{name: name, search: func(ctx context.Context) ([]domain.Result, error) {
			started <- name
			select {
			case <-release:
				return []domain.Result{{Ref: name}}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}}
		plan = append(plan, Registration{Engine: engine, Stage: i / 3, Timeout: 5 * time.Second})
	}
	database, service := stageFixtureService(t, plan, nil, 2)
	job, done, err := service.Start(t.Context(), domain.Query{Header: "fixture"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	first := []string{waitForStageValue(t, started), waitForStageValue(t, started)}
	slices.Sort(first)
	if !slices.Equal(first, []string{"binsearch", "nzbindex"}) {
		t.Fatalf("first wave = %v", first)
	}
	latest, err := database.GetJob(t.Context(), job.ID)
	if err != nil || latest.Engines["nzbking"].Status != "queued" || latest.Engines["easynews"].Status != "queued" {
		t.Fatalf("later work exceeded concurrency limit: %+v (%v)", latest, err)
	}
	close(gate["binsearch"])
	if name := waitForStageValue(t, started); name != "nzbking" {
		t.Fatalf("next engine = %q, want remaining public engine", name)
	}
	close(gate["nzbindex"])
	latest, err = database.GetJob(t.Context(), job.ID)
	if err != nil || latest.Engines["easynews"].Status != "queued" {
		t.Fatalf("later stage started while a public engine is running: %+v (%v)", latest, err)
	}
	close(gate["nzbking"])
	if name := waitForStageValue(t, started); name != "easynews" {
		t.Fatalf("next engine = %q, want Easynews", name)
	}
	close(gate["easynews"])
	waitForStageValue(t, done)
	latest, err = database.GetJob(t.Context(), job.ID)
	if err != nil || latest.Status != "done" || len(latest.Results) != len(plan) {
		t.Fatalf("exhaustive search job = %+v (%v)", latest, err)
	}
}

func TestConcurrentStageCancelsSiblingsAfterFirstSearchHit(t *testing.T) {
	slowStarted, slowStopped := make(chan struct{}), make(chan struct{})
	var laterCalls atomic.Int32
	slow := stagedEngine{name: "nzbindex", search: func(ctx context.Context) ([]domain.Result, error) {
		close(slowStarted)
		<-ctx.Done()
		close(slowStopped)
		return nil, ctx.Err()
	}}
	fast := stagedEngine{name: "binsearch", search: func(ctx context.Context) ([]domain.Result, error) {
		select {
		case <-slowStarted:
			return []domain.Result{{Ref: "public hit"}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	later := func(name string) stagedEngine {
		return stagedEngine{name: name, search: func(context.Context) ([]domain.Result, error) {
			laterCalls.Add(1)
			return nil, nil
		}}
	}
	plan := []Registration{{Engine: slow, Timeout: 5 * time.Second}, {Engine: fast, Timeout: time.Second},
		{Engine: later("nzbking"), Timeout: time.Second}, {Engine: later("easynews"), Stage: 1, Timeout: time.Second}}
	database, service := stageFixtureService(t, plan, nil, 2)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", FirstHit: true}, nil)
	if job.Hit == nil || job.Hit.Engine != "binsearch" || len(job.Results) != 1 || laterCalls.Load() != 0 {
		t.Fatalf("first-hit job = %+v, later calls = %d", job, laterCalls.Load())
	}
	select {
	case <-slowStopped:
	default:
		t.Fatal("the winning engine did not cancel the running sibling")
	}
	for _, name := range []string{"nzbindex", "nzbking", "easynews"} {
		state := job.Engines[name]
		if state.Status != "skipped" || state.Error != "binsearch found a result." {
			t.Errorf("%s final state = %+v", name, state)
		}
		if (state.DurationMs > 0) != (name == "nzbindex") {
			t.Errorf("%s duration = %d ms; only the cancelled peer ran", name, state.DurationMs)
		}
	}
}

func TestConcurrentStageSendFallsThroughUnusableHitsAndUploadsOnce(t *testing.T) {
	invalidFetched, slowStopped := make(chan struct{}), make(chan struct{})
	var uploads, laterCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uploads.Add(1)
		select {
		case <-slowStopped:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, `{"status":false,"error":"fixture rejection"}`)
	}))
	t.Cleanup(server.Close)
	client, err := sab.New(server.URL, "fixture-key", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	slow := stagedEngine{name: "nzbindex", search: func(ctx context.Context) ([]domain.Result, error) {
		<-ctx.Done()
		close(slowStopped)
		return nil, ctx.Err()
	}}
	invalid := eventFixtureEngine("binsearch")
	invalid.fetch = func(context.Context, domain.Result) ([]byte, error) {
		close(invalidFetched)
		return []byte("invalid NZB"), nil
	}
	usable := eventFixtureEngine("nzbking")
	usable.search = func(ctx context.Context) ([]domain.Result, error) {
		select {
		case <-invalidFetched:
			return []domain.Result{{Ref: "usable"}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	later := stagedEngine{name: "easynews", search: func(context.Context) ([]domain.Result, error) {
		laterCalls.Add(1)
		return nil, nil
	}}
	plan := []Registration{{Engine: slow, Timeout: 5 * time.Second}, {Engine: invalid, Timeout: time.Second},
		{Engine: usable, Timeout: time.Second}, {Engine: later, Stage: 1, Timeout: time.Second}}
	database, service := stageFixtureService(t, plan, client, 2)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", FirstHit: true}, &SendOptions{})
	if job.Hit == nil || job.Hit.Engine != "nzbking" || len(job.Results) != 2 || job.Send.Status != "failed" || uploads.Load() != 1 || laterCalls.Load() != 0 {
		t.Fatalf("one-shot job = %+v, uploads = %d, later calls = %d", job, uploads.Load(), laterCalls.Load())
	}
	stopped, queued := job.Engines["nzbindex"], job.Engines["easynews"]
	if stopped.Status != "skipped" || stopped.DurationMs < 1 || queued.Status != "skipped" || queued.DurationMs != 0 {
		t.Fatalf("remaining engines did not distinguish stopped and queued work: running %+v, queued %+v", stopped, queued)
	}
}

func TestMaxResultsTruncatesAndSkipsRemainingEngines(t *testing.T) {
	slowStarted, slowStopped := make(chan struct{}), make(chan struct{})
	var laterCalls atomic.Int32
	slow := stagedEngine{name: "nzbindex", search: func(ctx context.Context) ([]domain.Result, error) {
		close(slowStarted)
		<-ctx.Done()
		close(slowStopped)
		return nil, ctx.Err()
	}}
	fast := stagedEngine{name: "binsearch", search: func(ctx context.Context) ([]domain.Result, error) {
		select {
		case <-slowStarted:
			return []domain.Result{{Ref: "one"}, {Ref: "two"}, {Ref: "three"}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	later := stagedEngine{name: "easynews", search: func(context.Context) ([]domain.Result, error) {
		laterCalls.Add(1)
		return []domain.Result{{Ref: "later"}}, nil
	}}
	plan := []Registration{{Engine: slow, Timeout: 5 * time.Second}, {Engine: fast, Timeout: time.Second}, {Engine: later, Stage: 1, Timeout: time.Second}}
	database, service := stageFixtureService(t, plan, nil, 2)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", MaxResults: 2}, nil)
	if len(job.Results) != 2 || !job.ResultsTruncated || job.Hit == nil || job.Hit.ResultID != job.Results[0].ID {
		t.Fatalf("limited job = %+v", job)
	}
	if state := job.Engines["binsearch"]; state.Status != "found" || state.Count != 3 {
		t.Fatalf("truncated engine state = %+v", state)
	}
	select {
	case <-slowStopped:
	default:
		t.Fatal("the result limit did not cancel the running sibling")
	}
	for _, name := range []string{"nzbindex", "easynews"} {
		state := job.Engines[name]
		if state.Status != "skipped" || state.Error != "The result limit was reached." {
			t.Errorf("%s final state = %+v", name, state)
		}
	}
	if laterCalls.Load() != 0 {
		t.Fatal("a later stage ran after the result limit")
	}
}

func TestMaxResultsTruncatesFirstHitResults(t *testing.T) {
	engine := stagedEngine{name: "nzbindex", search: func(context.Context) ([]domain.Result, error) {
		return []domain.Result{{Ref: "one"}, {Ref: "two"}, {Ref: "three"}}, nil
	}}
	database, service := stageFixtureService(t, []Registration{{Engine: engine, Timeout: time.Second}}, nil, 1)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", FirstHit: true, MaxResults: 2}, nil)
	if job.Status != "done" || len(job.Results) != 2 || !job.ResultsTruncated || job.Hit == nil {
		t.Fatalf("first-hit limited job = %+v", job)
	}
	stored, err := database.GetJob(t.Context(), job.ID)
	if err != nil || !stored.ResultsTruncated || len(stored.Results) != 2 {
		t.Fatalf("stored first-hit limited job = %+v (%v)", stored, err)
	}
}

func TestMaxResultsFirstHitExactCapSkipsLaterCoverage(t *testing.T) {
	first := stagedEngine{name: "nzbindex", search: func(context.Context) ([]domain.Result, error) {
		return []domain.Result{{Ref: "one"}, {Ref: "two"}}, nil
	}}
	later := stagedEngine{name: "easynews", search: func(context.Context) ([]domain.Result, error) {
		return []domain.Result{{Ref: "later"}}, nil
	}}
	plan := []Registration{{Engine: first, Timeout: time.Second}, {Engine: later, Stage: 1, Timeout: time.Second}}
	database, service := stageFixtureService(t, plan, nil, 1)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", FirstHit: true, MaxResults: 2}, nil)
	if len(job.Results) != 2 || !job.ResultsTruncated || job.Engines["easynews"].Status != "skipped" ||
		job.Engines["easynews"].Error != "The result limit was reached." {
		t.Fatalf("first-hit exact-coverage job = %+v", job)
	}
}

func TestMaxResultsReachedExactlySkipsLaterCoverage(t *testing.T) {
	var laterCalls atomic.Int32
	first := stagedEngine{name: "nzbindex", search: func(context.Context) ([]domain.Result, error) {
		return []domain.Result{{Ref: "one"}, {Ref: "two"}}, nil
	}}
	later := stagedEngine{name: "easynews", search: func(context.Context) ([]domain.Result, error) {
		laterCalls.Add(1)
		return nil, nil
	}}
	plan := []Registration{{Engine: first, Timeout: time.Second}, {Engine: later, Stage: 1, Timeout: time.Second}}
	database, service := stageFixtureService(t, plan, nil, 1)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", MaxResults: 2}, nil)
	if len(job.Results) != 2 || !job.ResultsTruncated || laterCalls.Load() != 0 ||
		job.Engines["easynews"].Status != "skipped" || job.Engines["easynews"].Error != "The result limit was reached." {
		t.Fatalf("coverage-limited job = %+v, later calls = %d", job, laterCalls.Load())
	}
}

func TestMaxResultsExactlyReachedWithoutOmissionIsNotTruncated(t *testing.T) {
	engine := stagedEngine{name: "nzbindex", search: func(context.Context) ([]domain.Result, error) {
		return []domain.Result{{Ref: "one"}, {Ref: "two"}}, nil
	}}
	database, service := stageFixtureService(t, []Registration{{Engine: engine, Timeout: time.Second}}, nil, 1)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", MaxResults: 2}, nil)
	if len(job.Results) != 2 || job.ResultsTruncated {
		t.Fatalf("exactly limited job = %+v", job)
	}
}

func TestMaxResultsAppliesAfterStrictGroupFiltering(t *testing.T) {
	const group = "alt.binaries.selected"
	engine := stagedEngine{name: "nzbindex", search: func(context.Context) ([]domain.Result, error) {
		return []domain.Result{
			{Ref: "outside", Groups: []string{"alt.binaries.other"}},
			{Ref: "inside-one", Groups: []string{group}},
			{Ref: "inside-two", Groups: []string{group}},
		}, nil
	}}
	database, service := stageFixtureService(t, []Registration{{Engine: engine, Timeout: time.Second}}, nil, 1)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", Groups: []string{group}, LimitGroups: true, MaxResults: 1}, nil)
	if len(job.Results) != 1 || job.Results[0].Ref != "inside-one" || !job.ResultsTruncated {
		t.Fatalf("strict limited job = %+v", job)
	}
}

func TestMaxResultsCountsCandidatesBeforeExactDuplicateMerging(t *testing.T) {
	engine := eventFixtureEngine("nzbindex")
	engine.search = func(context.Context) ([]domain.Result, error) {
		return []domain.Result{{Ref: "one"}, {Ref: "two"}, {Ref: "three"}}, nil
	}
	database, service := stageFixtureService(t, []Registration{{Engine: engine, Timeout: time.Second}}, nil, 1)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", Title: "fixture", MaxResults: 2}, nil)
	if len(job.Results) != 2 || !job.ResultsTruncated {
		t.Fatalf("limited duplicate candidates = %+v", job)
	}
	for _, result := range job.Results {
		if _, _, err := service.NZB(t.Context(), result.ID, false); err != nil {
			t.Fatalf("cache duplicate candidate: %v", err)
		}
	}
	stored, err := database.GetJob(t.Context(), job.ID)
	if err != nil || len(stored.Results) != 1 || !stored.ResultsTruncated {
		t.Fatalf("canonical limited job = %+v (%v)", stored, err)
	}
}

func TestPrecachedStagePublishesCanonicalResultsBeforeDone(t *testing.T) {
	normalized, err := nzb.Normalize([]byte(stagedNZB), "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	direct := stagedEngine{name: "directsearch", search: func(ctx context.Context) ([]domain.Result, error) {
		close(started)
		select {
		case <-release:
			return []domain.Result{{Ref: normalized.SHA256, SHA256: normalized.SHA256, MsgsetHash: normalized.MsgsetHash, NZBReady: true}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	plan := []Registration{{Engine: eventFixtureEngine("nzbindex"), Timeout: time.Second}, {Engine: direct, Stage: 2, Timeout: 5 * time.Second}}
	database, service := stageFixtureService(t, plan, nil, 2)
	job, done, err := service.Start(t.Context(), domain.Query{Header: "fixture", Title: "fixture"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitForStageValue(t, started)
	snapshot, events, unsubscribe, err := service.SnapshotAndSubscribe(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	if len(snapshot.Results) != 1 {
		t.Fatalf("public search results = %+v", snapshot.Results)
	}
	canonicalID := snapshot.Results[0].ID
	if _, _, err := service.NZB(t.Context(), canonicalID, false); err != nil {
		t.Fatal(err)
	}
	if event := nextEvent(t, events); event.Name != "results" {
		t.Fatalf("lazy cache event = %+v", event)
	}
	close(release)
	if event := nextEvent(t, events); event.Name != "engine" || event.Data.(engineEvent).Status != "found" {
		t.Fatalf("direct engine event = %+v", event)
	}
	event := nextEvent(t, events)
	if event.Name != "results" {
		t.Fatalf("expected a canonical result list, got %+v", event)
	}
	results := event.Data.(resultsEvent).Results
	if len(results) != 1 || results[0].ID != canonicalID || !slices.Equal(results[0].Engines, []string{"nzbindex", "directsearch"}) {
		t.Fatalf("published results = %+v", results)
	}
	if event := nextEvent(t, events); event.Name != "done" {
		t.Fatalf("final event = %+v", event)
	}
	waitForStageValue(t, done)
	stored, err := database.GetJob(t.Context(), job.ID)
	if err != nil || len(stored.Results) != 1 || !slices.Equal(stored.Results[0].Engines, results[0].Engines) {
		t.Fatalf("stored job = %+v (%v)", stored, err)
	}
}

func stageFixtureService(t *testing.T, plan []Registration, downloader *sab.Client, limit int) (*store.Store, *Service) {
	t.Helper()
	options := fixtureOptions(t.TempDir())
	options.Limit = limit
	database, err := store.Open(t.Context(), options.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	service := New(database, plan, downloader, options)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := service.Shutdown(ctx); err != nil {
			t.Errorf("stop fixture service: %v", err)
		}
	})
	return database, service
}

func waitForStageValue[T any](t *testing.T, events <-chan T) T {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for fixture engine")
		var zero T
		return zero
	}
}

func TestDirectSearchDeadlineAndCancellation(t *testing.T) {
	for _, date := range []string{"", "2026-12-08"} {
		t.Run("date="+date, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			entered := make(chan bool, 1)
			stopped := make(chan error, 1)
			engine := stagedEngine{name: "directsearch", search: func(ctx context.Context) ([]domain.Result, error) {
				_, hasDeadline := ctx.Deadline()
				entered <- hasDeadline
				<-ctx.Done()
				stopped <- ctx.Err()
				return nil, ctx.Err()
			}}
			updates := make(chan stageUpdate, 1)
			done := make(chan struct{})
			go func() {
				defer close(done)
				searchStageEngine(ctx, Registration{Engine: engine, Timeout: time.Millisecond}, domain.Query{Date: date}, updates)
			}()
			if got := <-entered; got != (date != "") {
				t.Errorf("engine context deadline present = %v", got)
			}
			if date == "" {
				cancel()
				if err := <-stopped; err != context.Canceled {
					t.Fatalf("local search returned %v after cancellation", err)
				}
			} else if err := <-stopped; err != context.DeadlineExceeded {
				t.Fatalf("live search returned %v after the configured deadline", err)
			}
			<-done
		})
	}
}
