package model

import (
	"fmt"
	"strings"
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

// IsWithinOperatingHours checks if the schedule window falls entirely within
// operating hours. Both clocks and both boundaries are compared at second
// precision, so a window that runs past closing by part of a minute is outside.
// A clock reading 24:00:00 is end of day and stays inside a dealership that
// closes at 24:00:00.
func IsWithinOperatingHours(hours []DealershipOperatingHours, w ScheduleWindow) bool {
	if w.CrossesMidnight {
		return false
	}

	ctStart, errStart := parseClockTime(w.StartClock)
	ctEnd, errEnd := parseClockTime(w.EndClock)
	if errStart != nil || errEnd != nil {
		return false
	}

	startSecs := ctStart.Seconds()
	endSecs := ctEnd.Seconds()

	for _, oh := range hours {
		if oh.Weekday == w.Weekday {
			if startSecs >= oh.StartTime.Seconds() && endSecs <= oh.EndTime.Seconds() {
				return true
			}
		}
	}

	return false
}

// parseClockTime parses the canonical "15:04:05" clock a ScheduleWindow carries
// into a ClockTime. It delegates to ClockTime.parse so the package has one clock
// grammar: a single-digit field, a negative field and an out-of-range value are
// rejected here exactly as they are when scanning a database value. The one
// extra rule is that a fraction is refused instead of truncated, because
// NewScheduleWindow always renders whole seconds. Fractional text belongs to
// TIME(6) values reaching ClockTime.Scan, not to a schedule window.
func parseClockTime(s string) (ClockTime, error) {
	if strings.ContainsRune(s, '.') {
		return ClockTime{}, fmt.Errorf("scheduler: cannot parse %q as HH:MM:SS", s)
	}

	var ct ClockTime
	if err := ct.parse(s); err != nil {
		return ClockTime{}, err
	}

	return ct, nil
}
