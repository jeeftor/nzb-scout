package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/search"
)

func TestConfigAPIReportsSourcesAndLocks(t *testing.T) {
	t.Setenv("NZBSCOUT_LOG_LEVEL", "debug")
	t.Setenv("NZBSCOUT_SABNZBD_API_KEY", "fixture-config-key")
	options := config.Options{ConfigPath: filepath.Join(t.TempDir(), "config.yaml"), Create: true}
	cfg, err := config.Load(options)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.DiscardHandler)
	service := search.New(nil, nil, nil, search.Options{Logger: logger})
	handler := NewHandler(nil, Options{Search: service, Config: cfg, ConfigEditor: config.NewEditor(cfg, options), Logger: logger})
	const path = "/api/v1/config"
	read := requestAPI(handler, http.MethodGet, path, "")
	var view config.SettingsView
	if err := json.Unmarshal(read.Body.Bytes(), &view); err != nil || read.Code != http.StatusOK {
		t.Fatalf("config read returned %d: %s (%v)", read.Code, read.Body, err)
	}
	if settings := view.Fields["log.level"]; settings.Source != "env" || settings.Editable || settings.Value != "debug" {
		t.Fatalf("environment setting was not locked: %+v", settings)
	}
	if strings.Contains(read.Body.String(), "fixture-config-key") || view.Fields["sabnzbd.url"].Editable {
		t.Fatal("Settings exposed a credential or unlocked its destination")
	}
	if locked := requestAPI(handler, http.MethodPatch, path, `{"log":{"level":"warn"}}`); locked.Code != http.StatusConflict {
		t.Fatalf("locked patch returned %d: %s", locked.Code, locked.Body)
	}

	req := httptest.NewRequest(http.MethodPatch, path, strings.NewReader(`{"log":{"format":"text"}}`))
	req.Header.Set("Origin", "https://outside.example")
	refused := httptest.NewRecorder()
	handler.ServeHTTP(refused, req)
	if refused.Code != http.StatusForbidden {
		t.Fatalf("cross-origin patch returned %d: %s", refused.Code, refused.Body)
	}
	changed := requestAPI(handler, http.MethodPatch, path, `{"log":{"format":"text"}}`)
	if err := json.Unmarshal(changed.Body.Bytes(), &view); err != nil || changed.Code != http.StatusOK {
		t.Fatalf("editable patch returned %d: %s (%v)", changed.Code, changed.Body, err)
	}
	if field := view.Fields["log.format"]; field.Value != "json" || field.Pending != "text" || !view.RestartRequired {
		t.Fatalf("saved value did not remain pending restart: %+v", field)
	}
	reopened, err := config.Load(options)
	if err != nil || reopened.Log.Format != "text" || reopened.Log.Level != "debug" {
		t.Fatalf("saved setting or environment override was lost: %v", err)
	}
}
