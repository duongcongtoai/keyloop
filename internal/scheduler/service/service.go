package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/google/uuid"
)

// Store defines the persistence and lookup operations required by the booking service.
type Store interface {
	// GetDealership retrieves dealership details by ID.
	GetDealership(ctx context.Context, id uuid.UUID) (*model.Dealership, error)
	// GetServiceType retrieves service type details by ID.
	GetServiceType(ctx context.Context, id uuid.UUID) (*model.ServiceType, error)
	// GetCustomer retrieves customer details by ID.
	GetCustomer(ctx context.Context, id uuid.UUID) (*model.Customer, error)
	// GetVehicle retrieves vehicle details by ID.
	GetVehicle(ctx context.Context, id uuid.UUID) (*model.Vehicle, error)
	// ListOperatingHours lists operating hours for a dealership.
	ListOperatingHours(ctx context.Context, dealershipID uuid.UUID) ([]model.DealershipOperatingHours, error)
	// ListDealerships lists available dealerships.
	ListDealerships(ctx context.Context) ([]model.Dealership, error)
	// ListServiceTypes lists available service types.
	ListServiceTypes(ctx context.Context) ([]model.ServiceType, error)
	// GetAppointment retrieves an appointment and its resource allocations by ID.
	GetAppointment(ctx context.Context, id uuid.UUID) (*model.Appointment, []model.ResourceAllocation, error)
	// ListAppointmentsWithAllocations lists appointments and their resource allocations based on filter criteria.
	ListAppointmentsWithAllocations(ctx context.Context, filter model.AppointmentFilter) ([]model.Appointment, []model.ResourceAllocation, error)
	// CancelAppointment cancels an appointment and its resource allocations.
	CancelAppointment(ctx context.Context, id uuid.UUID) error
	// FindEligibleTechnicians finds technicians matching eligibility and availability constraints.
	FindEligibleTechnicians(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error)
	// FindEligibleServiceBays finds service bays matching eligibility and availability constraints.
	FindEligibleServiceBays(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error)
	// CreateAppointment creates an appointment and locks its resource
	// allocations. The adapter derives any storage-specific time-range
	// representation from appt.StartTime and appt.EndTime; callers pass only
	// domain values.
	CreateAppointment(ctx context.Context, appt model.Appointment, techID, bayID uuid.UUID) error
}

// Booking provides business logic for appointment scheduling and availability.
type Booking struct {
	// store is the persistence store used by Booking.
	store Store
}

// NewBooking creates a new Booking service instance with the given store.
func NewBooking(store Store) *Booking {
	return &Booking{store: store}
}

// CheckAvailability checks if a service slot is available at a dealership.
//
// The results are named so the deferred counter sees the final outcome:
// availability_checks_total is incremented exactly once per call with the
// decided availability, and a call that fails before deciding counts as
// unavailable rather than being skipped.
func (s *Booking) CheckAvailability(ctx context.Context, req CheckAvailabilityRequest) (resp *AvailabilityResponse, err error) {
	defer func() {
		available := err == nil && resp != nil && resp.Available
		availabilityChecksTotal.WithLabelValues(boolLabel(available)).Inc()
	}()

	dealership, err := s.store.GetDealership(ctx, req.DealershipID)
	if err != nil {
		return nil, err
	}

	serviceType, err := s.store.GetServiceType(ctx, req.ServiceTypeID)
	if err != nil {
		return nil, err
	}

	endTime := req.StartTime.Add(time.Duration(serviceType.DurationMinutes) * time.Minute)

	w, err := model.NewScheduleWindow(dealership.Timezone, req.StartTime, endTime)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to create schedule window: %v", model.ErrInvalidInput, err)
	}

	operatingHours, err := s.store.ListOperatingHours(ctx, req.DealershipID)
	if err != nil {
		return nil, err
	}

	if !model.IsWithinOperatingHours(operatingHours, w) {
		response := newAvailabilityResponse(
			false,
			req.DealershipID,
			req.ServiceTypeID,
			req.StartTime,
			endTime,
			serviceType.DurationMinutes,
			nil,
			nil,
			"Requested time is outside dealership operating hours",
		)
		return &response, nil
	}

	// The availability rule lives here in the service: a slot is available
	// only when both candidate lists are non-empty. Technicians are looked up
	// first, then service bays, so a technician-query failure surfaces before
	// the bay query runs.
	searchStart := time.Now()
	techIDs, err := s.store.FindEligibleTechnicians(ctx, req.DealershipID, req.ServiceTypeID, w)
	allocationSearchDuration.WithLabelValues(lookupTechnician).Observe(time.Since(searchStart).Seconds())
	if err != nil {
		return nil, err
	}

	searchStart = time.Now()
	bayIDs, err := s.store.FindEligibleServiceBays(ctx, req.DealershipID, req.ServiceTypeID, w)
	allocationSearchDuration.WithLabelValues(lookupBay).Observe(time.Since(searchStart).Seconds())
	if err != nil {
		return nil, err
	}

	available := len(techIDs) > 0 && len(bayIDs) > 0

	var reason string
	if !available {
		if len(techIDs) == 0 && len(bayIDs) == 0 {
			reason = "No eligible technicians or service bays available for the requested time slot"
		} else if len(techIDs) == 0 {
			reason = "No eligible technicians available for the requested time slot"
		} else {
			reason = "No eligible service bays available for the requested time slot"
		}
	}

	response := newAvailabilityResponse(
		available,
		req.DealershipID,
		req.ServiceTypeID,
		req.StartTime,
		endTime,
		serviceType.DurationMinutes,
		techIDs,
		bayIDs,
		reason,
	)
	return &response, nil
}

// CreateAppointment creates a new appointment if resources are available and within operating hours.
//
// The results are named so the deferred counter sees the final outcome:
// appointments_total records one increment per call, labelled with the result
// and the classified failure reason.
func (s *Booking) CreateAppointment(ctx context.Context, req CreateAppointmentRequest) (resp *AppointmentResponse, err error) {
	defer func() {
		appointmentsTotal.WithLabelValues(resultLabel(err), appointmentReason(err)).Inc()
	}()

	dealership, err := s.store.GetDealership(ctx, req.DealershipID)
	if err != nil {
		return nil, err
	}

	serviceType, err := s.store.GetServiceType(ctx, req.ServiceTypeID)
	if err != nil {
		return nil, err
	}

	_, err = s.store.GetCustomer(ctx, req.CustomerID)
	if err != nil {
		return nil, err
	}

	vehicle, err := s.store.GetVehicle(ctx, req.VehicleID)
	if err != nil {
		return nil, err
	}

	if vehicle.CustomerID != req.CustomerID {
		return nil, model.ErrVehicleCustomerMismatch
	}

	endTime := req.StartTime.Add(time.Duration(serviceType.DurationMinutes) * time.Minute)

	w, err := model.NewScheduleWindow(dealership.Timezone, req.StartTime, endTime)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to create schedule window: %v", model.ErrInvalidInput, err)
	}

	operatingHours, err := s.store.ListOperatingHours(ctx, req.DealershipID)
	if err != nil {
		return nil, err
	}

	if !model.IsWithinOperatingHours(operatingHours, w) {
		return nil, model.ErrOutsideOperatingHours
	}

	// Read the candidate lists through the same two store calls the
	// availability endpoint composes; the service decides bookability from the
	// list contents.
	searchStart := time.Now()
	techIDs, err := s.store.FindEligibleTechnicians(ctx, req.DealershipID, req.ServiceTypeID, w)
	allocationSearchDuration.WithLabelValues(lookupTechnician).Observe(time.Since(searchStart).Seconds())
	if err != nil {
		return nil, err
	}

	searchStart = time.Now()
	bayIDs, err := s.store.FindEligibleServiceBays(ctx, req.DealershipID, req.ServiceTypeID, w)
	allocationSearchDuration.WithLabelValues(lookupBay).Observe(time.Since(searchStart).Seconds())
	if err != nil {
		return nil, err
	}

	if len(techIDs) == 0 && len(bayIDs) == 0 {
		return nil, model.ErrConflict
	}
	if len(techIDs) == 0 {
		return nil, model.ErrNoEligibleTechnician
	}
	if len(bayIDs) == 0 {
		return nil, model.ErrNoEligibleBay
	}

	appt := model.Appointment{
		CustomerID:      req.CustomerID,
		VehicleID:       req.VehicleID,
		DealershipID:    req.DealershipID,
		ServiceTypeID:   req.ServiceTypeID,
		StartTime:       req.StartTime,
		EndTime:         endTime,
		DurationMinutes: serviceType.DurationMinutes,
		Status:          "CONFIRMED",
		CreatedAt:       time.Now(),
	}

	// The eligibility reads return a snapshot; a concurrent booking can claim
	// a pair between that read and the write, and the exclusion constraint
	// arbitrates it. So walk every candidate (technician, service bay) pair
	// and only give up once all of them conflict. Each attempt carries a fresh
	// ID because the losing transaction rolled back and left no row behind.
	var lastErr error
	for _, techID := range techIDs {
		for _, bayID := range bayIDs {
			attempt := appt
			attempt.ID = uuid.New()
			if err := s.store.CreateAppointment(ctx, attempt, techID, bayID); err != nil {
				if !errors.Is(err, model.ErrConflict) {
					return nil, err
				}
				lastErr = err
				continue
			}
			response := newAppointmentResponse(attempt, techID, bayID)
			return &response, nil
		}
	}
	return nil, fmt.Errorf("%w: every candidate resource pair conflicted: %v", model.ErrConflict, lastErr)
}

// resourcesFromAllocations maps ACTIVE resource allocations to the allocated
// technician and service bay IDs. The first ACTIVE allocation of each resource
// type wins; it is not an error for a type to be absent, in which case the
// corresponding ID stays uuid.Nil.
func resourcesFromAllocations(apptID uuid.UUID, allocations []model.ResourceAllocation) (technicianID uuid.UUID, serviceBayID uuid.UUID, err error) {
	for _, alloc := range allocations {
		if alloc.Status != "ACTIVE" {
			continue
		}
		switch alloc.ResourceType {
		case "TECHNICIAN":
			if technicianID == uuid.Nil {
				technicianID = alloc.ResourceID
			}
		case "SERVICE_BAY":
			if serviceBayID == uuid.Nil {
				serviceBayID = alloc.ResourceID
			}
		default:
			return uuid.Nil, uuid.Nil, fmt.Errorf("appointment %s has allocation with unknown or empty resource type %q", apptID, alloc.ResourceType)
		}
	}
	return technicianID, serviceBayID, nil
}

// GetAppointment retrieves appointment details by ID.
func (s *Booking) GetAppointment(ctx context.Context, id uuid.UUID) (*AppointmentResponse, error) {
	appt, allocations, err := s.store.GetAppointment(ctx, id)
	if err != nil {
		return nil, err
	}

	technicianID, serviceBayID, err := resourcesFromAllocations(appt.ID, allocations)
	if err != nil {
		return nil, err
	}

	response := newAppointmentResponse(*appt, technicianID, serviceBayID)
	return &response, nil
}

// ListAppointments lists appointments matching the filter with resource allocations.
func (s *Booking) ListAppointments(ctx context.Context, filter model.AppointmentFilter) ([]AppointmentResponse, error) {
	appointments, allocations, err := s.store.ListAppointmentsWithAllocations(ctx, filter)
	if err != nil {
		return nil, err
	}

	return newAppointmentResponses(appointments, allocations)
}

// CancelAppointment cancels an appointment. The named result exists for the
// deferred counter: cancellations_total records one increment per call.
func (s *Booking) CancelAppointment(ctx context.Context, id uuid.UUID) (err error) {
	defer func() {
		cancellationsTotal.WithLabelValues(resultLabel(err)).Inc()
	}()

	_, _, err = s.store.GetAppointment(ctx, id)
	if err != nil {
		return err
	}
	return s.store.CancelAppointment(ctx, id)
}

// ListDealerships lists available dealerships. The returned slice is always
// non-nil so an empty result encodes as "[]" instead of "null".
func (s *Booking) ListDealerships(ctx context.Context) ([]DealershipResponse, error) {
	dealerships, err := s.store.ListDealerships(ctx)
	if err != nil {
		return nil, err
	}

	responses := make([]DealershipResponse, 0, len(dealerships))
	for _, dealership := range dealerships {
		responses = append(responses, newDealershipResponse(dealership))
	}
	return responses, nil
}

// ListServiceTypes lists available service types. The returned slice is
// always non-nil so an empty result encodes as "[]" instead of "null".
func (s *Booking) ListServiceTypes(ctx context.Context) ([]ServiceTypeResponse, error) {
	serviceTypes, err := s.store.ListServiceTypes(ctx)
	if err != nil {
		return nil, err
	}

	responses := make([]ServiceTypeResponse, 0, len(serviceTypes))
	for _, serviceType := range serviceTypes {
		responses = append(responses, newServiceTypeResponse(serviceType))
	}
	return responses, nil
}
