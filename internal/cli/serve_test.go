package cli

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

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
	for _, want := range []string{`"search_engines":["nzbindex"]`, `"sabnzbd_key_set":true`, `"setup_enabled":true`, `"browser_origin_configured":true`, `"version":`, `"commit":`} {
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
