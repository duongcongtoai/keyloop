package model

import (
	"strings"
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

// TestNewScheduleWindowTimezoneEdges covers the branches the happy-path test
// above does not reach: an unusable zone name, the Sunday mapping to 7, and the
// cases where the UTC calendar date of an instant is not the dealership's local
// date. Date, Weekday and both clocks are read from the local time, so a window
// built just before UTC midnight reports the following day.
func TestNewScheduleWindowTimezoneEdges(t *testing.T) {
	t.Run("invalid_timezone", func(t *testing.T) {
		start := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

		w, err := NewScheduleWindow("Not/AZone", start, start.Add(time.Hour))
		require.Error(t, err, `NewScheduleWindow("Not/AZone", ...)`)
		assert.Contains(t, err.Error(), `invalid timezone "Not/AZone"`, "the error must name the offending zone")
		assert.Equal(t, ScheduleWindow{}, w, "a rejected timezone must return the zero window")
	})

	berlin, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err, "test requires the IANA database")

	tests := []struct {
		name           string
		tz             string
		start          time.Time
		end            time.Time
		wantDate       string
		wantWeekday    int16
		wantStartClock string
		wantEndClock   string
		wantCrosses    bool
	}{
		{
			// 2026-12-13 is a Sunday; time.Sunday is 0 and the schema wants 7.
			name:           "sunday_is_weekday_7",
			tz:             "Europe/Berlin",
			start:          time.Date(2026, 12, 13, 10, 0, 0, 0, berlin),
			end:            time.Date(2026, 12, 13, 11, 0, 0, 0, berlin),
			wantDate:       "2026-12-13",
			wantWeekday:    7,
			wantStartClock: "10:00:00",
			wantEndClock:   "11:00:00",
		},
		{
			// 2026-12-14 is a Monday in the schema, so the UTC Monday instant
			// already belongs to Tuesday in Berlin.
			name:           "utc_monday_is_local_tuesday",
			tz:             "Europe/Berlin",
			start:          time.Date(2026, 12, 14, 23, 0, 0, 0, time.UTC),
			end:            time.Date(2026, 12, 15, 0, 30, 0, 0, time.UTC),
			wantDate:       "2026-12-15",
			wantWeekday:    2,
			wantStartClock: "00:00:00",
			wantEndClock:   "01:30:00",
		},
		{
			// Both instants are on 2026-12-13 in UTC, yet Berlin crosses into the
			// 14th, so CrossesMidnight is true while Date stays the local start date.
			name:           "crosses_local_midnight",
			tz:             "Europe/Berlin",
			start:          time.Date(2026, 12, 13, 22, 30, 0, 0, time.UTC),
			end:            time.Date(2026, 12, 13, 23, 30, 0, 0, time.UTC),
			wantDate:       "2026-12-13",
			wantWeekday:    7,
			wantStartClock: "23:30:00",
			wantEndClock:   "00:30:00",
			wantCrosses:    true,
		},
		{
			// A +09:00 zone pushes the local date a day past the UTC instant,
			// which a UTC-derived Date would report wrongly.
			name:           "large_offset_keeps_local_date",
			tz:             "Asia/Tokyo",
			start:          time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC),
			end:            time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC),
			wantDate:       "2026-12-15",
			wantWeekday:    2,
			wantStartClock: "03:00:00",
			wantEndClock:   "04:00:00",
		},
		{
			// UTC as the dealership zone: local and UTC agree, so nothing shifts.
			name:           "utc_timezone",
			tz:             "UTC",
			start:          time.Date(2026, 6, 14, 0, 0, 0, 0, time.UTC),
			end:            time.Date(2026, 6, 14, 0, 30, 0, 0, time.UTC),
			wantDate:       "2026-06-14",
			wantWeekday:    7,
			wantStartClock: "00:00:00",
			wantEndClock:   "00:30:00",
		},
		{
			// 2026-07-06 is a Monday and Berlin is on CEST (UTC+02:00), so the
			// same wall clock sits a further hour behind UTC than in winter.
			name:           "daylight_saving_summer",
			tz:             "Europe/Berlin",
			start:          time.Date(2026, 7, 6, 8, 0, 0, 0, berlin),
			end:            time.Date(2026, 7, 6, 9, 30, 0, 0, berlin),
			wantDate:       "2026-07-06",
			wantWeekday:    1,
			wantStartClock: "08:00:00",
			wantEndClock:   "09:30:00",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, err := NewScheduleWindow(tt.tz, tt.start, tt.end)
			require.NoError(t, err, "NewScheduleWindow(%q, ...)", tt.tz)

			assert.Equal(t, tt.wantDate, w.Date, "Date must be the local calendar date")
			assert.Equal(t, tt.wantWeekday, w.Weekday, "Weekday must be the local weekday, 1=Monday to 7=Sunday")
			assert.Equal(t, tt.wantStartClock, w.StartClock, "StartClock must be the local wall clock")
			assert.Equal(t, tt.wantEndClock, w.EndClock, "EndClock must be the local wall clock")
			assert.Equal(t, tt.wantCrosses, w.CrossesMidnight)
			assert.Equal(t, tt.tz, w.Timezone, "Timezone must be stored verbatim")
		})
	}
}

// TestNewScheduleWindowInstantIsUTC pins that Start and End are normalised to
// UTC: the caller may pass instants in any zone, the stored pair must compare
// and serialize as absolute time, and it must still denote the same instants.
func TestNewScheduleWindowInstantIsUTC(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err, "test requires the IANA database")

	start := time.Date(2026, 12, 14, 10, 0, 0, 0, berlin) // CET, UTC+01:00
	end := time.Date(2026, 12, 14, 11, 30, 0, 0, berlin)

	w, err := NewScheduleWindow("Europe/Berlin", start, end)
	require.NoError(t, err)

	assert.Equal(t, time.UTC, w.Start.Location(), "Start must carry the UTC location")
	assert.Equal(t, time.UTC, w.End.Location(), "End must carry the UTC location")
	assert.Equal(t, "2026-12-14T09:00:00Z", w.Start.Format(time.RFC3339))
	assert.Equal(t, "2026-12-14T10:30:00Z", w.End.Format(time.RFC3339))
	assert.True(t, w.Start.Equal(start), "Start must denote the same instant it was given")
	assert.True(t, w.End.Equal(end), "End must denote the same instant it was given")
	assert.Equal(t, "10:00:00", w.StartClock, "the UTC instant must still report the Berlin wall clock")
}

// TestIsWithinOperatingHoursBranches covers the decision table the existing test
// leaves out: an hours list with no row for the weekday, an empty list, several
// rows for one weekday where only a later row contains the window, and the
// clock strings that cannot be parsed.
//
// The 24:00:00 rows pin the grammar unity fix: parseClockTime delegates to
// ClockTime.parse, which accepts 24:00:00 as end of day, so a window reaching
// 24:00:00 is inside a dealership that closes at 24:00:00 and outside one that
// closes earlier. Before the delegation time.Parse rejected hour 24 and every
// such window was refused whatever the operating hours said.
func TestIsWithinOperatingHoursBranches(t *testing.T) {
	// handBuiltWindow builds a window directly instead of through
	// NewScheduleWindow, because that formatter can only produce "15:04:05"
	// output and never the malformed or 24:00:00 inputs under test here.
	handBuiltWindow := func(startClock, endClock string) ScheduleWindow {
		return ScheduleWindow{
			Weekday:    2, // Tuesday
			StartClock: startClock,
			EndClock:   endClock,
		}
	}

	tests := []struct {
		name  string
		hours []DealershipOperatingHours
		w     ScheduleWindow
		want  bool
	}{
		{
			name:  "no_row_for_the_weekday",
			hours: []DealershipOperatingHours{{Weekday: 3, StartTime: ClockTime{Hour: 0}, EndTime: ClockTime{Hour: 24}}},
			w:     handBuiltWindow("10:00:00", "11:00:00"),
			want:  false,
		},
		{
			name:  "nil_hours",
			hours: nil,
			w:     handBuiltWindow("10:00:00", "11:00:00"),
			want:  false,
		},
		{
			name:  "empty_hours",
			hours: []DealershipOperatingHours{},
			w:     handBuiltWindow("10:00:00", "11:00:00"),
			want:  false,
		},
		{
			// Split opening hours: the first Tuesday row misses, the second hits.
			// The loop must keep scanning instead of returning on the first match
			// on the weekday.
			name: "second_row_on_the_same_weekday_hits",
			hours: []DealershipOperatingHours{
				{Weekday: 2, StartTime: ClockTime{Hour: 8}, EndTime: ClockTime{Hour: 10}},
				{Weekday: 2, StartTime: ClockTime{Hour: 13}, EndTime: ClockTime{Hour: 17}},
			},
			w:    handBuiltWindow("14:00:00", "16:00:00"),
			want: true,
		},
		{
			name: "no_row_contains_a_lunch_break_window",
			hours: []DealershipOperatingHours{
				{Weekday: 2, StartTime: ClockTime{Hour: 8}, EndTime: ClockTime{Hour: 10}},
				{Weekday: 2, StartTime: ClockTime{Hour: 13}, EndTime: ClockTime{Hour: 17}},
			},
			w:    handBuiltWindow("10:00:00", "13:00:00"),
			want: false,
		},
		{
			name: "other_weekday_rows_are_ignored",
			hours: []DealershipOperatingHours{
				{Weekday: 1, StartTime: ClockTime{Hour: 0}, EndTime: ClockTime{Hour: 24}},
				{Weekday: 2, StartTime: ClockTime{Hour: 9}, EndTime: ClockTime{Hour: 17}},
			},
			w:    handBuiltWindow("10:00:00", "11:00:00"),
			want: true,
		},
		{
			// Exact boundaries are inclusive.
			name:  "window_equals_the_operating_hours",
			hours: []DealershipOperatingHours{{Weekday: 2, StartTime: ClockTime{Hour: 8}, EndTime: ClockTime{Hour: 18}}},
			w:     handBuiltWindow("08:00:00", "18:00:00"),
			want:  true,
		},
		{
			name:  "closing_at_midnight_is_24_hours",
			hours: []DealershipOperatingHours{{Weekday: 2, StartTime: ClockTime{Hour: 8}, EndTime: ClockTime{Hour: 24}}},
			w:     handBuiltWindow("20:00:00", "23:30:00"),
			want:  true,
		},
		{
			// 24:00:00 is end of day, so a zero-length window at the very end of
			// the day sits inside a dealership open 00:00 - 24:00.
			name:  "start_clock_24_is_end_of_day",
			hours: []DealershipOperatingHours{{Weekday: 2, StartTime: ClockTime{Hour: 0}, EndTime: ClockTime{Hour: 24}}},
			w:     handBuiltWindow("24:00:00", "24:00:00"),
			want:  true,
		},
		{
			name:  "end_clock_24_is_end_of_day",
			hours: []DealershipOperatingHours{{Weekday: 2, StartTime: ClockTime{Hour: 0}, EndTime: ClockTime{Hour: 24}}},
			w:     handBuiltWindow("09:00:00", "24:00:00"),
			want:  true,
		},
		{
			// The same clock against an 18:00 closing is 86400 seconds, past 64800.
			name:  "end_clock_24_is_past_an_evening_closing",
			hours: []DealershipOperatingHours{{Weekday: 2, StartTime: ClockTime{Hour: 0}, EndTime: ClockTime{Hour: 18}}},
			w:     handBuiltWindow("09:00:00", "24:00:00"),
			want:  false,
		},
		{
			// Second precision: both clocks round to the same whole minute as the
			// 08:00 - 18:00 hours, yet the window runs thirty seconds past
			// closing, so it is outside.
			name:  "thirty_seconds_past_closing",
			hours: []DealershipOperatingHours{{Weekday: 2, StartTime: ClockTime{Hour: 8}, EndTime: ClockTime{Hour: 18}}},
			w:     handBuiltWindow("08:00:00", "18:00:30"),
			want:  false,
		},
		{
			name:  "thirty_seconds_before_opening",
			hours: []DealershipOperatingHours{{Weekday: 2, StartTime: ClockTime{Hour: 8}, EndTime: ClockTime{Hour: 18}}},
			w:     handBuiltWindow("07:59:30", "12:00:00"),
			want:  false,
		},
		{
			name:  "second_boundaries_are_inclusive",
			hours: []DealershipOperatingHours{{Weekday: 2, StartTime: ClockTime{Hour: 8}, EndTime: ClockTime{Hour: 18}}},
			w:     handBuiltWindow("08:00:00", "18:00:00"),
			want:  true,
		},
		{
			name:  "word_is_not_a_clock",
			hours: []DealershipOperatingHours{{Weekday: 2, StartTime: ClockTime{Hour: 0}, EndTime: ClockTime{Hour: 24}}},
			w:     handBuiltWindow("morning", "evening"),
			want:  false,
		},
		{
			name:  "one_digit_second_is_not_a_clock",
			hours: []DealershipOperatingHours{{Weekday: 2, StartTime: ClockTime{Hour: 0}, EndTime: ClockTime{Hour: 24}}},
			w:     handBuiltWindow("08:30:0", "10:00:00"),
			want:  false,
		},
		{
			name:  "empty_clocks",
			hours: []DealershipOperatingHours{{Weekday: 2, StartTime: ClockTime{Hour: 0}, EndTime: ClockTime{Hour: 24}}},
			w:     handBuiltWindow("", ""),
			want:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsWithinOperatingHours(tt.hours, tt.w),
				"IsWithinOperatingHours(%d rows, %s -> %s)", len(tt.hours), tt.w.StartClock, tt.w.EndClock)
		})
	}
}

// TestIsWithinOperatingHoursRejectsNonCanonicalClocks pins the grammar the
// comparison now uses: parseClockTime delegates to ClockTime.parse, so a
// ScheduleWindow clock string is valid here exactly when the same text scanned
// into a ClockTime column is valid. The two shapes time.Parse used to swallow,
// a single-digit hour and a clock with no seconds field, are refused. The one
// deliberate difference is a fraction: a TIME(6) value truncates into a
// ClockTime, while a window clock is refused because NewScheduleWindow only
// ever renders whole seconds.
func TestIsWithinOperatingHoursRejectsNonCanonicalClocks(t *testing.T) {
	hours := []DealershipOperatingHours{
		{Weekday: 2, StartTime: ClockTime{Hour: 8}, EndTime: ClockTime{Hour: 18}},
	}

	tests := []struct {
		name       string
		startClock string
		endClock   string
		want       bool
	}{
		{name: "single_digit_hour", startClock: "9:00:00", endClock: "10:00:00", want: false},
		{name: "no_seconds_field", startClock: "09:00", endClock: "10:00", want: false},
		{name: "negative_field", startClock: "-1:00:00", endClock: "10:00:00", want: false},
		{name: "out_of_range_field", startClock: "08:60:00", endClock: "10:00:00", want: false},
		{name: "hh_mm_out_of_range", startClock: "10:60", endClock: "11:00:00", want: false},
		{
			// A fraction is the documented exception to the shared grammar: a
			// TIME(6) value truncates into a ClockTime column, but a window clock
			// must be whole seconds, so the row is refused instead of read.
			name: "fraction_is_refused", startClock: "10:00:00.5", endClock: "11:00:00", want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := ScheduleWindow{Weekday: 2, StartClock: tt.startClock, EndClock: tt.endClock}
			assert.Equal(t, tt.want, IsWithinOperatingHours(hours, w),
				"IsWithinOperatingHours(%s -> %s)", tt.startClock, tt.endClock)
		})
	}
}

// TestIsWithinOperatingHoursUsesSecondPrecision pins the comparison's unit. The
// old implementation went through Minutes, which rounds a clock down to a whole
// minute, so 08:00:45 -> 18:00:45 and 08:00:00 -> 18:00:00 were indistinguish-
// able against 08:00 -> 18:00 hours. ClockTime.Seconds keeps the field, and only
// the window that stops on the closing second is inside.
func TestIsWithinOperatingHoursUsesSecondPrecision(t *testing.T) {
	hours := []DealershipOperatingHours{
		{Weekday: 2, StartTime: ClockTime{Hour: 8}, EndTime: ClockTime{Hour: 18}},
	}

	late := ClockTime{Hour: 18, Second: 45}
	assert.Equal(t, 1080, late.Minutes(), "Minutes rounds 18:00:45 down to the closing minute")
	assert.Equal(t, 64845, late.Seconds(), "Seconds is the value the comparison uses")

	t.Run("on_the_closing_second", func(t *testing.T) {
		w := ScheduleWindow{Weekday: 2, StartClock: "08:00:00", EndClock: "18:00:00"}
		assert.True(t, IsWithinOperatingHours(hours, w), "08:00:00 -> 18:00:00 is inside 08:00 -> 18:00")
	})

	t.Run("past_the_closing_second", func(t *testing.T) {
		w := ScheduleWindow{Weekday: 2, StartClock: "08:00:45", EndClock: "18:00:45"}
		assert.False(t, IsWithinOperatingHours(hours, w), "the extra 45 seconds must put the window outside")
	})

	t.Run("past_the_opening_second", func(t *testing.T) {
		w := ScheduleWindow{Weekday: 2, StartClock: "07:59:59", EndClock: "12:00:00"}
		assert.False(t, IsWithinOperatingHours(hours, w), "one second before opening is outside")
	})

	t.Run("thirty_seconds_on_both_ends", func(t *testing.T) {
		// The two clocks round to 480 and 1080 minutes, exactly the operating
		// hours, so a minute-based comparison cannot tell this window apart from
		// the one on the closing second above.
		w := ScheduleWindow{Weekday: 2, StartClock: "08:00:30", EndClock: "18:00:30"}
		assert.False(t, IsWithinOperatingHours(hours, w),
			"08:00:30 -> 18:00:30 runs thirty seconds past closing, so it is outside")
	})

	t.Run("thirty_seconds_past_opening_ends_on_closing", func(t *testing.T) {
		w := ScheduleWindow{Weekday: 2, StartClock: "08:00:30", EndClock: "18:00:00"}
		assert.True(t, IsWithinOperatingHours(hours, w),
			"08:00:30 -> 18:00:00 stays inside 08:00 -> 18:00")
	})
}

// TestParseClockTime covers the unexported helper both branches above use,
// through the one grammar the package now has: it calls ClockTime.parse, so the
// accepted shape is exactly what a TIME column value scans as. The "15:04"
// fallback that time.Parse allowed is gone, 24:00:00 is the accepted end of day,
// and every rejection reports the scheduler message rather than a stdlib one.
func TestParseClockTime(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    ClockTime
		wantErr string
	}{
		{name: "canonical", in: "10:00:00", want: ClockTime{Hour: 10}},
		{name: "with_seconds", in: "08:30:15", want: ClockTime{Hour: 8, Minute: 30, Second: 15}},
		{name: "midnight", in: "00:00:00", want: ClockTime{}},
		{name: "last_second", in: "23:59:59", want: ClockTime{Hour: 23, Minute: 59, Second: 59}},
		{
			// End of day is legal here, which is what lets a window running to
			// 24:00:00 compare against a dealership that closes at midnight.
			name: "end_of_day", in: "24:00:00", want: ClockTime{Hour: 24},
		},
		{
			// The documented exception to the shared grammar: a TIME(6) fraction
			// truncates on the way into a ClockTime column, but a ScheduleWindow
			// clock is always whole seconds, so the fraction is refused here.
			name: "fraction_refused", in: "10:00:00.5", wantErr: `scheduler: cannot parse "10:00:00.5" as HH:MM:SS`,
		},
		{
			// The fallback is deliberately gone: a clock with no seconds field is
			// malformed, so a hand-built ScheduleWindow cannot smuggle HH:MM in.
			name: "no_seconds_field", in: "10:00", wantErr: `scheduler: cannot parse "10:00" as HH:MM:SS`,
		},
		{name: "hh_mm_zero", in: "00:00", wantErr: `scheduler: cannot parse "00:00" as HH:MM:SS`},
		{name: "single_digit_hour", in: "9:00:00", wantErr: `scheduler: cannot parse "9:00:00" as HH:MM:SS`},
		{name: "single_digit_minute", in: "10:0:00", wantErr: `scheduler: cannot parse "10:0:00" as HH:MM:SS`},
		{name: "end_of_day_with_minute", in: "24:01:00", wantErr: `scheduler: clock "24:01:00" out of range`},
		{name: "end_of_day_with_second", in: "24:00:01", wantErr: `scheduler: clock "24:00:01" out of range`},
		{name: "hour_out_of_range", in: "25:00:00", wantErr: `scheduler: clock "25:00:00" out of range`},
		{name: "minute_out_of_range", in: "10:60:00", wantErr: `scheduler: clock "10:60:00" out of range`},
		{name: "second_out_of_range", in: "10:00:60", wantErr: `scheduler: clock "10:00:60" out of range`},
		{name: "negative_hour", in: "-1:00:00", wantErr: `scheduler: clock "-1:00:00" out of range`},
		{name: "empty", in: "", wantErr: `scheduler: cannot parse "" as HH:MM:SS`},
		{name: "no_separators", in: "1000", wantErr: `scheduler: cannot parse "1000" as HH:MM:SS`},
		{name: "extra_field", in: "10:00:00:00", wantErr: `scheduler: cannot parse "10:00:00:00" as HH:MM:SS`},
		{name: "words", in: "morning", wantErr: `scheduler: cannot parse "morning" as HH:MM:SS`},
		{name: "date_and_time", in: "2026-12-14 10:00:00", wantErr: `scheduler: cannot parse "2026-12-14 10:00:00" as HH:MM:SS`},
		{name: "zone_offset", in: "10:00:00+09:00", wantErr: `scheduler: cannot parse "10:00:00+09:00" as HH:MM:SS`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseClockTime(tt.in)
			if tt.wantErr != "" {
				require.Error(t, err, "parseClockTime(%q)", tt.in)
				assert.EqualError(t, err, tt.wantErr, "parseClockTime(%q)", tt.in)
				assert.Equal(t, ClockTime{}, got, "parseClockTime(%q) must return the zero value with an error", tt.in)
				return
			}

			require.NoError(t, err, "parseClockTime(%q)", tt.in)
			assert.Equal(t, tt.want, got, "parseClockTime(%q)", tt.in)
		})
	}

	// The delegation is the contract, so it is asserted for every input above
	// instead of by example: parseClockTime and a ClockTime decoded from the same
	// text must agree on the decision, the value and the message. The fraction
	// rows are the one documented difference, and they are pinned as such.
	t.Run("one_grammar_for_both_directions", func(t *testing.T) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var decoded ClockTime
				scanErr := decoded.parse(tt.in)
				parsed, parseErr := parseClockTime(tt.in)

				if strings.Contains(tt.in, ".") {
					require.NoError(t, scanErr, "ClockTime.parse(%q) must still truncate a TIME(6) fraction", tt.in)
					require.Error(t, parseErr, "parseClockTime(%q) must refuse the same fraction", tt.in)
					assert.Contains(t, parseErr.Error(), "cannot parse", "parseClockTime(%q)", tt.in)
					return
				}

				require.Equal(t, scanErr == nil, parseErr == nil,
					"parseClockTime(%q) must accept exactly what ClockTime.parse accepts", tt.in)
				if parseErr != nil {
					assert.EqualError(t, parseErr, scanErr.Error(), "parseClockTime(%q) must report the same error", tt.in)
					return
				}

				assert.Equal(t, decoded, parsed, "parseClockTime(%q) must return the same value", tt.in)
			})
		}
	})
}
