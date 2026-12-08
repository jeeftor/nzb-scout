package config

import (
	"errors"
	"strings"
	"time"
	_ "time/tzdata" // Published scratch containers have no system zoneinfo.
)

// ArchiveSchedule is the parsed header catch-up cadence and local calendar time.
type ArchiveSchedule struct {
	Cadence      string
	Hour, Minute int
	Location     *time.Location
	Weekday      time.Weekday
}

// ArchiveSchedule validates and parses the header catch-up settings.
func (cfg *Config) ArchiveSchedule() (ArchiveSchedule, error) {
	schedule := ArchiveSchedule{Cadence: cfg.HeaderArchiveSchedule}
	switch schedule.Cadence {
	case "off", "30m", "nightly", "weekly":
	default:
		return schedule, errors.New("header_archive_schedule must be off, 30m, nightly or weekly")
	}
	clock, err := time.Parse("15:04", cfg.HeaderArchiveTime)
	if err != nil || len(cfg.HeaderArchiveTime) != len("15:04") {
		return schedule, errors.New("header_archive_schedule_time must use 24-hour HH:MM")
	}
	location, err := time.LoadLocation(cfg.HeaderArchiveTimezone)
	if err != nil || cfg.HeaderArchiveTimezone == "Local" || cfg.HeaderArchiveTimezone == "" {
		return schedule, errors.New("header_archive_schedule_timezone must be an IANA zone such as America/Denver or UTC")
	}
	schedule.Hour, schedule.Minute = clock.Hour(), clock.Minute()
	schedule.Location = location
	for day := time.Sunday; day <= time.Saturday; day++ {
		if cfg.HeaderArchiveWeekday == strings.ToLower(day.String()) {
			schedule.Weekday = day
			return schedule, nil
		}
	}
	return schedule, errors.New("header_archive_schedule_weekday must be a lowercase weekday name")
}
