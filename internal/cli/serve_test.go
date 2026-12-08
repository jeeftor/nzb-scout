package cli

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeeftor/nzb-scout/internal/api"
	"github.com/jeeftor/nzb-scout/internal/config"
)

func TestStartupReportsConfigurationWithoutCredentials(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	cfg := &config.Config{
		Server:  config.Server{BaseURL: "https://scout.example.test", SetupKey: "fixture-setup-key"},
		SABnzbd: config.SABnzbd{APIKey: "fixture-sab-key"},
		Engines: []config.Engine{
			{Name: "nzbindex", Enabled: true},
			{Name: "easynews", Enabled: true, DisabledReason: "missing Easynews credentials"},
		},
	}
	logStartup(logger, cfg)
	output := logs.String()
	for _, want := range []string{`"search_engines":["nzbindex"]`, `"sabnzbd_key_set":true`, `"setup_enabled":true`, `"browser_origin_configured":true`} {
		if !strings.Contains(output, want) {
			t.Errorf("startup summary omitted %s", want)
		}
	}
	if strings.Contains(output, cfg.Server.SetupKey) || strings.Contains(output, cfg.SABnzbd.APIKey) {
		t.Fatal("startup log exposed a credential")
	}
	logs.Reset()
	cfg.SABnzbd.APIKey = ""
	logStartup(logger, cfg)
	if output := logs.String(); !strings.Contains(output, `"sabnzbd_key_set":false`) || !strings.Contains(output, "NZBSCOUT_SABNZBD_API_KEY_FILE") {
		t.Fatal("missing SABnzbd key had no actionable startup warning")
	}
}

func TestStartupLogsBuildBeforeApplyingFilter(t *testing.T) {
	response := httptest.NewRecorder()
	api.NewHandler(nil, api.Options{Version: buildInfo()}).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/version", nil))
	var served api.VersionInfo
	if err := json.Unmarshal(response.Body.Bytes(), &served); err != nil || response.Code != http.StatusOK {
		t.Fatalf("/version returned %d (%v)", response.Code, err)
	}
	for _, level := range []slog.Level{slog.LevelDebug, slog.LevelWarn, slog.LevelError} {
		t.Run(level.String(), func(t *testing.T) {
			var logs bytes.Buffer
			logger := newServeLogger(&logs, "json", level)
			logger.Info("info fixture")
			logger.Error("error fixture")
			first, remaining, _ := strings.Cut(logs.String(), "\n")
			var startup struct {
				Message string `json:"msg"`
				api.VersionInfo
			}
			if err := json.Unmarshal([]byte(first), &startup); err != nil ||
				startup.Message != "VERSION "+served.Version+" | Starting nzb-scout" || startup.VersionInfo != served {
				t.Fatalf("first log did not match /version: %s (%v)", first, err)
			}
			if strings.Contains(remaining, "info fixture") != (level <= slog.LevelInfo) || !strings.Contains(remaining, "error fixture") {
				t.Fatalf("startup changed the filter for later logs: %s", remaining)
			}
		})
	}
	var text bytes.Buffer
	newServeLogger(&text, "text", slog.LevelError)
	if !strings.Contains(text.String(), "VERSION "+served.Version+" | Starting nzb-scout") ||
		!strings.Contains(text.String(), "version="+served.Version) || !strings.Contains(text.String(), "commit="+served.Commit) {
		t.Fatal("text startup log did not include the build version")
	}
}
