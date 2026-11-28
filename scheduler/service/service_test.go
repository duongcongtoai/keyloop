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

// createAppointmentCall records one Store.CreateAppointment invocation so a
// test can assert the exact appointment, resources, and range string the
// service built.
type createAppointmentCall struct {
	// appointment is the appointment the service asked the store to create.
	appointment model.Appointment
	// technicianID is the technician resource allocated for the appointment.
	technicianID uuid.UUID
	// serviceBayID is the service bay resource allocated for the appointment.
	serviceBayID uuid.UUID
	// timeRange is the range string passed to the store.
	timeRange string
}

// fakeStore is a configurable service.Store double. Every method delegates to a
// per-test function field, so each test controls exactly the return value it
// cares about. Methods whose field is nil panic, which pins the decision tree:
// code under test can only reach methods the test configured. Every invocation
// appends the method name to calls in call order; CreateAppointment invocations
// are additionally recorded in createCalls and default to success when its
// field is nil.
type fakeStore struct {
	// calls records the names of invoked Store methods in call order.
	calls []string
	// createCalls records every CreateAppointment invocation in call order.
	createCalls []createAppointmentCall

	// getDealership backs GetDealership.
	getDealership func(ctx context.Context, id uuid.UUID) (*model.Dealership, error)
	// getServiceType backs GetServiceType.
	getServiceType func(ctx context.Context, id uuid.UUID) (*model.ServiceType, error)
	// getCustomer backs GetCustomer.
	getCustomer func(ctx context.Context, id uuid.UUID) (*model.Customer, error)
	// getVehicle backs GetVehicle.
	getVehicle func(ctx context.Context, id uuid.UUID) (*model.Vehicle, error)
	// listOperatingHours backs ListOperatingHours.
	listOperatingHours func(ctx context.Context, dealershipID uuid.UUID) ([]model.DealershipOperatingHours, error)
	// listDealerships backs ListDealerships.
	listDealerships func(ctx context.Context) ([]model.Dealership, error)
	// listServiceTypes backs ListServiceTypes.
	listServiceTypes func(ctx context.Context) ([]model.ServiceType, error)
	// getAppointment backs GetAppointment.
	getAppointment func(ctx context.Context, id uuid.UUID) (*model.Appointment, []model.ResourceAllocation, error)
	// listAppointmentsWithAllocations backs ListAppointmentsWithAllocations.
	listAppointmentsWithAllocations func(ctx context.Context, filter AppointmentFilter) ([]model.Appointment, []model.ResourceAllocation, error)
	// cancelAppointment backs CancelAppointment.
	cancelAppointment func(ctx context.Context, id uuid.UUID) error
	// findEligibleTechnicians backs FindEligibleTechnicians; the Booking
	// service never calls it, it exists only to satisfy Store.
	findEligibleTechnicians func(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error)
	// findEligibleServiceBays backs FindEligibleServiceBays; the Booking
	// service never calls it, it exists only to satisfy Store.
	findEligibleServiceBays func(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error)
	// createAppointment backs CreateAppointment; when nil the recorded call
	// defaults to success.
	createAppointment func(ctx context.Context, appt model.Appointment, techID, bayID uuid.UUID, timeRange string) error
	// checkAvailability backs CheckAvailability.
	checkAvailability func(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) (bool, []uuid.UUID, []uuid.UUID, error)
}

// _ compile-time assertion that fakeStore satisfies Store; if a method is
// added to Store the fake must implement it too.
var _ Store = (*fakeStore)(nil)

// record appends a Store method name to the call log.
func (f *fakeStore) record(method string) {
	f.calls = append(f.calls, method)
}

// callsOf returns how many times the named Store method was invoked.
func (f *fakeStore) callsOf(method string) int {
	count := 0
	for _, call := range f.calls {
		if call == method {
			count++
		}
	}
	return count
}

// GetDealership calls the configured getDealership function.
func (f *fakeStore) GetDealership(ctx context.Context, id uuid.UUID) (*model.Dealership, error) {
	f.record("GetDealership")
	if f.getDealership == nil {
		panic("fakeStore.GetDealership not configured")
	}
	return f.getDealership(ctx, id)
}

// GetServiceType calls the configured getServiceType function.
func (f *fakeStore) GetServiceType(ctx context.Context, id uuid.UUID) (*model.ServiceType, error) {
	f.record("GetServiceType")
	if f.getServiceType == nil {
		panic("fakeStore.GetServiceType not configured")
	}
	return f.getServiceType(ctx, id)
}

// GetCustomer calls the configured getCustomer function.
func (f *fakeStore) GetCustomer(ctx context.Context, id uuid.UUID) (*model.Customer, error) {
	f.record("GetCustomer")
	if f.getCustomer == nil {
		panic("fakeStore.GetCustomer not configured")
	}
	return f.getCustomer(ctx, id)
}

// GetVehicle calls the configured getVehicle function.
func (f *fakeStore) GetVehicle(ctx context.Context, id uuid.UUID) (*model.Vehicle, error) {
	f.record("GetVehicle")
	if f.getVehicle == nil {
		panic("fakeStore.GetVehicle not configured")
	}
	return f.getVehicle(ctx, id)
}

// ListOperatingHours calls the configured listOperatingHours function.
func (f *fakeStore) ListOperatingHours(ctx context.Context, dealershipID uuid.UUID) ([]model.DealershipOperatingHours, error) {
	f.record("ListOperatingHours")
	if f.listOperatingHours == nil {
		panic("fakeStore.ListOperatingHours not configured")
	}
	return f.listOperatingHours(ctx, dealershipID)
}

// ListDealerships calls the configured listDealerships function.
func (f *fakeStore) ListDealerships(ctx context.Context) ([]model.Dealership, error) {
	f.record("ListDealerships")
	if f.listDealerships == nil {
		panic("fakeStore.ListDealerships not configured")
	}
	return f.listDealerships(ctx)
}

// ListServiceTypes calls the configured listServiceTypes function.
func (f *fakeStore) ListServiceTypes(ctx context.Context) ([]model.ServiceType, error) {
	f.record("ListServiceTypes")
	if f.listServiceTypes == nil {
		panic("fakeStore.ListServiceTypes not configured")
	}
	return f.listServiceTypes(ctx)
}

// GetAppointment calls the configured getAppointment function.
func (f *fakeStore) GetAppointment(ctx context.Context, id uuid.UUID) (*model.Appointment, []model.ResourceAllocation, error) {
	f.record("GetAppointment")
	if f.getAppointment == nil {
		panic("fakeStore.GetAppointment not configured")
	}
	return f.getAppointment(ctx, id)
}

// ListAppointmentsWithAllocations calls the configured
// listAppointmentsWithAllocations function.
func (f *fakeStore) ListAppointmentsWithAllocations(ctx context.Context, filter AppointmentFilter) ([]model.Appointment, []model.ResourceAllocation, error) {
	f.record("ListAppointmentsWithAllocations")
	if f.listAppointmentsWithAllocations == nil {
		panic("fakeStore.ListAppointmentsWithAllocations not configured")
	}
	return f.listAppointmentsWithAllocations(ctx, filter)
}

// CancelAppointment calls the configured cancelAppointment function.
func (f *fakeStore) CancelAppointment(ctx context.Context, id uuid.UUID) error {
	f.record("CancelAppointment")
	if f.cancelAppointment == nil {
		panic("fakeStore.CancelAppointment not configured")
	}
	return f.cancelAppointment(ctx, id)
}

// FindEligibleTechnicians calls the configured findEligibleTechnicians function.
func (f *fakeStore) FindEligibleTechnicians(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error) {
	f.record("FindEligibleTechnicians")
	if f.findEligibleTechnicians == nil {
		panic("fakeStore.FindEligibleTechnicians not configured")
	}
	return f.findEligibleTechnicians(ctx, dealershipID, serviceTypeID, w)
}

// FindEligibleServiceBays calls the configured findEligibleServiceBays function.
func (f *fakeStore) FindEligibleServiceBays(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error) {
	f.record("FindEligibleServiceBays")
	if f.findEligibleServiceBays == nil {
		panic("fakeStore.FindEligibleServiceBays not configured")
	}
	return f.findEligibleServiceBays(ctx, dealershipID, serviceTypeID, w)
}

// CreateAppointment records the invocation and calls the configured
// createAppointment function, defaulting to success when it is nil.
func (f *fakeStore) CreateAppointment(ctx context.Context, appt model.Appointment, techID, bayID uuid.UUID, timeRange string) error {
	f.record("CreateAppointment")
	f.createCalls = append(f.createCalls, createAppointmentCall{
		appointment:  appt,
		technicianID: techID,
		serviceBayID: bayID,
		timeRange:    timeRange,
	})
	if f.createAppointment == nil {
		return nil
	}
	return f.createAppointment(ctx, appt, techID, bayID, timeRange)
}

// CheckAvailability calls the configured checkAvailability function.
func (f *fakeStore) CheckAvailability(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) (bool, []uuid.UUID, []uuid.UUID, error) {
	f.record("CheckAvailability")
	if f.checkAvailability == nil {
		panic("fakeStore.CheckAvailability not configured")
	}
	return f.checkAvailability(ctx, dealershipID, serviceTypeID, w)
}

// TestServicePassesLocalValuesToStore tests that the service correctly passes local window values to store.
func TestServicePassesLocalValuesToStore(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)

	hours := []model.DealershipOperatingHours{
		{
			Weekday:   2, // Tuesday
			StartTime: model.ClockTime{Hour: 8},
			EndTime:   model.ClockTime{Hour: 18},
		},
	}

	var capturedWindow model.ScheduleWindow
	fake := &fakeStore{
		getDealership: func(ctx context.Context, id uuid.UUID) (*model.Dealership, error) {
			return &model.Dealership{ID: id, Timezone: "Europe/Berlin"}, nil
		},
		getServiceType: func(ctx context.Context, id uuid.UUID) (*model.ServiceType, error) {
			return &model.ServiceType{ID: id, DurationMinutes: 60}, nil
		},
		listOperatingHours: func(ctx context.Context, dealershipID uuid.UUID) ([]model.DealershipOperatingHours, error) {
			return hours, nil
		},
		checkAvailability: func(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) (bool, []uuid.UUID, []uuid.UUID, error) {
			capturedWindow = w
			ok := model.IsWithinOperatingHours(hours, w)
			return ok, nil, nil, nil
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

	assert.Equal(t, "08:30:00", capturedWindow.StartClock)
	assert.Equal(t, int16(2), capturedWindow.Weekday)
	assert.Equal(t, "2026-12-15", capturedWindow.Date)
	assert.Equal(t, "09:30:00", capturedWindow.EndClock)
}
