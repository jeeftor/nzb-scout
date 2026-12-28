package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestConnectionSetupStoresWriteOnlySettings(t *testing.T) {
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", "fixture-setup-key")
	editor := newTestEditor(t, `sabnzbd:
  url: http://sabnzbd:8080
  api_key: fixture-old-sab-key
easynews:
  username: fixture-easy-user
`, Options{})
	ordinary, err := editor.View()
	if err != nil {
		t.Fatal(err)
	}
	if !ordinary.SetupEnabled || ordinary.Fields["sabnzbd.api_key"].Editable || ordinary.Fields["sabnzbd.url"].Editable ||
		ordinary.Fields["nzbking.username"].Editable || ordinary.Fields["nzbking.password"].Editable || ordinary.Fields["abook.api_key"].Editable {
		t.Fatal("ordinary Settings changed its permissions or omitted setup availability")
	}
	setup, err := editor.SetupView()
	if err != nil {
		t.Fatal(err)
	}
	if !setup.SetupEnabled || !setup.Fields["sabnzbd.api_key"].Editable || !setup.Fields["sabnzbd.url"].Editable ||
		!setup.Fields["nzbking.username"].Editable || !setup.Fields["nzbking.password"].Editable || !setup.Fields["abook.api_key"].Editable {
		t.Fatal("setup did not unlock the saved connection fields")
	}
	for path, names := range map[string][2]string{
		"server.setup_key":           {"NZBSCOUT_SERVER_SETUP_KEY", "NZBSCOUT_SERVER_SETUP_KEY_FILE"},
		"server.base_url":            {"NZBSCOUT_SERVER_BASE_URL", ""},
		"sabnzbd.api_key":            {"NZBSCOUT_SABNZBD_API_KEY", "NZBSCOUT_SABNZBD_API_KEY_FILE"},
		"providers.primary.password": {"NZBSCOUT_PROVIDERS_PRIMARY_PASSWORD", "NZBSCOUT_PROVIDERS_PRIMARY_PASSWORD_FILE"},
		"nzbking.username":           {"NZBSCOUT_NZBKING_USERNAME", "NZBSCOUT_NZBKING_USERNAME_FILE"},
		"nzbking.password":           {"NZBSCOUT_NZBKING_PASSWORD", "NZBSCOUT_NZBKING_PASSWORD_FILE"},
		"providers.primary.name":     {"", ""},
	} {
		field := setup.Fields[path]
		if field.EnvVar != names[0] || field.EnvFileVar != names[1] {
			t.Errorf("%s returned environment names %q and %q", path, field.EnvVar, field.EnvFileVar)
		}
	}
	setup, err = editor.PatchSetup(map[string]any{
		"sabnzbd":  map[string]any{"url": "https://sab.example.test/sabnzbd", "api_key": "fixture-new-sab-key"},
		"easynews": map[string]any{"password": "fixture-easy-key"},
		"nzbking":  map[string]any{"username": "fixture-king-user", "password": "fixture-king-key"},
		"abook":    map[string]any{"api_key": "fixture-abook-key"},
		"providers": []any{map[string]any{
			"name": "Backup-1", "host": "news.example.test", "username": "fixture-nntp-user", "password": "fixture-nntp-key",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !setup.RestartRequired || setup.Fields["sabnzbd.url"].Pending != "https://sab.example.test/sabnzbd" ||
		setup.Fields["providers.Backup-1.port"].Pending != 563 || setup.Fields["providers.Backup-1.host"].Value != nil {
		t.Fatal("pending settings did not show the new connection or provider defaults")
	}
	for _, path := range []string{"sabnzbd.api_key", "easynews.password", "nzbking.username", "nzbking.password", "abook.api_key", "providers.Backup-1.password"} {
		field := setup.Fields[path]
		if field.Set == nil || field.PendingSet == nil || !*field.PendingSet || field.Value != nil || field.Pending != nil {
			t.Errorf("secret field %s did not remain write-only", path)
		}
	}
	for _, view := range []SettingsView{ordinary, setup} {
		response, err := json.Marshal(view)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(response, []byte("fixture-")) {
			t.Fatal("settings view exposed a credential")
		}
	}
	if _, err := editor.PatchSetup(map[string]any{"providers": []any{map[string]any{"name": "Backup-1", "connections": 9}}}); err != nil {
		t.Fatal(err)
	}
	saved, err := editor.SavedSABnzbd()
	if err != nil {
		t.Fatal(err)
	}
	if saved.URL != "https://sab.example.test/sabnzbd" || saved.APIKey != "fixture-new-sab-key" || editor.active.SABnzbd.APIKey != "fixture-old-sab-key" {
		t.Fatal("connection test did not get the saved settings independently of active settings")
	}
	restarted, err := Load(editor.options)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.Abook.APIKey != "fixture-abook-key" || editor.active.Abook.APIKey != "" {
		t.Fatal("catalogue key did not apply after restart")
	}
	names := make([]string, 0, len(restarted.Providers))
	for _, provider := range restarted.Providers {
		names = append(names, provider.Name)
		if provider.Name == "Backup-1" && (provider.Connections != 9 || !provider.TLS || provider.Password != "fixture-nntp-key") {
			t.Fatal("saving a provider edit did not preserve defaults and omitted credentials")
		}
	}
	if !slices.Equal(names, []string{"primary", "Backup-1"}) || restarted.Easynews.Username != "fixture-easy-user" || restarted.Easynews.Password != "fixture-easy-key" ||
		restarted.NZBKing.Username != "fixture-king-user" || restarted.NZBKing.Password != "fixture-king-key" {
		t.Fatal("restart did not preserve existing entries or apply pending credentials")
	}
}

func TestConnectionSetupRespectsDeploymentOwnedDestinations(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "setup-key")
	writeTestFile(t, keyFile, "  fixture-setup-key\n")
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", "fixture-shadowed-key")
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY_FILE", keyFile)
	t.Setenv("NZBSCOUT_SABNZBD_API_KEY", "fixture-deployment-sab-key")
	t.Setenv("NZBSCOUT_PROVIDERS_PRIMARY_PASSWORD", "fixture-deployment-nntp-key")
	t.Setenv("NZBSCOUT_NZBKING_PASSWORD", "fixture-deployment-king-key")
	editor := newTestEditor(t, "# preserved\n", Options{})
	if editor.active.Server.SetupKey != "fixture-setup-key" {
		t.Fatal("setup key file did not take precedence over the environment value")
	}
	view, err := editor.SetupView()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"server.setup_key", "server.base_url", "sabnzbd.api_key", "sabnzbd.url", "nzbking.password",
		"providers.primary.host", "providers.primary.port", "providers.primary.tls", "providers.primary.password"} {
		if field := view.Fields[path]; field.Editable || field.Reason == "" {
			t.Errorf("setup unlocked deployment-controlled field %s", path)
		}
	}
	if !view.Fields["providers.primary.connections"].Editable || view.Fields["server.setup_key"].Source != "env-file" {
		t.Fatal("deployment locks obscured an unrelated edit or the setup key origin")
	}
	if out, err := editor.active.Print(); err != nil || bytes.Contains(out, []byte("fixture-")) || bytes.Contains(out, []byte(keyFile)) {
		t.Fatal("printing the configuration did not redact the setup key")
	}
	for _, input := range []string{
		`{"server":{"setup_key":"fixture-unsubmitted-key"}}`,
		`{"server":{"base_url":"https://scout.example.test"}}`,
		`{"sabnzbd":{"url":"https://other.example.test","category":"optional"}}`,
		`{"sabnzbd":{"api_key":"fixture-unsubmitted-key"}}`,
		`{"nzbking":{"password":"fixture-unsubmitted-key"}}`,
		`{"providers":[{"name":"primary","host":"other.example.test"}]}`,
		`{"providers":[{"name":"primary","port":119,"connections":4}]}`,
		`{"providers":[{"name":"primary","tls":false}]}`,
	} {
		var patch map[string]any
		if err := json.Unmarshal([]byte(input), &patch); err != nil {
			t.Fatal(err)
		}
		if _, err := editor.PatchSetup(patch); !errors.Is(err, ErrLocked) || strings.Contains(err.Error(), "fixture-") {
			t.Fatalf("protected field did not return a safe lock error: %v", err)
		}
		if got := readEditorFile(t, editor); string(got) != "# preserved\n" {
			t.Fatal("a rejected setup patch modified the file")
		}
	}
}

func TestConnectionSetupRequiresAnExplicitKeyWhenChangingSavedAddress(t *testing.T) {
	editor := newTestEditor(t, `sabnzbd:
  url: http://sabnzbd:8080
  api_key: fixture-saved-key
`, Options{})
	original := readEditorFile(t, editor)
	_, err := editor.PatchSetup(map[string]any{
		"sabnzbd": map[string]any{"url": "http://replacement.example.test:8080"},
	})
	var invalid *ValidationError
	if !errors.As(err, &invalid) || strings.Contains(err.Error(), "fixture-saved-key") || !bytes.Equal(readEditorFile(t, editor), original) {
		t.Fatal("changing the address retained the saved key or modified the file on rejection")
	}
	if _, err := editor.PatchSetup(map[string]any{
		"sabnzbd": map[string]any{"url": "http://sabnzbd:8080", "category": "new-category"},
	}); err != nil {
		t.Fatal(err)
	}
	current, err := editor.SavedSABnzbd()
	if err != nil || current.APIKey != "fixture-saved-key" || current.Category != "new-category" {
		t.Fatal("saving the same address lost the key or did not apply the category")
	}
	if _, err := editor.PatchSetup(map[string]any{
		"sabnzbd": map[string]any{"url": "http://replacement.example.test:8080", "api_key": ""},
	}); err != nil {
		t.Fatal(err)
	}
	cleared, err := editor.SavedSABnzbd()
	if err != nil || cleared.URL != "http://replacement.example.test:8080" || cleared.APIKey != "" {
		t.Fatal("explicitly clearing the key when changing the address did not apply")
	}
}

func TestConnectionSetupRestrictsFilePermissionsWhenWritingCredentials(t *testing.T) {
	editor := newTestEditor(t, `sabnzbd:
  api_key: fixture-saved-key
`, Options{})
	path := editor.active.FilePath
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	checkMode := func(want os.FileMode) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("saved mode = %#o, want %#o", got, want)
		}
	}
	for _, patch := range []map[string]any{
		{"sabnzbd": map[string]any{"category": "optional"}},
		{"sabnzbd": map[string]any{"api_key": "fixture-saved-key"}},
	} {
		if _, err := editor.PatchSetup(patch); err != nil {
			t.Fatal(err)
		}
		checkMode(0o644)
	}
	if _, err := editor.PatchSetup(map[string]any{"sabnzbd": map[string]any{"api_key": "fixture-new-key"}}); err != nil {
		t.Fatal(err)
	}
	checkMode(0o600)
}

func TestConnectionSetupRejectsInvalidConnectionsAndReadOnlyFile(t *testing.T) {
	editor := newTestEditor(t, "# preserved\n", Options{})
	for _, url := range []string{"https://fixture-key@example.test", "https://example.test/?fixture-key", "https://example.test/?", "https://example.test/#fixture-key", "https://example.test/#"} {
		patch := map[string]any{"sabnzbd": map[string]any{"url": url, "api_key": "fixture-unsubmitted-key"}}
		var invalid *ValidationError
		if _, err := editor.PatchSetup(patch); !errors.As(err, &invalid) || strings.Contains(err.Error(), "fixture-") {
			t.Fatalf("unsafe connection URL did not return a safe validation error: %v", err)
		}
	}
	invalidName := map[string]any{"providers": []any{map[string]any{"name": "bad.name", "host": "news.example.test"}}}
	if _, err := editor.PatchSetup(invalidName); err == nil {
		t.Fatal("dotted provider name was accepted")
	}
	if got := readEditorFile(t, editor); string(got) != "# preserved\n" {
		t.Fatal("an invalid connection modified the file")
	}
	if err := os.Chmod(editor.active.FilePath, 0o400); err != nil {
		t.Fatal(err)
	}
	view, err := editor.SetupView()
	if err != nil || !view.ReadOnly || view.Fields["sabnzbd.api_key"].Editable {
		t.Fatal("setup did not report the read-only config")
	}
	if _, err := editor.PatchSetup(map[string]any{"sabnzbd": map[string]any{"api_key": "fixture-unsaved-key"}}); !errors.Is(err, ErrLocked) {
		t.Fatalf("setup wrote to a read-only config: %v", err)
	}
}
