package model

import (
	"fmt"
	"time"
)

// ScheduleWindow represents a scheduled time window in UTC and dealership-local time.
type ScheduleWindow struct {
	// Start is the start time of the window in UTC.
	Start time.Time
	// End is the end time of the window in UTC.
	End time.Time
	// Timezone is the IANA timezone identifier for the location.
	Timezone string
	// Date is the local calendar date in YYYY-MM-DD format.
	Date string
	// Weekday is the weekday index (1=Monday to 7=Sunday).
	Weekday int16
	// StartClock is the local start clock time in HH:MM:SS format.
	StartClock string
	// EndClock is the local end clock time in HH:MM:SS format.
	EndClock string
	// CrossesMidnight is true if the local end date differs from the local start date.
	CrossesMidnight bool
}

// NewScheduleWindow creates a new ScheduleWindow for given timezone and UTC times.
func NewScheduleWindow(tz string, start, end time.Time) (ScheduleWindow, error) {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return ScheduleWindow{}, fmt.Errorf("invalid timezone %q: %w", tz, err)
	}

	localStart := start.In(loc)
	localEnd := end.In(loc)

	// In Go, time.Sunday is 0. Our schema uses 1 (Monday) to 7 (Sunday).
	wd := int16(localStart.Weekday())
	if wd == 0 {
		wd = 7
	}

	startDateStr := localStart.Format("2006-01-02")
	endDateStr := localEnd.Format("2006-01-02")
	crossesMidnight := startDateStr != endDateStr

	return ScheduleWindow{
		Start:           start.UTC(),
		End:             end.UTC(),
		Timezone:        tz,
		Date:            startDateStr,
		Weekday:         wd,
		StartClock:      localStart.Format("15:04:05"),
		EndClock:        localEnd.Format("15:04:05"),
		CrossesMidnight: crossesMidnight,
	}, nil
}

// IsWithinOperatingHours checks if the schedule window falls entirely within operating hours.
func IsWithinOperatingHours(hours []DealershipOperatingHours, w ScheduleWindow) bool {
	if w.CrossesMidnight {
		return false
	}

	ctStart, errStart := parseClockTime(w.StartClock)
	ctEnd, errEnd := parseClockTime(w.EndClock)
	if errStart != nil || errEnd != nil {
		return false
	}

	startMins := ctStart.Minutes()
	endMins := ctEnd.Minutes()

	for _, oh := range hours {
		if oh.Weekday == w.Weekday {
			if startMins >= oh.StartTime.Minutes() && endMins <= oh.EndTime.Minutes() {
				return true
			}
		}
	}

	return false
}

// parseClockTime parses a "15:04:05" string into a ClockTime.
func parseClockTime(s string) (ClockTime, error) {
	t, err := time.Parse("15:04:05", s)
	if err != nil {
		t, err = time.Parse("15:04", s)
		if err != nil {
			return ClockTime{}, err
		}
	}
	return ClockTime{Hour: t.Hour(), Minute: t.Minute(), Second: t.Second()}, nil
}
