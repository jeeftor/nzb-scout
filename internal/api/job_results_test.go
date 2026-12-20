package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/search"
	"github.com/jeeftor/nzb-scout/internal/store"
	"github.com/oklog/ulid/v2"
)

func TestJobResultsEndpointPagesResultsAndValidatesCursors(t *testing.T) {
	dir := t.TempDir()
	database, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	postedAt := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	newJob := func(resultCount int) *domain.Job {
		job := &domain.Job{
			ID: ulid.Make().String(), Status: "running", CreatedAt: postedAt,
			Query:   domain.Query{Header: "fixture", Title: "fixture"},
			Engines: map[string]domain.EngineState{},
		}
		if err := database.CreateJob(t.Context(), job); err != nil {
			t.Fatal(err)
		}
		for index := 0; index < resultCount; index++ {
			job.Results = append(job.Results, domain.Result{
				ID: ulid.Make().String(), JobID: job.ID, Engines: []string{"nzbindex"}, Subject: "fixture",
				Poster: "poster", PostedAt: postedAt, Size: int64(index + 1), Files: 1, Groups: []string{"alt.binaries.fixture"},
			})
		}
		job.Status = "done"
		if err := database.SaveJob(t.Context(), job); err != nil {
			t.Fatal(err)
		}
		return job
	}
	job := newJob(3)
	big := newJob(101)
	other := newJob(1)
	handler := NewHandler(database, Options{Search: search.New(database, nil, nil, search.Options{DataDir: dir})})

	path := "/api/v1/jobs/" + job.ID + "/results?limit=1"
	for pageNumber := 0; pageNumber < 3; pageNumber++ {
		response := requestAPI(handler, http.MethodGet, path, "")
		if response.Code != http.StatusOK {
			t.Fatalf("result page %d returned %d: %s", pageNumber+1, response.Code, response.Body)
		}
		checkContract(t, http.MethodGet, path, response)
		var page domain.ResultPage
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if page.Total != 3 || len(page.Results) != 1 || page.Results[0].ID != job.Results[pageNumber].ID {
			t.Fatalf("unexpected result page %d: %+v", pageNumber+1, page)
		}
		if pageNumber < 2 {
			if page.NextCursor != job.Results[pageNumber].ID {
				t.Fatalf("page %d cursor = %q, want %q", pageNumber+1, page.NextCursor, job.Results[pageNumber].ID)
			}
			path = "/api/v1/jobs/" + job.ID + "/results?limit=1&cursor=" + page.NextCursor
		} else if page.NextCursor != "" {
			t.Fatalf("final page cursor = %q", page.NextCursor)
		}
	}

	embedded := requestAPI(handler, http.MethodGet, "/api/v1/jobs/"+job.ID, "")
	var complete domain.Job
	if err := json.Unmarshal(embedded.Body.Bytes(), &complete); err != nil || embedded.Code != http.StatusOK || len(complete.Results) != 3 {
		t.Fatalf("job response no longer embeds complete results: %d %s (%v)", embedded.Code, embedded.Body, err)
	}

	defaultPath := "/api/v1/jobs/" + big.ID + "/results"
	defaultResponse := requestAPI(handler, http.MethodGet, defaultPath, "")
	checkContract(t, http.MethodGet, defaultPath, defaultResponse)
	var defaultPage domain.ResultPage
	if err := json.Unmarshal(defaultResponse.Body.Bytes(), &defaultPage); err != nil || defaultResponse.Code != http.StatusOK ||
		defaultPage.Total != 101 || len(defaultPage.Results) != 100 || defaultPage.NextCursor != big.Results[99].ID {
		t.Fatalf("unexpected default result page: %d %+v (%v)", defaultResponse.Code, defaultPage, err)
	}

	for _, query := range []string{"limit=0", "limit=501", "limit=one", "cursor=not-a-cursor", "cursor=" + other.Results[0].ID} {
		response := requestAPI(handler, http.MethodGet, "/api/v1/jobs/"+job.ID+"/results?"+query, "")
		if response.Code != http.StatusBadRequest || !json.Valid(response.Body.Bytes()) {
			t.Errorf("invalid query %q returned %d: %s", query, response.Code, response.Body)
		}
	}
	missing := requestAPI(handler, http.MethodGet, "/api/v1/jobs/"+ulid.Make().String()+"/results", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing job returned %d: %s", missing.Code, missing.Body)
	}
}
