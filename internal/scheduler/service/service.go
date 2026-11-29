package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/duongcongtoai/keyloop/tracing"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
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
	// logger records every error the service catches from a store call or a
	// domain constructor, so a failure is visible before it is returned.
	logger zerolog.Logger
}

// NewBooking creates a new Booking service instance with the given store and
// logger. The logger receives one Debug event for every error the service
// catches, tagged with the method and the identifiers of the failed call.
func NewBooking(store Store, logger zerolog.Logger) *Booking {
	return &Booking{store: store, logger: logger}
}

// CheckAvailability checks if a service slot is available at a dealership.
//
// The results are named so the deferred counter sees the final outcome:
// availability_checks_total is incremented exactly once per call with the
// decided availability, and a call that fails before deciding counts as
// unavailable rather than being skipped.
func (s *Booking) CheckAvailability(ctx context.Context, req CheckAvailabilityRequest) (resp *AvailabilityResponse, err error) {
	ctx, span := tracer.Start(ctx, "Booking.CheckAvailability")
	defer span.End()

	defer func() {
		available := err == nil && resp != nil && resp.Available
		availabilityChecksTotal.WithLabelValues(boolLabel(available)).Inc()
	}()

	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "Booking.CheckAvailability").
		Str("dealership_id", req.DealershipID.String()).
		Str("service_type_id", req.ServiceTypeID.String()).
		Time("start_time", req.StartTime).
		Logger()

	span.SetAttributes(
		attribute.String("dealership_id", req.DealershipID.String()),
		attribute.String("service_type_id", req.ServiceTypeID.String()),
		attribute.String("start_time", req.StartTime.Format(time.RFC3339Nano)),
	)

	dealership, err := s.store.GetDealership(ctx, req.DealershipID)
	if err != nil {
		log.Debug().Err(err).Msg("get dealership failed")
		recordFault(span, err)
		return nil, err
	}

	serviceType, err := s.store.GetServiceType(ctx, req.ServiceTypeID)
	if err != nil {
		log.Debug().Err(err).Msg("get service type failed")
		recordFault(span, err)
		return nil, err
	}

	endTime := req.StartTime.Add(time.Duration(serviceType.DurationMinutes) * time.Minute)

	w, err := model.NewScheduleWindow(dealership.Timezone, req.StartTime, endTime)
	if err != nil {
		log.Debug().Err(err).Msg("create schedule window failed")
		return nil, fmt.Errorf("%w: failed to create schedule window: %v", model.ErrInvalidInput, err)
	}

	operatingHours, err := s.store.ListOperatingHours(ctx, req.DealershipID)
	if err != nil {
		log.Debug().Err(err).Msg("list operating hours failed")
		recordFault(span, err)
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
		log.Debug().Err(err).Msg("find eligible technicians failed")
		recordFault(span, err)
		return nil, err
	}

	searchStart = time.Now()
	bayIDs, err := s.store.FindEligibleServiceBays(ctx, req.DealershipID, req.ServiceTypeID, w)
	allocationSearchDuration.WithLabelValues(lookupBay).Observe(time.Since(searchStart).Seconds())
	if err != nil {
		log.Debug().Err(err).Msg("find eligible service bays failed")
		recordFault(span, err)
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
	ctx, span := tracer.Start(ctx, "Booking.CreateAppointment")
	defer span.End()

	defer func() {
		appointmentsTotal.WithLabelValues(resultLabel(err), appointmentReason(err)).Inc()
	}()

	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "Booking.CreateAppointment").
		Str("dealership_id", req.DealershipID.String()).
		Str("service_type_id", req.ServiceTypeID.String()).
		Str("customer_id", req.CustomerID.String()).
		Time("start_time", req.StartTime).
		Logger()

	span.SetAttributes(
		attribute.String("dealership_id", req.DealershipID.String()),
		attribute.String("service_type_id", req.ServiceTypeID.String()),
		attribute.String("customer_id", req.CustomerID.String()),
		attribute.String("start_time", req.StartTime.Format(time.RFC3339Nano)),
	)

	dealership, err := s.store.GetDealership(ctx, req.DealershipID)
	if err != nil {
		log.Debug().Err(err).Msg("get dealership failed")
		recordFault(span, err)
		return nil, err
	}

	serviceType, err := s.store.GetServiceType(ctx, req.ServiceTypeID)
	if err != nil {
		log.Debug().Err(err).Msg("get service type failed")
		recordFault(span, err)
		return nil, err
	}

	_, err = s.store.GetCustomer(ctx, req.CustomerID)
	if err != nil {
		log.Debug().Err(err).Msg("get customer failed")
		recordFault(span, err)
		return nil, err
	}

	vehicle, err := s.store.GetVehicle(ctx, req.VehicleID)
	if err != nil {
		log.Debug().
			Str("vehicle_id", req.VehicleID.String()).
			Err(err).
			Msg("get vehicle failed")
		recordFault(span, err)
		return nil, err
	}

	if vehicle.CustomerID != req.CustomerID {
		return nil, model.ErrVehicleCustomerMismatch
	}

	endTime := req.StartTime.Add(time.Duration(serviceType.DurationMinutes) * time.Minute)

	w, err := model.NewScheduleWindow(dealership.Timezone, req.StartTime, endTime)
	if err != nil {
		log.Debug().Err(err).Msg("create schedule window failed")
		return nil, fmt.Errorf("%w: failed to create schedule window: %v", model.ErrInvalidInput, err)
	}

	operatingHours, err := s.store.ListOperatingHours(ctx, req.DealershipID)
	if err != nil {
		log.Debug().Err(err).Msg("list operating hours failed")
		recordFault(span, err)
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
		log.Debug().Err(err).Msg("find eligible technicians failed")
		recordFault(span, err)
		return nil, err
	}

	searchStart = time.Now()
	bayIDs, err := s.store.FindEligibleServiceBays(ctx, req.DealershipID, req.ServiceTypeID, w)
	allocationSearchDuration.WithLabelValues(lookupBay).Observe(time.Since(searchStart).Seconds())
	if err != nil {
		log.Debug().Err(err).Msg("find eligible service bays failed")
		recordFault(span, err)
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
	attempt := 0
	for _, techID := range techIDs {
		for _, bayID := range bayIDs {
			attempt++
			attemptAppt := appt
			attemptAppt.ID = uuid.New()
			span.AddEvent("attempt", trace.WithAttributes(
				attribute.Int("keyloop.attempt", attempt),
				attribute.String("technician_id", techID.String()),
				attribute.String("service_bay_id", bayID.String()),
			))
			if err := s.store.CreateAppointment(ctx, attemptAppt, techID, bayID); err != nil {
				if !errors.Is(err, model.ErrConflict) {
					log.Debug().
						Int("attempt", attempt).
						Str("technician_id", techID.String()).
						Str("service_bay_id", bayID.String()).
						Err(err).
						Msg("create appointment failed")
					recordFault(span, err)
					return nil, err
				}
				span.AddEvent("conflict")
				log.Debug().
					Int("attempt", attempt).
					Str("technician_id", techID.String()).
					Str("service_bay_id", bayID.String()).
					Msg("resource pair conflicted")
				lastErr = err
				continue
			}
			span.SetAttributes(
				attribute.String("keyloop.outcome", outcomeSuccess),
				attribute.Int("keyloop.attempts", attempt),
			)
			response := newAppointmentResponse(attemptAppt, techID, bayID)
			return &response, nil
		}
	}
	span.SetAttributes(
		attribute.String("keyloop.outcome", outcomeConflict),
		attribute.Int("keyloop.attempts", attempt),
	)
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
	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "Booking.GetAppointment").
		Str("appointment_id", id.String()).
		Logger()

	appt, allocations, err := s.store.GetAppointment(ctx, id)
	if err != nil {
		log.Debug().Err(err).Msg("get appointment failed")
		return nil, err
	}

	technicianID, serviceBayID, err := resourcesFromAllocations(appt.ID, allocations)
	if err != nil {
		log.Debug().Err(err).Msg("resources from allocations failed")
		return nil, err
	}

	response := newAppointmentResponse(*appt, technicianID, serviceBayID)
	return &response, nil
}

// ListAppointments lists appointments matching the filter with resource allocations.
func (s *Booking) ListAppointments(ctx context.Context, filter model.AppointmentFilter) ([]AppointmentResponse, error) {
	c := tracing.WithTrace(ctx, s.logger).With().Str("func", "Booking.ListAppointments")
	if filter.CustomerID != nil {
		c = c.Str("customer_id", filter.CustomerID.String())
	}
	if filter.DealershipID != nil {
		c = c.Str("dealership_id", filter.DealershipID.String())
	}
	if filter.Status != "" {
		c = c.Str("status", filter.Status)
	}
	log := c.Logger()

	appointments, allocations, err := s.store.ListAppointmentsWithAllocations(ctx, filter)
	if err != nil {
		log.Debug().Err(err).Msg("list appointments failed")
		return nil, err
	}

	return newAppointmentResponses(appointments, allocations)
}

// CancelAppointment cancels an appointment. The named result exists for the
// deferred counter: cancellations_total records one increment per call.
func (s *Booking) CancelAppointment(ctx context.Context, id uuid.UUID) (err error) {
	ctx, span := tracer.Start(ctx, "Booking.CancelAppointment")
	defer span.End()

	defer func() {
		cancellationsTotal.WithLabelValues(resultLabel(err)).Inc()
	}()

	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "Booking.CancelAppointment").
		Str("appointment_id", id.String()).
		Logger()

	span.SetAttributes(attribute.String("appointment_id", id.String()))

	_, _, err = s.store.GetAppointment(ctx, id)
	if err != nil {
		log.Debug().Err(err).Msg("get appointment failed")
		recordFault(span, err)
		return err
	}

	err = s.store.CancelAppointment(ctx, id)
	recordFault(span, err)
	return err
}

// ListDealerships lists available dealerships. The returned slice is always
// non-nil so an empty result encodes as "[]" instead of "null".
func (s *Booking) ListDealerships(ctx context.Context) ([]DealershipResponse, error) {
	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "Booking.ListDealerships").
		Logger()

	dealerships, err := s.store.ListDealerships(ctx)
	if err != nil {
		log.Debug().Err(err).Msg("list dealerships failed")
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
	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "Booking.ListServiceTypes").
		Logger()

	serviceTypes, err := s.store.ListServiceTypes(ctx)
	if err != nil {
		log.Debug().Err(err).Msg("list service types failed")
		return nil, err
	}

	responses := make([]ServiceTypeResponse, 0, len(serviceTypes))
	for _, serviceType := range serviceTypes {
		responses = append(responses, newServiceTypeResponse(serviceType))
	}
	return responses, nil
}
