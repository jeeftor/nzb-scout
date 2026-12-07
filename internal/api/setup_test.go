package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/search"
)

const (
	setupFixtureKey = "fixture-setup-key"
	setupOrigin     = "https://scout.example.test"
)

func TestSetupRoutesRequireKeyAndSameOrigin(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "disabled"
		key := ""
		missingStatus := http.StatusServiceUnavailable
		if enabled {
			name, key = "enabled", setupFixtureKey
			missingStatus = http.StatusUnauthorized
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", key)
			t.Setenv("NZBSCOUT_SERVER_BASE_URL", setupOrigin)
			handler, _, _ := setupFixture(t, slog.New(slog.DiscardHandler))
			for _, route := range []struct{ method, path string }{
				{http.MethodGet, "/api/v1/setup"},
				{http.MethodPatch, "/api/v1/setup"},
				{http.MethodPost, "/api/v1/setup/sab/test"},
				{http.MethodGet, "/api/v1/setup/sab/servers"},
			} {
				response := setupRequest(handler, route.method, route.path, "", "", setupOrigin)
				if response.Code != missingStatus {
					t.Errorf("%s %s returned %d, want %d", route.method, route.path, response.Code, missingStatus)
				}
				if enabled {
					for _, attempt := range []struct {
						key, origin string
						status      int
					}{
						{"incorrect", setupOrigin, http.StatusUnauthorized},
						{setupFixtureKey, "http://scout.example.test", http.StatusForbidden},
					} {
						response := setupRequest(handler, route.method, route.path, "", attempt.key, attempt.origin)
						if response.Code != attempt.status {
							t.Errorf("%s %s returned %d, want %d", route.method, route.path, response.Code, attempt.status)
						}
					}
				}
			}
			if response := requestAPI(handler, http.MethodGet, "/api/v1/config", ""); response.Code != http.StatusOK {
				t.Errorf("ordinary Settings requires setup authentication: %d", response.Code)
			}
		})
	}
}

func TestSetupSavesTestsAndDiscoversThroughSavedSABnzbd(t *testing.T) {
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", setupFixtureKey)
	t.Setenv("NZBSCOUT_SERVER_BASE_URL", setupOrigin)
	t.Setenv("NZBSCOUT_EASYNEWS_PASSWORD", "fixture-env-credential")
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	handler, active, options := setupFixture(t, logger)
	var calls atomic.Int32
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		query := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/sabnzbd/api" || query.Get("apikey") != "fixture-sab-key" {
			t.Error("unexpected request to saved SABnzbd connection")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch query.Get("mode") {
		case "get_cats":
			_, _ = io.WriteString(w, `{"categories":["test"]}`)
		case "get_config":
			if query.Get("section") != "servers" {
				t.Error("discovery did not limit the configuration request to servers")
			}
			_, _ = io.WriteString(w, `{"config":{"servers":[{"name":"fixture.server","host":"news.example.test","port":563,"ssl":1,"connections":8,"username":"fixture-upstream-user","password":"fixture-upstream-password"}]}}`)
		default:
			t.Error("setup attempted an unexpected SABnzbd action")
		}
	}))
	defer fixture.Close()

	path := "/api/v1/setup"
	get := setupRequest(handler, http.MethodGet, path, "", setupFixtureKey, setupOrigin)
	var view config.SettingsView
	if err := json.Unmarshal(get.Body.Bytes(), &view); err != nil || get.Code != http.StatusOK || !view.SetupEnabled || !view.Fields["sabnzbd.api_key"].Editable {
		t.Fatalf("privileged setup view returned %d (%v)", get.Code, err)
	}
	checkContract(t, http.MethodGet, path, get)
	if response := requestAPI(handler, http.MethodPatch, "/api/v1/config", `{"sabnzbd":{"api_key":"fixture-sab-key"}}`); response.Code != http.StatusConflict {
		t.Fatal("ordinary Settings allowed credentials to be edited")
	}
	if response := setupRequest(handler, http.MethodPatch, path, `{"easynews":{"password":"new-fixture-password"}}`, setupFixtureKey, setupOrigin); response.Code != http.StatusConflict {
		t.Fatal("privileged setup allowed an environment override to be edited")
	}
	save := setupRequest(handler, http.MethodPatch, path, `{"sabnzbd":{"url":"`+fixture.URL+`/sabnzbd","api_key":"fixture-sab-key"}}`, setupFixtureKey, setupOrigin)
	if err := json.Unmarshal(save.Body.Bytes(), &view); err != nil || save.Code != http.StatusOK || !view.RestartRequired || active.SABnzbd.APIKey != "" {
		t.Fatalf("setup did not save changes for restart: %d (%v)", save.Code, err)
	}
	checkContract(t, http.MethodPatch, path, save)

	testPath := path + "/sab/test"
	probe := setupRequest(handler, http.MethodPost, testPath, "", setupFixtureKey, setupOrigin)
	var result search.EngineTest
	if err := json.Unmarshal(probe.Body.Bytes(), &result); err != nil || probe.Code != http.StatusOK || !result.OK {
		t.Fatalf("saved connection test returned %d (%v)", probe.Code, err)
	}
	checkContract(t, http.MethodPost, testPath, probe)
	serversPath := path + "/sab/servers"
	found := setupRequest(handler, http.MethodGet, serversPath, "", setupFixtureKey, setupOrigin)
	var servers []sab.ServerInfo
	if err := json.Unmarshal(found.Body.Bytes(), &servers); err != nil || found.Code != http.StatusOK || len(servers) != 1 || servers[0].Host != "news.example.test" || !servers[0].TLS || calls.Load() != 2 {
		t.Fatalf("discovery returned %d or unexpected server details (%v)", found.Code, err)
	}
	checkContract(t, http.MethodGet, serversPath, found)
	provider := setupRequest(handler, http.MethodPatch, path, `{"providers":[{"name":"discovered","host":"news.example.test","port":563,"tls":true,"connections":8,"username":"fixture-nntp-user","password":"fixture-nntp-password"}]}`, setupFixtureKey, setupOrigin)
	if provider.Code != http.StatusOK {
		t.Fatalf("provider save returned %d", provider.Code)
	}
	next, err := config.Load(options)
	if err != nil || len(next.Providers) != 2 || next.Providers[1].Name != "discovered" || next.Providers[1].Password != "fixture-nntp-password" || next.SABnzbd.APIKey != "fixture-sab-key" {
		t.Fatal("saved credentials were not available after restart")
	}
	for _, output := range []string{logs.String(), get.Body.String(), save.Body.String(), probe.Body.String(), found.Body.String(), provider.Body.String()} {
		for _, secret := range []string{setupFixtureKey, "fixture-env-credential", "fixture-sab-key", "fixture-upstream-user", "fixture-upstream-password", "fixture-nntp-user", "fixture-nntp-password"} {
			if strings.Contains(output, secret) {
				t.Fatal("setup response or logs exposed a credential")
			}
		}
	}
}

func setupFixture(t *testing.T, logger *slog.Logger) (http.Handler, *config.Config, config.Options) {
	t.Helper()
	options := config.Options{ConfigPath: filepath.Join(t.TempDir(), "config.yaml"), Create: true}
	cfg, err := config.Load(options)
	if err != nil {
		t.Fatal(err)
	}
	service := search.New(nil, nil, nil, search.Options{Logger: logger})
	return NewHandler(nil, Options{Config: cfg, ConfigEditor: config.NewEditor(cfg, options), Search: service, BaseURL: cfg.Server.BaseURL, Logger: logger}), cfg, options
}

func setupRequest(handler http.Handler, method, path, body, key, origin string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		request.Header.Set(setupKeyHeader, key)
	}
	request.Header.Set("Origin", origin)
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
