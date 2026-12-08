package config

import (
	"errors"
	"testing"
)

func TestAutomaticHeaderImportSettings(t *testing.T) {
	const field = "header_index_auto_import"
	editor := newTestEditor(t, "{}\n", Options{})
	view, err := editor.Patch(map[string]any{field: false})
	if err != nil {
		t.Fatal(err)
	}
	if value := view.Fields[field]; value.Value != true || value.Pending != false || !view.RestartRequired {
		t.Fatalf("expected default on and pending opt-out, got %+v", value)
	}
	restarted, err := Load(editor.options)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.HeaderIndexAutoImport {
		t.Fatal("expected explicit opt-out after restart")
	}

	t.Setenv("NZBSCOUT_HEADER_INDEX_AUTO_IMPORT", "false")
	locked := newTestEditor(t, "header_index_auto_import: true\n", Options{})
	if _, err := locked.Patch(map[string]any{field: true}); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected environment override to stay locked, got %v", err)
	}
	if locked.active.HeaderIndexAutoImport {
		t.Fatal("environment override did not disable automatic import")
	}
}
