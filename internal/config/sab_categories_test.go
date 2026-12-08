package config

import (
	"errors"
	"slices"
	"testing"
)

func TestVisibleSABCategoriesSettings(t *testing.T) {
	const field = "sabnzbd.visible_categories"
	editor := newTestEditor(t, "{}\n", Options{})
	view, err := editor.View()
	if err != nil {
		t.Fatal(err)
	}
	if value, ok := view.Fields[field].Value.([]string); !ok || len(value) != 0 {
		t.Fatalf("expected an empty default category list, got %v", view.Fields[field].Value)
	}
	want := []string{"test", "audio books"}
	view, err = editor.Patch(map[string]any{"sabnzbd": map[string]any{"visible_categories": want}})
	if err != nil {
		t.Fatal(err)
	}
	if pending, ok := view.Fields[field].Pending.([]string); !ok || !slices.Equal(pending, want) || !view.RestartRequired {
		t.Fatalf("unexpected pending categories: %+v", view.Fields[field])
	}
	restarted, err := Load(editor.options)
	if err != nil || !slices.Equal(restarted.SABnzbd.VisibleCategories, want) {
		t.Fatalf("saved categories did not survive restart: %v", err)
	}

	t.Setenv("NZBSCOUT_SABNZBD_VISIBLE_CATEGORIES", "audio books, test")
	locked := newTestEditor(t, "sabnzbd:\n  visible_categories: [unused]\n", Options{})
	if got := locked.active.SABnzbd.VisibleCategories; !slices.Equal(got, []string{"audio books", "test"}) {
		t.Fatalf("environment categories = %v", got)
	}
	if _, err := locked.Patch(map[string]any{"sabnzbd": map[string]any{"visible_categories": want}}); !errors.Is(err, ErrLocked) {
		t.Fatalf("environment category list was writable: %v", err)
	}
}
