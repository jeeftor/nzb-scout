package search

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/store"
)

func TestEventsFollowSavedJobAndSendStates(t *testing.T) {
	awaitSearch := make(chan struct{})
	free := stagedEngine{
		name: "nzbindex",
		search: func(ctx context.Context) ([]domain.Result, error) {
			select {
			case <-awaitSearch:
				return nil, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	easy := eventFixtureEngine("easynews")
	var uploads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"status":true,"nzo_ids":["job-%d"]}`, uploads.Add(1))
	}))
	defer server.Close()
	downloader, err := sab.New(server.URL, "fixture-key", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	options := fixtureOptions(t.TempDir())
	database, err := store.Open(t.Context(), options.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, []Registration{{Engine: free, Timeout: 3 * time.Second}, {Engine: easy, Timeout: time.Second, Stage: 1}}, downloader, options)
	job, _, err := service.Start(t.Context(), domain.Query{Header: "abc", Title: "fixture", Password: "archive-fixture", FirstHit: true}, &SendOptions{Paused: true})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, events, unsubscribe, err := service.SnapshotAndSubscribe(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	close(awaitSearch)
	var names []string
	var resultID string
	for {
		event := nextEvent(t, events)
		names = append(names, event.Name)
		data, err := json.Marshal(event.Data)
		if err != nil || strings.Contains(string(data), "archive-fixture") || strings.Contains(string(data), "fixture-key") {
			t.Fatalf("event %s did not encode safely", event.Name)
		}
		switch event.Name {
		case "result":
			result := event.Data.(domain.Result)
			resultID = result.ID
			if _, err := database.GetResult(t.Context(), resultID); err != nil {
				t.Fatalf("published result before saving it: %v", err)
			}
		case "results":
			results := event.Data.(resultsEvent).Results
			if len(results) != 1 || !results[0].NZBReady {
				t.Fatalf("cache update = %+v", results)
			}
		case "sent":
			record := event.Data.(domain.SendRecord)
			latest, err := database.GetJob(t.Context(), job.ID)
			if err != nil || latest.Send == nil || latest.Send.Record == nil || latest.Send.Record.ID != record.ID || record.NzoID != "job-1" {
				t.Fatalf("published send before saving it: %v", err)
			}
		case "done":
			if event.Data.(doneEvent).Status != "done" {
				t.Fatalf("unexpected done event: %s", data)
			}
		}
		if event.Name == "done" {
			break
		}
	}
	// The snapshot can include the initial searching state. Only transitions
	// newer than the snapshot should be queued for replay.
	want := []string{"engine", "engine", "engine", "result", "results", "sent", "done"}
	if snapshot.Engines["nzbindex"].Status == "queued" {
		want = append([]string{"engine"}, want...)
	}
	if !slices.Equal(names, want) {
		t.Fatalf("events = %v, want %v", names, want)
	}
	if _, err := service.Send(t.Context(), resultID, SendOptions{Paused: true}); err != nil {
		t.Fatal(err)
	}
	if event := nextEvent(t, events); event.Name != "sent" || event.Data.(domain.SendRecord).NzoID != "job-2" {
		t.Fatalf("expected a manual sent event after done, got %+v", event)
	}
}

func TestDedupePublishesCanonicalResultReplacement(t *testing.T) {
	options := fixtureOptions(t.TempDir())
	database, err := store.Open(t.Context(), options.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, []Registration{
		{Engine: eventFixtureEngine("nzbindex"), Timeout: time.Second},
		{Engine: eventFixtureEngine("easynews"), Timeout: time.Second, Stage: 1},
	}, nil, options)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "abc", Title: "fixture"}, nil)
	if len(job.Results) != 2 {
		t.Fatalf("expected two unresolved results, got %+v", job.Results)
	}
	events, unsubscribe := service.Subscribe(job.ID)
	defer unsubscribe()
	for i, result := range job.Results {
		if _, _, err := service.NZB(t.Context(), result.ID, false); err != nil {
			t.Fatal(err)
		}
		event := nextEvent(t, events)
		if event.Name != "results" {
			t.Fatalf("expected result replacement, got %+v", event)
		}
		results := event.Data.(resultsEvent).Results
		if len(results) != 2-i {
			t.Fatalf("replacement %d = %+v", i, results)
		}
		if i == 1 && !slices.Equal(results[0].Engines, []string{"nzbindex", "easynews"}) {
			t.Fatalf("canonical result is missing source engines: %+v", results[0])
		}
	}
}

func TestLateSubscriberReceivesCurrentScanProgress(t *testing.T) {
	service := New(nil, nil, nil, Options{})
	hub := &service.events
	initial := progressEvent{Engine: "directsearch", Total: 20}
	latest := progressEvent{Engine: "directsearch", Scanned: 12, Total: 20}
	hub.publish("lookup", Event{Name: "progress", Data: initial})
	hub.publish("lookup", Event{Name: "progress", Data: latest})
	stream, stop := hub.subscribe("lookup")
	defer stop()
	if event := nextEvent(t, stream); event.Name != "progress" || event.Data != latest {
		t.Fatalf("progress replay = %+v, want %+v", event, latest)
	}

	hub.publish("lookup", engineTransition("directsearch", domain.EngineState{Status: "none"}))
	after, stopAfter := hub.subscribe("lookup")
	defer stopAfter()
	select {
	case event := <-after:
		t.Fatalf("completed search replayed %+v", event)
	default:
	}
}

func TestSlowSubscriberIsDisconnectedWithoutBlockingOtherJobs(t *testing.T) {
	service := New(nil, nil, nil, Options{})
	lagging, unsubscribe := service.Subscribe("busy")
	fast, stopFast := service.Subscribe("busy")
	defer stopFast()
	other, stopOther := service.Subscribe("other")
	defer stopOther()
	for i := 0; i <= subscriberBuffer; i++ {
		service.events.publish("busy", Event{Name: "result", Data: i})
		if event := nextEvent(t, fast); event.Data != i {
			t.Fatalf("fast subscriber skipped event %d: %+v", i, event)
		}
	}
	for i := 0; i < subscriberBuffer; i++ {
		nextEvent(t, lagging)
	}
	assertEventStreamClosed(t, lagging)
	unsubscribe()
	unsubscribe()
	select {
	case event := <-other:
		t.Fatalf("other job received %+v", event)
	default:
	}
	if err := service.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertEventStreamClosed(t, fast)
	assertEventStreamClosed(t, other)
	late, stopLate := service.Subscribe("other")
	defer stopLate()
	assertEventStreamClosed(t, late)
}

func eventFixtureEngine(name string) stagedEngine {
	return stagedEngine{
		name: name,
		search: func(context.Context) ([]domain.Result, error) {
			return []domain.Result{{Ref: "fixture-ref"}}, nil
		},
		fetch: func(context.Context, domain.Result) ([]byte, error) {
			return []byte(stagedNZB), nil
		},
	}
}

func nextEvent(t *testing.T, stream <-chan Event) Event {
	t.Helper()
	select {
	case event, open := <-stream:
		if !open {
			t.Fatal("event stream closed early")
		}
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for an event")
		return Event{}
	}
}

func assertEventStreamClosed(t *testing.T, stream <-chan Event) {
	t.Helper()
	select {
	case event, open := <-stream:
		if open {
			t.Fatalf("stream still contains %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("event stream did not close")
	}
}
