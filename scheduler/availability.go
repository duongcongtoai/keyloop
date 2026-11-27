package scheduler

import (
	"fmt"
	"time"
)

// IsWithinOperatingHours evaluates whether the requested interval [startTime, endTime)
// falls entirely within the operating hours of the dealership for that weekday,
// taking the dealership's IANA timezone into account.
func IsWithinOperatingHours(dealershipTimezone string, operatingHours []DealershipOperatingHours, startTime, endTime time.Time, durationMinutes int) (bool, error) {
	loc, err := time.LoadLocation(dealershipTimezone)
	if err != nil {
		return false, fmt.Errorf("invalid timezone %s: %w", dealershipTimezone, err)
	}

	localStart := startTime.In(loc)
	localEnd := endTime.In(loc)

	// ISO weekday: Monday=1, ..., Sunday=7
	weekday := int16(localStart.Weekday())
	if weekday == 0 {
		weekday = 7
	}

	// Ensure the entire interval is on the same calendar day or fits operating hours on that weekday
	reqStartTimeOfDay := localStart.Hour()*60 + localStart.Minute()
	reqEndTimeOfDay := localEnd.Hour()*60 + localEnd.Minute()

	// If end time crosses midnight into next day or doesn't match duration
	expectedEnd := localStart.Add(time.Duration(durationMinutes) * time.Minute)
	if !localEnd.Equal(expectedEnd) {
		return false, nil
	}

	for _, oh := range operatingHours {
		if oh.Weekday != weekday {
			continue
		}

		ohStartMin := oh.StartTime.Hour()*60 + oh.StartTime.Minute()
		ohEndMin := oh.EndTime.Hour()*60 + oh.EndTime.Minute()

		if reqStartTimeOfDay >= ohStartMin && reqEndTimeOfDay <= ohEndMin {
			return true, nil
		}
	}

	return false, nil
}
