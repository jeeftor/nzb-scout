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
				{http.MethodPost, "/api/v1/setup/sab/probe"},
				{http.MethodPost, "/api/v1/setup/sab/test"},
				{http.MethodGet, "/api/v1/setup/sab/servers"},
				{http.MethodPost, "/api/v1/setup/nzbget/probe"},
				{http.MethodPost, "/api/v1/setup/nzbget/test"},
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

func TestSetupChecksSABDraftWithoutSendingSavedKeyToNewAddress(t *testing.T) {
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", setupFixtureKey)
	t.Setenv("NZBSCOUT_SERVER_BASE_URL", setupOrigin)
	var savedRequests, draftRequests atomic.Int32
	saved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		savedRequests.Add(1)
		if r.URL.Query().Get("mode") != "get_cats" || r.URL.Query().Get("apikey") != "fixture-saved-key" {
			t.Error("saved settings test used the wrong mode or key")
		}
		_, _ = io.WriteString(w, `{"categories":["test"]}`)
	}))
	defer saved.Close()
	draft := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		draftRequests.Add(1)
		query := r.URL.Query()
		if r.URL.Path != "/sabnzbd/api" || query.Get("output") != "json" {
			t.Error("test ignored the proxy subpath or JSON output mode")
		}
		switch query.Get("mode") {
		case "version":
			if query.Has("apikey") || r.Header.Get("Authorization") != "" {
				t.Error("version probe sent a credential")
			}
			_, _ = io.WriteString(w, `{"version":"5.1.3"}`)
		case "get_cats":
			if query.Get("apikey") != "fixture-draft-key" {
				t.Error("test of a changed address did not use the draft API key")
			}
			_, _ = io.WriteString(w, `{"categories":["test"]}`)
		default:
			t.Error("setup did not use the version or categories API")
		}
	}))
	defer draft.Close()

	handler, _, _ := setupFixture(t, slog.New(slog.DiscardHandler))
	path := "/api/v1/setup"
	save := setupRequest(handler, http.MethodPatch, path,
		`{"sabnzbd":{"url":"`+saved.URL+`","api_key":"fixture-saved-key"}}`, setupFixtureKey, setupOrigin)
	if save.Code != http.StatusOK {
		t.Fatalf("setup fixture could not save its connection: HTTP %d", save.Code)
	}
	address := draft.URL + "/sabnzbd"
	check := func(path, body string) search.EngineTest {
		t.Helper()
		response := setupRequest(handler, http.MethodPost, path, body, setupFixtureKey, setupOrigin)
		var result search.EngineTest
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || response.Code != http.StatusOK {
			t.Fatalf("setup diagnostic returned %d (%v)", response.Code, err)
		}
		for _, secret := range []string{"fixture-saved-key", "fixture-draft-key"} {
			if strings.Contains(response.Body.String(), secret) {
				t.Fatal("setup diagnostic exposed a credential")
			}
		}
		return result
	}
	if result := check(path+"/sab/test", `{"url":"`+address+`"}`); result.OK || result.Code != sab.CodeNotConfigured || draftRequests.Load() != 0 {
		t.Fatal("a changed address without a fresh key triggered an authenticated request")
	}
	if result := check(path+"/sab/probe", `{"url":"`+address+`"}`); !result.OK || draftRequests.Load() != 1 {
		t.Fatal("version probe did not verify the selected address")
	}
	if result := check(path+"/sab/test", `{"url":"`+address+`","apiKey":"fixture-draft-key"}`); !result.OK || draftRequests.Load() != 2 {
		t.Fatal("draft settings test did not verify categories")
	}
	if result := check(path+"/sab/test", ""); !result.OK || savedRequests.Load() != 1 || draftRequests.Load() != 2 {
		t.Fatal("draft test modified the saved connection")
	}
}

func TestSetupSABDiagnosticsRejectUnsafeRequestsAndResponses(t *testing.T) {
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", setupFixtureKey)
	t.Setenv("NZBSCOUT_SERVER_BASE_URL", setupOrigin)
	var redirected atomic.Int32
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect/api":
			http.Redirect(w, r, "/redirect-target", http.StatusFound)
		case "/wrong-service/api":
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		case "/refused/api":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"fixture-draft-key fixture-reflected-address"}`)
		case "/redirect-target":
			redirected.Add(1)
		default:
			t.Error("unexpected request destination")
		}
	}))
	defer fixture.Close()
	handler, _, _ := setupFixture(t, slog.New(slog.DiscardHandler))
	for _, item := range []struct {
		name, path, body string
		status           int
		code             string
	}{
		{"unknown probe field", "probe", `{"url":"` + fixture.URL + `","apiKey":"fixture-draft-key"}`, http.StatusBadRequest, ""},
		{"non-HTTP address", "probe", `{"url":"ftp://example.test"}`, http.StatusBadRequest, ""},
		{"invalid port", "probe", `{"url":"http://example.test:99999"}`, http.StatusBadRequest, ""},
		{"null test", "test", "null", http.StatusBadRequest, ""},
		{"key control characters", "test", `{"apiKey":"fixture-draft-key\n"}`, http.StatusBadRequest, ""},
		{"version redirect", "probe", `{"url":"` + fixture.URL + `/redirect"}`, http.StatusOK, sab.CodeUnreachable},
		{"malformed version", "probe", `{"url":"` + fixture.URL + `/wrong-service"}`, http.StatusOK, sab.CodeUnreachable},
		{"categories redirect", "test", `{"url":"` + fixture.URL + `/redirect","apiKey":"fixture-draft-key"}`, http.StatusOK, sab.CodeUnreachable},
		{"refused key", "test", `{"url":"` + fixture.URL + `/refused","apiKey":"fixture-draft-key"}`, http.StatusOK, sab.CodeRejected},
	} {
		t.Run(item.name, func(t *testing.T) {
			response := setupRequest(handler, http.MethodPost, "/api/v1/setup/sab/"+item.path, item.body, setupFixtureKey, setupOrigin)
			if response.Code != item.status {
				t.Fatalf("diagnostic returned %d, want %d", response.Code, item.status)
			}
			if item.code != "" {
				var diagnostic search.EngineTest
				if err := json.Unmarshal(response.Body.Bytes(), &diagnostic); err != nil || diagnostic.OK || diagnostic.Code != item.code {
					t.Fatalf("expected a safe unsuccessful diagnostic with code %s", item.code)
				}
			}
			for _, secret := range []string{"fixture-draft-key", "fixture-reflected-address", fixture.URL} {
				if strings.Contains(response.Body.String(), secret) {
					t.Fatal("setup diagnostic exposed a request or upstream value")
				}
			}
		})
	}
	if redirected.Load() != 0 {
		t.Fatal("a setup diagnostic followed a redirect")
	}
}

func TestSetupSABDiagnosticsRespectManagedConnection(t *testing.T) {
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", setupFixtureKey)
	t.Setenv("NZBSCOUT_SERVER_BASE_URL", setupOrigin)
	t.Setenv("NZBSCOUT_SABNZBD_API_KEY", "fixture-managed-key")
	var probes atomic.Int32
	saved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		query := r.URL.Query()
		if query.Get("mode") != "version" || query.Has("apikey") {
			t.Error("check of managed address did not use the unauthenticated version API")
		}
		_, _ = io.WriteString(w, `{"version":"5.1.3"}`)
	}))
	defer saved.Close()
	t.Setenv("NZBSCOUT_SABNZBD_URL", saved.URL)
	handler, _, _ := setupFixture(t, slog.New(slog.DiscardHandler))
	for _, item := range []struct{ route, body string }{
		{"probe", `{"url":"` + saved.URL + `/other"}`},
		{"test", `{"url":"` + saved.URL + `/other","apiKey":"fixture-draft-key"}`},
		{"test", `{"apiKey":"fixture-draft-key"}`},
	} {
		response := setupRequest(handler, http.MethodPost, "/api/v1/setup/sab/"+item.route, item.body, setupFixtureKey, setupOrigin)
		if response.Code != http.StatusConflict || probes.Load() != 0 {
			t.Fatalf("diagnostic with a managed draft override returned %d or made a request", response.Code)
		}
	}
	response := setupRequest(handler, http.MethodPost, "/api/v1/setup/sab/probe", `{"url":"`+saved.URL+`"}`, setupFixtureKey, setupOrigin)
	var diagnostic search.EngineTest
	if err := json.Unmarshal(response.Body.Bytes(), &diagnostic); err != nil || response.Code != http.StatusOK || !diagnostic.OK || probes.Load() != 1 {
		t.Fatalf("unauthenticated probe of managed address returned %d (%v)", response.Code, err)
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

func TestSetupChecksNZBGetWithoutSendingSavedPasswordToNewAddress(t *testing.T) {
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", setupFixtureKey)
	t.Setenv("NZBSCOUT_SERVER_BASE_URL", setupOrigin)
	nzbgetServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="NZBGet"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if user != "fixture-draft-user" || password != "fixture-draft-password" {
			t.Error("test did not use the draft credentials")
		}
		_, _ = io.WriteString(w, `{"result":[{"Name":"Category1.Name","Value":"books"}]}`)
	}))
	defer nzbgetServer.Close()
	handler, _, _ := setupFixture(t, slog.New(slog.DiscardHandler))
	save := setupRequest(handler, http.MethodPatch, "/api/v1/setup",
		`{"nzbget":{"username":"fixture-saved-user","password":"fixture-saved-password"}}`, setupFixtureKey, setupOrigin)
	if save.Code != http.StatusOK || strings.Contains(save.Body.String(), "fixture-saved") {
		t.Fatalf("save = %d %s", save.Code, save.Body)
	}
	for _, request := range []struct{ route, body, want string }{
		{"probe", `{"url":"` + nzbgetServer.URL + `"}`, `"ok":true`},
		{"test", `{"url":"` + nzbgetServer.URL + `"}`, `"code":"sab_not_configured"`},
		{"test", `{"url":"` + nzbgetServer.URL + `","username":"fixture-draft-user","password":"fixture-draft-password"}`, `"ok":true`},
	} {
		response := setupRequest(handler, http.MethodPost, "/api/v1/setup/nzbget/"+request.route, request.body, setupFixtureKey, setupOrigin)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), request.want) {
			t.Errorf("%s = %d %s, want %s", request.route, response.Code, response.Body, request.want)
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
