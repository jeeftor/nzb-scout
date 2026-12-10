package api

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

func TestJobSendsListsOnlyConfirmedSendsForRequestedJob(t *testing.T) {
	index := &fixtureIndex{results: []domain.Result{{Ref: "good", Subject: "fixture"}}}
	handler, _ := setupSearchFixture(t, index, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":true,"nzo_ids":["job_send"]}`)
	})
	create := func(input string) (string, domain.Job) {
		t.Helper()
		created := requestAPI(handler, http.MethodPost, "/api/v1/jobs", input)
		if created.Code != http.StatusCreated {
			t.Fatalf("create job returned %d: %s", created.Code, created.Body)
		}
		location := created.Header().Get("Location")
		return location, pollJob(t, handler, location)
	}

	firstLocation, first := create(`{"header":"FIRST"}`)
	secondLocation, _ := create(`{"header":"SECOND"}`)
	if len(first.Results) != 1 {
		t.Fatalf("expected a sendable result, got %+v", first.Results)
	}
	sent := requestAPI(handler, http.MethodPost, "/api/v1/results/"+first.Results[0].ID+"/send", "")
	if sent.Code != http.StatusOK {
		t.Fatalf("send returned %d: %s", sent.Code, sent.Body)
	}

	path := firstLocation + "/sends"
	response := requestAPI(handler, http.MethodGet, path, "")
	var records []domain.SendRecord
	if err := json.Unmarshal(response.Body.Bytes(), &records); response.Code != http.StatusOK || err != nil {
		t.Fatalf("job sends returned %d: %s (%v)", response.Code, response.Body, err)
	}
	if len(records) != 1 || records[0].ResultID != first.Results[0].ID || records[0].NzoID != "job_send" {
		t.Fatalf("expected the confirmed send for the first job, got %+v", records)
	}
	checkContract(t, http.MethodGet, path, response)

	empty := requestAPI(handler, http.MethodGet, secondLocation+"/sends", "")
	if empty.Code != http.StatusOK || empty.Body.String() != "[]\n" {
		t.Fatalf("unrelated job sends returned %d: %s", empty.Code, empty.Body)
	}
	missing := requestAPI(handler, http.MethodGet, "/api/v1/jobs/missing/sends", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing job sends returned %d: %s", missing.Code, missing.Body)
	}
}
