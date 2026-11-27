package scheduler

import (
	"fmt"
	"time"
)

// ScheduleWindow is a requested booking interval expressed in a dealership's
// local schedule terms, plus the absolute instants used for overlap queries.
type ScheduleWindow struct {
	// Start is the absolute instant (UTC ok) for resource_unavailability and tstzrange.
	Start time.Time
	// End is the absolute instant (UTC ok) for resource_unavailability and tstzrange.
	End time.Time
	// Weekday is the ISO 8601 weekday in dealership timezone: Monday=1 ... Sunday=7.
	Weekday int16
	// Date is the "2006-01-02" string in dealership timezone (for qualification valid_until).
	Date string
	// StartClock is the "15:04:05" time string in dealership timezone.
	StartClock string
	// EndClock is the "15:04:05" time string in dealership timezone.
	EndClock string
	// CrossesMidnight indicates whether the local end date differs from the local start date.
	CrossesMidnight bool
}

// NewScheduleWindow converts an absolute interval into dealership-local schedule terms.
func NewScheduleWindow(dealershipTimezone string, start, end time.Time) (ScheduleWindow, error) {
	loc, err := time.LoadLocation(dealershipTimezone)
	if err != nil {
		return ScheduleWindow{}, fmt.Errorf("invalid timezone %s: %w", dealershipTimezone, err)
	}

	localStart := start.In(loc)
	localEnd := end.In(loc)

	weekday := int16(localStart.Weekday())
	if weekday == 0 {
		weekday = 7
	}

	crossesMidnight := localStart.Format("2006-01-02") != localEnd.Format("2006-01-02")

	return ScheduleWindow{
		Start:           start,
		End:             end,
		Weekday:         weekday,
		Date:            localStart.Format("2006-01-02"),
		StartClock:      localStart.Format("15:04:05"),
		EndClock:        localEnd.Format("15:04:05"),
		CrossesMidnight: crossesMidnight,
	}, nil
}

// IsWithinOperatingHours evaluates whether the requested schedule window
// falls entirely within the operating hours of the dealership for that weekday.
func IsWithinOperatingHours(operatingHours []DealershipOperatingHours, w ScheduleWindow) bool {
	if w.CrossesMidnight {
		return false
	}

	// Parse clock strings into minutes-of-day
	var startHour, startMin, startSec int
	var endHour, endMin, endSec int
	_, err := fmt.Sscanf(w.StartClock, "%d:%d:%d", &startHour, &startMin, &startSec)
	if err != nil {
		return false
	}
	_, err = fmt.Sscanf(w.EndClock, "%d:%d:%d", &endHour, &endMin, &endSec)
	if err != nil {
		return false
	}

	reqStartTimeOfDay := startHour*60 + startMin
	reqEndTimeOfDay := endHour*60 + endMin

	for _, oh := range operatingHours {
		if oh.Weekday != w.Weekday {
			continue
		}

		ohStartMin := oh.StartTime.Hour()*60 + oh.StartTime.Minute()
		ohEndMin := oh.EndTime.Hour()*60 + oh.EndTime.Minute()

		if reqStartTimeOfDay >= ohStartMin && reqEndTimeOfDay <= ohEndMin {
			return true
		}
	}

	return false
}
