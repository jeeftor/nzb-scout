package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func writeTestFile(t *testing.T, path string, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadPrecedenceAndRedactedSources(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	secretPath := filepath.Join(dir, "sab.key")
	kingSecretPath := filepath.Join(dir, "nzbking-password")
	writeTestFile(t, path, `server:
  listen: :8081
log:
  format: text
sabnzbd:
  api_key: file-key
  timeout: 8s
providers:
  - name: primary
    host: news.example.net
    username: provider-user
    password: provider-file-key
`)
	writeTestFile(t, secretPath, "  secret-file-key\n")
	writeTestFile(t, kingSecretPath, " fixture-king-file-key\n")
	t.Setenv("NZBSCOUT_CONFIG", filepath.Join(dir, "ignored.yaml"))
	t.Setenv("NZBSCOUT_SERVER_LISTEN", ":8082")
	t.Setenv("NZBSCOUT_LOG_LEVEL", "debug")
	t.Setenv("NZBSCOUT_SABNZBD_API_KEY", "env-key")
	t.Setenv("NZBSCOUT_SABNZBD_API_KEY_FILE", secretPath)
	t.Setenv("NZBSCOUT_PROVIDERS_PRIMARY_PASSWORD", "provider-env-key")
	t.Setenv("NZBSCOUT_PROVIDERS_BACKUP_HOST", "backup.example.net")
	t.Setenv("NZBSCOUT_PROVIDERS_BACKUP_USERNAME", "backup-user")
	t.Setenv("NZBSCOUT_PROVIDERS_BACKUP_PASSWORD", "backup-key")
	t.Setenv("NZBSCOUT_NZBKING_USERNAME", "king-env-user")
	t.Setenv("NZBSCOUT_NZBKING_PASSWORD_FILE", kingSecretPath)
	t.Setenv("NZBSCOUT_CHECK_PROVIDERS", "primary, backup")
	t.Setenv("NZBSCOUT_ENGINES_NZBKING_ENABLED", "true")

	cfg, err := Load(Options{ConfigPath: path, Listen: ":8083"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FilePath != path || cfg.Server.Listen != ":8083" || cfg.Log.Level != "debug" || cfg.Log.Format != "text" {
		t.Fatalf("unexpected overrides: path %q, listener %q, log %#v", cfg.FilePath, cfg.Server.Listen, cfg.Log)
	}
	if cfg.SABnzbd.APIKey != "secret-file-key" || cfg.SABnzbd.Timeout != 8*time.Second {
		t.Fatal("SABnzbd settings did not retain the YAML timeout and file secret")
	}
	if len(cfg.Providers) != 2 || cfg.Providers[0].Password != "provider-env-key" {
		t.Fatal("the named provider password was not overridden or the backup provider was not created")
	}
	backup := cfg.Providers[1]
	if backup.Name != "backup" || backup.Host != "backup.example.net" || !backup.TLS || backup.Port != 563 || backup.Connections != 20 {
		t.Fatal("backup provider did not get the standard provider defaults")
	}
	if strings.Join(cfg.Check.Providers, ",") != "primary,backup" || !cfg.Engines[2].Enabled {
		t.Fatal("named engine and string list overrides were not applied")
	}
	if cfg.NZBKing.Username != "king-env-user" || cfg.NZBKing.Password != "fixture-king-file-key" || cfg.Engines[2].DisabledReason != "" {
		t.Fatal("NZBKing credentials did not load or enable the configured engine")
	}

	printed, err := cfg.Print()
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"file-key", "env-key", "secret-file-key", "provider-user", "backup-user", "backup-key", "king-env-user", "fixture-king-file-key", secretPath, kingSecretPath} {
		if bytes.Contains(printed, []byte(secret)) {
			t.Fatal("effective configuration leaked a credential or its path")
		}
	}
	for _, line := range []string{"listen: :8083 # flag", "level: debug # env", "format: text # file", "timeout: 8s # file", "port: 563 # default", "# env-file"} {
		if !strings.Contains(string(printed), line) {
			t.Errorf("missing effective configuration source %q", line)
		}
	}
	var effective Config
	if err := yaml.Unmarshal(printed, &effective); err != nil {
		t.Fatalf("printed configuration is not valid YAML: %v", err)
	}
	if effective.SABnzbd.APIKey != "***" || effective.Providers[1].Username != "***" || effective.NZBKing.Username != "***" || effective.NZBKing.Password != "***" {
		t.Fatal("printed configuration did not mask credential fields")
	}
}

func TestFirstServeCreatesPristineConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "config.yaml")
	t.Setenv("NZBSCOUT_CONFIG", path)
	t.Setenv("NZBSCOUT_SABNZBD_API_KEY", "environment-secret")

	if _, err := Load(Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only configuration load unexpectedly created the file: %v", err)
	}
	cfg, err := Load(Options{Create: true})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SABnzbd.APIKey != "environment-secret" {
		t.Fatal("the environment key was not used")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(content, Example()) || info.Mode().Perm() != 0o600 {
		t.Fatal("first serve did not create the pristine example with private permissions")
	}
	replacement := "log:\n  level: warn\n"
	writeTestFile(t, path, replacement)
	cfg, err = Load(Options{Create: true})
	if err != nil {
		t.Fatal(err)
	}
	content, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Log.Level != "warn" || string(content) != replacement {
		t.Fatal("serve did not preserve settings in the existing file")
	}
}

func TestLoadReportsStrictYAMLWithoutLeakingBadSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, "server:\n  typo: 1\nsabnzbd:\n  api_key: [do-not-log-this]\n")
	_, err := Load(Options{ConfigPath: path})
	var invalid *ValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("expected a validation error, got %v", err)
	}
	for _, key := range []string{"line 2, column 3", "server.typo", "line 4, column 12", "sabnzbd.api_key"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("missing configuration issue %q from %v", key, err)
		}
	}
	if strings.Contains(err.Error(), "do-not-log-this") {
		t.Fatal("validation included the invalid token value")
	}
}

func TestLoadCollectsSemanticAndEnvProblems(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, `server:
  listen: :65536
providers:
  - { name: primary, port: -1 }
  - { name: primary }
engines:
  - { name: easynews, timeout: -1s }
  - { name: directsearch, provider: missing }
check:
  providers: [missing]
`)
	t.Setenv("NZBSCOUT_SABNZBD_TIMEOUT", "not-a-duration")
	t.Setenv("NZBSCOUT_MISSPELLED", "unused")
	_, err := Load(Options{ConfigPath: path})
	var invalid *ValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("expected a validation error, got %v", err)
	}
	for _, issue := range []string{"server.listen", "port must be between", "duplicate provider name", "engine \"easynews\" timeout", "directsearch references unknown provider", "check.providers references unknown provider", "at least one search engine", "expected a duration", "unknown environment variable NZBSCOUT_MISSPELLED"} {
		if !strings.Contains(err.Error(), issue) {
			t.Errorf("missing config problem %q from %v", issue, err)
		}
	}
}

func TestCredentiallessDefaultsDisableDependentServices(t *testing.T) {
	cfg, err := Load(Options{ConfigPath: filepath.Join(t.TempDir(), "missing.yaml")})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers[0].DisabledReason == "" || cfg.Engines[2].DisabledReason != "missing NZBKing credentials" ||
		cfg.Engines[3].DisabledReason == "" || cfg.Engines[4].DisabledReason == "" {
		t.Fatal("credential-dependent defaults were not marked disabled")
	}
	if !cfg.Engines[0].Enabled || cfg.Engines[0].DisabledReason != "" {
		t.Fatal("the public NZBIndex search engine should remain available")
	}
}

func TestLoadDirectSearchGroups(t *testing.T) {
	const oldConfig = "engines:\n  - name: nzbindex\n  - name: directsearch\n"
	const groupVariable = "NZBSCOUT_ENGINES_DIRECTSEARCH_GROUPS"
	for _, test := range []struct {
		name, yaml string
		env        *string
		want       []string
	}{
		{
			name: "inherited by older files",
			yaml: oldConfig,
			want: []string{"alt.binaries.mp3.abooks"},
		},
		{
			name: "file order",
			yaml: oldConfig + "    groups: [alt.binaries.z, alt.binaries.a]\n",
			want: []string{"alt.binaries.z", "alt.binaries.a"},
		},
		{
			name: "empty YAML disables default groups",
			yaml: oldConfig + "    groups: []\n",
			want: []string{},
		},
		{
			name: "environment list overrides YAML",
			yaml: oldConfig + "    groups: [alt.binaries.file]\n",
			env:  new("alt.binaries.z, alt.binaries.a"),
			want: []string{"alt.binaries.z", "alt.binaries.a"},
		},
		{
			name: "empty environment disables default groups",
			yaml: oldConfig,
			env:  new(""),
			want: []string{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.env != nil {
				t.Setenv(groupVariable, *test.env)
			}
			path := filepath.Join(t.TempDir(), "config.yaml")
			writeTestFile(t, path, test.yaml)
			cfg, err := Load(Options{ConfigPath: path})
			if err != nil {
				t.Fatal(err)
			}
			if len(cfg.Engines) != 2 || cfg.Engines[1].Name != "directsearch" || !slices.Equal(cfg.Engines[1].Groups, test.want) {
				t.Fatalf("loaded engines = %+v, want direct search groups %v", cfg.Engines, test.want)
			}
			printed, err := cfg.Print()
			if err != nil {
				t.Fatal(err)
			}
			var effective Config
			if err := yaml.Unmarshal(printed, &effective); err != nil || len(effective.Engines) != 2 ||
				effective.Engines[1].Groups == nil || !slices.Equal(effective.Engines[1].Groups, test.want) {
				t.Fatalf("printed configuration did not preserve direct search groups: %s, error %v", printed, err)
			}
		})
	}
}

func TestLoadRejectsInvalidDirectSearchGroups(t *testing.T) {
	const yamlPrefix = "engines:\n  - name: nzbindex\n  - name: directsearch\n    groups: "
	tests := map[string]string{
		"empty name": `[""]`,
		"null entry": `[null]`,
		"whitespace": `["alt.binaries.\u2003fixture"]`,
		"control":    `["alt.binaries.\u0007fixture"]`,
		"long name":  "[" + strings.Repeat("a", 256) + "]",
		"too many":   "[" + strings.Repeat("alt.binaries.fixture,", 32) + "alt.binaries.last]",
	}
	for name, value := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			writeTestFile(t, path, yamlPrefix+value+"\n")
			if _, err := Load(Options{ConfigPath: path}); err == nil || !strings.Contains(err.Error(), "engines.directsearch.groups") {
				t.Fatalf("expected a direct search group validation error, got %v", err)
			}
		})
	}
}
