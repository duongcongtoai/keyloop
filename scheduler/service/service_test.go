package service

import (
	"context"
	"testing"
	"time"

	"github.com/duongcongtoai/helper/scheduler/model"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeStoreForWindow implements Store for testing window pass-through behavior.
type fakeStoreForWindow struct {
	// Store embeds the Store interface for stubbing.
	Store
	// capturedWindow holds the schedule window passed to CheckAvailability.
	capturedWindow model.ScheduleWindow
	// hours holds the operating hours configured for the test store.
	hours []model.DealershipOperatingHours
}

// GetDealership returns a mock dealership with the given timezone.
func (f *fakeStoreForWindow) GetDealership(ctx context.Context, id uuid.UUID) (*model.Dealership, error) {
	return &model.Dealership{
		ID:       id,
		Timezone: "Europe/Berlin",
	}, nil
}

// GetServiceType returns a mock service type with 60 minute duration.
func (f *fakeStoreForWindow) GetServiceType(ctx context.Context, id uuid.UUID) (*model.ServiceType, error) {
	return &model.ServiceType{
		ID:              id,
		DurationMinutes: 60,
	}, nil
}

// ListOperatingHours returns the configured operating hours.
func (f *fakeStoreForWindow) ListOperatingHours(ctx context.Context, dealershipID uuid.UUID) ([]model.DealershipOperatingHours, error) {
	return f.hours, nil
}

// CheckAvailability captures the schedule window and checks availability against operating hours.
func (f *fakeStoreForWindow) CheckAvailability(ctx context.Context, dealershipID uuid.UUID, serviceTypeID uuid.UUID, w model.ScheduleWindow) (bool, []uuid.UUID, []uuid.UUID, error) {
	f.capturedWindow = w
	ok := model.IsWithinOperatingHours(f.hours, w)
	return ok, nil, nil, nil
}

// TestServicePassesLocalValuesToStore tests that the service correctly passes local window values to store.
func TestServicePassesLocalValuesToStore(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)

	fake := &fakeStoreForWindow{
		hours: []model.DealershipOperatingHours{
			{
				Weekday:   2, // Tuesday
				StartTime: model.ClockTime{Hour: 8},
				EndTime:   model.ClockTime{Hour: 18},
			},
		},
	}

	svc := NewBooking(fake)

	// Tuesday Dec 15 2026 08:30:00 Berlin time
	start := time.Date(2026, 12, 15, 8, 30, 0, 0, loc)

	dealershipID := uuid.New()
	serviceTypeID := uuid.New()

	req := CheckAvailabilityRequest{
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     start,
	}

	_, err = svc.CheckAvailability(context.Background(), req)
	require.NoError(t, err)

	assert.Equal(t, "08:30:00", fake.capturedWindow.StartClock)
	assert.Equal(t, int16(2), fake.capturedWindow.Weekday)
	assert.Equal(t, "2026-12-15", fake.capturedWindow.Date)
	assert.Equal(t, "09:30:00", fake.capturedWindow.EndClock)
}
