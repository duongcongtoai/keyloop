package model

import (
	"database/sql"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestClockTimeScanValid covers the sql.Scanner paths that must succeed: the
// text pgx hands over, the []byte form some drivers use, NULL, and the
// time.Time form other drivers and test doubles produce. Every row asserts the
// whole struct, so a sign or field-order mistake cannot hide behind a partial
// comparison.
func TestClockTimeScanValid(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	require.NoError(t, err, "test requires the IANA database")

	tests := []struct {
		name string
		src  any
		want ClockTime
	}{
		{name: "midnight", src: "00:00:00", want: ClockTime{}},
		{name: "typical", src: "08:30:15", want: ClockTime{Hour: 8, Minute: 30, Second: 15}},
		{name: "last_second_of_day", src: "23:59:59", want: ClockTime{Hour: 23, Minute: 59, Second: 59}},
		{name: "end_of_day_24", src: "24:00:00", want: ClockTime{Hour: 24}},
		{name: "fraction_dropped", src: "08:30:00.123456", want: ClockTime{Hour: 8, Minute: 30, Second: 0}},
		{name: "fraction_on_midnight", src: "00:00:00.000001", want: ClockTime{}},
		{name: "fraction_on_end_of_day", src: "24:00:00.500000", want: ClockTime{Hour: 24}},
		{name: "bytes", src: []byte("09:15:00"), want: ClockTime{Hour: 9, Minute: 15}},
		{name: "nil_is_zero", src: nil, want: ClockTime{}},
		{name: "zero_time", src: time.Time{}, want: ClockTime{}},
		{name: "time_keeps_wall_clock", src: time.Date(2026, 12, 14, 9, 30, 15, 0, tokyo), want: ClockTime{Hour: 9, Minute: 30, Second: 15}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A sentinel proves Scan writes the receiver rather than a copy,
			// and that a successful call always owns every field.
			got := ClockTime{Hour: 7, Minute: 7, Second: 7}
			require.NoError(t, got.Scan(tt.src), "Scan(%#v)", tt.src)
			assert.Equal(t, tt.want, got, "Scan(%#v)", tt.src)
		})
	}
}

// TestClockTimeScanWallClockNotConverted pins the comment on the time.Time
// branch of Scan: the driver hands over an absolute instant, ClockTime keeps
// the local wall clock, and drops the date and the zone. The same instant
// read back in UTC is three hours earlier, so a conversion instead of a
// truncation produces a visible and different value.
func TestClockTimeScanWallClockNotConverted(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	require.NoError(t, err, "test requires the IANA database")

	instant := time.Date(2026, 12, 14, 9, 30, 15, 0, tokyo)
	require.Equal(t, "2026-12-14T00:30:15Z", instant.UTC().Format(time.RFC3339), "the two readings must differ")

	var fromTokyo, fromUTC ClockTime
	require.NoError(t, fromTokyo.Scan(instant))
	require.NoError(t, fromUTC.Scan(instant.UTC()))

	assert.Equal(t, ClockTime{Hour: 9, Minute: 30, Second: 15}, fromTokyo, "Scan must keep the Asia/Tokyo wall clock")
	assert.Equal(t, ClockTime{Hour: 0, Minute: 30, Second: 15}, fromUTC, "the same instant in UTC is a different wall clock")
	assert.NotEqual(t, fromTokyo, fromUTC, "Scan must not normalise an instant to UTC")
}

// TestClockTimeScanInvalid covers the inputs Scan must reject, and pins which
// message each one produces. Out-of-range values report the range, malformed
// text reports the shape, and a source of an unexpected type reports the type,
// so a caller can tell the three failures apart. Each row also asserts the
// receiver keeps its previous value: a rejected Scan must not half-write a
// ClockTime.
func TestClockTimeScanInvalid(t *testing.T) {
	tests := []struct {
		name    string
		src     any
		wantErr string
	}{
		{name: "24_with_seconds", src: "24:00:01", wantErr: `scheduler: clock "24:00:01" out of range`},
		{name: "24_with_minutes", src: "24:01:00", wantErr: `scheduler: clock "24:01:00" out of range`},
		{name: "hour_25", src: "25:00:00", wantErr: `scheduler: clock "25:00:00" out of range`},
		{name: "minute_60", src: "10:60:00", wantErr: `scheduler: clock "10:60:00" out of range`},
		{name: "second_60", src: "10:00:60", wantErr: `scheduler: clock "10:00:60" out of range`},
		{name: "three_digit_hour", src: "100:00:00", wantErr: `scheduler: cannot parse "100:00:00" as HH:MM:SS`},
		{name: "single_digit_hour", src: "8:30:00", wantErr: `scheduler: cannot parse "8:30:00" as HH:MM:SS`},
		{name: "no_seconds", src: "08:30", wantErr: `scheduler: cannot parse "08:30" as HH:MM:SS`},
		{name: "empty", src: "", wantErr: `scheduler: cannot parse "" as HH:MM:SS`},
		{name: "one_digit_second", src: "08:30:0", wantErr: `scheduler: cannot parse "08:30:0" as HH:MM:SS`},
		{name: "missing_colon", src: "08:3000", wantErr: `scheduler: cannot parse "08:3000" as HH:MM:SS`},
		{name: "extra_field", src: "08:30:00:00", wantErr: `scheduler: cannot parse "08:30:00:00" as HH:MM:SS`},
		{name: "date_and_time", src: "2026-12-14 08:30:00", wantErr: `scheduler: cannot parse "2026-12-14 08:30:00" as HH:MM:SS`},
		{name: "offset", src: "08:30:00+09", wantErr: `scheduler: cannot parse "08:30:00+09" as HH:MM:SS`},
		{name: "bytes_out_of_range", src: []byte("10:60:00"), wantErr: `scheduler: clock "10:60:00" out of range`},
		{name: "bytes_empty", src: []byte(""), wantErr: `scheduler: cannot parse "" as HH:MM:SS`},
		{name: "int", src: 5, wantErr: "scheduler: cannot scan int into ClockTime"},
		{name: "string_like_int64", src: int64(510), wantErr: "scheduler: cannot scan int64 into ClockTime"},
		{name: "struct", src: struct{}{}, wantErr: "scheduler: cannot scan struct {} into ClockTime"},
		{name: "pointer", src: (*time.Time)(nil), wantErr: "scheduler: cannot scan *time.Time into ClockTime"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClockTime{Hour: 7, Minute: 7, Second: 7}
			err := got.Scan(tt.src)

			require.Error(t, err, "Scan(%#v)", tt.src)
			assert.EqualError(t, err, tt.wantErr, "Scan(%#v)", tt.src)
			assert.Equal(t, ClockTime{Hour: 7, Minute: 7, Second: 7}, got, "a failed Scan must leave the receiver untouched")
		})
	}
}

// TestClockTimeScanNegativeHour covers the negative fields Scan must reject. A
// leading '-' fits the two characters each field reserves, so strconv.Atoi hands
// back -1 and only an explicit lower-bound check keeps it out of the struct;
// without it, Scan stores a ClockTime that Value refuses to write back, which
// makes the pair non round-trippable. Each row also asserts the receiver keeps
// its previous value.
func TestClockTimeScanNegativeHour(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr string
	}{
		{name: "negative_hour", in: "-1:00:00", wantErr: `scheduler: clock "-1:00:00" out of range`},
		{name: "negative_hour_keeps_the_other_fields", in: "-8:30:00", wantErr: `scheduler: clock "-8:30:00" out of range`},
		{name: "negative_minute", in: "08:-1:00", wantErr: `scheduler: clock "08:-1:00" out of range`},
		{name: "negative_second", in: "08:30:-1", wantErr: `scheduler: clock "08:30:-1" out of range`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClockTime{Hour: 7, Minute: 7, Second: 7}
			err := got.Scan(tt.in)

			require.Error(t, err, `Scan(%q) must reject a negative field`, tt.in)
			assert.EqualError(t, err, tt.wantErr, "Scan(%q)", tt.in)
			assert.Equal(t, ClockTime{Hour: 7, Minute: 7, Second: 7}, got, "a failed Scan must leave the receiver untouched")
		})
	}
}

// TestClockTimeParse covers the unexported parser directly, including the two
// error branches the range checks cannot reach: a field that is not a number
// at all, and a fraction that is not validated because the scan for '.'
// truncates the input before any digit check runs. Both bounds of every field
// are pinned: Value rejects a negative field, so parse has to reject it too or
// the pair is not round-trippable.
func TestClockTimeParse(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    ClockTime
		wantErr string
	}{
		{name: "midnight", in: "00:00:00", want: ClockTime{}},
		{name: "typical", in: "08:30:15", want: ClockTime{Hour: 8, Minute: 30, Second: 15}},
		{name: "end_of_day", in: "24:00:00", want: ClockTime{Hour: 24}},
		{name: "fraction_dropped", in: "08:30:00.123456", want: ClockTime{Hour: 8, Minute: 30}},
		{
			// The fraction is only cut off, never validated: everything after
			// the first '.' is ignored, which is how a TIME(6) value stays
			// readable but also means garbage there is silently accepted.
			name: "garbage_fraction_dropped", in: "08:30:00.xx", want: ClockTime{Hour: 8, Minute: 30},
		},
		{name: "first_dot_wins", in: "08:30:00.1.2", want: ClockTime{Hour: 8, Minute: 30}},
		{
			// A leading '+' survives the Atoi call, so "+8" reads as hour 8. A
			// '-' does not reach the struct: the range check rejects it, which is
			// what keeps a scanned value writable by Value.
			name: "signed_hour", in: "+8:30:00", want: ClockTime{Hour: 8, Minute: 30},
		},
		{name: "negative_hour", in: "-1:00:00", wantErr: `scheduler: clock "-1:00:00" out of range`},
		{name: "negative_minute", in: "08:-1:00", wantErr: `scheduler: clock "08:-1:00" out of range`},
		{name: "negative_second", in: "08:30:-1", wantErr: `scheduler: clock "08:30:-1" out of range`},
		{
			// Two negative fields do not fit the two characters each reserves, so
			// this one fails the shape check before the range check ever sees a
			// number. The negative rows above are the ones the range check exists
			// for.
			name: "negative_and_too_wide", in: "08:-30:-15", wantErr: `scheduler: cannot parse "08:-30:-15" as HH:MM:SS`,
		},
		{name: "out_of_range_hour", in: "25:00:00", wantErr: `scheduler: clock "25:00:00" out of range`},
		{name: "out_of_range_minute", in: "08:60:00", wantErr: `scheduler: clock "08:60:00" out of range`},
		{name: "out_of_range_second", in: "08:30:60", wantErr: `scheduler: clock "08:30:60" out of range`},
		{name: "24_with_minute", in: "24:01:00", wantErr: `scheduler: clock "24:01:00" out of range`},
		{name: "too_short", in: "8:30", wantErr: `scheduler: cannot parse "8:30" as HH:MM:SS`},
		{name: "too_long", in: "08:30:000", wantErr: `scheduler: cannot parse "08:30:000" as HH:MM:SS`},
		{name: "wrong_separators", in: "08-30-00", wantErr: `scheduler: cannot parse "08-30-00" as HH:MM:SS`},
		{name: "colon_only", in: "::", wantErr: `scheduler: cannot parse "::" as HH:MM:SS`},
		{name: "dot_before_time", in: "0.8:30:00", wantErr: `scheduler: cannot parse "0.8:30:00" as HH:MM:SS`},
		{name: "space_padded", in: " 8:30:00", wantErr: `scheduler: cannot parse " 8:30:00" as HH:MM:SS: strconv.Atoi: parsing " 8": invalid syntax`},
		{name: "hour_not_a_number", in: "ab:30:00", wantErr: `scheduler: cannot parse "ab:30:00" as HH:MM:SS: strconv.Atoi: parsing "ab": invalid syntax`},
		{name: "minute_not_a_number", in: "08:cd:00", wantErr: `scheduler: cannot parse "08:cd:00" as HH:MM:SS: strconv.Atoi: parsing "cd": invalid syntax`},
		{name: "second_not_a_number", in: "08:30:ef", wantErr: `scheduler: cannot parse "08:30:ef" as HH:MM:SS: strconv.Atoi: parsing "ef": invalid syntax`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got ClockTime
			err := got.parse(tt.in)
			if tt.wantErr != "" {
				require.Error(t, err, "parse(%q)", tt.in)
				assert.EqualError(t, err, tt.wantErr, "parse(%q)", tt.in)
				assert.Equal(t, ClockTime{}, got, "parse(%q) must not write a partial value", tt.in)
				return
			}

			require.NoError(t, err, "parse(%q)", tt.in)
			assert.Equal(t, tt.want, got, "parse(%q)", tt.in)
		})
	}
}

// TestClockTimeValue covers driver.Valuer: the clock is written as a bare
// HH:MM:SS string with no date and no zone, 24:00:00 is legal, and every
// out-of-range field is rejected rather than silently normalised.
func TestClockTimeValue(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		tests := []struct {
			name string
			ct   ClockTime
			want string
		}{
			{name: "midnight", ct: ClockTime{}, want: "00:00:00"},
			{name: "typical", ct: ClockTime{Hour: 8, Minute: 30, Second: 15}, want: "08:30:15"},
			{name: "single_digits_padded", ct: ClockTime{Hour: 8, Minute: 5, Second: 9}, want: "08:05:09"},
			{name: "last_second", ct: ClockTime{Hour: 23, Minute: 59, Second: 59}, want: "23:59:59"},
			{name: "end_of_day", ct: ClockTime{Hour: 24}, want: "24:00:00"},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				v, err := tt.ct.Value()
				require.NoError(t, err, "Value() on %s", tt.ct)
				s, ok := v.(string)
				require.True(t, ok, "Value() must return a string, got %T", v)
				assert.Equal(t, tt.want, s, "Value() on %s", tt.ct)
			})
		}
	})

	t.Run("invalid", func(t *testing.T) {
		tests := []struct {
			name    string
			ct      ClockTime
			wantErr string
		}{
			{name: "hour_24_with_second", ct: ClockTime{Hour: 24, Second: 1}, wantErr: "scheduler: invalid ClockTime 24:00:01"},
			{name: "hour_24_with_minute", ct: ClockTime{Hour: 24, Minute: 1}, wantErr: "scheduler: invalid ClockTime 24:01:00"},
			{name: "hour_25", ct: ClockTime{Hour: 25}, wantErr: "scheduler: invalid ClockTime 25:00:00"},
			{name: "negative_hour", ct: ClockTime{Hour: -1}, wantErr: "scheduler: invalid ClockTime -1:00:00"},
			{name: "minute_60", ct: ClockTime{Minute: 60}, wantErr: "scheduler: invalid ClockTime 00:60:00"},
			{name: "second_60", ct: ClockTime{Second: 60}, wantErr: "scheduler: invalid ClockTime 00:00:60"},
			{name: "negative_minute", ct: ClockTime{Minute: -1}, wantErr: "scheduler: invalid ClockTime 00:-1:00"},
			{name: "negative_second", ct: ClockTime{Second: -1}, wantErr: "scheduler: invalid ClockTime 00:00:-1"},
			{name: "hour_24_rolls_the_minute", ct: ClockTime{Hour: 24, Minute: 60}, wantErr: "scheduler: invalid ClockTime 24:60:00"},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				v, err := tt.ct.Value()
				require.Error(t, err, "Value() on %s", tt.ct)
				assert.EqualError(t, err, tt.wantErr, "Value() on %s", tt.ct)
				assert.Nil(t, v, "Value() on %s must return no driver value", tt.ct)
			})
		}
	})
}

// TestClockTimeMinutes covers the minutes-since-midnight helper. Seconds are
// deliberately not counted, so a caller that needs to see the Second field must
// use Seconds instead; that is what IsWithinOperatingHours does.
func TestClockTimeMinutes(t *testing.T) {
	tests := []struct {
		ct   ClockTime
		want int
	}{
		{ct: ClockTime{}, want: 0},
		{ct: ClockTime{Hour: 0, Minute: 0, Second: 59}, want: 0},
		{ct: ClockTime{Minute: 1}, want: 1},
		{ct: ClockTime{Hour: 1}, want: 60},
		{ct: ClockTime{Hour: 8, Minute: 30, Second: 15}, want: 510},
		{ct: ClockTime{Hour: 12, Second: 30}, want: 720},
		{ct: ClockTime{Hour: 23, Minute: 59, Second: 59}, want: 1439},
		{ct: ClockTime{Hour: 24}, want: 1440},
	}

	for _, tt := range tests {
		t.Run(tt.ct.String(), func(t *testing.T) {
			assert.Equal(t, tt.want, tt.ct.Minutes(), "%s.Minutes()", tt.ct)
		})
	}
}

// TestClockTimeSeconds covers the seconds-since-midnight helper the operating
// hours comparison relies on. Unlike Minutes it keeps the Second field, so the
// row that matters most is a clock that sits part of a minute past a whole
// minute: 08:00:30 must read 28830 rather than the 480 Minutes reports.
func TestClockTimeSeconds(t *testing.T) {
	tests := []struct {
		ct   ClockTime
		want int
	}{
		{ct: ClockTime{}, want: 0},
		{ct: ClockTime{Second: 1}, want: 1},
		{ct: ClockTime{Minute: 1}, want: 60},
		{ct: ClockTime{Hour: 1}, want: 3600},
		{ct: ClockTime{Hour: 8, Minute: 0, Second: 30}, want: 28830},
		{ct: ClockTime{Hour: 8, Minute: 30, Second: 15}, want: 30615},
		{ct: ClockTime{Hour: 12, Second: 30}, want: 43230},
		{ct: ClockTime{Hour: 23, Minute: 59, Second: 59}, want: 86399},
		{ct: ClockTime{Hour: 24}, want: 86400},
	}

	for _, tt := range tests {
		t.Run(tt.ct.String(), func(t *testing.T) {
			assert.Equal(t, tt.want, tt.ct.Seconds(), "%s.Seconds()", tt.ct)
		})
	}
}

// TestClockTimeString covers the HH:MM:SS rendering, including the zero
// padding a PostgreSQL TIME column expects, and pins that String is the exact
// inverse of parse for every canonical clock.
func TestClockTimeString(t *testing.T) {
	tests := []struct {
		name string
		ct   ClockTime
		want string
	}{
		{name: "zero_is_not_empty", ct: ClockTime{}, want: "00:00:00"},
		{name: "pads_every_field", ct: ClockTime{Hour: 1, Minute: 2, Second: 3}, want: "01:02:03"},
		{name: "typical", ct: ClockTime{Hour: 8, Minute: 30, Second: 15}, want: "08:30:15"},
		{name: "end_of_day", ct: ClockTime{Hour: 24}, want: "24:00:00"},
		{name: "last_second", ct: ClockTime{Hour: 23, Minute: 59, Second: 59}, want: "23:59:59"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.ct.String()
			assert.Equal(t, tt.want, got, "%#v.String()", tt.ct)
			assert.Len(t, got, 8, "%q must be exactly HH:MM:SS so a TIME column accepts it", got)

			var back ClockTime
			require.NoError(t, back.parse(got), "parse(%q) must accept the rendering of %#v", got, tt.ct)
			assert.Equal(t, tt.ct, back, "parse(String()) must be the identity")
		})
	}
}

// TestClockTimeRoundTrip is the hexagonal check: a ClockTime written with Value
// and read back with Scan must be bit-for-bit the value that went in, and the
// text a driver stores must be stable across a second pass. This is what
// catches sign and precision drift between the two directions, which the
// separate Scan and Value tables cannot see on their own.
func TestClockTimeRoundTrip(t *testing.T) {
	t.Run("value_to_string_to_value", func(t *testing.T) {
		values := []ClockTime{
			{},
			{Hour: 8, Minute: 30, Second: 15},
			{Hour: 23, Minute: 59, Second: 59},
			{Hour: 24},
			{Hour: 1, Minute: 2, Second: 3},
			{Minute: 45},
			{Second: 45},
		}

		for _, want := range values {
			t.Run(want.String(), func(t *testing.T) {
				v, err := want.Value()
				require.NoError(t, err, "Value() on %s", want)

				var got ClockTime
				require.NoError(t, got.Scan(v), "Scan(%v) must accept Value() output", v)
				assert.Equal(t, want, got, "Scan(Value(x)) must equal x")

				// A driver may hand the same text back as []byte, and a second
				// pass must not drift.
				var again ClockTime
				require.NoError(t, again.Scan([]byte(want.String())))
				assert.Equal(t, got, again, "the text and byte forms must decode identically")

				v2, err := again.Value()
				require.NoError(t, err)
				assert.Equal(t, v, v2, "a value that survived a round trip must render the same text")
			})
		}
	})

	t.Run("string_to_value_to_string", func(t *testing.T) {
		// Each pair is the stored text and the canonical text ClockTime writes
		// back. Only the fraction-carrying rows change, which is the documented
		// TIME(6) truncation, not a bug.
		tests := []struct {
			name string
			in   string
			want string
		}{
			{name: "midnight", in: "00:00:00", want: "00:00:00"},
			{name: "typical", in: "08:30:15", want: "08:30:15"},
			{name: "end_of_day", in: "24:00:00", want: "24:00:00"},
			{name: "truncates_fraction", in: "08:30:15.123456", want: "08:30:15"},
			{name: "truncates_zero_fraction", in: "08:30:15.000000", want: "08:30:15"},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var ct ClockTime
				require.NoError(t, ct.Scan(tt.in), "Scan(%q)", tt.in)

				v, err := ct.Value()
				require.NoError(t, err, "Value() after Scan(%q)", tt.in)
				assert.Equal(t, tt.want, v, "Value() after Scan(%q)", tt.in)

				// The canonical text is a fixed point: scanning it again yields
				// the same text, so repeated reads cannot drift.
				var second ClockTime
				require.NoError(t, second.Scan(v))
				v2, err := second.Value()
				require.NoError(t, err)
				assert.Equal(t, v, v2, "Scan then Value must be stable for %q", tt.in)
				assert.Equal(t, ct, second, "the decoded value must be stable for %q", tt.in)
			})
		}
	})
}

// TestClockTimeDatabaseInterfaces exercises ClockTime through the
// database/sql interfaces rather than the concrete methods, so a signature
// change that breaks driver.Valuer or sql.Scanner fails here even though
// clock.go also asserts them at compile time.
func TestClockTimeDatabaseInterfaces(t *testing.T) {
	t.Run("valuer", func(t *testing.T) {
		var valuer driver.Valuer = ClockTime{Hour: 8, Minute: 30, Second: 15}

		v, err := valuer.Value()
		require.NoError(t, err)
		assert.Equal(t, "08:30:15", v, "the driver value must be a plain clock string")
	})

	t.Run("scanner", func(t *testing.T) {
		var scanner sql.Scanner = &ClockTime{}

		require.NoError(t, scanner.Scan("24:00:00"))
	})

	t.Run("nil_scans_to_the_zero_value", func(t *testing.T) {
		// The zero value means 00:00:00, not NULL: a nullable column must use a
		// *ClockTime that stays nil, and a driver that does hand over a NULL
		// must land on midnight rather than an error.
		ct := &ClockTime{Hour: 23, Minute: 59, Second: 59}
		require.NoError(t, ct.Scan(nil))
		assert.Equal(t, ClockTime{}, *ct, "NULL must reset the receiver to midnight")
		assert.Equal(t, 0, ct.Minutes())
		assert.Equal(t, "00:00:00", ct.String())
	})
}
