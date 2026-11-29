package model

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strconv"
	"time"
)

// ClockTime is a timezone-free time of day matching a PostgreSQL TIME column.
// The zero value is 00:00:00, not NULL; use *ClockTime for nullable columns.
// Sub-second precision from TIME(6) values is truncated to whole seconds.
type ClockTime struct {
	// Hour is the hour of day, 0-24 (24 only with zero minutes and seconds).
	Hour int
	// Minute is the minute of the hour, 0-59.
	Minute int
	// Second is the second of the minute, 0-59.
	Second int
}

var (
	// _ asserts that ClockTime can be scanned from a database value.
	_ sql.Scanner = (*ClockTime)(nil)
	// _ asserts that ClockTime can be written as a database value.
	_ driver.Valuer = ClockTime{}
)

// Scan implements sql.Scanner. pgx hands TIME to database/sql as text.
func (ct *ClockTime) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*ct = ClockTime{}
		return nil
	case string:
		return ct.parse(v)
	case []byte:
		return ct.parse(string(v))
	case time.Time:
		// Other drivers and test doubles: keep the wall clock, drop date and zone.
		*ct = ClockTime{Hour: v.Hour(), Minute: v.Minute(), Second: v.Second()}
		return nil
	default:
		return fmt.Errorf("scheduler: cannot scan %T into ClockTime", src)
	}
}

// Value implements driver.Valuer, returning a bare clock string with no date or zone.
func (ct ClockTime) Value() (driver.Value, error) {
	if ct.Hour < 0 || ct.Hour > 24 || ct.Minute < 0 || ct.Minute > 59 || ct.Second < 0 || ct.Second > 59 {
		return nil, fmt.Errorf("scheduler: invalid ClockTime %s", ct)
	}
	if ct.Hour == 24 && (ct.Minutes() > 1440 || ct.Minute > 0 || ct.Second > 0) {
		return nil, fmt.Errorf("scheduler: invalid ClockTime %s", ct)
	}
	return ct.String(), nil
}

// String returns the clock as "HH:MM:SS".
func (ct ClockTime) String() string {
	return fmt.Sprintf("%02d:%02d:%02d", ct.Hour, ct.Minute, ct.Second)
}

// Minutes returns the total number of minutes since midnight.
func (ct ClockTime) Minutes() int {
	return ct.Hour*60 + ct.Minute
}

// Seconds returns the total number of seconds since midnight. Unlike Minutes it
// keeps the Second field, so comparisons that must not round a clock down to a
// whole minute use this one.
func (ct ClockTime) Seconds() int {
	return ct.Hour*3600 + ct.Minute*60 + ct.Second
}

// parse parses an "HH:MM:SS" or "HH:MM:SS.ffffff" clock string. A leading '-'
// fits the two characters a field reserves, so the range check has to reject
// negatives: otherwise Scan stores a ClockTime that Value refuses to write.
func (ct *ClockTime) parse(s string) error {
	base := s
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			base = s[:i]
			break
		}
	}

	if len(base) != 8 || base[2] != ':' || base[5] != ':' {
		return fmt.Errorf("scheduler: cannot parse %q as HH:MM:SS", s)
	}

	h, err := strconv.Atoi(base[0:2])
	if err != nil {
		return fmt.Errorf("scheduler: cannot parse %q as HH:MM:SS: %w", s, err)
	}
	m, err := strconv.Atoi(base[3:5])
	if err != nil {
		return fmt.Errorf("scheduler: cannot parse %q as HH:MM:SS: %w", s, err)
	}
	sec, err := strconv.Atoi(base[6:8])
	if err != nil {
		return fmt.Errorf("scheduler: cannot parse %q as HH:MM:SS: %w", s, err)
	}

	if h < 0 || m < 0 || sec < 0 || h > 24 || m > 59 || sec > 59 {
		return fmt.Errorf("scheduler: clock %q out of range", s)
	}
	if h == 24 && (m > 0 || sec > 0) {
		return fmt.Errorf("scheduler: clock %q out of range", s)
	}

	ct.Hour, ct.Minute, ct.Second = h, m, sec
	return nil
}
