package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNewScheduleWindow tests ScheduleWindow creation across timezones and weekdays.
func TestNewScheduleWindow(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)

	// Dec 14 2026 is a Monday (weekday 1 in our schema)
	start := time.Date(2026, 12, 14, 10, 0, 0, 0, loc)
	end := time.Date(2026, 12, 14, 11, 0, 0, 0, loc)

	w, err := NewScheduleWindow("Europe/Berlin", start, end)
	require.NoError(t, err)

	assert.Equal(t, "2026-12-14", w.Date)
	assert.Equal(t, int16(1), w.Weekday)
	assert.Equal(t, "10:00:00", w.StartClock)
	assert.Equal(t, "11:00:00", w.EndClock)
	assert.False(t, w.CrossesMidnight)
}

// TestIsWithinOperatingHours tests operating hours checking logic, including cross-midnight windows.
func TestIsWithinOperatingHours(t *testing.T) {
	hours := []DealershipOperatingHours{
		{
			Weekday:   2, // Tuesday
			StartTime: ClockTime{Hour: 8, Minute: 0},
			EndTime:   ClockTime{Hour: 18, Minute: 0},
		},
	}

	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)

	// Inside hours: 10:00 to 11:00
	wIn, err := NewScheduleWindow("Europe/Berlin", time.Date(2026, 1, 13, 10, 0, 0, 0, loc), time.Date(2026, 1, 13, 11, 0, 0, 0, loc))
	require.NoError(t, err)
	assert.True(t, IsWithinOperatingHours(hours, wIn))

	// Outside hours: 17:30 to 18:30
	wOut, err := NewScheduleWindow("Europe/Berlin", time.Date(2026, 1, 13, 17, 30, 0, 0, loc), time.Date(2026, 1, 13, 18, 30, 0, 0, loc))
	require.NoError(t, err)
	assert.False(t, IsWithinOperatingHours(hours, wOut))

	// Crosses local midnight: 2026-01-13 22:30 Berlin time, duration 120m -> local 22:30 -> 00:30 (next day)
	startCross := time.Date(2026, 1, 13, 22, 30, 0, 0, loc)
	endCross := startCross.Add(120 * time.Minute)
	wCross, err := NewScheduleWindow("Europe/Berlin", startCross, endCross)
	require.NoError(t, err)
	assert.True(t, wCross.CrossesMidnight)
	assert.False(t, IsWithinOperatingHours(hours, wCross))
}
