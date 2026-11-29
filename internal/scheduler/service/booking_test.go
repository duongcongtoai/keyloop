package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errStore is a unique sentinel returned by configured fakeStore methods in
// error-propagation tests; the service must return it verbatim.
var errStore = errors.New("store exploded")

// bookingFixture bundles the identifiers, times, and candidate resources that
// drive the Booking decision-tree tests. The default window is Tuesday
// 2026-12-15 09:00 Berlin plus 60 minutes, which falls inside the fixture's
// operating hours (Tuesday 08:00-18:00).
type bookingFixture struct {
	// customerID is the customer on the request.
	customerID uuid.UUID
	// vehicleID is the vehicle on the request.
	vehicleID uuid.UUID
	// dealershipID is the dealership on the request.
	dealershipID uuid.UUID
	// serviceTypeID is the service type on the request.
	serviceTypeID uuid.UUID
	// technicianIDs is the first candidate technician list.
	technicianIDs []uuid.UUID
	// bayIDs is the first candidate service bay list.
	bayIDs []uuid.UUID
	// start is the request start time.
	start time.Time
	// end is start plus the 60-minute service duration.
	end time.Time
	// hours are the dealership operating hours returned by the fake store.
	hours []model.DealershipOperatingHours
}

// newBookingFixture returns a bookingFixture for the default in-hours window.
func newBookingFixture(t *testing.T) *bookingFixture {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)

	start := time.Date(2026, 12, 15, 9, 0, 0, 0, loc)
	return &bookingFixture{
		customerID:    uuid.New(),
		vehicleID:     uuid.New(),
		dealershipID:  uuid.New(),
		serviceTypeID: uuid.New(),
		technicianIDs: []uuid.UUID{uuid.New(), uuid.New()},
		bayIDs:        []uuid.UUID{uuid.New(), uuid.New()},
		start:         start,
		end:           start.Add(60 * time.Minute),
		hours: []model.DealershipOperatingHours{
			{Weekday: 2, StartTime: model.ClockTime{Hour: 8}, EndTime: model.ClockTime{Hour: 18}},
		},
	}
}

// store returns a fakeStore on which every method in the happy path succeeds
// with the fixture's data and the given eligible resources.
func (f *bookingFixture) store(techIDs, bayIDs []uuid.UUID) *fakeStore {
	return &fakeStore{
		getDealership: func(ctx context.Context, id uuid.UUID) (*model.Dealership, error) {
			return &model.Dealership{ID: id, Name: "Fixture Garage", Timezone: "Europe/Berlin"}, nil
		},
		getServiceType: func(ctx context.Context, id uuid.UUID) (*model.ServiceType, error) {
			return &model.ServiceType{ID: id, Name: "Oil change", DurationMinutes: 60}, nil
		},
		getCustomer: func(ctx context.Context, id uuid.UUID) (*model.Customer, error) {
			return &model.Customer{ID: id}, nil
		},
		getVehicle: func(ctx context.Context, id uuid.UUID) (*model.Vehicle, error) {
			return &model.Vehicle{ID: id, CustomerID: f.customerID}, nil
		},
		listOperatingHours: func(ctx context.Context, dealershipID uuid.UUID) ([]model.DealershipOperatingHours, error) {
			return f.hours, nil
		},
		findEligibleTechnicians: func(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error) {
			return techIDs, nil
		},
		findEligibleServiceBays: func(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error) {
			return bayIDs, nil
		},
	}
}

// createRequest returns a CreateAppointmentRequest for the fixture window.
func (f *bookingFixture) createRequest() CreateAppointmentRequest {
	return CreateAppointmentRequest{
		CustomerID:    f.customerID,
		VehicleID:     f.vehicleID,
		DealershipID:  f.dealershipID,
		ServiceTypeID: f.serviceTypeID,
		StartTime:     f.start,
	}
}

// checkRequest returns a CheckAvailabilityRequest for the fixture window.
func (f *bookingFixture) checkRequest() CheckAvailabilityRequest {
	return CheckAvailabilityRequest{
		DealershipID:  f.dealershipID,
		ServiceTypeID: f.serviceTypeID,
		StartTime:     f.start,
	}
}

// TestBookingCreateAppointmentGetterErrors asserts that every lookup error on
// the CreateAppointment path is returned verbatim, with the store call order
// stopping at the failing method.
func TestBookingCreateAppointmentGetterErrors(t *testing.T) {
	tests := []struct {
		// name is the subtest name.
		name string
		// fail replaces exactly one configured method with an error return.
		fail func(*fakeStore)
		// wantCalls is the exact store invocation order before the failure.
		wantCalls []string
	}{
		{
			name: "GetDealership",
			fail: func(f *fakeStore) {
				f.getDealership = func(ctx context.Context, id uuid.UUID) (*model.Dealership, error) { return nil, errStore }
			},
			wantCalls: []string{"GetDealership"},
		},
		{
			name: "GetServiceType",
			fail: func(f *fakeStore) {
				f.getServiceType = func(ctx context.Context, id uuid.UUID) (*model.ServiceType, error) { return nil, errStore }
			},
			wantCalls: []string{"GetDealership", "GetServiceType"},
		},
		{
			name: "GetCustomer",
			fail: func(f *fakeStore) {
				f.getCustomer = func(ctx context.Context, id uuid.UUID) (*model.Customer, error) { return nil, errStore }
			},
			wantCalls: []string{"GetDealership", "GetServiceType", "GetCustomer"},
		},
		{
			name: "GetVehicle",
			fail: func(f *fakeStore) {
				f.getVehicle = func(ctx context.Context, id uuid.UUID) (*model.Vehicle, error) { return nil, errStore }
			},
			wantCalls: []string{"GetDealership", "GetServiceType", "GetCustomer", "GetVehicle"},
		},
		{
			name: "ListOperatingHours",
			fail: func(f *fakeStore) {
				f.listOperatingHours = func(ctx context.Context, dealershipID uuid.UUID) ([]model.DealershipOperatingHours, error) {
					return nil, errStore
				}
			},
			wantCalls: []string{"GetDealership", "GetServiceType", "GetCustomer", "GetVehicle", "ListOperatingHours"},
		},
		{
			name: "FindEligibleTechnicians",
			fail: func(f *fakeStore) {
				f.findEligibleTechnicians = func(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error) {
					return nil, errStore
				}
			},
			wantCalls: []string{"GetDealership", "GetServiceType", "GetCustomer", "GetVehicle", "ListOperatingHours", "FindEligibleTechnicians"},
		},
		{
			name: "FindEligibleServiceBays",
			fail: func(f *fakeStore) {
				f.findEligibleServiceBays = func(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error) {
					return nil, errStore
				}
			},
			wantCalls: []string{"GetDealership", "GetServiceType", "GetCustomer", "GetVehicle", "ListOperatingHours", "FindEligibleTechnicians", "FindEligibleServiceBays"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newBookingFixture(t)
			store := fixture.store(fixture.technicianIDs, fixture.bayIDs)
			tt.fail(store)

			resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(context.Background(), fixture.createRequest())

			assert.Nil(t, resp)
			require.ErrorIs(t, err, errStore)
			assert.Equal(t, tt.wantCalls, store.calls)
			assert.Zero(t, store.callsOf("CreateAppointment"))
		})
	}
}

// TestBookingCreateAppointmentVehicleCustomerMismatch asserts that a vehicle
// owned by another customer aborts the booking with
// model.ErrVehicleCustomerMismatch before any appointment is created.
func TestBookingCreateAppointmentVehicleCustomerMismatch(t *testing.T) {
	fixture := newBookingFixture(t)
	store := fixture.store(fixture.technicianIDs, fixture.bayIDs)
	otherCustomerID := uuid.New()
	store.getVehicle = func(ctx context.Context, id uuid.UUID) (*model.Vehicle, error) {
		return &model.Vehicle{ID: id, CustomerID: otherCustomerID}, nil
	}

	resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(context.Background(), fixture.createRequest())

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, model.ErrVehicleCustomerMismatch)
	assert.Equal(t, []string{"GetDealership", "GetServiceType", "GetCustomer", "GetVehicle"}, store.calls)
	assert.Zero(t, store.callsOf("CreateAppointment"), "CreateAppointment on the store must never be called")
}

// TestBookingCreateAppointmentInvalidTimezone asserts that an undialable
// dealership timezone fails with model.ErrInvalidInput before operating hours
// are read.
func TestBookingCreateAppointmentInvalidTimezone(t *testing.T) {
	fixture := newBookingFixture(t)
	store := fixture.store(fixture.technicianIDs, fixture.bayIDs)
	store.getDealership = func(ctx context.Context, id uuid.UUID) (*model.Dealership, error) {
		return &model.Dealership{ID: id, Timezone: "Not/AZone"}, nil
	}

	resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(context.Background(), fixture.createRequest())

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, model.ErrInvalidInput)
	assert.Equal(t, []string{"GetDealership", "GetServiceType", "GetCustomer", "GetVehicle"}, store.calls)
	assert.Zero(t, store.callsOf("CreateAppointment"))
}

// TestBookingCreateAppointmentOutsideOperatingHours asserts that a window that
// does not fall inside operating hours fails with
// model.ErrOutsideOperatingHours without consulting resource availability.
func TestBookingCreateAppointmentOutsideOperatingHours(t *testing.T) {
	fixture := newBookingFixture(t)
	fixture.start = fixture.start.AddDate(0, 0, 4) // Saturday 09:00 Berlin, weekday 6 has no hours row.
	fixture.end = fixture.start.Add(60 * time.Minute)
	store := fixture.store(fixture.technicianIDs, fixture.bayIDs)

	resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(context.Background(), fixture.createRequest())

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, model.ErrOutsideOperatingHours)
	assert.Equal(t, []string{"GetDealership", "GetServiceType", "GetCustomer", "GetVehicle", "ListOperatingHours"}, store.calls)
	assert.Zero(t, store.callsOf("FindEligibleTechnicians"))
	assert.Zero(t, store.callsOf("FindEligibleServiceBays"))
	assert.Zero(t, store.callsOf("CreateAppointment"))
}

// TestBookingCreateAppointmentEligibilitySentinels pins the sentinel returned
// for each combination of empty eligible technician and service bay lists,
// including which sentinel wins when both lists are empty.
func TestBookingCreateAppointmentEligibilitySentinels(t *testing.T) {
	tests := []struct {
		// name is the subtest name.
		name string
		// techs is the technician list returned by the store's FindEligibleTechnicians.
		techs []uuid.UUID
		// bays is the service bay list returned by the store's FindEligibleServiceBays.
		bays []uuid.UUID
		// wantErr is the sentinel the implementation returns for the combination.
		wantErr error
	}{
		{
			name:    "both empty returns conflict",
			techs:   nil,
			bays:    nil,
			wantErr: model.ErrConflict,
		},
		{
			name:    "no technicians bays present",
			techs:   nil,
			bays:    []uuid.UUID{uuid.New()},
			wantErr: model.ErrNoEligibleTechnician,
		},
		{
			name:    "technicians present no bays",
			techs:   []uuid.UUID{uuid.New()},
			bays:    nil,
			wantErr: model.ErrNoEligibleBay,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newBookingFixture(t)
			store := fixture.store(tt.techs, tt.bays)

			resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(context.Background(), fixture.createRequest())

			assert.Nil(t, resp)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Zero(t, store.callsOf("CreateAppointment"))
		})
	}
}

// TestBookingCreateAppointmentSuccess asserts the happy path: the first
// candidate technician and bay are selected, the appointment is built from the
// request, and the response mirrors the created appointment.
func TestBookingCreateAppointmentSuccess(t *testing.T) {
	fixture := newBookingFixture(t)
	store := fixture.store(fixture.technicianIDs, fixture.bayIDs)
	req := fixture.createRequest()

	resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, store.createCalls, 1)
	call := store.createCalls[0]

	// The first candidate of each list wins.
	assert.Equal(t, fixture.technicianIDs[0], call.technicianID)
	assert.Equal(t, fixture.bayIDs[0], call.serviceBayID)

	// The appointment is built from the request and service type.
	assert.NotEqual(t, uuid.Nil, call.appointment.ID)
	assert.Equal(t, req.CustomerID, call.appointment.CustomerID)
	assert.Equal(t, req.VehicleID, call.appointment.VehicleID)
	assert.Equal(t, req.DealershipID, call.appointment.DealershipID)
	assert.Equal(t, req.ServiceTypeID, call.appointment.ServiceTypeID)
	assert.Equal(t, "CONFIRMED", call.appointment.Status)
	assert.Equal(t, 60, call.appointment.DurationMinutes)
	assert.True(t, call.appointment.EndTime.Equal(req.StartTime.Add(60*time.Minute)))
	assert.False(t, call.appointment.CreatedAt.IsZero())

	// The range formatting moved to the store, so the service must hand over
	// the appointment itself: the request instants, which as UTC times are
	// 08:00-09:00 on 2026-12-15.
	assert.True(t, call.appointment.StartTime.Equal(req.StartTime))
	assert.True(t, call.appointment.EndTime.Equal(req.StartTime.Add(60*time.Minute)))
	assert.Equal(t, "2026-12-15T08:00:00Z", call.appointment.StartTime.UTC().Format(time.RFC3339Nano))
	assert.Equal(t, "2026-12-15T09:00:00Z", call.appointment.EndTime.UTC().Format(time.RFC3339Nano))

	// The response mirrors the created appointment and the selected pair.
	assert.Equal(t, call.appointment.ID, resp.ID)
	assert.Equal(t, "CONFIRMED", resp.Status)
	assert.Equal(t, req.CustomerID, resp.CustomerID)
	assert.Equal(t, req.VehicleID, resp.VehicleID)
	assert.Equal(t, req.DealershipID, resp.DealershipID)
	assert.Equal(t, req.ServiceTypeID, resp.ServiceTypeID)
	assert.True(t, resp.StartTime.Equal(req.StartTime))
	assert.True(t, resp.EndTime.Equal(req.StartTime.Add(60*time.Minute)))
	assert.Equal(t, 60, resp.DurationMinutes)
	assert.Equal(t, fixture.technicianIDs[0], resp.Resources.TechnicianID)
	assert.Equal(t, fixture.bayIDs[0], resp.Resources.ServiceBayID)
	assert.Equal(t, call.appointment.CreatedAt, resp.CreatedAt)

	assert.Equal(t,
		[]string{"GetDealership", "GetServiceType", "GetCustomer", "GetVehicle", "ListOperatingHours", "FindEligibleTechnicians", "FindEligibleServiceBays", "CreateAppointment"},
		store.calls,
	)
}

// TestBookingCreateAppointmentConflictFallback asserts how the service reacts
// to store.CreateAppointment failures on the candidate (technician, service
// bay) pairs: a conflict advances to the next pair, any other error aborts
// immediately and unmasked, and exhausting every pair still reports a
// scheduling conflict.
func TestBookingCreateAppointmentConflictFallback(t *testing.T) {
	fixture := newBookingFixture(t)
	techs := []uuid.UUID{uuid.New(), uuid.New()}
	bays := []uuid.UUID{uuid.New(), uuid.New()}

	// pairOrder is the order the nested loop must try the pairs in: technicians
	// outer, service bays inner.
	type pair struct {
		// technicianID is the technician of the pair.
		technicianID uuid.UUID
		// serviceBayID is the service bay of the pair.
		serviceBayID uuid.UUID
	}
	allPairs := []pair{
		{techs[0], bays[0]},
		{techs[0], bays[1]},
		{techs[1], bays[0]},
		{techs[1], bays[1]},
	}

	t.Run("every pair conflicts", func(t *testing.T) {
		store := fixture.store(techs, bays)
		store.createAppointment = func(ctx context.Context, appt model.Appointment, techID, bayID uuid.UUID) error {
			return model.ErrConflict
		}

		resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(context.Background(), fixture.createRequest())

		assert.Nil(t, resp)
		assert.ErrorIs(t, err, model.ErrConflict)
		assert.Equal(t, len(techs)*len(bays), store.callsOf("CreateAppointment"))

		// Every pair is tried exactly once, in the documented order.
		require.Len(t, store.createCalls, len(allPairs))
		for i, call := range store.createCalls {
			assert.Equal(t, allPairs[i].technicianID, call.technicianID, "call %d technician", i)
			assert.Equal(t, allPairs[i].serviceBayID, call.serviceBayID, "call %d service bay", i)
			assert.NotEqual(t, uuid.Nil, call.appointment.ID, "call %d must carry an id", i)
		}
		// The failed transactions rolled back, so each retry needs its own id.
		assert.NotEqual(t, store.createCalls[0].appointment.ID, store.createCalls[1].appointment.ID)
	})

	t.Run("second pair would succeed", func(t *testing.T) {
		store := fixture.store(techs, bays)
		store.createAppointment = func(ctx context.Context, appt model.Appointment, techID, bayID uuid.UUID) error {
			if techID == techs[0] && bayID == bays[0] {
				return model.ErrConflict
			}
			return nil
		}

		resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(context.Background(), fixture.createRequest())

		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.Equal(t, 2, store.callsOf("CreateAppointment"), "must stop at the first pair that succeeds")
		require.Len(t, store.createCalls, 2)

		// The response resources are the second pair, not the conflicting one.
		assert.Equal(t, techs[0], resp.Resources.TechnicianID)
		assert.Equal(t, bays[1], resp.Resources.ServiceBayID)
		assert.Equal(t, allPairs[1].technicianID, store.createCalls[1].technicianID)
		assert.Equal(t, allPairs[1].serviceBayID, store.createCalls[1].serviceBayID)

		// The response carries the successful attempt: its id and createdAt,
		// distinct from the rolled-back first attempt.
		assert.Equal(t, store.createCalls[1].appointment.ID, resp.ID)
		assert.Equal(t, store.createCalls[1].appointment.CreatedAt, resp.CreatedAt)
		assert.NotEqual(t, store.createCalls[0].appointment.ID, resp.ID)
		assert.Equal(t, "CONFIRMED", resp.Status)
		// The window is computed once from the request and reused verbatim on
		// every attempt: both calls carry identical appointment instants.
		assert.True(t, store.createCalls[0].appointment.StartTime.Equal(store.createCalls[1].appointment.StartTime))
		assert.True(t, store.createCalls[0].appointment.EndTime.Equal(store.createCalls[1].appointment.EndTime))
		assert.True(t, store.createCalls[1].appointment.StartTime.Equal(fixture.start))
		assert.True(t, store.createCalls[1].appointment.EndTime.Equal(fixture.end))
	})

	t.Run("conflict wrapped by the store is retried", func(t *testing.T) {
		store := fixture.store(techs, bays)
		store.createAppointment = func(ctx context.Context, appt model.Appointment, techID, bayID uuid.UUID) error {
			// scheduler/store.go wraps the sentinel with context; the retry
			// decision goes through errors.Is, not error identity.
			if techID == techs[0] && bayID == bays[0] {
				return fmt.Errorf("resource allocation conflict: %w", model.ErrConflict)
			}
			return nil
		}

		resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(context.Background(), fixture.createRequest())

		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.Equal(t, 2, store.callsOf("CreateAppointment"))
		assert.Equal(t, bays[1], resp.Resources.ServiceBayID)
	})

	t.Run("non-conflict error aborts without retry", func(t *testing.T) {
		boom := errors.New("boom")
		store := fixture.store(techs, bays)
		store.createAppointment = func(ctx context.Context, appt model.Appointment, techID, bayID uuid.UUID) error {
			return boom
		}

		resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(context.Background(), fixture.createRequest())

		assert.Nil(t, resp)
		assert.Equal(t, boom, err, "the store error must be returned unchanged, not masked by a conflict")
		assert.NotErrorIs(t, err, model.ErrConflict)
		assert.Equal(t, 1, store.callsOf("CreateAppointment"))
	})
}

// TestBookingCheckAvailabilityOutsideHours asserts the early return when the
// window falls outside operating hours: an in-response unavailable verdict
// with empty candidates and the operating-hours reason, without reaching the
// store's resource check.
func TestBookingCheckAvailabilityOutsideHours(t *testing.T) {
	fixture := newBookingFixture(t)
	fixture.start = fixture.start.AddDate(0, 0, 4) // Saturday, outside the Tuesday-only hours.
	fixture.end = fixture.start.Add(60 * time.Minute)
	store := fixture.store(fixture.technicianIDs, fixture.bayIDs)
	req := fixture.checkRequest()

	resp, err := NewBooking(store, zerolog.Nop()).CheckAvailability(context.Background(), req)
	require.NoError(t, err)

	assert.False(t, resp.Available)
	assert.Empty(t, resp.CandidateTechnicians)
	assert.Empty(t, resp.CandidateServiceBays)
	assert.Equal(t, "Requested time is outside dealership operating hours", resp.Reason)
	assert.Equal(t, fixture.dealershipID, resp.DealershipID)
	assert.Equal(t, fixture.serviceTypeID, resp.ServiceTypeID)
	assert.True(t, resp.StartTime.Equal(req.StartTime))
	assert.True(t, resp.EndTime.Equal(req.StartTime.Add(60*time.Minute)))
	assert.Equal(t, 60, resp.DurationMinutes)

	assert.Equal(t, []string{"GetDealership", "GetServiceType", "ListOperatingHours"}, store.calls)
	assert.Zero(t, store.callsOf("FindEligibleTechnicians"))
	assert.Zero(t, store.callsOf("FindEligibleServiceBays"))
}

// TestBookingCheckAvailabilityReasons pins the reason string the service
// derives from the lengths of the candidate lists returned by the store's
// eligibility lookups.
func TestBookingCheckAvailabilityReasons(t *testing.T) {
	technicianID := uuid.New()
	bayID := uuid.New()

	tests := []struct {
		// name is the subtest name.
		name string
		// techs is the technician list returned by the store.
		techs []uuid.UUID
		// bays is the service bay list returned by the store.
		bays []uuid.UUID
		// wantAvailable is the expected verdict on the response.
		wantAvailable bool
		// wantReason is the expected reason string on the response.
		wantReason string
	}{
		{
			name:          "available",
			techs:         []uuid.UUID{technicianID},
			bays:          []uuid.UUID{bayID},
			wantAvailable: true,
			wantReason:    "",
		},
		{
			name:          "no technicians and no bays",
			techs:         nil,
			bays:          nil,
			wantAvailable: false,
			wantReason:    "No eligible technicians or service bays available for the requested time slot",
		},
		{
			name:          "no technicians",
			techs:         nil,
			bays:          []uuid.UUID{bayID},
			wantAvailable: false,
			wantReason:    "No eligible technicians available for the requested time slot",
		},
		{
			name:          "no bays",
			techs:         []uuid.UUID{technicianID},
			bays:          nil,
			wantAvailable: false,
			wantReason:    "No eligible service bays available for the requested time slot",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newBookingFixture(t)
			store := fixture.store(tt.techs, tt.bays)

			resp, err := NewBooking(store, zerolog.Nop()).CheckAvailability(context.Background(), fixture.checkRequest())
			require.NoError(t, err)

			assert.Equal(t, tt.wantAvailable, resp.Available)
			assert.Equal(t, tt.wantReason, resp.Reason)
			assert.Equal(t, tt.techs, resp.CandidateTechnicians)
			assert.Equal(t, tt.bays, resp.CandidateServiceBays)
			assert.Equal(t,
				[]string{"GetDealership", "GetServiceType", "ListOperatingHours", "FindEligibleTechnicians", "FindEligibleServiceBays"},
				store.calls,
			)
		})
	}
}

// TestBookingCheckAvailabilityErrors asserts that lookup failures and an
// invalid timezone propagate out of CheckAvailability.
func TestBookingCheckAvailabilityErrors(t *testing.T) {
	tests := []struct {
		// name is the subtest name.
		name string
		// mutate replaces one configured method or return value.
		mutate func(*fakeStore)
		// wantErr is the error the service must return.
		wantErr error
		// wantCalls is the exact store invocation order before the failure.
		wantCalls []string
	}{
		{
			name: "GetDealership error",
			mutate: func(f *fakeStore) {
				f.getDealership = func(ctx context.Context, id uuid.UUID) (*model.Dealership, error) { return nil, errStore }
			},
			wantErr:   errStore,
			wantCalls: []string{"GetDealership"},
		},
		{
			name: "GetServiceType error",
			mutate: func(f *fakeStore) {
				f.getServiceType = func(ctx context.Context, id uuid.UUID) (*model.ServiceType, error) { return nil, errStore }
			},
			wantErr:   errStore,
			wantCalls: []string{"GetDealership", "GetServiceType"},
		},
		{
			name: "invalid timezone",
			mutate: func(f *fakeStore) {
				f.getDealership = func(ctx context.Context, id uuid.UUID) (*model.Dealership, error) {
					return &model.Dealership{ID: id, Timezone: "Not/AZone"}, nil
				}
			},
			wantErr:   model.ErrInvalidInput,
			wantCalls: []string{"GetDealership", "GetServiceType"},
		},
		{
			name: "ListOperatingHours error",
			mutate: func(f *fakeStore) {
				f.listOperatingHours = func(ctx context.Context, dealershipID uuid.UUID) ([]model.DealershipOperatingHours, error) {
					return nil, errStore
				}
			},
			wantErr:   errStore,
			wantCalls: []string{"GetDealership", "GetServiceType", "ListOperatingHours"},
		},
		{
			name: "store FindEligibleTechnicians error",
			mutate: func(f *fakeStore) {
				f.findEligibleTechnicians = func(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error) {
					return nil, errStore
				}
			},
			wantErr:   errStore,
			wantCalls: []string{"GetDealership", "GetServiceType", "ListOperatingHours", "FindEligibleTechnicians"},
		},
		{
			name: "store FindEligibleServiceBays error",
			mutate: func(f *fakeStore) {
				f.findEligibleServiceBays = func(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error) {
					return nil, errStore
				}
			},
			wantErr:   errStore,
			wantCalls: []string{"GetDealership", "GetServiceType", "ListOperatingHours", "FindEligibleTechnicians", "FindEligibleServiceBays"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newBookingFixture(t)
			store := fixture.store(fixture.technicianIDs, fixture.bayIDs)
			tt.mutate(store)

			resp, err := NewBooking(store, zerolog.Nop()).CheckAvailability(context.Background(), fixture.checkRequest())

			assert.Nil(t, resp)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.wantCalls, store.calls)
		})
	}
}

// TestBookingGetAppointment asserts the error passthrough of GetAppointment;
// the response mapping itself is covered by response and store tests.
func TestBookingGetAppointment(t *testing.T) {
	fixture := newBookingFixture(t)
	store := &fakeStore{
		getAppointment: func(ctx context.Context, id uuid.UUID) (*model.Appointment, []model.ResourceAllocation, error) {
			return nil, nil, errStore
		},
	}

	resp, err := NewBooking(store, zerolog.Nop()).GetAppointment(context.Background(), fixture.dealershipID)

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, errStore)
}

// TestBookingListAppointments asserts the error passthrough of
// ListAppointments; the mapping is covered by the response mappers' tests.
func TestBookingListAppointments(t *testing.T) {
	store := &fakeStore{
		listAppointmentsWithAllocations: func(ctx context.Context, filter model.AppointmentFilter) ([]model.Appointment, []model.ResourceAllocation, error) {
			return nil, nil, errStore
		},
	}

	resp, err := NewBooking(store, zerolog.Nop()).ListAppointments(context.Background(), model.AppointmentFilter{})

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, errStore)
}

// TestBookingCancelAppointment asserts that CancelAppointment forwards store
// errors and only reaches the cancel once the appointment lookup succeeded.
func TestBookingCancelAppointment(t *testing.T) {
	fixture := newBookingFixture(t)

	t.Run("GetAppointment error", func(t *testing.T) {
		store := &fakeStore{
			getAppointment: func(ctx context.Context, id uuid.UUID) (*model.Appointment, []model.ResourceAllocation, error) {
				return nil, nil, errStore
			},
		}

		err := NewBooking(store, zerolog.Nop()).CancelAppointment(context.Background(), fixture.customerID)

		assert.ErrorIs(t, err, errStore)
		assert.Zero(t, store.callsOf("CancelAppointment"))
	})

	t.Run("store CancelAppointment error", func(t *testing.T) {
		store := &fakeStore{
			getAppointment: func(ctx context.Context, id uuid.UUID) (*model.Appointment, []model.ResourceAllocation, error) {
				return &model.Appointment{ID: id}, nil, nil
			},
			cancelAppointment: func(ctx context.Context, id uuid.UUID) error {
				return errStore
			},
		}

		err := NewBooking(store, zerolog.Nop()).CancelAppointment(context.Background(), fixture.customerID)

		assert.ErrorIs(t, err, errStore)
		assert.Equal(t, []string{"GetAppointment", "CancelAppointment"}, store.calls)
	})
}
