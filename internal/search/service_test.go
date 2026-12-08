package search

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/store"
)

const stagedNZB = `<nzb><file subject="fixture"><segments><segment number="1" bytes="12">article@example.invalid</segment></segments></file></nzb>`

type stagedEngine struct {
	name   string
	search func(context.Context) ([]domain.Result, error)
	fetch  func(context.Context, domain.Result) ([]byte, error)
}

func (e stagedEngine) Name() string                { return e.name }
func (e stagedEngine) Validate(domain.Query) error { return nil }
func (e stagedEngine) Search(ctx context.Context, _ domain.Query, _ func(int64, int64)) ([]domain.Result, error) {
	return e.search(ctx)
}
func (e stagedEngine) FetchNZB(ctx context.Context, result domain.Result) ([]byte, error) {
	return e.fetch(ctx, result)
}

func TestStagedSearchAndOneShotFallback(t *testing.T) {
	fixtures := []struct {
		name            string
		firstHit        bool
		send            bool
		freeResult      string
		searchError     bool
		rejectUpload    bool
		selectedEngines []string
		calls           []string
		winner          string
		sendStatus      string
	}{
		{name: "first public hit", firstHit: true, freeResult: "valid", calls: []string{"search nzbindex"}, winner: "nzbindex"},
		{name: "public miss", firstHit: true, calls: []string{"search nzbindex", "search easynews"}, winner: "easynews"},
		{name: "public failure", firstHit: true, searchError: true, calls: []string{"search nzbindex", "search easynews"}, winner: "easynews"},
		{name: "engine subset", firstHit: true, freeResult: "valid", selectedEngines: []string{"easynews"}, calls: []string{"search easynews"}, winner: "easynews"},
		{name: "unusable public NZBs", firstHit: true, send: true, freeResult: "invalid", calls: []string{"search nzbindex", "fetch nzbindex one", "fetch nzbindex two", "search easynews", "fetch easynews one"}, winner: "easynews", sendStatus: "sent"},
		{name: "shared fetch budget", firstHit: true, send: true, freeResult: "timeout", calls: []string{"search nzbindex", "fetch nzbindex one", "search easynews", "fetch easynews one"}, winner: "easynews", sendStatus: "sent"},
		{name: "no retry after rejected upload", firstHit: true, send: true, freeResult: "valid", rejectUpload: true, calls: []string{"search nzbindex", "fetch nzbindex one"}, winner: "nzbindex", sendStatus: "failed"},
		{name: "exhaustive before sending", send: true, freeResult: "valid", calls: []string{"search nzbindex", "search easynews", "fetch nzbindex one"}, winner: "nzbindex", sendStatus: "sent"},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			var calls []string
			free := stagedEngine{
				name: "nzbindex",
				search: func(context.Context) ([]domain.Result, error) {
					calls = append(calls, "search nzbindex")
					if fixture.searchError {
						return nil, errors.New("fixture outage")
					}
					if fixture.freeResult == "" {
						return nil, nil
					}
					return []domain.Result{{Ref: "one"}, {Ref: "two"}}, nil
				},
				fetch: func(ctx context.Context, result domain.Result) ([]byte, error) {
					calls = append(calls, "fetch nzbindex "+result.Ref)
					switch fixture.freeResult {
					case "timeout":
						<-ctx.Done()
						return nil, ctx.Err()
					case "invalid":
						return []byte("invalid NZB"), nil
					default:
						return []byte(stagedNZB), nil
					}
				},
			}
			easy := stagedEngine{
				name: "easynews",
				search: func(context.Context) ([]domain.Result, error) {
					calls = append(calls, "search easynews")
					return []domain.Result{{Ref: "one"}}, nil
				},
				fetch: func(_ context.Context, result domain.Result) ([]byte, error) {
					calls = append(calls, "fetch easynews "+result.Ref)
					return []byte(stagedNZB), nil
				},
			}
			var uploads atomic.Int32
			downloader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				uploads.Add(1)
				if fixture.rejectUpload {
					_, _ = io.WriteString(w, `{"status":false,"error":"fixture rejection"}`)
					return
				}
				_, _ = io.WriteString(w, `{"status":true,"nzo_ids":["fixture-nzo"]}`)
			}))
			defer downloader.Close()
			client, err := sab.New(downloader.URL, "fixture-key", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			options := fixtureOptions(t.TempDir())
			database, err := store.Open(t.Context(), options.DataDir)
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			freeTimeout := time.Second
			if fixture.freeResult == "timeout" {
				freeTimeout = 100 * time.Millisecond
			}
			service := New(database, []Registration{{Engine: easy, Stage: 1, Timeout: time.Second}, {Engine: free, Stage: 0, Timeout: freeTimeout}}, client, options)
			var send *SendOptions
			if fixture.send {
				send = &SendOptions{}
			}
			job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", Title: "fixture", FirstHit: fixture.firstHit, Engines: fixture.selectedEngines}, send)
			if !slices.Equal(calls, fixture.calls) {
				t.Fatalf("calls = %v, want %v", calls, fixture.calls)
			}
			if job.Hit == nil || job.Hit.Engine != fixture.winner {
				t.Fatalf("hit = %+v, want engine %s", job.Hit, fixture.winner)
			}
			if fixture.send {
				if count := uploads.Load(); count != 1 || job.Send == nil || job.Send.Status != fixture.sendStatus {
					t.Fatalf("sent %d uploads with outcome %+v, want one upload with status %s", count, job.Send, fixture.sendStatus)
				}
			} else if uploads.Load() != 0 || job.Send != nil {
				t.Fatal("search-only job unexpectedly uploaded an NZB")
			}
			if fixture.firstHit && fixture.winner == "nzbindex" && job.Engines["easynews"].Status != "skipped" {
				t.Fatalf("later engine was not marked skipped: %+v", job.Engines["easynews"])
			}
		})
	}
}

func TestFetchUsesOriginatingEngineAfterReopeningStore(t *testing.T) {
	const easyTimeout = 250 * time.Millisecond
	easy := stagedEngine{
		name:   "easynews",
		search: func(context.Context) ([]domain.Result, error) { return []domain.Result{{Ref: "easy-42"}}, nil },
		fetch: func(ctx context.Context, result domain.Result) ([]byte, error) {
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > easyTimeout || result.Ref != "easy-42" {
				t.Errorf("wrong deadline or stored reference: %s, %s", deadline, result.Ref)
			}
			return []byte(stagedNZB), nil
		},
	}
	free := stagedEngine{
		name:   "nzbindex",
		search: func(context.Context) ([]domain.Result, error) { return nil, nil },
		fetch: func(context.Context, domain.Result) ([]byte, error) {
			return nil, errors.New("attempted to fetch an Easynews result using NZBIndex")
		},
	}
	registrations := []Registration{{Engine: free, Timeout: time.Second}, {Engine: easy, Stage: 1, Timeout: easyTimeout}}
	options := fixtureOptions(t.TempDir())
	database, err := store.Open(t.Context(), options.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	query := domain.Query{Header: "fixture", Title: "fixture", FirstHit: true}
	job := finishFixtureJob(t, New(database, registrations, nil, options), database, query, nil)
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(t.Context(), options.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	data, filename, err := New(reopened, registrations, nil, options).NZB(t.Context(), job.Hit.ResultID, false)
	if err != nil || filename != "fixture.nzb" || !strings.Contains(string(data), "article@example.invalid") {
		t.Fatalf("NZB export = %q, %q, %v", data, filename, err)
	}
}

func fixtureOptions(dataDir string) Options {
	return Options{DataDir: dataDir, Priority: -100, Limit: 1, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestClearHistoryRemovesCachedNZBAndClosesSavedJobStream(t *testing.T) {
	options := fixtureOptions(t.TempDir())
	database, err := store.Open(t.Context(), options.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	engine := stagedEngine{
		name:   "nzbindex",
		search: func(context.Context) ([]domain.Result, error) { return []domain.Result{{Ref: "fixture"}}, nil },
		fetch:  func(context.Context, domain.Result) ([]byte, error) { return []byte(stagedNZB), nil },
	}
	service := New(database, []Registration{{Engine: engine, Timeout: time.Second}}, nil, options)
	query := domain.Query{Header: "fixture", Title: "fixture", FirstHit: true}
	job := finishFixtureJob(t, service, database, query, nil)
	if _, _, err := service.NZB(t.Context(), job.Hit.ResultID, false); err != nil {
		t.Fatal(err)
	}
	result, err := database.GetResult(t.Context(), job.Hit.ResultID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.cache.Read(result.SHA256); err != nil {
		t.Fatal(err)
	}
	_, events, unsubscribe, err := service.SnapshotAndSubscribe(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	if err := service.ClearHistory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.cache.Read(result.SHA256); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cached NZB should have been removed: %v", err)
	}
	select {
	case _, ok := <-events:
		if ok {
			t.Fatal("received an event for a cleared job")
		}
	default:
		t.Fatal("the cleared job's event stream was left open")
	}
	newJob := finishFixtureJob(t, service, database, query, nil)
	_, freshEvents, unsubscribeNew, err := service.SnapshotAndSubscribe(t.Context(), newJob.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribeNew()
	select {
	case <-freshEvents:
		t.Fatal("clearing history closed subscriptions for later jobs")
	default:
	}
}

func finishFixtureJob(t *testing.T, service *Service, database *store.Store, query domain.Query, send *SendOptions) *domain.Job {
	t.Helper()
	job, done, err := service.Start(t.Context(), query, send)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture job did not finish")
	}
	latest, err := database.GetJob(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if latest.Status != "done" || latest.FinishedAt == nil {
		t.Fatalf("fixture job was not persisted as done: %+v", latest)
	}
	return latest
}
