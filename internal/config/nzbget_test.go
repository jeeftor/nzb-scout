package config

import (
	"errors"
	"slices"
	"testing"

	"github.com/jeeftor/nzb-scout/internal/download"
)

func TestDownloadClientSelection(t *testing.T) {
	editor := newTestEditor(t, "{}", Options{})
	if got := editor.active.Downloads(); got.Kind != download.SABnzbd || got.Priority != -100 {
		t.Fatalf("existing configurations changed client: %#v", got)
	}
	t.Setenv("NZBSCOUT_DOWNLOAD_CLIENT", "nzbget")
	t.Setenv("NZBSCOUT_NZBGET_CATEGORY", "books")
	editor = newTestEditor(t, "{}", Options{})
	if got := editor.active.Downloads(); got.Kind != download.NZBGet || got.Category != "books" {
		t.Fatalf("downloads = %#v", got)
	}
	t.Setenv("NZBSCOUT_DOWNLOAD_CLIENT", "deluge")
	if _, err := Load(Options{ConfigPath: editor.active.FilePath}); err == nil {
		t.Fatal("accepted an unknown download client")
	}
}

func TestBoardMappingsFollowTheActiveClient(t *testing.T) {
	editor := newTestEditor(t, `download_client: nzbget
sabnzbd:
  abook_category_mappings: [fiction=sab-books]
`, Options{})
	if err := editor.RememberAbookCategory("fiction", "books"); err != nil {
		t.Fatal(err)
	}
	mappings, editable, err := editor.AbookCategoryMappings()
	if err != nil || !editable || !slices.Equal(mappings, []string{"fiction=books"}) {
		t.Fatalf("mappings = %q, %v, %v", mappings, editable, err)
	}
	saved, err := editor.SavedSABnzbd()
	if err != nil || !slices.Equal(saved.AbookCategoryMappings, []string{"fiction=sab-books"}) {
		t.Fatalf("SABnzbd mappings = %q, %v", saved.AbookCategoryMappings, err)
	}
}

func TestSetupKeepsNZBGetCredentialsWithTheirAddress(t *testing.T) {
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", "fixture-setup-key")
	editor := newTestEditor(t, `nzbget:
  url: http://nzbget:6789
  username: fixture-user
  password: fixture-secret
`, Options{})
	view, err := editor.SetupView()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"nzbget.username", "nzbget.password"} {
		if field := view.Fields[path]; !field.Editable || field.Value != nil || field.Set == nil || !*field.Set {
			t.Errorf("%s is not write-only: %#v", path, field)
		}
	}
	_, err = editor.PatchSetup(map[string]any{"nzbget": map[string]any{"url": "http://other.example.test:6789"}})
	var invalid *ValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("moved the saved password to a new address: %v", err)
	}
	preview, err := editor.PreviewNZBGet(new("http://other.example.test:6789"), nil, nil)
	if err != nil || preview.Username != "" || preview.Password != "" {
		t.Fatalf("preview reused saved credentials: %v", err)
	}
}

func TestDeploymentCredentialsLockTheNZBGetAddress(t *testing.T) {
	t.Setenv("NZBSCOUT_SERVER_SETUP_KEY", "fixture-setup-key")
	t.Setenv("NZBSCOUT_NZBGET_PASSWORD", "fixture-secret")
	editor := newTestEditor(t, "{}", Options{})
	if _, err := editor.PreviewNZBGet(new("http://other.example.test:6789"), nil, nil); !errors.Is(err, ErrLocked) {
		t.Fatalf("preview = %v", err)
	}
}
