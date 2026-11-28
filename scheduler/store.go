package scheduler

import (
	"context"
	"errors"
	"fmt"
	"time"

	dbprovider "github.com/duongcongtoai/helper/db/gorm"
	"github.com/duongcongtoai/helper/scheduler/model"
	"github.com/duongcongtoai/helper/scheduler/service"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// _ is a compile-time assertion that GormStore implements service.Store.
var _ service.Store = (*GormStore)(nil)

// GormStore implements service.Store using GORM.
type GormStore struct {
	// provider resolves the session for each call, so a store used inside a
	// transaction follows the transaction carried by the context.
	provider dbprovider.Provider
}

// NewGormStore creates a new GormStore instance.
func NewGormStore(provider dbprovider.Provider) *GormStore {
	return &GormStore{provider: provider}
}

// db returns the transactional or base database session.
func (s *GormStore) db(ctx context.Context) *gorm.DB {
	return s.provider.GetDB(ctx)
}

// GetDealership retrieves dealership details by ID.
func (s *GormStore) GetDealership(ctx context.Context, id uuid.UUID) (*model.Dealership, error) {
	var dealership model.Dealership
	err := s.db(ctx).First(&dealership, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("dealership %s: %w", id, model.ErrNotFound)
		}
		return nil, fmt.Errorf("failed to get dealership: %w", err)
	}
	return &dealership, nil
}

// GetServiceType retrieves service type details by ID.
func (s *GormStore) GetServiceType(ctx context.Context, id uuid.UUID) (*model.ServiceType, error) {
	var serviceType model.ServiceType
	err := s.db(ctx).First(&serviceType, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("service type %s: %w", id, model.ErrNotFound)
		}
		return nil, fmt.Errorf("failed to get service type: %w", err)
	}
	return &serviceType, nil
}

// GetCustomer retrieves customer details by ID.
func (s *GormStore) GetCustomer(ctx context.Context, id uuid.UUID) (*model.Customer, error) {
	var customer model.Customer
	err := s.db(ctx).First(&customer, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("customer %s: %w", id, model.ErrNotFound)
		}
		return nil, fmt.Errorf("failed to get customer: %w", err)
	}
	return &customer, nil
}

// GetVehicle retrieves vehicle details by ID.
func (s *GormStore) GetVehicle(ctx context.Context, id uuid.UUID) (*model.Vehicle, error) {
	var vehicle model.Vehicle
	err := s.db(ctx).First(&vehicle, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("vehicle %s: %w", id, model.ErrNotFound)
		}
		return nil, fmt.Errorf("failed to get vehicle: %w", err)
	}
	return &vehicle, nil
}

// ListOperatingHours lists operating hours for a dealership.
func (s *GormStore) ListOperatingHours(ctx context.Context, dealershipID uuid.UUID) ([]model.DealershipOperatingHours, error) {
	var hours []model.DealershipOperatingHours
	err := s.db(ctx).Where("dealership_id = ?", dealershipID).Find(&hours).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list operating hours: %w", err)
	}
	return hours, nil
}

// ListDealerships lists available dealerships.
func (s *GormStore) ListDealerships(ctx context.Context) ([]model.Dealership, error) {
	var dealerships []model.Dealership
	err := s.db(ctx).Find(&dealerships).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list dealerships: %w", err)
	}
	return dealerships, nil
}

// ListServiceTypes lists available service types.
func (s *GormStore) ListServiceTypes(ctx context.Context) ([]model.ServiceType, error) {
	var serviceTypes []model.ServiceType
	err := s.db(ctx).Find(&serviceTypes).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list service types: %w", err)
	}
	return serviceTypes, nil
}

// GetAppointment retrieves an appointment and its resource allocations by ID.
func (s *GormStore) GetAppointment(ctx context.Context, id uuid.UUID) (*model.Appointment, []model.ResourceAllocation, error) {
	var appt model.Appointment
	err := s.db(ctx).First(&appt, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, fmt.Errorf("appointment %s: %w", id, model.ErrNotFound)
		}
		return nil, nil, fmt.Errorf("failed to get appointment: %w", err)
	}

	var allocations []model.ResourceAllocation
	err = s.db(ctx).Table("resource_allocations").
		Select("resource_allocations.*, resources.resource_type").
		Joins("JOIN resources ON resources.id = resource_allocations.resource_id").
		Where("resource_allocations.appointment_id = ?", id).
		Scan(&allocations).Error
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get resource allocations: %w", err)
	}

	return &appt, allocations, nil
}

// ListAppointmentsWithAllocations lists appointments and their resource allocations based on filter criteria.
func (s *GormStore) ListAppointmentsWithAllocations(ctx context.Context, filter service.AppointmentFilter) ([]model.Appointment, []model.ResourceAllocation, error) {
	query := s.db(ctx).Model(&model.Appointment{})
	if filter.CustomerID != nil {
		query = query.Where("customer_id = ?", *filter.CustomerID)
	}
	if filter.DealershipID != nil {
		query = query.Where("dealership_id = ?", *filter.DealershipID)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}

	var appointments []model.Appointment
	err := query.Find(&appointments).Error
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list appointments: %w", err)
	}

	if len(appointments) == 0 {
		return []model.Appointment{}, []model.ResourceAllocation{}, nil
	}

	var apptIDs []uuid.UUID
	for _, appt := range appointments {
		apptIDs = append(apptIDs, appt.ID)
	}

	var allocations []model.ResourceAllocation
	err = s.db(ctx).Table("resource_allocations").
		Select("resource_allocations.*, resources.resource_type").
		Joins("JOIN resources ON resources.id = resource_allocations.resource_id").
		Where("resource_allocations.appointment_id IN ?", apptIDs).
		Scan(&allocations).Error
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list resource allocations: %w", err)
	}

	return appointments, allocations, nil
}

// CancelAppointment cancels an appointment and its resource allocations in a
// transaction. It is idempotent: cancelling an already-cancelled appointment
// succeeds, so only an unknown id reports model.ErrNotFound.
func (s *GormStore) CancelAppointment(ctx context.Context, id uuid.UUID) error {
	return s.provider.Transaction(ctx, func(txCtx context.Context) error {
		db := s.db(txCtx)

		// No "status != 'CANCELLED'": PostgreSQL counts a row as affected even
		// when the assigned value equals the stored one, so a repeat cancel still
		// reports one affected row and stays distinguishable from an unknown id.
		result := db.Model(&model.Appointment{}).Where("id = ?", id).Update("status", "CANCELLED")
		if result.Error != nil {
			return fmt.Errorf("failed to cancel appointment: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("appointment %s: %w", id, model.ErrNotFound)
		}

		err := db.Model(&model.ResourceAllocation{}).Where("appointment_id = ?", id).Update("status", "CANCELLED").Error
		if err != nil {
			return fmt.Errorf("failed to cancel resource allocations: %w", err)
		}

		return nil
	})
}

// FindEligibleTechnicians finds technicians matching eligibility and availability constraints within a dealership-local schedule window.
//
// A technician is excluded when an ACTIVE allocation overlaps the window, or
// when a resource_unavailability row (technician leave, sickness) overlaps it.
// The unavailability window is half-open against the absolute window bounds: a
// record ending exactly at w.Start or starting exactly at w.End does not block.
func (s *GormStore) FindEligibleTechnicians(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error) {
	query := `
		SELECT DISTINCT t.resource_id
		FROM technicians t
		JOIN resources r ON r.id = t.resource_id
		JOIN technician_qualifications tq ON tq.technician_id = t.resource_id
		JOIN technician_work_schedule tws ON tws.technician_id = t.resource_id
		WHERE r.dealership_id = ?
		  AND r.status = 'ACTIVE'
		  AND tq.service_type_id = ?
		  AND (tq.valid_until IS NULL OR tq.valid_until >= ?)
		  AND tws.weekday = ?
		  AND tws.start_time <= ?::time
		  AND tws.end_time >= ?::time
		  AND NOT EXISTS (
			SELECT 1 FROM resource_allocations ra
			WHERE ra.resource_id = t.resource_id
			  AND ra.status = 'ACTIVE'
			  AND ra.time_range && tstzrange(?, ?, '[)')
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM resource_unavailability ru
			WHERE ru.resource_id = t.resource_id
			  AND ru.start_time < ?
			  AND ru.end_time > ?
		  )
		ORDER BY t.resource_id
	`

	var techIDs []uuid.UUID
	err := s.db(ctx).Raw(
		query,
		dealershipID,
		serviceTypeID,
		w.Date,
		w.Weekday,
		w.StartClock,
		w.EndClock,
		w.Start.UTC().Format(time.RFC3339Nano),
		w.End.UTC().Format(time.RFC3339Nano),
		w.End.UTC().Format(time.RFC3339Nano),
		w.Start.UTC().Format(time.RFC3339Nano),
	).Scan(&techIDs).Error

	if err != nil {
		return nil, fmt.Errorf("failed to find eligible technicians: %w", err)
	}

	return techIDs, nil
}

// FindEligibleServiceBays finds service bays matching eligibility and availability constraints within a dealership-local schedule window.
//
// A bay is excluded when an ACTIVE allocation overlaps the window, or when a
// resource_unavailability row (maintenance, blocked lift) overlaps it. The
// unavailability window is half-open against the absolute window bounds: a
// record ending exactly at w.Start or starting exactly at w.End does not block.
func (s *GormStore) FindEligibleServiceBays(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w model.ScheduleWindow) ([]uuid.UUID, error) {
	query := `
		SELECT DISTINCT sb.resource_id
		FROM service_bays sb
		JOIN resources r ON r.id = sb.resource_id
		JOIN service_bay_service_types sbst ON sbst.service_bay_id = sb.resource_id
		JOIN service_bay_work_schedule sbws ON sbws.service_bay_id = sb.resource_id
		WHERE r.dealership_id = ?
		  AND r.status = 'ACTIVE'
		  AND sbst.service_type_id = ?
		  AND sbws.weekday = ?
		  AND sbws.start_time <= ?::time
		  AND sbws.end_time >= ?::time
		  AND NOT EXISTS (
			SELECT 1 FROM resource_allocations ra
			WHERE ra.resource_id = sb.resource_id
			  AND ra.status = 'ACTIVE'
			  AND ra.time_range && tstzrange(?, ?, '[)')
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM resource_unavailability ru
			WHERE ru.resource_id = sb.resource_id
			  AND ru.start_time < ?
			  AND ru.end_time > ?
		  )
		ORDER BY sb.resource_id
	`

	var bayIDs []uuid.UUID
	err := s.db(ctx).Raw(
		query,
		dealershipID,
		serviceTypeID,
		w.Weekday,
		w.StartClock,
		w.EndClock,
		w.Start.UTC().Format(time.RFC3339Nano),
		w.End.UTC().Format(time.RFC3339Nano),
		w.End.UTC().Format(time.RFC3339Nano),
		w.Start.UTC().Format(time.RFC3339Nano),
	).Scan(&bayIDs).Error

	if err != nil {
		return nil, fmt.Errorf("failed to find eligible service bays: %w", err)
	}

	return bayIDs, nil
}

// exclusionViolationSQLSTATE is the PostgreSQL SQLSTATE for a violated exclusion
// constraint. resource_allocations.no_overlapping_resource_allocations raises it
// when two ACTIVE allocations for one resource overlap, which is the database's
// arbitration between two concurrent bookings of the same technician or bay.
const exclusionViolationSQLSTATE = "23P01"

// CreateAppointment creates an appointment and locks its resource allocations transactionally.
//
// The half-open [start,end) tstzrange literal is built here from the
// appointment's StartTime and EndTime: range syntax is a persistence detail
// and never crosses the Store boundary as a caller-supplied string.
//
// A losing concurrent booking surfaces as an exclusion-constraint violation
// (SQLSTATE 23P01) from no_overlapping_resource_allocations. That is an expected
// business outcome, so it is mapped to model.ErrConflict and every caller sees a
// 409 instead of a 500. Any other database error keeps its raw cause.
func (s *GormStore) CreateAppointment(ctx context.Context, appt model.Appointment, techID, bayID uuid.UUID) error {
	timeRange := fmt.Sprintf("[%s,%s)", appt.StartTime.UTC().Format(time.RFC3339Nano), appt.EndTime.UTC().Format(time.RFC3339Nano))
	return s.provider.Transaction(ctx, func(txCtx context.Context) error {
		db := s.db(txCtx)

		if err := db.Create(&appt).Error; err != nil {
			return fmt.Errorf("failed to create appointment record: %w", err)
		}

		allocTech := model.ResourceAllocation{
			ID:            uuid.New(),
			AppointmentID: appt.ID,
			ResourceID:    techID,
			TimeRange:     timeRange,
			Status:        "ACTIVE",
		}
		if err := db.Create(&allocTech).Error; err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == exclusionViolationSQLSTATE {
				return fmt.Errorf("resource allocation conflict: %w", model.ErrConflict)
			}
			return fmt.Errorf("failed to allocate technician resource: %w", err)
		}

		allocBay := model.ResourceAllocation{
			ID:            uuid.New(),
			AppointmentID: appt.ID,
			ResourceID:    bayID,
			TimeRange:     timeRange,
			Status:        "ACTIVE",
		}
		if err := db.Create(&allocBay).Error; err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == exclusionViolationSQLSTATE {
				return fmt.Errorf("resource allocation conflict: %w", model.ErrConflict)
			}
			return fmt.Errorf("failed to allocate service bay resource: %w", err)
		}

		return nil
	})
}
