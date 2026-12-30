package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/engines"
	"github.com/jeeftor/nzb-scout/internal/search"
)

func TestSyncedIndexersAreListedAndSelectable(t *testing.T) {
	options := config.Options{ConfigPath: t.TempDir() + "/config.yaml", Create: true}
	cfg, err := config.Load(options)
	if err != nil {
		t.Fatal(err)
	}
	client, err := engines.NewProwlarr("http://prowlarr.invalid", "key", "test")
	if err != nil {
		t.Fatal(err)
	}
	service := search.New(nil, nil, nil, search.Options{Logger: slog.New(slog.DiscardHandler)})
	var registrations []search.Registration
	for _, engine := range client.Engines([]engines.ProwlarrIndexer{{ID: 1, Name: "Geek"}}) {
		registrations = append(registrations, search.Registration{Engine: engine, Timeout: time.Second, Stage: 1})
	}
	service.SetSyncedEngines(registrations)
	handler := NewHandler(nil, Options{Config: cfg, ConfigEditor: config.NewEditor(cfg, options), Search: service, Logger: slog.New(slog.DiscardHandler)})

	list := requestAPI(handler, http.MethodGet, "/api/v1/engines", "")
	if body := list.Body.String(); !strings.Contains(body, `"name":"prowlarr-Geek","enabled":true`) {
		t.Errorf("engines = %s", body)
	}
	if !syncedEngineName("prowlarr-Geek") || syncedEngineName("prowlarr-") || syncedEngineName("other") {
		t.Error("engine name validation")
	}
	sync := requestAPI(handler, http.MethodPost, "/api/v1/prowlarr/sync", "")
	if sync.Code != http.StatusServiceUnavailable {
		t.Errorf("sync without Prowlarr = %d", sync.Code)
	}
	service.SetSyncedEngines(nil)
	if body := requestAPI(handler, http.MethodGet, "/api/v1/engines", "").Body.String(); strings.Contains(body, "prowlarr-") {
		t.Errorf("removed indexer is still listed: %s", body)
	}
}

func TestSetupTestsProwlarr(t *testing.T) {
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", setupFixtureKey)
	t.Setenv("NZBSCOUT_SERVER_BASE_URL", setupOrigin)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "fixture-draft-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `[{"id":1,"name":"One","enable":true,"protocol":"usenet"}]`)
	}))
	defer server.Close()
	handler, _, _ := setupFixture(t, slog.New(slog.DiscardHandler))
	for body, want := range map[string]string{
		`{"url":"` + server.URL + `","apiKey":"fixture-draft-key"}`: `"indexers":1`,
		`{"url":"` + server.URL + `","apiKey":"wrong"}`:             `"ok":false`,
		`{"url":"` + server.URL + `"}`:                              `Enter the Prowlarr address`,
	} {
		response := setupRequest(handler, http.MethodPost, "/api/v1/setup/prowlarr/test", body, setupFixtureKey, setupOrigin)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), want) {
			t.Errorf("%s = %d %s", body, response.Code, response.Body)
		}
	}
}
