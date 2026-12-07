package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeeftor/nzb-scout/internal/api"
)

func TestConfigPrintRedactsAndReportsSources(t *testing.T) {
	const key = "cli-test-key-7890"
	t.Setenv("NZBSCOUT_SABNZBD_API_KEY", key)
	path := filepath.Join(t.TempDir(), "config.yaml")
	var stdout, stderr bytes.Buffer
	if exit := Run([]string{"--config", path, "--listen", ":8081", "config", "print"}, &stdout, &stderr); exit != 0 {
		t.Fatalf("config print exited %d: %s", exit, &stderr)
	}
	for _, expected := range []string{":8081", "***", "# flag", "# env", "# default"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("config print missing %q", expected)
		}
	}
	if strings.Contains(stdout.String(), key) {
		t.Error("config print disclosed an API key")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("config print should leave the missing config untouched, stat: %v", err)
	}
}

func TestConfigValidateReturnsExitTwoForUnknownKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("server:\n  unknown_key: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if exit := Run([]string{"--config", path, "config", "validate"}, &stdout, &stderr); exit != 2 {
		t.Fatalf("config validate exited %d, want 2: %s", exit, &stderr)
	}
	if text := stderr.String(); !strings.Contains(text, "line 2") || !strings.Contains(text, "unknown_key") {
		t.Errorf("config validate did not identify the unknown key and line: %q", text)
	}
}

func TestVersionMatchesBuildMetadata(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if exit := Run([]string{"version"}, &stdout, &stderr); exit != 0 {
		t.Fatalf("version exited %d: %s", exit, &stderr)
	}
	handler := api.NewHandler(nil, api.Options{Version: buildInfo()})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/version", nil))
	var info api.VersionInfo
	if err := json.Unmarshal(response.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if want := "nzb-scout " + info.Version + " (commit " + info.Commit + ", built " + info.BuildDate + ")\n"; stdout.String() != want {
		t.Errorf("CLI version %q does not match API metadata %q", stdout.String(), want)
	}
}
