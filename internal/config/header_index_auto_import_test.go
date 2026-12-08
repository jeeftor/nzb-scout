package config

import (
	"errors"
	"testing"
)

func TestAutomaticHeaderImportSettings(t *testing.T) {
	const field = "header_index_auto_import"
	editor := newTestEditor(t, "{}\n", Options{})
	view, err := editor.Patch(map[string]any{field: true})
	if err != nil {
		t.Fatal(err)
	}
	if value := view.Fields[field]; value.Value != false || value.Pending != true || !view.RestartRequired {
		t.Fatalf("expected default off and pending opt-in, got %+v", value)
	}
	restarted, err := Load(editor.options)
	if err != nil {
		t.Fatal(err)
	}
	if !restarted.HeaderIndexAutoImport {
		t.Fatal("expected automatic import enabled after restart")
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
