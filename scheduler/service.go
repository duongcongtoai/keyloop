package scheduler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Service coordinates booking logic, appointment retrieval, cancellation, and availability checking.
type Service struct {
	// store is the data store for scheduler domain entities.
	store Store
}

// NewService creates a new scheduler Service.
func NewService(store Store) *Service {
	return &Service{store: store}
}

// CreateAppointment orchestrates the booking workflow and resource allocation.
func (s *Service) CreateAppointment(ctx context.Context, req CreateAppointmentRequest) (*AppointmentResponse, error) {
	// 1. Validations
	customer, err := s.store.GetCustomer(ctx, req.CustomerID)
	if err != nil {
		return nil, err
	}

	vehicle, err := s.store.GetVehicle(ctx, req.VehicleID)
	if err != nil {
		return nil, err
	}
	if vehicle.CustomerID != customer.ID {
		return nil, fmt.Errorf("%w: vehicle %s does not belong to customer %s", ErrVehicleCustomerMismatch, req.VehicleID, req.CustomerID)
	}

	dealership, err := s.store.GetDealership(ctx, req.DealershipID)
	if err != nil {
		return nil, err
	}

	serviceType, err := s.store.GetServiceType(ctx, req.ServiceTypeID)
	if err != nil {
		return nil, err
	}

	// 2. Calculate EndTime
	duration := serviceType.DurationMinutes
	endTime := req.StartTime.Add(time.Duration(duration) * time.Minute)

	// 3. Check Dealership Operating Hours
	operatingHours, err := s.store.GetDealershipOperatingHours(ctx, req.DealershipID)
	if err != nil {
		return nil, err
	}

	withinHours, err := IsWithinOperatingHours(dealership.Timezone, operatingHours, req.StartTime, endTime, duration)
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate operating hours: %w", err)
	}
	if !withinHours {
		return nil, fmt.Errorf("%w: requested interval [%s, %s) is outside operating hours for dealership %s", ErrOutsideOperatingHours, req.StartTime, endTime, req.DealershipID)
	}

	// 4. Find eligible & available Technicians and ServiceBays
	techs, err := s.store.FindEligibleTechnicians(ctx, req.DealershipID, req.ServiceTypeID, req.StartTime, endTime)
	if err != nil {
		return nil, err
	}
	if len(techs) == 0 {
		return nil, fmt.Errorf("%w: no eligible technician found", ErrNoEligibleTechnician)
	}

	bays, err := s.store.FindEligibleServiceBays(ctx, req.DealershipID, req.ServiceTypeID, req.StartTime, endTime)
	if err != nil {
		return nil, err
	}
	if len(bays) == 0 {
		return nil, fmt.Errorf("%w: no eligible service bay found", ErrNoEligibleBay)
	}

	// 6. Try candidate pairs (First Available) with retry/fallback
	var bookedTech uuid.UUID
	var bookedBay uuid.UUID
	var appt *Appointment

	booked := false
	for _, tID := range techs {
		for _, bID := range bays {
			appt = &Appointment{
				ID:              uuid.New(),
				CustomerID:      req.CustomerID,
				VehicleID:       req.VehicleID,
				DealershipID:    req.DealershipID,
				ServiceTypeID:   req.ServiceTypeID,
				StartTime:       req.StartTime,
				EndTime:         endTime,
				DurationMinutes: duration,
				Status:          "CONFIRMED",
				CreatedAt:       time.Now(),
			}

			err = s.store.CreateAppointmentWithAllocations(ctx, appt, tID, bID)
			if err == nil {
				bookedTech = tID
				bookedBay = bID
				booked = true
				break
			}
			if !errors.Is(err, ErrConflict) {
				return nil, err
			}
		}
		if booked {
			break
		}
	}

	if !booked {
		return nil, fmt.Errorf("%w: all candidate resource pairs experienced booking conflicts", ErrConflict)
	}

	return &AppointmentResponse{
		ID:              appt.ID,
		Status:          appt.Status,
		CustomerID:      appt.CustomerID,
		VehicleID:       appt.VehicleID,
		DealershipID:    appt.DealershipID,
		ServiceTypeID:   appt.ServiceTypeID,
		StartTime:       appt.StartTime,
		EndTime:         appt.EndTime,
		DurationMinutes: appt.DurationMinutes,
		Resources: AppointmentResources{
			TechnicianID: bookedTech,
			ServiceBayID: bookedBay,
		},
		CreatedAt: appt.CreatedAt,
	}, nil
}

// GetAppointment retrieves appointment details by ID.
func (s *Service) GetAppointment(ctx context.Context, id uuid.UUID) (*AppointmentResponse, error) {
	appt, allocations, err := s.store.GetAppointment(ctx, id)
	if err != nil {
		return nil, err
	}

	var techID, bayID uuid.UUID
	for _, alloc := range allocations {
		if alloc.Status != "ACTIVE" {
			continue
		}
		// We can determine resource type or assign based on allocation
		// To be robust, let's check if the resource is a technician or service bay
		// Or simply assign first as tech and second as bay based on count
		if techID == uuid.Nil {
			techID = alloc.ResourceID
		} else if bayID == uuid.Nil {
			bayID = alloc.ResourceID
		}
	}

	return &AppointmentResponse{
		ID:              appt.ID,
		Status:          appt.Status,
		CustomerID:      appt.CustomerID,
		VehicleID:       appt.VehicleID,
		DealershipID:    appt.DealershipID,
		ServiceTypeID:   appt.ServiceTypeID,
		StartTime:       appt.StartTime,
		EndTime:         appt.EndTime,
		DurationMinutes: appt.DurationMinutes,
		Resources: AppointmentResources{
			TechnicianID: techID,
			ServiceBayID: bayID,
		},
		CreatedAt: appt.CreatedAt,
	}, nil
}

// ListAppointments lists appointments matching the filter.
func (s *Service) ListAppointments(ctx context.Context, filter AppointmentFilter) ([]Appointment, error) {
	return s.store.ListAppointments(ctx, filter)
}

// CancelAppointment cancels an appointment.
func (s *Service) CancelAppointment(ctx context.Context, id uuid.UUID) error {
	return s.store.CancelAppointment(ctx, id)
}

// CheckAvailability checks resource availability for a requested time.
func (s *Service) CheckAvailability(ctx context.Context, req CheckAvailabilityRequest) (*AvailabilityResponse, error) {
	dealership, err := s.store.GetDealership(ctx, req.DealershipID)
	if err != nil {
		return nil, err
	}

	serviceType, err := s.store.GetServiceType(ctx, req.ServiceTypeID)
	if err != nil {
		return nil, err
	}

	duration := serviceType.DurationMinutes
	endTime := req.StartTime.Add(time.Duration(duration) * time.Minute)

	operatingHours, err := s.store.GetDealershipOperatingHours(ctx, req.DealershipID)
	if err != nil {
		return nil, err
	}

	withinHours, err := IsWithinOperatingHours(dealership.Timezone, operatingHours, req.StartTime, endTime, duration)
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate operating hours: %w", err)
	}

	if !withinHours {
		return &AvailabilityResponse{
			Available:       false,
			DealershipID:    req.DealershipID,
			ServiceTypeID:   req.ServiceTypeID,
			StartTime:       req.StartTime,
			EndTime:         endTime,
			DurationMinutes: duration,
			Reason:          "outside operating hours",
		}, nil
	}

	techs, err := s.store.FindEligibleTechnicians(ctx, req.DealershipID, req.ServiceTypeID, req.StartTime, endTime)
	if err != nil {
		return nil, err
	}

	bays, err := s.store.FindEligibleServiceBays(ctx, req.DealershipID, req.ServiceTypeID, req.StartTime, endTime)
	if err != nil {
		return nil, err
	}

	available := len(techs) > 0 && len(bays) > 0
	reason := ""
	if !available {
		if len(techs) == 0 && len(bays) == 0 {
			reason = "no eligible technicians or service bays available"
		} else if len(techs) == 0 {
			reason = "no eligible technicians available"
		} else {
			reason = "no eligible service bays available"
		}
	}

	return &AvailabilityResponse{
		Available:            available,
		DealershipID:         req.DealershipID,
		ServiceTypeID:        req.ServiceTypeID,
		StartTime:            req.StartTime,
		EndTime:              endTime,
		DurationMinutes:      duration,
		CandidateTechnicians: techs,
		CandidateServiceBays: bays,
		Reason:               reason,
	}, nil
}

// ListDealerships lists all dealerships.
func (s *Service) ListDealerships(ctx context.Context) ([]Dealership, error) {
	return s.store.ListDealerships(ctx)
}

// ListServiceTypes lists all service types.
func (s *Service) ListServiceTypes(ctx context.Context) ([]ServiceType, error) {
	return s.store.ListServiceTypes(ctx)
}
