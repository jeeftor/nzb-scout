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
	"time"
)

func newTestEditor(t *testing.T, contents string, options Options) *Editor {
	t.Helper()
	options.ConfigPath = filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, options.ConfigPath, contents)
	active, err := Load(options)
	if err != nil {
		t.Fatal(err)
	}
	return NewEditor(active, options)
}

func readEditorFile(t *testing.T, editor *Editor) []byte {
	t.Helper()
	data, err := os.ReadFile(editor.active.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestEngineStagesUseDefaultsAndSaveExplicitPriority(t *testing.T) {
	editor := newTestEditor(t, `engines:
  - name: directsearch
    enabled: false
  - name: easynews
  - name: nzbindex
`, Options{})
	view, err := editor.View()
	if err != nil {
		t.Fatal(err)
	}
	for name, stage := range map[string]string{"nzbindex": "first", "easynews": "next", "directsearch": "last"} {
		if field := view.Fields["engines."+name+".stage"]; field.Value != stage || field.Source != "default" || !field.Editable {
			t.Fatalf("%s stage = %+v, want editable default %s", name, field, stage)
		}
	}
	patch := func(stage string) map[string]any {
		return map[string]any{"engines": []any{
			map[string]any{"name": "directsearch", "stage": stage},
			map[string]any{"name": "easynews", "stage": stage},
		}}
	}
	before := readEditorFile(t, editor)
	if _, err := editor.Patch(patch("urgent")); err == nil || !strings.Contains(err.Error(), "stage must be first, next, or last") {
		t.Fatalf("invalid stage returned %v", err)
	}
	if !bytes.Equal(before, readEditorFile(t, editor)) {
		t.Fatal("invalid stage changed the config file")
	}
	view, err = editor.Patch(patch("first"))
	if err != nil {
		t.Fatal(err)
	}
	if !view.RestartRequired || view.Fields["engines.directsearch.stage"].Pending != "first" ||
		view.Fields["engines.easynews.stage"].Pending != "first" || view.Fields["engines.directsearch.enabled"].Value != false {
		t.Fatalf("unexpected saved stages: %+v", view)
	}
	cfg, err := Load(editor.options)
	if err != nil {
		t.Fatal(err)
	}
	for _, engine := range cfg.Engines {
		if engine.Stage != "first" || engine.StageOrder() != 0 {
			t.Fatalf("engine did not reload in stage first: %+v", engine)
		}
	}

	t.Setenv("NZBSCOUT_ENGINES_NZBINDEX_STAGE", "last")
	cfg, err = Load(editor.options)
	if err != nil {
		t.Fatal(err)
	}
	view, err = NewEditor(cfg, editor.options).View()
	if err != nil {
		t.Fatal(err)
	}
	if field := view.Fields["engines.nzbindex.stage"]; field.Value != "last" || field.Editable || field.Source != "env" {
		t.Fatalf("stage environment override: %+v", field)
	}
}

func TestSettingsPersistsOnlySubmittedFieldsAndShowsPending(t *testing.T) {
	t.Setenv("NZBSCOUT_PROVIDERS_PRIMARY_TLS", "false")
	t.Setenv("NZBSCOUT_PROVIDERS_BACKUP_HOST", "backup.example.invalid")
	t.Setenv("NZBSCOUT_PROVIDERS_BACKUP_PASSWORD", "fixture-env-provider-pass")
	secret := filepath.Join(t.TempDir(), "sab-key")
	writeTestFile(t, secret, "fixture-env-file-key")
	t.Setenv("NZBSCOUT_SABNZBD_API_KEY_FILE", secret)
	editor := newTestEditor(t, `# deployment settings
log:
  format: json
sabnzbd:
  api_key: fixture-file-key
  priority: -100
providers:
  - name: primary
    host: example.invalid
    tls: true
    connections: 10
    username: fixture-file-provider-user
    password: fixture-file-provider-pass
`, Options{LogLevel: "warn"})

	view, err := editor.View()
	if err != nil {
		t.Fatal(err)
	}
	if view.RestartRequired || view.Fields["log.level"].Source != "flag" || view.Fields["log.level"].Editable ||
		view.Fields["providers.primary.tls"].Source != "env" || view.Fields["providers.primary.tls"].Editable ||
		!view.Fields["providers.primary.connections"].Editable || view.Fields["providers.primary.connections"].Source != "file" {
		t.Fatal("settings did not preserve source and editability")
	}
	key := view.Fields["sabnzbd.api_key"]
	if key.Source != "env-file" || key.Editable || key.Set == nil || !*key.Set || key.Value != nil || key.Pending != nil {
		t.Fatal("API key was not masked")
	}

	view, err = editor.Patch(map[string]any{
		"sabnzbd": map[string]any{"priority": json.Number("0")},
		"search":  map[string]any{"first_hit": false},
		"providers": []any{
			map[string]any{"name": "primary", "connections": 12},
			map[string]any{"name": "backup", "connections": 8},
		},
		"engines": []any{map[string]any{"name": "easynews", "timeout": "45s"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !view.RestartRequired || view.Fields["providers.primary.connections"].Value != 10 ||
		view.Fields["providers.primary.connections"].Pending != 12 ||
		view.Fields["engines.easynews.timeout"].Pending != "45s" || view.Fields["sabnzbd.priority"].Pending != 0 ||
		view.Fields["search.first_hit"].Pending != false {
		t.Fatal("pending response did not distinguish active from saved values")
	}
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"pending":false`, `"pending":0`} {
		if !bytes.Contains(data, []byte(want)) {
			t.Fatal("zero-valued pending setting was omitted")
		}
	}
	for _, credential := range []string{"fixture-env-file-key", "fixture-file-key", "fixture-env-provider-pass", "fixture-file-provider-user", "fixture-file-provider-pass", secret} {
		if bytes.Contains(data, []byte(credential)) {
			t.Fatal("settings response disclosed a credential")
		}
	}
	saved := string(readEditorFile(t, editor))
	for _, kept := range []string{"# deployment settings", "fixture-file-key", "fixture-file-provider-user", "fixture-file-provider-pass", "tls: true"} {
		if !strings.Contains(saved, kept) {
			t.Fatal("updating settings lost unsubmitted file values")
		}
	}
	for _, unsaved := range []string{"fixture-env-file-key", "fixture-env-provider-pass", "backup.example.invalid", "level: warn"} {
		if strings.Contains(saved, unsaved) {
			t.Fatal("updating settings wrote effective overrides to YAML")
		}
	}

	restarted, err := Load(editor.options)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, engine := range restarted.Engines {
		names = append(names, engine.Name)
		if engine.Name == "easynews" && engine.Timeout != 45*time.Second {
			t.Fatal("named engine change did not survive restart")
		}
	}
	if !slices.Equal(names, []string{"nzbindex", "binsearch", "nzbking", "easynews", "directsearch"}) ||
		restarted.SABnzbd.Priority != 0 || restarted.Search.FirstHit || len(restarted.Providers) != 2 ||
		restarted.Providers[0].Connections != 12 || restarted.Providers[1].Connections != 8 {
		t.Fatal("saved edits or unmodified defaults did not survive restart")
	}
}

func TestSettingsRejectsLockedUnknownAndInvalidPatches(t *testing.T) {
	t.Setenv("NZBSCOUT_SEARCH_CONCURRENCY", "2")
	editor := newTestEditor(t, "# keep unchanged\nlog:\n  format: json\n", Options{LogLevel: "warn"})
	original := readEditorFile(t, editor)
	tests := []struct {
		name string
		body string
		lock bool
	}{
		{"environment override", `{"search":{"concurrency":8}}`, true},
		{"command-line flag", `{"log":{"level":"debug"}}`, true},
		{"credentials", `{"easynews":{"password":"do-not-echo"}}`, true},
		{"downloader address", `{"sabnzbd":{"url":"http://example.invalid"}}`, true},
		{"provider address", `{"providers":[{"name":"primary","host":"example.invalid"}]}`, true},
		{"provider transport", `{"providers":[{"name":"primary","tls":false}]}`, true},
		{"http listener", `{"server":{"listen":":8081"}}`, true},
		{"trust boundary", `{"server":{"trusted_user_headers":["Example-User"]}}`, true},
		{"filesystem location", `{"data_dir":"/other"}`, true},
		{"unknown path", `{"log":{"missing":""}}`, false},
		{"dotted yaml key", `{"log.format":"text"}`, false},
		{"unknown named item", `{"providers":[{"name":"elsewhere","connections":10}]}`, false},
		{"duplicate named item", `{"engines":[{"name":"nzbindex","timeout":"15s"},{"name":"nzbindex","timeout":"45s"}]}`, false},
		{"invalid value type", `{"log":{"format":7}}`, false},
		{"nonintegral number", `{"sabnzbd":{"priority":1.25}}`, false},
		{"invalid duration", `{"history":{"retention":"never"}}`, false},
		{"invalid merged configuration", `{"check":{"providers":["missing"]},"log":{"format":"text"}}`, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var patch map[string]any
			if err := json.Unmarshal([]byte(test.body), &patch); err != nil {
				t.Fatal(err)
			}
			_, err := editor.Patch(patch)
			var invalid *ValidationError
			if err == nil || (test.lock && !errors.Is(err, ErrLocked)) || (!test.lock && !errors.As(err, &invalid)) {
				t.Fatalf("unexpected edit error: %v", err)
			}
			if strings.Contains(err.Error(), "do-not-echo") {
				t.Fatal("edit error disclosed a credential")
			}
			if !bytes.Equal(original, readEditorFile(t, editor)) {
				t.Fatal("rejected patch changed the file")
			}
		})
	}
	if _, err := editor.Patch(map[string]any{"log": map[string]any{}}); err != nil || !bytes.Equal(original, readEditorFile(t, editor)) {
		t.Fatalf("no-op patch changed the config: %v", err)
	}
}

func TestSettingsReadOnlyFileLocksEveryField(t *testing.T) {
	editor := newTestEditor(t, "log:\n  format: json\n", Options{})
	original := readEditorFile(t, editor)
	if err := os.Chmod(editor.active.FilePath, 0o400); err != nil {
		t.Fatal(err)
	}
	view, err := editor.View()
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range view.Fields {
		if field.Editable || !strings.Contains(field.Reason, "read-only") {
			t.Fatal("configuration setting remained editable on a read-only file")
		}
	}
	if _, err := editor.Patch(map[string]any{"log": map[string]any{"format": "text"}}); !errors.Is(err, ErrLocked) {
		t.Fatalf("read-only file returned unexpected edit result: %v", err)
	}
	if !bytes.Equal(original, readEditorFile(t, editor)) {
		t.Fatal("read-only file was modified")
	}
}

func TestSettingsEditPreservesValuesPreviouslyUsingYAMLAliases(t *testing.T) {
	editor := newTestEditor(t, `log:
  level: &mode info
sabnzbd:
  category: *mode
`, Options{})
	view, err := editor.Patch(map[string]any{"log": map[string]any{"level": "debug"}})
	if err != nil || view.Fields["log.level"].Pending != "debug" || view.Fields["sabnzbd.category"].Pending != nil {
		t.Fatalf("editing a YAML alias anchor changed the category: %v", err)
	}
}
