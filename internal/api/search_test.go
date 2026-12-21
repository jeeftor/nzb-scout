package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers/legacy"
	apispec "github.com/jeeftor/nzb-scout/api"
	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/search"
	"github.com/jeeftor/nzb-scout/internal/store"
)

type fixtureIndex struct {
	name               string
	gate               <-chan struct{}
	results            []domain.Result
	calls              atomic.Int32
	legacyBinSearchNZB bool
}

func (f *fixtureIndex) Name() string {
	if f.name != "" {
		return f.name
	}
	return "nzbindex"
}
func (f *fixtureIndex) Validate(domain.Query) error { return nil }
func (f *fixtureIndex) Search(ctx context.Context, _ domain.Query, _ func(int64, int64)) ([]domain.Result, error) {
	f.calls.Add(1)
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return append([]domain.Result(nil), f.results...), nil
}

func (f *fixtureIndex) FetchNZB(_ context.Context, result domain.Result) ([]byte, error) {
	if result.Ref == "bad" {
		return []byte(`<html>broken result</html>`), nil
	}
	prefix := `<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">`
	subject := "fixture.rar"
	if f.legacyBinSearchNZB {
		prefix = `<?xml version="1.0" encoding="iso-8859-1" ?>` +
			`<nzb xmlns="https://www.newzbin.com/DTD/2003/nzb">`
		subject = "caf\xe9.rar"
	}
	extraFile := ""
	if result.Ref == "wrong-group-nzb" {
		extraFile = `<file subject="outside"><groups><group>alt.binaries.outside</group></groups><segments><segment number="1">outside@example.test</segment></segments></file>`
	}
	return []byte(prefix + `<head><meta type="password">source-password</meta></head>` +
		`<file poster="fixture" date="1700000000" subject="&quot;` + subject + `&quot; yEnc (1/1)"><groups>` +
		`<group>alt.binaries.test</group></groups><segments><segment bytes="10" number="1">fixture@example.test</segment></segments></file>` + extraFile + `</nzb>`), nil
}

func setupSearchFixture(t *testing.T, engine *fixtureIndex, download http.HandlerFunc) (http.Handler, *store.Store) {
	t.Helper()
	return setupSearchEngines(t, []search.Registration{{Engine: engine, Timeout: 2 * time.Second}}, download)
}

func setupSearchEngines(t *testing.T, engines []search.Registration, download http.HandlerFunc, groups ...string) (http.Handler, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	database, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	fixture := httptest.NewServer(download)
	t.Cleanup(fixture.Close)
	client, err := sab.New(fixture.URL+"/sabnzbd", "fixture-key", 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.DiscardHandler)
	service := search.New(database, engines, client, search.Options{
		DataDir: dir, Category: "default", Priority: -100, Limit: 4, Logger: logger, DefaultGroups: groups,
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := service.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	return NewHandler(database, Options{Logger: logger, Search: service, FirstHit: true}), database
}

func TestNZBLNKJobFallsBackToEasynews(t *testing.T) {
	index := &fixtureIndex{}
	easy := &fixtureIndex{name: "easynews", results: []domain.Result{{Ref: "good", Subject: "fixture"}}}
	handler, _ := setupSearchEngines(t, []search.Registration{
		{Engine: easy, Timeout: 2 * time.Second, Stage: 1},
		{Engine: index, Timeout: 2 * time.Second, Stage: 0},
	}, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer r.MultipartForm.RemoveAll()
		if r.FormValue("password") != "part+two" || r.FormValue("nzbname") != "An Audiobook" {
			t.Error("SABnzbd did not receive the link's archive password and title")
		}
		_, _ = io.WriteString(w, `{"status":true,"nzo_ids":["fixture_easy"]}`)
	})
	malformed := requestAPI(handler, http.MethodPost, "/api/v1/jobs", `{"nzblnk":"nzblnk:?h=ABC","header":""}`)
	if malformed.Code != http.StatusBadRequest || index.calls.Load() != 0 {
		t.Fatal("mixed input was not rejected before starting a job")
	}
	created := requestAPI(handler, http.MethodPost, "/api/v1/jobs", `{"nzblnk":"nzblnk:?h=ABC&t=An+Audiobook&p=part%2Btwo&g=first.group&g=second.group&d=01.12.2026"}`)
	if created.Code != http.StatusCreated || strings.Contains(created.Body.String(), "part+two") {
		t.Fatalf("create job returned %d: %s", created.Code, created.Body)
	}
	job := pollJob(t, handler, created.Header().Get("Location"))
	if job.Hit == nil || job.Hit.Engine != "easynews" || job.Engines["nzbindex"].Status != "none" ||
		len(job.Query.Groups) != 2 || job.Query.Groups[0] != "first.group" || job.Query.Title != "An Audiobook" {
		t.Fatalf("unexpected job: %+v", job)
	}
	sent := requestAPI(handler, http.MethodPost, "/api/v1/results/"+job.Hit.ResultID+"/send", "")
	if sent.Code != http.StatusOK || !strings.Contains(sent.Body.String(), "fixture_easy") {
		t.Fatalf("send returned %d: %s", sent.Code, sent.Body)
	}
}

func TestRepeatJobPreservesStoredSearchOptions(t *testing.T) {
	const password = "fixture-repeat-password"
	index := &fixtureIndex{results: []domain.Result{{Ref: "good", Subject: "fixture"}}}
	handler, _ := setupSearchFixture(t, index, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("repeating a search unexpectedly contacted SABnzbd")
		w.WriteHeader(http.StatusBadRequest)
	})
	created := requestAPI(handler, http.MethodPost, "/api/v1/jobs",
		`{"header":"ABC","title":"Fixture title","password":"`+password+`","firstHit":false,"directWorkers":8,"maxResults":25,"groups":["alt.binaries.test"]}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create job returned %d: %s", created.Code, created.Body)
	}
	original := pollJob(t, handler, created.Header().Get("Location"))

	repeated := requestAPI(handler, http.MethodPost, "/api/v1/jobs/"+original.ID+"/repeat", "")
	if repeated.Code != http.StatusCreated {
		t.Fatalf("repeat returned %d: %s", repeated.Code, repeated.Body)
	}
	if strings.Contains(repeated.Body.String(), password) {
		t.Fatal("repeat response exposed the archive password")
	}
	job := pollJob(t, handler, repeated.Header().Get("Location"))
	if job.ID == original.ID || job.Query.Title != original.Query.Title || job.Query.FirstHit || job.Query.DirectWorkers != 8 || job.Query.MaxResults != 25 ||
		len(job.Query.Groups) != 1 || job.Query.Groups[0] != "alt.binaries.test" || job.Hit == nil || job.Send != nil {
		t.Fatalf("unexpected repeated job: %+v", job)
	}

	export := requestAPI(handler, http.MethodGet, "/api/v1/results/"+job.Hit.ResultID+"/nzb", "")
	if export.Code != http.StatusOK || !strings.Contains(export.Body.String(), `type="password">`+password+`</meta>`) {
		t.Fatalf("repeated job's NZB did not contain its stored password (HTTP %d)", export.Code)
	}
	missing := requestAPI(handler, http.MethodPost, "/api/v1/jobs/missing/repeat", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("repeat missing job returned %d: %s", missing.Code, missing.Body)
	}
}

func TestStrictGroupSearchFiltersResultsBeforeHandoff(t *testing.T) {
	const group = "alt.binaries.test"
	index := &fixtureIndex{results: []domain.Result{
		{Ref: "outside", Subject: "Outside group", Groups: []string{"alt.binaries.test.other"}},
		{Ref: "unknown", Subject: "Unknown group"},
		{Ref: "wrong-group-nzb", Subject: "Mixed descriptor", Groups: []string{group}},
		{Ref: "good", Subject: "Selected group", Groups: []string{group, "alt.binaries.crosspost"}},
	}}
	easy := &fixtureIndex{name: "easynews"}
	king := &fixtureIndex{name: "nzbking"}
	var uploads atomic.Int32
	handler, _ := setupSearchEngines(t, []search.Registration{
		{Engine: index, Timeout: time.Second},
		{Engine: king, Timeout: time.Second},
		{Engine: easy, Stage: 1, Timeout: time.Second},
	}, func(w http.ResponseWriter, _ *http.Request) {
		uploads.Add(1)
		_, _ = io.WriteString(w, `{"status":true,"nzo_ids":["fixture-nzo"]}`)
	}, group)
	path := "/api/v1/search?header=fixture&limit_groups=1&send=1"
	once := requestAPI(handler, http.MethodGet, path, "")
	checkContract(t, http.MethodGet, path, once)
	var response oneShotResponse
	if err := json.Unmarshal(once.Body.Bytes(), &response); err != nil || once.Code != http.StatusOK || response.Job == nil {
		t.Fatalf("strict one-shot returned %d: %s (%v)", once.Code, once.Body, err)
	}
	job := response.Job
	if !job.Query.LimitGroups || len(job.Query.Groups) != 1 || job.Query.Groups[0] != group ||
		len(job.Results) != 2 || job.Results[0].Subject != "Mixed descriptor" || job.Results[1].Subject != "Selected group" ||
		job.Hit == nil || job.Hit.ResultID != job.Results[1].ID || uploads.Load() != 1 {
		t.Fatalf("unexpected strict job: %+v", job)
	}
	for _, skipped := range []*fixtureIndex{easy, king} {
		state := job.Engines[skipped.Name()]
		if skipped.calls.Load() != 0 || state.Status != "skipped" || !strings.Contains(state.Error, "Group filtering") {
			t.Fatalf("strict search did not skip %s: %+v", skipped.Name(), state)
		}
	}
	attempt := requestAPI(handler, http.MethodPost, "/api/v1/results/"+job.Results[0].ID+"/send", "")
	if attempt.Code != http.StatusBadGateway || !strings.Contains(attempt.Body.String(), "outside the selected newsgroups") || uploads.Load() != 1 {
		t.Fatalf("manual send did not reject an out-of-scope NZB (%d): %s", attempt.Code, attempt.Body)
	}
	saved := pollJob(t, handler, "/api/v1/jobs/"+job.ID)
	if !saved.Query.LimitGroups || len(saved.Query.Groups) != 1 || saved.Query.Groups[0] != group {
		t.Fatalf("resolved strict scope was lost: %+v", saved.Query)
	}
}

func TestStrictGroupSearchNeedsGroups(t *testing.T) {
	index := &fixtureIndex{}
	handler, _ := setupSearchFixture(t, index, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("invalid request unexpectedly used SABnzbd")
		w.WriteHeader(http.StatusBadRequest)
	})
	for _, request := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/jobs", `{"header":"fixture","limitGroups":true}`},
		{http.MethodGet, "/api/v1/search?header=fixture&limit_groups=1", ""},
		{http.MethodGet, "/api/v1/search?header=fixture&limit_groups=2", ""},
	} {
		response := requestAPI(handler, request.method, request.path, request.body)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "invalid_query") {
			t.Fatalf("%s %s returned %d: %s", request.method, request.path, response.Code, response.Body)
		}
	}
	if index.calls.Load() != 0 {
		t.Fatal("invalid request contacted an upstream provider")
	}
	created := requestAPI(handler, http.MethodPost, "/api/v1/jobs", `{"header":"fixture","limitGroups":true,"groups":["alt.binaries.test"]}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("strict JSON job with explicit groups returned %d: %s", created.Code, created.Body)
	}
	job := pollJob(t, handler, created.Header().Get("Location"))
	if !job.Query.LimitGroups || len(job.Query.Groups) != 1 || job.Query.Groups[0] != "alt.binaries.test" {
		t.Fatalf("strict JSON scope was lost: %+v", job.Query)
	}
}

func TestSearchSourcePermalink(t *testing.T) {
	handler, _ := setupSearchFixture(t, &fixtureIndex{}, http.NotFound)
	const post = "https://abook.link/d/27/15"
	const board = "kids-children-12"
	created := requestAPI(handler, http.MethodPost, "/api/v1/jobs", `{"header":"fixture","sourceUrl":"`+post+`","sourceBoard":"`+board+`"}`)
	var job domain.Job
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &job) != nil ||
		job.Query.SourceURL != post || job.Query.SourceBoard != board {
		t.Fatalf("POST jobs = %d %s", created.Code, created.Body)
	}

	history := requestAPI(handler, http.MethodGet, "/api/v1/history", "")
	var page domain.HistoryPage
	if history.Code != http.StatusOK || json.Unmarshal(history.Body.Bytes(), &page) != nil ||
		len(page.Items) != 1 || page.Items[0].Job.Query.SourceURL != post || page.Items[0].Job.Query.SourceBoard != board {
		t.Fatalf("GET history = %d %s", history.Code, history.Body)
	}

	const discussion = "https://abook.link/d/27"
	searchPath := "/api/v1/search?header=fixture&source_url=" + url.QueryEscape(discussion)
	oneShot := requestAPI(handler, http.MethodGet, searchPath+"&source_board="+board, "")
	var response struct {
		Job domain.Job `json:"job"`
	}
	if oneShot.Code != http.StatusNotFound || json.Unmarshal(oneShot.Body.Bytes(), &response) != nil ||
		response.Job.Query.SourceURL != discussion || response.Job.Query.SourceBoard != board {
		t.Fatalf("GET search = %d %s", oneShot.Code, oneShot.Body)
	}
	for _, invalidPath := range []string{
		searchPath + "&source_board=kids-children-12&source_board=other",
		searchPath + "&source_board=kids%2F..",
		"/api/v1/search?header=fixture&source_board=kids-children-12",
	} {
		rejected := requestAPI(handler, http.MethodGet, invalidPath, "")
		if rejected.Code != http.StatusBadRequest || !strings.Contains(rejected.Body.String(), `"invalid_query"`) {
			t.Errorf("GET invalid source board = %d %s", rejected.Code, rejected.Body)
		}
	}

	for _, invalid := range []string{
		"javascript:alert(1)", "http://abook.link/d/27", "https://abook.link.evil.test/d/27",
		"https://user:secret@abook.link/d/27", "https://abook.link:443/d/27", "https://abook.link/api/token",
		"https://abook.link/d/27?tracking=secret", "https://abook.link/d/27#7",
		"https://abook.link/d/27/0", "https://abook.link/d/27/%31", "https://abook.link/d/27/1/2",
	} {
		data, err := json.Marshal(map[string]string{"header": "fixture", "sourceUrl": invalid})
		if err != nil {
			t.Fatal(err)
		}
		rejected := requestAPI(handler, http.MethodPost, "/api/v1/jobs", string(data))
		if rejected.Code != http.StatusBadRequest || !strings.Contains(rejected.Body.String(), `"invalid_query"`) ||
			strings.Contains(rejected.Body.String(), invalid) {
			t.Errorf("invalid source %q = %d %s", invalid, rejected.Code, rejected.Body)
		}
	}
}

func requestAPI(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(method, path, strings.NewReader(body)))
	return response
}

func checkContract(t *testing.T, method, path string, response *httptest.ResponseRecorder) {
	t.Helper()
	document, err := apispec.JSON()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := openapi3.NewLoader().LoadFromData(document)
	if err != nil {
		t.Fatal(err)
	}
	router, err := legacy.NewRouter(schema)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(method, path, nil)
	route, params, err := router.FindRoute(request)
	if err != nil {
		t.Fatal(err)
	}
	input := openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: request, PathParams: params, Route: route},
		Status:                 response.Code, Header: response.Header(),
	}
	input.SetBodyBytes(response.Body.Bytes())
	if err := openapi3filter.ValidateResponse(t.Context(), &input); err != nil {
		t.Fatalf("response does not match OpenAPI: %v", err)
	}
}

func pollJob(t *testing.T, handler http.Handler, location string) domain.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		response := requestAPI(handler, http.MethodGet, location, "")
		var job domain.Job
		if err := json.Unmarshal(response.Body.Bytes(), &job); err != nil || response.Code != http.StatusOK {
			t.Fatalf("poll returned %d: %s (%v)", response.Code, response.Body, err)
		}
		if job.Status != "running" {
			return job
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("job did not reach a terminal state")
	return domain.Job{}
}

func TestOneShotTimeoutThenSendAndExport(t *testing.T) {
	gate := make(chan struct{})
	index := &fixtureIndex{gate: gate, results: []domain.Result{{Ref: "bad", Subject: "broken"}, {Ref: "good", Subject: "usable"}}}
	var sentCount atomic.Int32
	handler, _ := setupSearchFixture(t, index, func(w http.ResponseWriter, r *http.Request) {
		sentCount.Add(1)
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer r.MultipartForm.RemoveAll()
		if r.URL.Path != "/sabnzbd/api" || r.URL.Query().Get("apikey") != "fixture-key" ||
			r.FormValue("mode") != "addfile" || r.FormValue("cat") != "test" ||
			r.FormValue("priority") != "-2" || r.FormValue("password") != "fixture-pass" ||
			r.FormValue("nzbname") != "My Audiobook" {
			t.Error("unexpected SABnzbd upload fields")
		}
		file, header, err := r.FormFile("name")
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		body, err := io.ReadAll(file)
		if err != nil || header.Filename != "My Audiobook.nzb" || !strings.Contains(string(body), "fixture@example.test") {
			t.Error("SABnzbd did not receive the next usable NZB with a plain filename")
		}
		_, _ = io.WriteString(w, `{"status":true,"nzo_ids":["fixture_nzo"]}`)
	})
	path := "/api/v1/search?header=abc&title=My%20Audiobook&password=fixture-pass&send=1&paused=1&cat=test&wait=0"
	start := requestAPI(handler, http.MethodGet, path, "")
	location := start.Header().Get("Location")
	if start.Code != http.StatusAccepted || !strings.HasPrefix(location, "/api/v1/jobs/") || strings.Contains(start.Body.String(), "fixture-pass") {
		t.Fatalf("expected redacted 202 and job URL, got %d %q: %s", start.Code, location, start.Body)
	}
	checkContract(t, http.MethodGet, path, start)
	close(gate)
	job := pollJob(t, handler, location)
	if job.Status != "done" || job.Send == nil || job.Send.Status != "sent" || job.Send.Record == nil ||
		job.Send.Record.NzoID != "fixture_nzo" || !job.Send.Record.Paused || len(job.Results) != 2 || job.Hit == nil || job.Hit.ResultID != job.Results[1].ID {
		t.Fatalf("unexpected terminal job: %+v", job)
	}
	fixturePath := "/api/v1/results/" + job.Hit.ResultID + "/nzb"
	for _, item := range []struct{ suffix, name string }{
		{"", "My Audiobook.nzb"}, {"?include_password=1", "My Audiobook {{fixture-pass}}.nzb"},
	} {
		export := requestAPI(handler, http.MethodGet, fixturePath+item.suffix, "")
		_, params, err := mime.ParseMediaType(export.Header().Get("Content-Disposition"))
		if export.Code != http.StatusOK || err != nil || params["filename"] != item.name || export.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("unexpected export %d with filename %q: %v", export.Code, params["filename"], err)
		}
	}
	checkContract(t, http.MethodGet, location, requestAPI(handler, http.MethodGet, location, ""))
	if sentCount.Load() != 1 {
		t.Errorf("sent %d uploads, expected one", sentCount.Load())
	}
}

func TestSearchSendsOnlyOnExplicitAuthorizedRequest(t *testing.T) {
	index := &fixtureIndex{results: []domain.Result{{Ref: "good", Subject: "usable"}}}
	var uploads atomic.Int32
	handler, _ := setupSearchFixture(t, index, func(w http.ResponseWriter, _ *http.Request) {
		uploads.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	})
	path := "/api/v1/search?header=abc&send=1"
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Origin", "https://elsewhere.example")
	crossOrigin := httptest.NewRecorder()
	handler.ServeHTTP(crossOrigin, req)
	if crossOrigin.Code != http.StatusForbidden {
		t.Fatalf("cross-origin send returned %d", crossOrigin.Code)
	}
	if result := requestAPI(handler, http.MethodHead, path, ""); result.Code != http.StatusMethodNotAllowed {
		t.Fatalf("HEAD send returned %d", result.Code)
	}
	if index.calls.Load() != 0 || uploads.Load() != 0 {
		t.Fatal("a denied call started an outbound request")
	}
	created := requestAPI(handler, http.MethodPost, "/api/v1/jobs", `{"header":"test","firstHit":false}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create job returned %d: %s", created.Code, created.Body)
	}
	job := pollJob(t, handler, created.Header().Get("Location"))
	if job.Query.FirstHit || job.Send != nil || uploads.Load() != 0 {
		t.Fatal("search-only request changed the first-hit override or sent an upload")
	}
	attempt := requestAPI(handler, http.MethodGet, path, "")
	var response oneShotResponse
	if err := json.Unmarshal(attempt.Body.Bytes(), &response); err != nil || attempt.Code != http.StatusBadGateway ||
		response.Job == nil || response.Job.Send == nil || response.Job.Send.Status != "unknown" || uploads.Load() != 1 {
		t.Fatalf("ambiguous upload result %d: %s", attempt.Code, attempt.Body)
	}
}

func TestManualSendNormalizesBinSearchNZB(t *testing.T) {
	index := &fixtureIndex{
		name: "binsearch", legacyBinSearchNZB: true,
		results: []domain.Result{{Ref: "good", Subject: "fixture"}},
	}
	var uploads atomic.Int32
	handler, _ := setupSearchFixture(t, index, func(w http.ResponseWriter, r *http.Request) {
		uploads.Add(1)
		upload, _, err := r.FormFile("name")
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer upload.Close()
		data, err := io.ReadAll(upload)
		if err != nil || !strings.Contains(string(data), `xmlns="http://www.newzbin.com/DTD/2003/nzb"`) ||
			!strings.Contains(string(data), "café.rar") || !strings.Contains(string(data), "fixture@example.test") {
			t.Error("SABnzbd did not receive the normalized descriptor and its segments")
		}
		_, _ = io.WriteString(w, `{"status":true,"nzo_ids":["fixture_binsearch"]}`)
	})
	started := requestAPI(handler, http.MethodPost, "/api/v1/jobs", `{"header":"fixture"}`)
	if started.Code != http.StatusCreated {
		t.Fatalf("job creation returned %d: %s", started.Code, started.Body)
	}
	job := pollJob(t, handler, started.Header().Get("Location"))
	if job.Hit == nil {
		t.Fatal("search did not return the BinSearch result")
	}
	resultPath := "/api/v1/results/" + job.Hit.ResultID
	send := requestAPI(handler, http.MethodPost, resultPath+"/send", "")
	if send.Code != http.StatusOK || !strings.Contains(send.Body.String(), "fixture_binsearch") || uploads.Load() != 1 {
		t.Fatalf("send returned %d and made %d uploads: %s", send.Code, uploads.Load(), send.Body)
	}
}

func TestRememberResultBoardCategoryAppliesWithoutRestart(t *testing.T) {
	dir := t.TempDir()
	options := config.Options{ConfigPath: filepath.Join(dir, "config.yaml")}
	if err := os.WriteFile(options.ConfigPath, []byte("sabnzbd:\n  visible_categories: [kids, missing]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(options)
	if err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("mode") != "get_cats" {
			t.Error("remembering a category must not upload an NZB")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"categories":["*","kids","hidden"]}`)
	}))
	defer fixture.Close()
	client, err := sab.New(fixture.URL, "fixture-key", 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, item := range []struct{ id, board string }{{"known", "kids-board"}, {"unknown", ""}} {
		job := &domain.Job{
			ID: item.id, Status: "running", CreatedAt: time.Now(),
			Query:   domain.Query{Header: "fixture", SourceURL: "https://abook.link/d/12", SourceBoard: item.board},
			Results: []domain.Result{{ID: item.id + "-result", Subject: "fixture"}},
		}
		if err := database.CreateJob(ctx, job); err != nil {
			t.Fatal(err)
		}
		job.Status = "done"
		if err := database.SaveJob(ctx, job); err != nil {
			t.Fatal(err)
		}
	}
	handler := NewHandler(database, Options{
		Config: cfg, ConfigEditor: config.NewEditor(cfg, options),
		Search: search.New(database, nil, client, search.Options{DataDir: dir}),
	})
	for _, testcase := range []struct {
		result, category string
		status           int
	}{
		{"unknown-result", "kids", http.StatusBadRequest},
		{"known-result", "*", http.StatusBadRequest},
		{"known-result", "hidden", http.StatusBadRequest},
		{"known-result", "missing", http.StatusBadRequest},
		{"known-result", "kids", http.StatusNoContent},
	} {
		path := "/api/v1/results/" + testcase.result + "/board-category"
		response := requestAPI(handler, http.MethodPost, path, `{"category":"`+testcase.category+`"}`)
		if response.Code != testcase.status {
			t.Fatalf("%s category %q returned %d: %s", path, testcase.category, response.Code, response.Body)
		}
		checkContract(t, http.MethodPost, path, response)
	}
	capabilities := requestAPI(handler, http.MethodGet, "/api/v1/capabilities", "")
	if capabilities.Code != http.StatusOK || !strings.Contains(capabilities.Body.String(), `"sabAbookCategoryMappings":["kids-board=kids"]`) ||
		!strings.Contains(capabilities.Body.String(), `"sabCanRememberBoard":true`) {
		t.Fatalf("saved mapping unavailable in current capabilities: %s", capabilities.Body)
	}
	settings := requestAPI(handler, http.MethodGet, "/api/v1/config", "")
	if settings.Code != http.StatusOK || !strings.Contains(settings.Body.String(), `"restartRequired":false`) {
		t.Fatalf("mapping unexpectedly requires a restart: %s", settings.Body)
	}
}

func TestMaxResultsInput(t *testing.T) {
	for _, tc := range []struct {
		form, link string
		want       int
		valid      bool
	}{
		{`{"header":"Fixture"}`, "header=Fixture", 0, true},
		{`{"header":"Fixture","maxResults":100}`, "header=Fixture&max_results=100", 100, true},
		{`{"header":"Fixture","maxResults":10000}`, "header=Fixture&max_results=10000", 10000, true},
		{`{"header":"Fixture","maxResults":0}`, "header=Fixture&max_results=0", 0, false},
		{`{"header":"Fixture","maxResults":10001}`, "header=Fixture&max_results=10001", 0, false},
		{`{"header":"Fixture","maxResults":2.5}`, "header=Fixture&max_results=2&max_results=4", 0, false},
	} {
		body, bodyErr := parseJobInput(json.RawMessage(tc.form), false)
		url, _, _, _, urlErr := parseOneShot(tc.link, false)
		if (bodyErr == nil) != tc.valid || (urlErr == nil) != tc.valid ||
			body.MaxResults != tc.want || url.MaxResults != tc.want {
			t.Errorf("max results (body/url): %d (%v), %d (%v), want %d, valid %v", body.MaxResults, bodyErr, url.MaxResults, urlErr, tc.want, tc.valid)
		}
	}
}

func TestDirectWorkerCountInput(t *testing.T) {
	for _, tc := range []struct {
		form, link string
		want       int
		valid      bool
	}{
		{`{"header":"Fixture"}`, "header=Fixture", 0, true},
		{`{"header":"Fixture","directWorkers":8}`, "header=Fixture&direct_workers=8", 8, true},
		{`{"header":"Fixture","directWorkers":0}`, "header=Fixture&direct_workers=0", 0, false},
		{`{"header":"Fixture","directWorkers":9}`, "header=Fixture&direct_workers=9", 0, false},
		{`{"header":"Fixture","directWorkers":2.5}`, "header=Fixture&direct_workers=2&direct_workers=4", 0, false},
	} {
		body, bodyErr := parseJobInput(json.RawMessage(tc.form), false)
		url, _, _, _, urlErr := parseOneShot(tc.link, false)
		if (bodyErr == nil) != tc.valid || (urlErr == nil) != tc.valid ||
			body.DirectWorkers != tc.want || url.DirectWorkers != tc.want {
			t.Errorf("worker count (body/url): %d (%v), %d (%v), want %d, valid %v", body.DirectWorkers, bodyErr, url.DirectWorkers, urlErr, tc.want, tc.valid)
		}
	}
}
