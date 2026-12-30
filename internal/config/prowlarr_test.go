package config

import (
	"errors"
	"testing"
)

func TestProwlarrAloneSatisfiesTheEngineRequirement(t *testing.T) {
	disabled := `engines:
  - { name: nzbindex, enabled: false }
`
	editor := newTestEditor(t, disabled+"prowlarr: { url: 'http://prowlarr:9696', api_key: fixture-key }\n", Options{})
	if !editor.active.Prowlarr.Enabled() || editor.active.Prowlarr.Stage != "next" {
		t.Fatalf("prowlarr = %#v", editor.active.Prowlarr.Stage)
	}
}

func TestSetupKeepsTheProwlarrKeyWithItsAddress(t *testing.T) {
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", "fixture-setup-key")
	editor := newTestEditor(t, "prowlarr: { url: 'http://prowlarr:9696', api_key: fixture-key }\n", Options{})
	_, err := editor.PatchSetup(map[string]any{"prowlarr": map[string]any{"url": "http://other.example.test"}})
	var invalid *ValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("moved the saved key to a new address: %v", err)
	}
	preview, err := editor.PreviewProwlarr(new("http://other.example.test"), nil)
	if err != nil || preview.APIKey != "" {
		t.Fatalf("preview reused the saved key: %v", err)
	}
}
