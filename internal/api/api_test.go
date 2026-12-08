package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/search"
	"github.com/jeeftor/nzb-scout/internal/store"
)

func TestHealthAndReadiness(t *testing.T) {
	database, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	var logs bytes.Buffer
	version := VersionInfo{Version: "fixture<build>", Commit: "abcdef0", BuildDate: "2026-01-01T00:00:00Z"}
	handler := NewHandler(database, Options{
		Logger:  slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Version: version,
	})
	request := func(path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, httptest.NewRequest(http.MethodGet, path, nil))
		if result.Code != status {
			t.Fatalf("GET %s returned %d, expected %d: %s", path, result.Code, status, result.Body)
		}
		return result
	}

	if body := request("/healthz", http.StatusOK).Body.String(); body != "ok\n" {
		t.Fatalf("liveness body = %q", body)
	}
	page := request("/", http.StatusOK).Body.String()
	if !strings.Contains(page, `name="nzb-scout-auto-send"`) {
		if !strings.Contains(page, "<h1>nzb-scout</h1>") {
			t.Fatal("placeholder title is missing")
		}
		if !strings.Contains(page, "<footer>Version fixture&lt;build&gt;</footer>") {
			t.Fatal("placeholder version footer is missing or was not escaped")
		}
	}
	versionResponse := request("/version", http.StatusOK)
	if versionResponse.Header().Get("Cache-Control") != "no-store" || versionResponse.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("unexpected version response headers: %v", versionResponse.Header())
	}
	var reportedVersion VersionInfo
	if err := json.Unmarshal(versionResponse.Body.Bytes(), &reportedVersion); err != nil || reportedVersion != version {
		t.Fatalf("version response = %+v, error = %v", reportedVersion, err)
	}
	request("/api/v1/search?password=fixture-secret", http.StatusNotFound)
	if body := request("/readyz", http.StatusOK).Body.String(); body != "{\"status\":\"ready\"}\n" {
		t.Fatalf("unexpected readiness result: %s", body)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	request("/healthz", http.StatusOK)
	if body := request("/readyz", http.StatusServiceUnavailable).Body.String(); !strings.Contains(body, "database") {
		t.Fatalf("database outage reason is missing: %s", body)
	}
	if strings.Contains(logs.String(), "fixture-secret") {
		t.Fatal("request logging exposed a secret query value")
	}
}

func TestOptionalServiceStatus(t *testing.T) {
	dir := t.TempDir()
	database, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	const key = "fixture-secret"
	var calls, fixtureStatus atomic.Int32
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		query := r.URL.Query()
		if r.URL.Path != "/sabnzbd/api" || query.Get("mode") != "get_cats" || query.Get("output") != "json" || query.Get("apikey") != key {
			t.Error("SABnzbd health request did not test category access with the configured key")
		}
		w.WriteHeader(int(fixtureStatus.Load()))
		if fixtureStatus.Load() == http.StatusOK {
			_, _ = io.WriteString(w, `{"categories":["fixture"]}`)
			return
		}
		_, _ = io.WriteString(w, `{"status":false,"error":"fixture-secret upstream fixture URL"}`)
	}))
	t.Cleanup(fixture.Close)

	request := func(handler http.Handler, path string, want map[string]any) {
		t.Helper()
		response := requestAPI(handler, http.MethodGet, path, "")
		var body map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatalf("GET %s returned invalid JSON: %v", path, err)
		}
		if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" || strings.Contains(response.Body.String(), key) || strings.Contains(response.Body.String(), "upstream fixture URL") {
			t.Fatalf("GET %s returned unexpected status, headers, or body: %d %v %s", path, response.Code, response.Header(), response.Body)
		}
		checkContract(t, http.MethodGet, path, response)
		for field, value := range want {
			if !reflect.DeepEqual(body[field], value) {
				t.Errorf("GET %s %s = %v, want %v", path, field, body[field], value)
			}
		}
	}

	noKey, err := sab.New(fixture.URL+"/sabnzbd", "", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	engines := []search.Registration{{
		Engine:  &fixtureIndex{results: []domain.Result{{Ref: "fixture", Subject: "Fixture post"}}},
		Timeout: time.Second,
	}}
	searchOnly := NewHandler(database, Options{
		Search: search.New(database, engines, noKey, search.Options{DataDir: dir, Limit: 1, Logger: slog.New(slog.DiscardHandler)}),
	})
	request(searchOnly, "/readyz", map[string]any{"status": "ready"})
	request(searchOnly, "/api/v1/capabilities", map[string]any{"sabConfigured": false, "checksAvailable": false})
	request(searchOnly, "/api/v1/sab/health", map[string]any{"status": "not_configured"})
	found := requestAPI(searchOnly, http.MethodGet, "/api/v1/search?header=fixture&wait=3", "")
	var result oneShotResponse
	if err := json.Unmarshal(found.Body.Bytes(), &result); err != nil || found.Code != http.StatusOK || len(result.Results) != 1 {
		t.Fatalf("search without configured services: %d %s, error = %v", found.Code, found.Body, err)
	}
	export := requestAPI(searchOnly, http.MethodGet, "/api/v1/results/"+result.Results[0].ID+"/nzb", "")
	if export.Code != http.StatusOK || !strings.Contains(export.Body.String(), "fixture@example.test") {
		t.Fatalf("export without configured services: %d %s", export.Code, export.Body)
	}

	client, err := sab.New(fixture.URL+"/sabnzbd", key, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	provider := nntp.New(config.Provider{Host: "provider.example.test", Port: 563, TLS: true, Connections: 1})
	connected := NewHandler(database, Options{
		Config: &config.Config{SABnzbd: config.SABnzbd{
			Category: "default", VisibleCategories: []string{"fixture"},
			AbookCategoryMappings: []string{"kids-children-12=fixture"},
		}},
		Search: search.New(database, nil, client, search.Options{
			Check:          config.Check{Providers: []string{"fixture"}},
			CheckProviders: map[string]*nntp.Provider{"fixture": provider},
		})})
	fixtureStatus.Store(http.StatusServiceUnavailable)
	request(connected, "/readyz", map[string]any{"status": "ready"})
	request(connected, "/api/v1/capabilities", map[string]any{
		"sabConfigured": true, "checksAvailable": true,
		"sabDefaultCategory": "default", "sabVisibleCategories": []any{"fixture"},
		"sabAbookCategoryMappings": []any{"kids-children-12=fixture"},
	})
	if calls.Load() != 0 {
		t.Fatal("readiness or capabilities contacted SABnzbd")
	}
	request(connected, "/api/v1/sab/health", map[string]any{
		"status": "unavailable", "message": "Could not verify the SABnzbd connection. Check the address and that the instance is running.",
	})
	fixtureStatus.Store(http.StatusOK)
	request(connected, "/api/v1/sab/health", map[string]any{"status": "available"})
	fixtureStatus.Store(http.StatusUnauthorized)
	request(connected, "/api/v1/sab/health", map[string]any{
		"status": "unavailable", "message": "SABnzbd refused the request. Check the full API key and API permissions.",
	})
	if calls.Load() != 3 {
		t.Fatalf("made %d SABnzbd requests, want three fresh health probes", calls.Load())
	}
}
