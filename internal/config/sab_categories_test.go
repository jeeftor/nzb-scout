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

func TestAbookCategoryMappingsSettings(t *testing.T) {
	const field = "sabnzbd.abook_category_mappings"
	editor := newTestEditor(t, "{}\n", Options{})
	patch := func(mappings ...string) (SettingsView, error) {
		return editor.Patch(map[string]any{"sabnzbd": map[string]any{"abook_category_mappings": mappings}})
	}
	for _, invalid := range [][]string{
		{"youth"}, {"other/kids=fixture"}, {"kids-children-12=*"},
		{"kids-children-12=fixture", "kids-children-12=duplicate"},
	} {
		if _, err := patch(invalid...); err == nil {
			t.Fatalf("invalid board mapping accepted: %v", invalid)
		}
	}
	want := "kids-children-12=fixture"
	view, err := patch(want)
	if err != nil {
		t.Fatal(err)
	}
	if active, ok := view.Fields[field].Value.([]string); !ok ||
		!slices.Equal(active, []string{want}) || view.Fields[field].Pending != nil || view.RestartRequired {
		t.Fatalf("board mapping should be active immediately: %+v", view.Fields[field])
	}
	restarted, err := Load(editor.options)
	if err != nil || !slices.Equal(restarted.SABnzbd.AbookCategoryMappings, []string{want}) {
		t.Fatalf("saved board mapping did not survive restart: %v", err)
	}
}

func TestRememberAbookCategoryPreservesOtherRulesAndLocks(t *testing.T) {
	editor := newTestEditor(t, "sabnzbd:\n  abook_category_mappings: [other-board=books]\n", Options{})
	for _, category := range []string{"audio", "kids"} {
		if err := editor.RememberAbookCategory("kids-board", category); err != nil {
			t.Fatal(err)
		}
	}
	mappings, editable, err := editor.AbookCategoryMappings()
	if err != nil || !editable || !slices.Equal(mappings, []string{"other-board=books", "kids-board=kids"}) {
		t.Fatalf("unexpected current mappings %v, editable %v, error %v", mappings, editable, err)
	}

	t.Setenv("NZBSCOUT_SABNZBD_ABOOK_CATEGORY_MAPPINGS", "kids-board=locked")
	locked := newTestEditor(t, "{}\n", Options{})
	if err := locked.RememberAbookCategory("kids-board", "different"); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected locked mapping, got %v", err)
	}
	mappings, editable, err = locked.AbookCategoryMappings()
	if err != nil || editable || !slices.Equal(mappings, []string{"kids-board=locked"}) {
		t.Fatalf("unexpected locked mappings %v, editable %v, error %v", mappings, editable, err)
	}
}
