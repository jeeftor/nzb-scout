package config

import (
	"errors"
	"testing"
)

func TestHeaderArchiveScheduleSettings(t *testing.T) {
	const field = "header_archive_schedule"
	editor := newTestEditor(t, "{}\n", Options{})
	view, err := editor.View()
	if err != nil {
		t.Fatal(err)
	}
	if value := view.Fields[field]; value.Value != "off" || !value.Editable {
		t.Fatalf("expected editable off schedule, got %+v", value)
	}
	if _, err := editor.Patch(map[string]any{field: "hourly"}); err == nil {
		t.Fatal("unrecognized schedule was accepted")
	}
	view, err = editor.Patch(map[string]any{field: "nightly"})
	if err != nil {
		t.Fatal(err)
	}
	if value := view.Fields[field]; value.Value != "off" || value.Pending != "nightly" || !view.RestartRequired {
		t.Fatalf("unexpected active and saved schedule: %+v", value)
	}
	restarted, err := Load(editor.options)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.HeaderArchiveSchedule != "nightly" {
		t.Fatalf("expected saved schedule after restart, got %q", restarted.HeaderArchiveSchedule)
	}

	t.Setenv("NZBSCOUT_HEADER_ARCHIVE_SCHEDULE", "30m")
	locked := newTestEditor(t, "header_archive_schedule: nightly\n", Options{})
	view, err = locked.View()
	if err != nil {
		t.Fatal(err)
	}
	if value := view.Fields[field]; value.Value != "30m" || value.Editable || value.Source != "env" {
		t.Fatalf("unexpected environment override: %+v", value)
	}
	if _, err := locked.Patch(map[string]any{field: "off"}); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected environment override to stay locked, got %v", err)
	}
}
