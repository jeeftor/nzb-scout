package config

import (
	"errors"
	"testing"
	"time"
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
	schedule, err := restarted.ArchiveSchedule()
	if err != nil || schedule.Cadence != "nightly" || schedule.Hour != 0 || schedule.Minute != 0 || schedule.Location != time.UTC {
		t.Fatalf("nightly without new settings should retain midnight UTC: %+v, %v", schedule, err)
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

func TestHeaderArchiveCalendarSettings(t *testing.T) {
	editor := newTestEditor(t, "{}\n", Options{})
	for key, value := range map[string]string{
		"header_archive_schedule_time":     "25:00",
		"header_archive_schedule_weekday":  "tues",
		"header_archive_schedule_timezone": "Local",
	} {
		if _, err := editor.Patch(map[string]any{key: value}); err == nil {
			t.Errorf("%s accepted invalid value %q", key, value)
		}
	}
	values := map[string]any{
		"header_archive_schedule":          "weekly",
		"header_archive_schedule_time":     "01:45",
		"header_archive_schedule_timezone": "America/Denver",
		"header_archive_schedule_weekday":  "tuesday",
	}
	view, err := editor.Patch(values)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range values {
		if field := view.Fields[key]; field.Pending != want || field.Value == want || !view.RestartRequired {
			t.Errorf("pending %s = %+v, want %v", key, field, want)
		}
	}
	restarted, err := Load(editor.options)
	if err != nil {
		t.Fatal(err)
	}
	schedule, err := restarted.ArchiveSchedule()
	if err != nil || schedule.Cadence != "weekly" || schedule.Hour != 1 || schedule.Minute != 45 ||
		schedule.Weekday != time.Tuesday || schedule.Location.String() != "America/Denver" {
		t.Fatalf("weekly schedule = %+v, %v", schedule, err)
	}
}
