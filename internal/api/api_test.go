package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/store"
)

func TestHealthAndReadiness(t *testing.T) {
	database, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	var available atomic.Bool
	var requestCount atomic.Int32
	sab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		if r.URL.Path != "/sabnzbd/api" || r.URL.Query().Get("mode") != "version" || r.URL.Query().Get("output") != "json" || r.URL.Query().Has("apikey") {
			t.Errorf("unexpected SABnzbd probe: %s", r.URL)
		}
		if !available.Load() {
			http.Error(w, "fixture outage", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{"version":"5.1.3"}`)
	}))
	t.Cleanup(sab.Close)

	var logs bytes.Buffer
	version := VersionInfo{Version: "fixture<build>", Commit: "abcdef0", BuildDate: "2026-01-01T00:00:00Z"}
	handler := NewHandler(database, Options{
		SABURL:     sab.URL + "/sabnzbd?apikey=fixture-secret",
		SABTimeout: time.Second,
		Logger:     slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Version:    version,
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
	if count := requestCount.Load(); count != 0 {
		t.Fatalf("SABnzbd was contacted %d times before the readiness request", count)
	}
	if body := request("/readyz", http.StatusServiceUnavailable).Body.String(); !strings.Contains(body, "SABnzbd") {
		t.Fatalf("SABnzbd outage reason is missing: %s", body)
	}
	available.Store(true)
	request("/readyz", http.StatusOK)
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

func TestReadinessWithoutSABnzbd(t *testing.T) {
	database, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	handler := NewHandler(database, Options{})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "Configure the SABnzbd URL") {
		t.Fatalf("unexpected readiness result: %d %s", response.Code, response.Body)
	}
}
