package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	dbprovider "github.com/duongcongtoai/keyloop/db/gorm"
	"github.com/duongcongtoai/keyloop/tracing"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/attribute"
	"gorm.io/gorm"
)

// GormStore is the GORM-backed repository for the scheduling domain. It
// satisfies the service.Store port structurally; the compile-time assertion
// lives in the composition root, because model must not import service.
type GormStore struct {
	// provider resolves the session for each call, so a store used inside a
	// transaction follows the transaction carried by the context.
	provider dbprovider.Provider
	// logger records every query error with the identifiers of the call, so a
	// failure is visible before it is wrapped and returned.
	logger zerolog.Logger
}

// NewGormStore creates a new GormStore instance. The logger receives one
// Debug event for every query error, tagged with the method and the
// identifiers of the failed call.
func NewGormStore(provider dbprovider.Provider, logger zerolog.Logger) *GormStore {
	return &GormStore{provider: provider, logger: logger}
}

// db returns the transactional or base database session.
func (s *GormStore) db(ctx context.Context) *gorm.DB {
	return s.provider.GetDB(ctx)
}

// GetDealership retrieves dealership details by ID.
func (s *GormStore) GetDealership(ctx context.Context, id uuid.UUID) (*Dealership, error) {
	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.GetDealership").
		Str("dealership_id", id.String()).
		Logger()

	var dealership Dealership
	err := s.db(ctx).First(&dealership, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("dealership %s: %w", id, ErrNotFound)
		}
		log.Debug().Err(err).Msg("get dealership failed")
		return nil, fmt.Errorf("failed to get dealership: %w", err)
	}
	return &dealership, nil
}

// GetServiceType retrieves service type details by ID.
func (s *GormStore) GetServiceType(ctx context.Context, id uuid.UUID) (*ServiceType, error) {
	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.GetServiceType").
		Str("service_type_id", id.String()).
		Logger()

	var serviceType ServiceType
	err := s.db(ctx).First(&serviceType, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("service type %s: %w", id, ErrNotFound)
		}
		log.Debug().Err(err).Msg("get service type failed")
		return nil, fmt.Errorf("failed to get service type: %w", err)
	}
	return &serviceType, nil
}

// GetCustomer retrieves customer details by ID.
func (s *GormStore) GetCustomer(ctx context.Context, id uuid.UUID) (*Customer, error) {
	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.GetCustomer").
		Str("customer_id", id.String()).
		Logger()

	var customer Customer
	err := s.db(ctx).First(&customer, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("customer %s: %w", id, ErrNotFound)
		}
		log.Debug().Err(err).Msg("get customer failed")
		return nil, fmt.Errorf("failed to get customer: %w", err)
	}
	return &customer, nil
}

// GetVehicle retrieves vehicle details by ID.
func (s *GormStore) GetVehicle(ctx context.Context, id uuid.UUID) (*Vehicle, error) {
	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.GetVehicle").
		Str("vehicle_id", id.String()).
		Logger()

	var vehicle Vehicle
	err := s.db(ctx).First(&vehicle, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("vehicle %s: %w", id, ErrNotFound)
		}
		log.Debug().Err(err).Msg("get vehicle failed")
		return nil, fmt.Errorf("failed to get vehicle: %w", err)
	}
	return &vehicle, nil
}

// ListOperatingHours lists operating hours for a dealership.
func (s *GormStore) ListOperatingHours(ctx context.Context, dealershipID uuid.UUID) ([]DealershipOperatingHours, error) {
	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.ListOperatingHours").
		Str("dealership_id", dealershipID.String()).
		Logger()

	var hours []DealershipOperatingHours
	err := s.db(ctx).Where("dealership_id = ?", dealershipID).Find(&hours).Error
	if err != nil {
		log.Debug().Err(err).Msg("list operating hours failed")
		return nil, fmt.Errorf("failed to list operating hours: %w", err)
	}
	return hours, nil
}

// ListDealerships lists available dealerships.
func (s *GormStore) ListDealerships(ctx context.Context) ([]Dealership, error) {
	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.ListDealerships").
		Logger()

	var dealerships []Dealership
	err := s.db(ctx).Find(&dealerships).Error
	if err != nil {
		log.Debug().Err(err).Msg("list dealerships failed")
		return nil, fmt.Errorf("failed to list dealerships: %w", err)
	}
	return dealerships, nil
}

// ListServiceTypes lists available service types.
func (s *GormStore) ListServiceTypes(ctx context.Context) ([]ServiceType, error) {
	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.ListServiceTypes").
		Logger()

	var serviceTypes []ServiceType
	err := s.db(ctx).Find(&serviceTypes).Error
	if err != nil {
		log.Debug().Err(err).Msg("list service types failed")
		return nil, fmt.Errorf("failed to list service types: %w", err)
	}
	return serviceTypes, nil
}

// GetAppointment retrieves an appointment and its resource allocations by ID.
func (s *GormStore) GetAppointment(ctx context.Context, id uuid.UUID) (*Appointment, []ResourceAllocation, error) {
	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.GetAppointment").
		Str("appointment_id", id.String()).
		Logger()

	var appt Appointment
	err := s.db(ctx).First(&appt, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, fmt.Errorf("appointment %s: %w", id, ErrNotFound)
		}
		log.Debug().Err(err).Msg("get appointment failed")
		return nil, nil, fmt.Errorf("failed to get appointment: %w", err)
	}

	var allocations []ResourceAllocation
	err = s.db(ctx).Table("resource_allocations").
		Select("resource_allocations.*, resources.resource_type").
		Joins("JOIN resources ON resources.id = resource_allocations.resource_id").
		Where("resource_allocations.appointment_id = ?", id).
		Scan(&allocations).Error
	if err != nil {
		log.Debug().Err(err).Msg("get resource allocations failed")
		return nil, nil, fmt.Errorf("failed to get resource allocations: %w", err)
	}

	return &appt, allocations, nil
}

// ListAppointmentsWithAllocations lists appointments and their resource allocations based on filter criteria.
func (s *GormStore) ListAppointmentsWithAllocations(ctx context.Context, filter AppointmentFilter) ([]Appointment, []ResourceAllocation, error) {
	logCtx := tracing.WithTrace(ctx, s.logger).With().Str("func", "GormStore.ListAppointmentsWithAllocations")
	if filter.CustomerID != nil {
		logCtx = logCtx.Str("customer_id", filter.CustomerID.String())
	}
	if filter.DealershipID != nil {
		logCtx = logCtx.Str("dealership_id", filter.DealershipID.String())
	}
	if filter.Status != "" {
		logCtx = logCtx.Str("status", filter.Status)
	}
	log := logCtx.Logger()

	query := s.db(ctx).Model(&Appointment{})
	if filter.CustomerID != nil {
		query = query.Where("customer_id = ?", *filter.CustomerID)
	}
	if filter.DealershipID != nil {
		query = query.Where("dealership_id = ?", *filter.DealershipID)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}

	var appointments []Appointment
	err := query.Find(&appointments).Error
	if err != nil {
		log.Debug().Err(err).Msg("list appointments failed")
		return nil, nil, fmt.Errorf("failed to list appointments: %w", err)
	}

	if len(appointments) == 0 {
		return []Appointment{}, []ResourceAllocation{}, nil
	}

	var apptIDs []uuid.UUID
	for _, appt := range appointments {
		apptIDs = append(apptIDs, appt.ID)
	}

	var allocations []ResourceAllocation
	err = s.db(ctx).Table("resource_allocations").
		Select("resource_allocations.*, resources.resource_type").
		Joins("JOIN resources ON resources.id = resource_allocations.resource_id").
		Where("resource_allocations.appointment_id IN ?", apptIDs).
		Scan(&allocations).Error
	if err != nil {
		log.Debug().Err(err).Msg("list resource allocations failed")
		return nil, nil, fmt.Errorf("failed to list resource allocations: %w", err)
	}

	return appointments, allocations, nil
}

// CancelAppointment cancels an appointment and its resource allocations in a
// transaction. It is idempotent: cancelling an already-cancelled appointment
// succeeds, so only an unknown id reports ErrNotFound.
func (s *GormStore) CancelAppointment(ctx context.Context, id uuid.UUID) error {
	ctx, span := tracer.Start(ctx, "GormStore.CancelAppointment")
	defer span.End()

	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.CancelAppointment").
		Str("appointment_id", id.String()).
		Logger()
	span.SetAttributes(attribute.String("appointment_id", id.String()))

	err := s.provider.Transaction(ctx, func(txCtx context.Context) error {
		db := s.db(txCtx)

		// No "status != 'CANCELLED'": PostgreSQL counts a row as affected even
		// when the assigned value equals the stored one, so a repeat cancel still
		// reports one affected row and stays distinguishable from an unknown id.
		result := db.Model(&Appointment{}).Where("id = ?", id).Update("status", "CANCELLED")
		if result.Error != nil {
			log.Debug().Err(result.Error).Msg("cancel appointment failed")
			return fmt.Errorf("failed to cancel appointment: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("appointment %s: %w", id, ErrNotFound)
		}

		err := db.Model(&ResourceAllocation{}).Where("appointment_id = ?", id).Update("status", "CANCELLED").Error
		if err != nil {
			log.Debug().Err(err).Msg("cancel resource allocations failed")
			return fmt.Errorf("failed to cancel resource allocations: %w", err)
		}

		return nil
	})
	recordFault(span, err)
	return err
}

// FindEligibleTechnicians finds technicians matching eligibility and availability constraints within a dealership-local schedule window.
//
// A technician is excluded when an ACTIVE allocation overlaps the window, or
// when a resource_unavailability row (technician leave, sickness) overlaps it.
// The unavailability window is half-open against the absolute window bounds: a
// record ending exactly at w.Start or starting exactly at w.End does not block.
func (s *GormStore) FindEligibleTechnicians(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w ScheduleWindow) ([]uuid.UUID, error) {
	ctx, span := tracer.Start(ctx, "GormStore.FindEligibleTechnicians")
	defer span.End()

	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.FindEligibleTechnicians").
		Str("dealership_id", dealershipID.String()).
		Str("service_type_id", serviceTypeID.String()).
		Time("window_start", w.Start).
		Time("window_end", w.End).
		Logger()

	span.SetAttributes(
		attribute.String("dealership_id", dealershipID.String()),
		attribute.String("service_type_id", serviceTypeID.String()),
		attribute.String("window_start", w.Start.Format(time.RFC3339Nano)),
		attribute.String("window_end", w.End.Format(time.RFC3339Nano)),
	)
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
		log.Debug().Err(err).Msg("find eligible technicians failed")
		recordFault(span, err)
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
func (s *GormStore) FindEligibleServiceBays(ctx context.Context, dealershipID, serviceTypeID uuid.UUID, w ScheduleWindow) ([]uuid.UUID, error) {
	ctx, span := tracer.Start(ctx, "GormStore.FindEligibleServiceBays")
	defer span.End()

	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.FindEligibleServiceBays").
		Str("dealership_id", dealershipID.String()).
		Str("service_type_id", serviceTypeID.String()).
		Time("window_start", w.Start).
		Time("window_end", w.End).
		Logger()

	span.SetAttributes(
		attribute.String("dealership_id", dealershipID.String()),
		attribute.String("service_type_id", serviceTypeID.String()),
		attribute.String("window_start", w.Start.Format(time.RFC3339Nano)),
		attribute.String("window_end", w.End.Format(time.RFC3339Nano)),
	)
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
		log.Debug().Err(err).Msg("find eligible service bays failed")
		recordFault(span, err)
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
// business outcome, so it is mapped to ErrConflict and every caller sees a
// 409 instead of a 500. Any other database error keeps its raw cause.
func (s *GormStore) CreateAppointment(ctx context.Context, appt Appointment, techID, bayID uuid.UUID) error {
	ctx, span := tracer.Start(ctx, "GormStore.CreateAppointment")
	defer span.End()

	log := tracing.WithTrace(ctx, s.logger).With().
		Str("func", "GormStore.CreateAppointment").
		Str("appointment_id", appt.ID.String()).
		Logger()
	span.SetAttributes(attribute.String("appointment_id", appt.ID.String()))

	timeRange := fmt.Sprintf("[%s,%s)", appt.StartTime.UTC().Format(time.RFC3339Nano), appt.EndTime.UTC().Format(time.RFC3339Nano))
	err := s.provider.Transaction(ctx, func(txCtx context.Context) error {
		db := s.db(txCtx)

		if err := db.Create(&appt).Error; err != nil {
			log.Debug().Err(err).Msg("create appointment failed")
			return fmt.Errorf("failed to create appointment record: %w", err)
		}

		allocTech := ResourceAllocation{
			ID:            uuid.New(),
			AppointmentID: appt.ID,
			ResourceID:    techID,
			TimeRange:     timeRange,
			Status:        "ACTIVE",
		}
		if err := db.Create(&allocTech).Error; err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == exclusionViolationSQLSTATE {
				return fmt.Errorf("resource allocation conflict: %w", ErrConflict)
			}
			log.Debug().Str("technician_id", techID.String()).Err(err).Msg("allocate technician failed")
			return fmt.Errorf("failed to allocate technician resource: %w", err)
		}

		allocBay := ResourceAllocation{
			ID:            uuid.New(),
			AppointmentID: appt.ID,
			ResourceID:    bayID,
			TimeRange:     timeRange,
			Status:        "ACTIVE",
		}
		if err := db.Create(&allocBay).Error; err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == exclusionViolationSQLSTATE {
				return fmt.Errorf("resource allocation conflict: %w", ErrConflict)
			}
			log.Debug().Str("service_bay_id", bayID.String()).Err(err).Msg("allocate service bay failed")
			return fmt.Errorf("failed to allocate service bay resource: %w", err)
		}

		return nil
	})
	recordFault(span, err)
	return err
}
