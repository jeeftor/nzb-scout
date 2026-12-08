package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAbookSecretFileAndRedaction(t *testing.T) {
	const key = "fixture-abook-key"
	dir := t.TempDir()
	secret := filepath.Join(dir, "abook-key")
	if err := os.WriteFile(secret, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NZBSCOUT_ABOOK_API_KEY_FILE", secret)
	cfg, err := Load(Options{ConfigPath: filepath.Join(dir, "config.yaml")})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Abook.APIKey != key {
		t.Fatal("abook.link key was not loaded from the mounted file")
	}
	printed, err := cfg.Print()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(printed), "abook:") || strings.Contains(string(printed), key) {
		t.Fatal("abook.link key was not redacted")
	}
}
