package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNewScheduleWindowAndOperatingHours tests schedule window creation and operating hours checking across different timezones and times.
func TestNewScheduleWindowAndOperatingHours(t *testing.T) {
	oh := []DealershipOperatingHours{
		{
			Weekday:   2, // Tuesday
			StartTime: mustParseTimeOnly("08:00:00"),
			EndTime:   mustParseTimeOnly("17:30:00"),
		},
		{
			Weekday:   1, // Monday
			StartTime: mustParseTimeOnly("08:00:00"),
			EndTime:   mustParseTimeOnly("17:30:00"),
		},
	}

	tests := []struct {
		name          string
		timezone      string
		start         time.Time
		duration      time.Duration
		expectIn      bool
		expectWeekday int16
		expectStart   string
		expectError   bool
	}{
		{
			name:          "Berlin winter, exact shift start",
			timezone:      "Europe/Berlin",
			start:         time.Date(2026, 1, 13, 7, 0, 0, 0, time.UTC), // 08:00 local (CET = UTC+1)
			duration:      30 * time.Minute,
			expectIn:      true,
			expectWeekday: 2,
			expectStart:   "08:00:00",
		},
		{
			name:          "Berlin winter, before shift",
			timezone:      "Europe/Berlin",
			start:         time.Date(2026, 1, 13, 6, 30, 0, 0, time.UTC), // 07:30 local
			duration:      30 * time.Minute,
			expectIn:      false,
			expectWeekday: 2,
			expectStart:   "07:30:00",
		},
		{
			name:          "Berlin summer (CEST)",
			timezone:      "Europe/Berlin",
			start:         time.Date(2026, 7, 14, 6, 0, 0, 0, time.UTC), // 08:00 local (CEST = UTC+2)
			duration:      30 * time.Minute,
			expectIn:      true,
			expectWeekday: 2,
			expectStart:   "08:00:00",
		},
		{
			name:          "Berlin summer, before shift",
			timezone:      "Europe/Berlin",
			start:         time.Date(2026, 7, 14, 5, 30, 0, 0, time.UTC), // 07:30 local
			duration:      30 * time.Minute,
			expectIn:      false,
			expectWeekday: 2,
			expectStart:   "07:30:00",
		},
		{
			name:          "UTC dealership",
			timezone:      "UTC",
			start:         time.Date(2026, 1, 13, 8, 0, 0, 0, time.UTC),
			duration:      30 * time.Minute,
			expectIn:      true,
			expectWeekday: 2,
			expectStart:   "08:00:00",
		},
		{
			name:          "Ends exactly at close",
			timezone:      "Europe/Berlin",
			start:         time.Date(2026, 1, 13, 16, 30, 0, 0, time.UTC), // 17:30 local
			duration:      30 * time.Minute,
			expectIn:      true,
			expectWeekday: 2,
			expectStart:   "17:30:00",
		},
		{
			name:          "Ends one minute past close",
			timezone:      "Europe/Berlin",
			start:         time.Date(2026, 1, 13, 16, 31, 0, 0, time.UTC), // 17:31 local
			duration:      30 * time.Minute,
			expectIn:      false,
			expectWeekday: 2,
			expectStart:   "17:31:00",
		},
		{
			name:          "Local weekday rolls over",
			timezone:      "Etc/GMT-12",                                   // UTC+12
			start:         time.Date(2026, 1, 12, 23, 30, 0, 0, time.UTC), // 11:30 local next day (Tuesday)
			duration:      30 * time.Minute,
			expectIn:      true,
			expectWeekday: 2,
			expectStart:   "11:30:00",
		},
		{
			name:        "Invalid timezone",
			timezone:    "Not/AZone",
			start:       time.Date(2026, 1, 13, 8, 0, 0, 0, time.UTC),
			duration:    30 * time.Minute,
			expectError: true,
		},
		{
			name:          "Crosses local midnight",
			timezone:      "Europe/Berlin",
			start:         time.Date(2026, 1, 13, 22, 30, 0, 0, time.UTC),
			duration:      120 * time.Minute,
			expectIn:      false,
			expectWeekday: 2,
			expectStart:   "23:30:00",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			end := tc.start.Add(tc.duration)
			w, err := NewScheduleWindow(tc.timezone, tc.start, end)
			if tc.expectError {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.expectWeekday, w.Weekday)
			assert.Equal(t, tc.expectStart, w.StartClock)

			in := IsWithinOperatingHours(oh, w)
			assert.Equal(t, tc.expectIn, in)
		})
	}
}

// fakeStoreForWindow mocks Store to capture the ScheduleWindow passed by service calls.
type fakeStoreForWindow struct {
	// Store embeds Store interface.
	Store
	// capturedWindow records the window passed to FindEligibleTechnicians.
	capturedWindow ScheduleWindow
	// dealership is the mock dealership returned by GetDealership.
	dealership *Dealership
	// hours is the slice of operating hours returned by GetDealershipOperatingHours.
	hours []DealershipOperatingHours
}

// GetDealership returns the mock dealership.
func (f *fakeStoreForWindow) GetDealership(ctx context.Context, id uuid.UUID) (*Dealership, error) {
	return f.dealership, nil
}

// GetServiceType returns a mock service type with 30-minute duration.
func (f *fakeStoreForWindow) GetServiceType(ctx context.Context, id uuid.UUID) (*ServiceType, error) {
	return &ServiceType{
		ID:              id,
		DurationMinutes: 30,
	}, nil
}

// GetDealershipOperatingHours returns the mock operating hours.
func (f *fakeStoreForWindow) GetDealershipOperatingHours(ctx context.Context, dealershipID uuid.UUID) ([]DealershipOperatingHours, error) {
	return f.hours, nil
}

// FindEligibleTechnicians captures the schedule window and returns a mock technician ID.
func (f *fakeStoreForWindow) FindEligibleTechnicians(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w ScheduleWindow) ([]uuid.UUID, error) {
	f.capturedWindow = w
	return []uuid.UUID{uuid.New()}, nil
}

// FindEligibleServiceBays returns a mock service bay ID.
func (f *fakeStoreForWindow) FindEligibleServiceBays(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w ScheduleWindow) ([]uuid.UUID, error) {
	return []uuid.UUID{uuid.New()}, nil
}

// TestServicePassesLocalValuesToStore verifies that service calls pass dealership-local schedule window values to the store.
func TestServicePassesLocalValuesToStore(t *testing.T) {
	dealershipID := uuid.New()
	serviceTypeID := uuid.New()

	fake := &fakeStoreForWindow{
		dealership: &Dealership{
			ID:       dealershipID,
			Timezone: "Europe/Berlin",
		},
		hours: []DealershipOperatingHours{
			{
				Weekday:   2, // Tuesday
				StartTime: mustParseTimeOnly("08:00:00"),
				EndTime:   mustParseTimeOnly("18:00:00"),
			},
		},
	}

	svc := NewService(fake)

	// Tuesday 07:00 UTC = 08:00 Berlin winter time
	reqStartTime := time.Date(2026, 1, 13, 7, 0, 0, 0, time.UTC)

	ctx := context.Background()
	_, err := svc.CheckAvailability(ctx, CheckAvailabilityRequest{
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     reqStartTime,
	})
	require.NoError(t, err)

	assert.Equal(t, int16(2), fake.capturedWindow.Weekday)
	assert.Equal(t, "08:00:00", fake.capturedWindow.StartClock)
	assert.Equal(t, "08:30:00", fake.capturedWindow.EndClock)
}

// mustParseTimeOnly parses an "15:04:05" time string and panics on error.
func mustParseTimeOnly(s string) time.Time {
	t, err := time.Parse("15:04:05", s)
	if err != nil {
		panic(err)
	}
	return t
}
