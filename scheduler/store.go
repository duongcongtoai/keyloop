package scheduler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	dbprovider "github.com/duongcongtoai/helper/db/gorm"
)

// Store defines data operations for the scheduler domain.
type Store interface {
	// GetDealership retrieves a dealership by ID.
	GetDealership(ctx context.Context, id uuid.UUID) (*Dealership, error)
	// GetDealershipOperatingHours retrieves operating hours for a dealership.
	GetDealershipOperatingHours(ctx context.Context, dealershipID uuid.UUID) ([]DealershipOperatingHours, error)
	// GetCustomer retrieves a customer by ID.
	GetCustomer(ctx context.Context, id uuid.UUID) (*Customer, error)
	// GetVehicle retrieves a vehicle by ID.
	GetVehicle(ctx context.Context, id uuid.UUID) (*Vehicle, error)
	// GetServiceType retrieves a service type by ID.
	GetServiceType(ctx context.Context, id uuid.UUID) (*ServiceType, error)
	// ListDealerships lists all dealerships.
	ListDealerships(ctx context.Context) ([]Dealership, error)
	// ListServiceTypes lists all service types.
	ListServiceTypes(ctx context.Context) ([]ServiceType, error)
	// GetAppointment retrieves an appointment and its resource allocations by ID.
	GetAppointment(ctx context.Context, id uuid.UUID) (*Appointment, []ResourceAllocation, error)
	// ListAppointments lists appointments based on filter criteria.
	ListAppointments(ctx context.Context, filter AppointmentFilter) ([]Appointment, error)
	// CancelAppointment cancels an appointment and its resource allocations.
	CancelAppointment(ctx context.Context, id uuid.UUID) error
	// FindEligibleTechnicians finds technicians matching eligibility and availability constraints.
	FindEligibleTechnicians(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, startTime, endTime time.Time) ([]uuid.UUID, error)
	// FindEligibleServiceBays finds service bays matching eligibility and availability constraints.
	FindEligibleServiceBays(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, startTime, endTime time.Time) ([]uuid.UUID, error)
	// CreateAppointmentWithAllocations creates an appointment and its resource allocations atomically.
	CreateAppointmentWithAllocations(ctx context.Context, appt *Appointment, techID, bayID uuid.UUID) error
}

// GormStore implements Store using GORM and db/gorm.Provider.
type GormStore struct {
	// provider is the GORM database provider for transactions and sessions.
	provider dbprovider.Provider
}

// NewGormStore creates a new GormStore instance.
func NewGormStore(provider dbprovider.Provider) *GormStore {
	return &GormStore{provider: provider}
}

// db returns the GORM DB session for the context.
func (s *GormStore) db(ctx context.Context) *gorm.DB {
	return s.provider.GetDB(ctx)
}

// GetDealership retrieves a dealership by ID.
func (s *GormStore) GetDealership(ctx context.Context, id uuid.UUID) (*Dealership, error) {
	var d Dealership
	err := s.db(ctx).Where("id = ?", id).First(&d).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: dealership not found", ErrNotFound)
		}
		return nil, fmt.Errorf("failed to get dealership: %w", err)
	}
	return &d, nil
}

// GetDealershipOperatingHours retrieves operating hours for a dealership.
func (s *GormStore) GetDealershipOperatingHours(ctx context.Context, dealershipID uuid.UUID) ([]DealershipOperatingHours, error) {
	var hours []DealershipOperatingHours
	err := s.db(ctx).Where("dealership_id = ?", dealershipID).Find(&hours).Error
	if err != nil {
		return nil, fmt.Errorf("failed to get dealership operating hours: %w", err)
	}
	return hours, nil
}

// GetCustomer retrieves a customer by ID.
func (s *GormStore) GetCustomer(ctx context.Context, id uuid.UUID) (*Customer, error) {
	var c Customer
	err := s.db(ctx).Where("id = ?", id).First(&c).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: customer not found", ErrNotFound)
		}
		return nil, fmt.Errorf("failed to get customer: %w", err)
	}
	return &c, nil
}

// GetVehicle retrieves a vehicle by ID.
func (s *GormStore) GetVehicle(ctx context.Context, id uuid.UUID) (*Vehicle, error) {
	var v Vehicle
	err := s.db(ctx).Where("id = ?", id).First(&v).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: vehicle not found", ErrNotFound)
		}
		return nil, fmt.Errorf("failed to get vehicle: %w", err)
	}
	return &v, nil
}

// GetServiceType retrieves a service type by ID.
func (s *GormStore) GetServiceType(ctx context.Context, id uuid.UUID) (*ServiceType, error) {
	var st ServiceType
	err := s.db(ctx).Where("id = ?", id).First(&st).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: service type not found", ErrNotFound)
		}
		return nil, fmt.Errorf("failed to get service type: %w", err)
	}
	return &st, nil
}

// ListDealerships lists all dealerships.
func (s *GormStore) ListDealerships(ctx context.Context) ([]Dealership, error) {
	var dealerships []Dealership
	err := s.db(ctx).Find(&dealerships).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list dealerships: %w", err)
	}
	return dealerships, nil
}

// ListServiceTypes lists all service types.
func (s *GormStore) ListServiceTypes(ctx context.Context) ([]ServiceType, error) {
	var serviceTypes []ServiceType
	err := s.db(ctx).Find(&serviceTypes).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list service types: %w", err)
	}
	return serviceTypes, nil
}

// GetAppointment retrieves an appointment and its resource allocations by ID.
func (s *GormStore) GetAppointment(ctx context.Context, id uuid.UUID) (*Appointment, []ResourceAllocation, error) {
	var appt Appointment
	err := s.db(ctx).Where("id = ?", id).First(&appt).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, fmt.Errorf("%w: appointment not found", ErrNotFound)
		}
		return nil, nil, fmt.Errorf("failed to get appointment: %w", err)
	}

	var allocations []ResourceAllocation
	err = s.db(ctx).Where("appointment_id = ?", id).Find(&allocations).Error
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get resource allocations: %w", err)
	}

	return &appt, allocations, nil
}

// ListAppointments lists appointments based on filter criteria.
func (s *GormStore) ListAppointments(ctx context.Context, filter AppointmentFilter) ([]Appointment, error) {
	query := s.db(ctx).Model(&Appointment{})
	if filter.CustomerID != nil {
		query = query.Where("customer_id = ?", *filter.CustomerID)
	}
	if filter.DealershipID != nil {
		query = query.Where("dealership_id = ?", *filter.DealershipID)
	}
	if filter.Status != nil {
		query = query.Where("status = ?", *filter.Status)
	}

	var appointments []Appointment
	err := query.Find(&appointments).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list appointments: %w", err)
	}
	return appointments, nil
}

// CancelAppointment cancels an appointment and its resource allocations in a transaction.
func (s *GormStore) CancelAppointment(ctx context.Context, id uuid.UUID) error {
	return s.provider.Transaction(ctx, func(txCtx context.Context) error {
		tx := s.db(txCtx)
		var appt Appointment
		if err := tx.Where("id = ?", id).First(&appt).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: appointment not found", ErrNotFound)
			}
			return fmt.Errorf("failed to find appointment: %w", err)
		}

		if appt.Status == "CANCELLED" {
			return nil
		}

		if err := tx.Model(&Appointment{}).Where("id = ?", id).Update("status", "CANCELLED").Error; err != nil {
			return fmt.Errorf("failed to update appointment status: %w", err)
		}

		if err := tx.Model(&ResourceAllocation{}).Where("appointment_id = ?", id).Update("status", "CANCELLED").Error; err != nil {
			return fmt.Errorf("failed to update resource allocations status: %w", err)
		}

		return nil
	})
}

// FindEligibleTechnicians finds technicians matching eligibility and availability constraints.
func (s *GormStore) FindEligibleTechnicians(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, startTime, endTime time.Time) ([]uuid.UUID, error) {
	weekday := int16(startTime.Weekday())
	if weekday == 0 {
		weekday = 7 // Sunday = 7 in our schema (Monday=1...Sunday=7)
	}

	timeStartOnly := startTime.Format("15:04:05")
	timeEndOnly := endTime.Format("15:04:05")
	dateOnly := startTime.Format("2006-01-02")

	query := `
		SELECT t.resource_id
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
			SELECT 1 FROM resource_unavailability ru
			WHERE ru.resource_id = t.resource_id
			  AND ru.start_time < ?
			  AND ru.end_time > ?
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM resource_allocations ra
			WHERE ra.resource_id = t.resource_id
			  AND ra.status = 'ACTIVE'
			  AND ra.time_range && tstzrange(?, ?, '[)')
		  )
	`

	var techIDs []uuid.UUID
	err := s.db(ctx).Raw(
		query,
		dealershipID,
		serviceTypeID,
		dateOnly,
		weekday,
		timeStartOnly,
		timeEndOnly,
		endTime,
		startTime,
		startTime,
		endTime,
	).Scan(&techIDs).Error

	if err != nil {
		return nil, fmt.Errorf("failed to find eligible technicians: %w", err)
	}
	return techIDs, nil
}

// FindEligibleServiceBays finds service bays matching eligibility and availability constraints.
func (s *GormStore) FindEligibleServiceBays(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, startTime, endTime time.Time) ([]uuid.UUID, error) {
	weekday := int16(startTime.Weekday())
	if weekday == 0 {
		weekday = 7
	}

	timeStartOnly := startTime.Format("15:04:05")
	timeEndOnly := endTime.Format("15:04:05")

	query := `
		SELECT sb.resource_id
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
			SELECT 1 FROM resource_unavailability ru
			WHERE ru.resource_id = sb.resource_id
			  AND ru.start_time < ?
			  AND ru.end_time > ?
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM resource_allocations ra
			WHERE ra.resource_id = sb.resource_id
			  AND ra.status = 'ACTIVE'
			  AND ra.time_range && tstzrange(?, ?, '[)')
		  )
	`

	var bayIDs []uuid.UUID
	err := s.db(ctx).Raw(
		query,
		dealershipID,
		serviceTypeID,
		weekday,
		timeStartOnly,
		timeEndOnly,
		endTime,
		startTime,
		startTime,
		endTime,
	).Scan(&bayIDs).Error

	if err != nil {
		return nil, fmt.Errorf("failed to find eligible service bays: %w", err)
	}
	return bayIDs, nil
}

// CreateAppointmentWithAllocations creates an appointment and its resource allocations atomically.
func (s *GormStore) CreateAppointmentWithAllocations(ctx context.Context, appt *Appointment, techID, bayID uuid.UUID) error {
	return s.provider.Transaction(ctx, func(txCtx context.Context) error {
		tx := s.db(txCtx)
		if appt.ID == uuid.Nil {
			appt.ID = uuid.New()
		}
		if appt.CreatedAt.IsZero() {
			appt.CreatedAt = time.Now()
		}
		if appt.Status == "" {
			appt.Status = "CONFIRMED"
		}

		if err := tx.Create(appt).Error; err != nil {
			return fmt.Errorf("failed to create appointment: %w", err)
		}

		timeRangeStr := fmt.Sprintf("[%s,%s)", appt.StartTime.Format(time.RFC3339Nano), appt.EndTime.Format(time.RFC3339Nano))

		allocTech := ResourceAllocation{
			ID:            uuid.New(),
			AppointmentID: appt.ID,
			ResourceID:    techID,
			TimeRange:     timeRangeStr,
			Status:        "ACTIVE",
		}

		allocBay := ResourceAllocation{
			ID:            uuid.New(),
			AppointmentID: appt.ID,
			ResourceID:    bayID,
			TimeRange:     timeRangeStr,
			Status:        "ACTIVE",
		}

		if err := tx.Create(&allocTech).Error; err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23P01" {
				return fmt.Errorf("%w: exclusion constraint violation for technician", ErrConflict)
			}
			return fmt.Errorf("failed to allocate technician: %w", err)
		}

		if err := tx.Create(&allocBay).Error; err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23P01" {
				return fmt.Errorf("%w: exclusion constraint violation for service bay", ErrConflict)
			}
			return fmt.Errorf("failed to allocate service bay: %w", err)
		}

		return nil
	})
}
