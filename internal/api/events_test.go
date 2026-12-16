package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

func TestClearHistoryRejectsActiveUploadThenDeletesSavedJobs(t *testing.T) {
	uploadStarted := make(chan struct{})
	uploadResponse := make(chan struct{})
	var uploads atomic.Int32
	handler, _ := setupSearchFixture(t, &fixtureIndex{
		results: []domain.Result{{Ref: "good", Subject: "fixture"}},
	}, func(w http.ResponseWriter, r *http.Request) {
		if uploads.Add(1) != 1 {
			t.Error("clearing history contacted SABnzbd again")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		close(uploadStarted)
		select {
		case <-uploadResponse:
			_, _ = io.WriteString(w, `{"status":true,"nzo_ids":["clear_fixture"]}`)
		case <-r.Context().Done():
		}
	})
	const history = "/api/v1/history"
	searchResult := requestAPI(handler, http.MethodGet, "/api/v1/search?header=fixture", "")
	location := searchResult.Header().Get("Location")
	if searchResult.Code != http.StatusOK {
		t.Fatalf("search returned %d: %s", searchResult.Code, searchResult.Body)
	}
	job := pollJob(t, handler, location)
	resultPath := "/api/v1/results/" + job.Results[0].ID

	foreign := httptest.NewRequest(http.MethodDelete, history, nil)
	foreign.Header.Set("Origin", "https://other.example.test")
	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, foreign)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("cross-origin clear returned %d", denied.Code)
	}
	checkContract(t, http.MethodDelete, history, denied)

	upload := make(chan *httptest.ResponseRecorder, 1)
	go func() { upload <- requestAPI(handler, http.MethodPost, resultPath+"/send", "") }()
	select {
	case <-uploadStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("SABnzbd did not receive the fixture upload")
	}
	blocked := requestAPI(handler, http.MethodDelete, history, "")
	close(uploadResponse)
	if blocked.Code != http.StatusConflict || !strings.Contains(blocked.Body.String(), "history_busy") {
		t.Fatalf("clear during upload returned %d: %s", blocked.Code, blocked.Body)
	}
	checkContract(t, http.MethodDelete, history, blocked)
	select {
	case sent := <-upload:
		if sent.Code != http.StatusOK {
			t.Fatalf("send returned %d: %s", sent.Code, sent.Body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("upload did not finish")
	}
	before := requestAPI(handler, http.MethodGet, history, "")
	if !strings.Contains(before.Body.String(), "clear_fixture") {
		t.Fatal("the finished upload was not recorded in history")
	}
	for range 2 {
		cleared := requestAPI(handler, http.MethodDelete, history, "")
		if cleared.Code != http.StatusNoContent || cleared.Body.Len() != 0 {
			t.Fatalf("clear returned %d: %s", cleared.Code, cleared.Body)
		}
		checkContract(t, http.MethodDelete, history, cleared)
	}
	for _, path := range []string{location, resultPath} {
		if got := requestAPI(handler, http.MethodGet, path, ""); got.Code != http.StatusNotFound {
			t.Fatalf("removed path %s returned %d", path, got.Code)
		}
	}
	after := requestAPI(handler, http.MethodGet, history, "")
	var remaining domain.HistoryPage
	if err := json.Unmarshal(after.Body.Bytes(), &remaining); err != nil || after.Code != http.StatusOK || len(remaining.Items) != 0 {
		t.Fatalf("cleared history returned %d: %s (%v)", after.Code, after.Body, err)
	}
}

func TestClearHistoryRejectsActiveSearch(t *testing.T) {
	gate := make(chan struct{})
	defer close(gate)
	index := &fixtureIndex{gate: gate}
	handler, _ := setupSearchFixture(t, index, func(http.ResponseWriter, *http.Request) {
		t.Error("unexpected SABnzbd request")
	})
	created := requestAPI(handler, http.MethodPost, "/api/v1/jobs", `{"header":"fixture"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create returned %d: %s", created.Code, created.Body)
	}
	clear := requestAPI(handler, http.MethodDelete, "/api/v1/history", "")
	if clear.Code != http.StatusConflict || !strings.Contains(clear.Body.String(), "history_busy") {
		t.Fatalf("clear during search returned %d: %s", clear.Code, clear.Body)
	}
	job := requestAPI(handler, http.MethodGet, created.Header().Get("Location"), "")
	if job.Code != http.StatusOK {
		t.Fatalf("running job returned %d: %s", job.Code, job.Body)
	}
}

func TestJobEventsRemainOpenForSendAndHistory(t *testing.T) {
	gate := make(chan struct{})
	index := &fixtureIndex{gate: gate, results: []domain.Result{{Ref: "good", Subject: "fixture"}}}
	handler, _ := setupSearchFixture(t, index, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":true,"nzo_ids":["history_send"]}`)
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	created := requestAPI(handler, http.MethodPost, "/api/v1/jobs", `{"header":"TEST","title":"Event history","password":"hidden-from-events"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create job returned %d: %s", created.Code, created.Body)
	}
	location := created.Header().Get("Location")
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+location+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.Header.Get("Content-Type") != "text/event-stream" || stream.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("unexpected event headers: %v", stream.Header)
	}
	reader := bufio.NewReader(stream.Body)
	if name, raw := readFixtureEvent(t, reader); name != "snapshot" || strings.Contains(raw, "hidden-from-events") {
		t.Fatalf("expected redacted snapshot, got %s", name)
	}
	close(gate)
	var resultID string
	for name, raw := readFixtureEvent(t, reader); name != "done"; name, raw = readFixtureEvent(t, reader) {
		if name == "result" {
			var result domain.Result
			if err := json.Unmarshal([]byte(raw), &result); err != nil {
				t.Fatal(err)
			}
			resultID = result.ID
		}
	}
	if resultID == "" {
		t.Fatal("stream ended the search without a result event")
	}
	response := requestAPI(handler, http.MethodPost, "/api/v1/results/"+resultID+"/send", "")
	if response.Code != http.StatusOK {
		t.Fatalf("send returned %d: %s", response.Code, response.Body)
	}
	for name, raw := readFixtureEvent(t, reader); ; name, raw = readFixtureEvent(t, reader) {
		if name == "sent" {
			if !strings.Contains(raw, "history_send") {
				t.Fatal("send event did not include the SABnzbd ID")
			}
			break
		}
	}

	history := requestAPI(handler, http.MethodGet, "/api/v1/history?q=history", "")
	var page struct {
		Items []struct {
			Job   json.RawMessage `json:"job"`
			Sends []struct {
				NzoID    string `json:"nzoId"`
				Password string `json:"password"`
			} `json:"sends"`
		} `json:"items"`
	}
	if err := json.Unmarshal(history.Body.Bytes(), &page); err != nil || history.Code != http.StatusOK || len(page.Items) != 1 {
		t.Fatalf("history returned %d: %s (%v)", history.Code, history.Body, err)
	}
	if len(page.Items[0].Sends) != 1 || page.Items[0].Sends[0].NzoID != "history_send" || page.Items[0].Sends[0].Password != "hidden-from-events" {
		t.Fatal("history did not retain the send with its archive password")
	}
	if strings.Contains(string(page.Items[0].Job), "hidden-from-events") {
		t.Fatal("history job details leaked the archive password")
	}
}

func readFixtureEvent(t *testing.T, reader *bufio.Reader) (string, string) {
	t.Helper()
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	data, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if separator, err := reader.ReadString('\n'); err != nil || separator != "\n" {
		t.Fatalf("malformed event frame: %q (%v)", separator, err)
	}
	return strings.TrimSpace(strings.TrimPrefix(line, "event: ")), strings.TrimSpace(strings.TrimPrefix(data, "data: "))
}
