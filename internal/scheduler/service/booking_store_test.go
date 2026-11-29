package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	dbprovider "github.com/duongcongtoai/keyloop/db/gorm"
	"github.com/duongcongtoai/keyloop/db/migrate"
	dbtest "github.com/duongcongtoai/keyloop/db/test"
	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	gormio "gorm.io/gorm"
)

// These tests run the Booking service against a real PostgreSQL database and
// the real store, not the in-memory fake used by booking_test.go. They check
// what actually ends up in the database: the booking row, the two reservations
// that block the technician and the bay, and what happens when a resource is
// already taken, on leave, or after closing time.
//
// Each test creates only the rows it needs, calls the service, and deletes
// exactly those rows when it finishes, so the tests can run again against the
// same database. They run one at a time.

// openTestStore opens the database named by DATABASE_URL. It applies the schema
// migrations and returns the real booking store, plus a connection the test uses
// to create and remove its own rows. The connection closes when the test ends. An
// unset DATABASE_URL or a missing database fails the test instead of skipping it.
func openTestStore(t *testing.T) (*model.GormStore, dbprovider.Provider) {
	t.Helper()

	dsn := dbtest.GetDatabaseURL()
	require.NotEmpty(t, dsn, "DATABASE_URL is required for database tests (run via `make test`)")

	gormDB, err := gormio.Open(postgres.Open(dsn), &gormio.Config{
		Logger: dbprovider.NewLogger(zerolog.Nop()),
	})
	require.NoError(t, err, "cannot open the test database at %s", dsn)

	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, migrate.Up(context.Background(), sqlDB, zerolog.Nop()))

	provider := dbprovider.New(gormDB)
	return model.NewGormStore(&provider, zerolog.Nop()), &provider
}

// bookingStoreZone loads Europe/Berlin, the timezone of every dealership these
// tests create.
func bookingStoreZone(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)
	return loc
}

// insertDealership creates the dealership the test books against. Its
// timezone matches the times the test requests.
func insertDealership(t *testing.T, db *gormio.DB, id uuid.UUID) {
	t.Helper()
	require.NoError(t, db.Create(&model.Dealership{
		ID:       id,
		Name:     "Keyloop Booking Store Test Dealership",
		Timezone: "Europe/Berlin",
	}).Error, "insert dealership %s", id)
}

// insertOperatingHours sets the dealership's opening times: Monday to
// Friday, 08:00-18:00 on the dealership's own wall clock.
func insertOperatingHours(t *testing.T, db *gormio.DB, dealershipID uuid.UUID) {
	t.Helper()
	for weekday := int16(1); weekday <= 5; weekday++ {
		require.NoError(t, db.Create(&model.DealershipOperatingHours{
			ID:           uuid.New(),
			DealershipID: dealershipID,
			Weekday:      weekday,
			StartTime:    model.ClockTime{Hour: 8},
			EndTime:      model.ClockTime{Hour: 18},
		}).Error, "insert operating hours weekday %d", weekday)
	}
}

// insertServiceType creates the 60-minute service type the tests book.
func insertServiceType(t *testing.T, db *gormio.DB, id uuid.UUID) {
	t.Helper()
	require.NoError(t, db.Create(&model.ServiceType{
		ID:              id,
		Name:            "Booking Store Oil Change",
		DurationMinutes: 60,
	}).Error, "insert service type %s", id)
}

// insertCustomer creates the customer named by the booking request.
func insertCustomer(t *testing.T, db *gormio.DB, id uuid.UUID) {
	t.Helper()
	require.NoError(t, db.Create(&model.Customer{
		ID:   id,
		Name: "Booking Store Customer",
	}).Error, "insert customer %s", id)
}

// insertVehicle creates a vehicle owned by customerID, so the service sees a
// customer booking their own car.
func insertVehicle(t *testing.T, db *gormio.DB, id, customerID uuid.UUID) {
	t.Helper()
	require.NoError(t, db.Create(&model.Vehicle{
		ID:                 id,
		CustomerID:         customerID,
		RegistrationNumber: "BS-STORE-1",
	}).Error, "insert vehicle %s", id)
}

// insertTechnician creates a technician qualified for the service, working
// Monday to Friday 08:00-17:00. That covers the 10:00-11:00 hour the tests
// book.
func insertTechnician(t *testing.T, db *gormio.DB, resourceID, dealershipID, serviceTypeID uuid.UUID) {
	t.Helper()
	require.NoError(t, db.Create(&model.Resource{
		ID:           resourceID,
		DealershipID: dealershipID,
		ResourceType: "TECHNICIAN",
		Status:       "ACTIVE",
	}).Error, "insert technician resource %s", resourceID)
	require.NoError(t, db.Create(&model.Technician{
		ResourceID: resourceID,
		Name:       "Booking Store Technician",
	}).Error, "insert technician %s", resourceID)
	// ValidUntil stays nil, so the qualification never expires.
	require.NoError(t, db.Create(&model.TechnicianQualification{
		TechnicianID:  resourceID,
		ServiceTypeID: serviceTypeID,
	}).Error, "insert qualification for technician %s", resourceID)
	for weekday := int16(1); weekday <= 5; weekday++ {
		require.NoError(t, db.Create(&model.TechnicianWorkSchedule{
			ID:           uuid.New(),
			TechnicianID: resourceID,
			Weekday:      weekday,
			StartTime:    model.ClockTime{Hour: 8},
			EndTime:      model.ClockTime{Hour: 17},
		}).Error, "insert shift weekday %d for technician %s", weekday, resourceID)
	}
}

// insertServiceBay creates a bay that supports the service, open Monday to
// Friday 08:00-18:00. That covers the 10:00-11:00 hour the tests book.
func insertServiceBay(t *testing.T, db *gormio.DB, resourceID, dealershipID, serviceTypeID uuid.UUID) {
	t.Helper()
	require.NoError(t, db.Create(&model.Resource{
		ID:           resourceID,
		DealershipID: dealershipID,
		ResourceType: "SERVICE_BAY",
		Status:       "ACTIVE",
	}).Error, "insert bay resource %s", resourceID)
	require.NoError(t, db.Create(&model.ServiceBay{
		ResourceID: resourceID,
		Name:       "Booking Store Bay",
		BayType:    "GENERAL",
	}).Error, "insert service bay %s", resourceID)
	require.NoError(t, db.Create(&model.ServiceBayServiceType{
		ServiceBayID:  resourceID,
		ServiceTypeID: serviceTypeID,
	}).Error, "insert compatibility for bay %s", resourceID)
	for weekday := int16(1); weekday <= 5; weekday++ {
		require.NoError(t, db.Create(&model.ServiceBayWorkSchedule{
			ID:           uuid.New(),
			ServiceBayID: resourceID,
			Weekday:      weekday,
			StartTime:    model.ClockTime{Hour: 8},
			EndTime:      model.ClockTime{Hour: 18},
		}).Error, "insert schedule weekday %d for bay %s", weekday, resourceID)
	}
}

// insertCompetingBooking creates a booking that is already confirmed, holding
// the given resources for the same hour. It stands in for a customer who
// booked earlier. Each reservation is an active row (`status = 'ACTIVE'` in
// `resource_allocations`) over [start, end), written exactly the way a real
// booking writes it.
func insertCompetingBooking(t *testing.T, db *gormio.DB, apptID, dealershipID, customerID, vehicleID, serviceTypeID uuid.UUID, start, end time.Time, resourceIDs ...uuid.UUID) {
	t.Helper()
	require.NoError(t, db.Create(&model.Appointment{
		ID:              apptID,
		CustomerID:      customerID,
		VehicleID:       vehicleID,
		DealershipID:    dealershipID,
		ServiceTypeID:   serviceTypeID,
		StartTime:       start,
		EndTime:         end,
		DurationMinutes: int(end.Sub(start) / time.Minute),
		Status:          "CONFIRMED",
		CreatedAt:       time.Now(),
	}).Error, "insert competing appointment %s", apptID)

	timeRange := fmt.Sprintf("[%s,%s)", start.UTC().Format(time.RFC3339Nano), end.UTC().Format(time.RFC3339Nano))
	for _, resourceID := range resourceIDs {
		require.NoError(t, db.Create(&model.ResourceAllocation{
			ID:            uuid.New(),
			AppointmentID: apptID,
			ResourceID:    resourceID,
			TimeRange:     timeRange,
			Status:        "ACTIVE",
		}).Error, "insert competing allocation on resource %s", resourceID)
	}
}

// deleteWhere removes the rows one test created, scoped by the ids that test
// generated. A failing delete is reported and the remaining deletes still run.
func deleteWhere(t *testing.T, db *gormio.DB, rowModel any, query string, args ...any) {
	t.Helper()
	if err := db.Where(query, args...).Delete(rowModel).Error; err != nil {
		t.Errorf("cleanup: delete rows of %T: %v", rowModel, err)
	}
}

// TestBookingCreateAppointmentPersistsAllocations covers the normal case: the
// dealership has one qualified technician and one compatible bay, both free.
// The booking succeeds, the dealership ends up with a confirmed appointment,
// and two active reservations block that technician and that bay for the
// booked hour.
func TestBookingCreateAppointmentPersistsAllocations(t *testing.T) {
	store, provider := openTestStore(t)
	ctx := context.Background()

	loc := bookingStoreZone(t)
	start := time.Date(2027, 1, 4, 10, 0, 0, 0, loc) // Monday 10:00, inside every shift the helpers create.
	end := start.Add(60 * time.Minute)

	dealershipID := uuid.New()
	serviceTypeID := uuid.New()
	customerID := uuid.New()
	vehicleID := uuid.New()
	techIDs := []uuid.UUID{uuid.New()}
	bayIDs := []uuid.UUID{uuid.New()}
	resourceIDs := append(techIDs, bayIDs...)

	db := provider.GetDB(ctx)
	insertDealership(t, db, dealershipID)
	insertOperatingHours(t, db, dealershipID)
	insertServiceType(t, db, serviceTypeID)
	insertCustomer(t, db, customerID)
	insertVehicle(t, db, vehicleID, customerID)
	insertTechnician(t, db, techIDs[0], dealershipID, serviceTypeID)
	insertServiceBay(t, db, bayIDs[0], dealershipID, serviceTypeID)

	t.Cleanup(func() {
		db := provider.GetDB(context.Background())
		deleteWhere(t, db, &model.ResourceAllocation{}, "resource_id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Appointment{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.ResourceUnavailability{}, "resource_id IN ?", resourceIDs)
		deleteWhere(t, db, &model.TechnicianWorkSchedule{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.TechnicianQualification{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.Technician{}, "resource_id IN ?", techIDs)
		deleteWhere(t, db, &model.ServiceBayWorkSchedule{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBayServiceType{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBay{}, "resource_id IN ?", bayIDs)
		deleteWhere(t, db, &model.Resource{}, "id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Vehicle{}, "id = ?", vehicleID)
		deleteWhere(t, db, &model.Customer{}, "id = ?", customerID)
		deleteWhere(t, db, &model.ServiceType{}, "id = ?", serviceTypeID)
		deleteWhere(t, db, &model.DealershipOperatingHours{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.Dealership{}, "id = ?", dealershipID)
	})

	resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(ctx, CreateAppointmentRequest{
		CustomerID:    customerID,
		VehicleID:     vehicleID,
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     start,
	})
	require.NoError(t, err)
	require.NotNil(t, resp)

	// The response mirrors the request, the 60-minute service and the one
	// technician-and-bay pair that can do the job.
	assert.Equal(t, "CONFIRMED", resp.Status)
	assert.Equal(t, customerID, resp.CustomerID)
	assert.Equal(t, vehicleID, resp.VehicleID)
	assert.Equal(t, dealershipID, resp.DealershipID)
	assert.Equal(t, serviceTypeID, resp.ServiceTypeID)
	assert.True(t, resp.StartTime.Equal(start))
	assert.True(t, resp.EndTime.Equal(end))
	assert.Equal(t, 60, resp.DurationMinutes)
	assert.Equal(t, techIDs[0], resp.Resources.TechnicianID)
	assert.Equal(t, bayIDs[0], resp.Resources.ServiceBayID)

	// The booking is saved as confirmed, and it holds exactly two active
	// reservations: one on the technician and one on the bay.
	appt, allocations, err := store.GetAppointment(ctx, resp.ID)
	require.NoError(t, err)
	require.NotNil(t, appt)
	assert.Equal(t, "CONFIRMED", appt.Status)
	require.Len(t, allocations, 2, "one booking locks exactly two resources")
	byType := map[string]uuid.UUID{}
	for _, alloc := range allocations {
		assert.Equal(t, resp.ID, alloc.AppointmentID)
		assert.Equal(t, "ACTIVE", alloc.Status)
		byType[alloc.ResourceType] = alloc.ResourceID
	}
	assert.Equal(t, techIDs[0], byType["TECHNICIAN"])
	assert.Equal(t, bayIDs[0], byType["SERVICE_BAY"])

	// Both stored reservations cover exactly the booked hour: from 10:00 up
	// to, but not including, 11:00.
	var covering int64
	require.NoError(t, provider.GetDB(ctx).Raw(
		`SELECT count(*) FROM resource_allocations
		 WHERE appointment_id = ? AND status = 'ACTIVE'
		   AND time_range = tstzrange(?, ?, '[)')`,
		resp.ID, start.UTC().Format(time.RFC3339Nano), end.UTC().Format(time.RFC3339Nano),
	).Scan(&covering).Error)
	assert.Equal(t, int64(2), covering, "both reservations must cover the booked hour")
}

// TestBookingCreateAppointmentNoEligibleTechnician books an hour at a
// dealership that has a bay supporting the service but no technician at all.
// The booking fails with model.ErrNoEligibleTechnician, and nothing is saved.
func TestBookingCreateAppointmentNoEligibleTechnician(t *testing.T) {
	store, provider := openTestStore(t)
	ctx := context.Background()

	loc := bookingStoreZone(t)
	start := time.Date(2027, 1, 4, 10, 0, 0, 0, loc)

	dealershipID := uuid.New()
	serviceTypeID := uuid.New()
	customerID := uuid.New()
	vehicleID := uuid.New()
	bayIDs := []uuid.UUID{uuid.New()}

	db := provider.GetDB(ctx)
	insertDealership(t, db, dealershipID)
	insertOperatingHours(t, db, dealershipID)
	insertServiceType(t, db, serviceTypeID)
	insertCustomer(t, db, customerID)
	insertVehicle(t, db, vehicleID, customerID)
	// No technician exists: the bay alone cannot take the booking.
	insertServiceBay(t, db, bayIDs[0], dealershipID, serviceTypeID)

	t.Cleanup(func() {
		db := provider.GetDB(context.Background())
		deleteWhere(t, db, &model.ResourceAllocation{}, "resource_id IN ?", bayIDs)
		deleteWhere(t, db, &model.Appointment{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.ResourceUnavailability{}, "resource_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBayWorkSchedule{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBayServiceType{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBay{}, "resource_id IN ?", bayIDs)
		deleteWhere(t, db, &model.Resource{}, "id IN ?", bayIDs)
		deleteWhere(t, db, &model.Vehicle{}, "id = ?", vehicleID)
		deleteWhere(t, db, &model.Customer{}, "id = ?", customerID)
		deleteWhere(t, db, &model.ServiceType{}, "id = ?", serviceTypeID)
		deleteWhere(t, db, &model.DealershipOperatingHours{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.Dealership{}, "id = ?", dealershipID)
	})

	var before int64
	require.NoError(t, provider.GetDB(ctx).Model(&model.Appointment{}).
		Where("dealership_id = ?", dealershipID).Count(&before).Error)

	resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(ctx, CreateAppointmentRequest{
		CustomerID:    customerID,
		VehicleID:     vehicleID,
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     start,
	})

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, model.ErrNoEligibleTechnician)

	var after int64
	require.NoError(t, provider.GetDB(ctx).Model(&model.Appointment{}).
		Where("dealership_id = ?", dealershipID).Count(&after).Error)
	assert.Equal(t, before, after, "a rejected booking must not add an appointment")
}

// TestBookingCreateAppointmentNoEligibleBay books an hour at a dealership
// that has a qualified technician but no service bay. The booking fails with
// model.ErrNoEligibleBay, and nothing is saved.
func TestBookingCreateAppointmentNoEligibleBay(t *testing.T) {
	store, provider := openTestStore(t)
	ctx := context.Background()

	loc := bookingStoreZone(t)
	start := time.Date(2027, 1, 4, 10, 0, 0, 0, loc)

	dealershipID := uuid.New()
	serviceTypeID := uuid.New()
	customerID := uuid.New()
	vehicleID := uuid.New()
	techIDs := []uuid.UUID{uuid.New()}

	db := provider.GetDB(ctx)
	insertDealership(t, db, dealershipID)
	insertOperatingHours(t, db, dealershipID)
	insertServiceType(t, db, serviceTypeID)
	insertCustomer(t, db, customerID)
	insertVehicle(t, db, vehicleID, customerID)
	insertTechnician(t, db, techIDs[0], dealershipID, serviceTypeID)
	// No bay exists.

	t.Cleanup(func() {
		db := provider.GetDB(context.Background())
		deleteWhere(t, db, &model.ResourceAllocation{}, "resource_id IN ?", techIDs)
		deleteWhere(t, db, &model.Appointment{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.ResourceUnavailability{}, "resource_id IN ?", techIDs)
		deleteWhere(t, db, &model.TechnicianWorkSchedule{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.TechnicianQualification{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.Technician{}, "resource_id IN ?", techIDs)
		deleteWhere(t, db, &model.Resource{}, "id IN ?", techIDs)
		deleteWhere(t, db, &model.Vehicle{}, "id = ?", vehicleID)
		deleteWhere(t, db, &model.Customer{}, "id = ?", customerID)
		deleteWhere(t, db, &model.ServiceType{}, "id = ?", serviceTypeID)
		deleteWhere(t, db, &model.DealershipOperatingHours{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.Dealership{}, "id = ?", dealershipID)
	})

	resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(ctx, CreateAppointmentRequest{
		CustomerID:    customerID,
		VehicleID:     vehicleID,
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     start,
	})

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, model.ErrNoEligibleBay)

	var persisted int64
	require.NoError(t, provider.GetDB(ctx).Model(&model.Appointment{}).
		Where("dealership_id = ?", dealershipID).Count(&persisted).Error)
	assert.Zero(t, persisted, "a rejected booking must not be saved")
}

// TestBookingCreateAppointmentAfterClosingTime tries to book 19:00 on a Monday
// although the dealership closes at 18:00. The booking fails with
// model.ErrOutsideOperatingHours and nothing is saved, even though the same
// technician and bay would happily serve a 10:00 slot.
func TestBookingCreateAppointmentAfterClosingTime(t *testing.T) {
	store, provider := openTestStore(t)
	ctx := context.Background()

	loc := bookingStoreZone(t)
	// 19:00 in Berlin is after the 18:00 closing time.
	start := time.Date(2027, 1, 4, 19, 0, 0, 0, loc)

	dealershipID := uuid.New()
	serviceTypeID := uuid.New()
	customerID := uuid.New()
	vehicleID := uuid.New()
	techIDs := []uuid.UUID{uuid.New()}
	bayIDs := []uuid.UUID{uuid.New()}
	resourceIDs := append(techIDs, bayIDs...)

	db := provider.GetDB(ctx)
	insertDealership(t, db, dealershipID)
	insertOperatingHours(t, db, dealershipID)
	insertServiceType(t, db, serviceTypeID)
	insertCustomer(t, db, customerID)
	insertVehicle(t, db, vehicleID, customerID)
	insertTechnician(t, db, techIDs[0], dealershipID, serviceTypeID)
	insertServiceBay(t, db, bayIDs[0], dealershipID, serviceTypeID)

	t.Cleanup(func() {
		db := provider.GetDB(context.Background())
		deleteWhere(t, db, &model.ResourceAllocation{}, "resource_id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Appointment{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.ResourceUnavailability{}, "resource_id IN ?", resourceIDs)
		deleteWhere(t, db, &model.TechnicianWorkSchedule{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.TechnicianQualification{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.Technician{}, "resource_id IN ?", techIDs)
		deleteWhere(t, db, &model.ServiceBayWorkSchedule{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBayServiceType{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBay{}, "resource_id IN ?", bayIDs)
		deleteWhere(t, db, &model.Resource{}, "id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Vehicle{}, "id = ?", vehicleID)
		deleteWhere(t, db, &model.Customer{}, "id = ?", customerID)
		deleteWhere(t, db, &model.ServiceType{}, "id = ?", serviceTypeID)
		deleteWhere(t, db, &model.DealershipOperatingHours{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.Dealership{}, "id = ?", dealershipID)
	})

	resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(ctx, CreateAppointmentRequest{
		CustomerID:    customerID,
		VehicleID:     vehicleID,
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     start,
	})

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, model.ErrOutsideOperatingHours)

	var persisted int64
	require.NoError(t, provider.GetDB(ctx).Model(&model.Appointment{}).
		Where("dealership_id = ?", dealershipID).Count(&persisted).Error)
	assert.Zero(t, persisted, "a booking after closing time must not be saved")
}

// TestBookingCreateAppointmentResourceUnavailable books the normal 10:00 hour
// while the only technician is on leave across it. The service answers "no
// technician available" (model.ErrNoEligibleTechnician) even though the bay is
// free, and nothing is saved.
func TestBookingCreateAppointmentResourceUnavailable(t *testing.T) {
	store, provider := openTestStore(t)
	ctx := context.Background()

	loc := bookingStoreZone(t)
	start := time.Date(2027, 1, 4, 10, 0, 0, 0, loc)
	end := start.Add(60 * time.Minute)

	dealershipID := uuid.New()
	serviceTypeID := uuid.New()
	customerID := uuid.New()
	vehicleID := uuid.New()
	techIDs := []uuid.UUID{uuid.New()}
	bayIDs := []uuid.UUID{uuid.New()}
	resourceIDs := append(techIDs, bayIDs...)

	db := provider.GetDB(ctx)
	insertDealership(t, db, dealershipID)
	insertOperatingHours(t, db, dealershipID)
	insertServiceType(t, db, serviceTypeID)
	insertCustomer(t, db, customerID)
	insertVehicle(t, db, vehicleID, customerID)
	insertTechnician(t, db, techIDs[0], dealershipID, serviceTypeID)
	insertServiceBay(t, db, bayIDs[0], dealershipID, serviceTypeID)

	// The technician is on leave across the whole hour, with slack on both
	// sides so the overlap is unambiguous.
	unavailabilityID := uuid.New()
	reason := "annual leave"
	require.NoError(t, db.Create(&model.ResourceUnavailability{
		ID:         unavailabilityID,
		ResourceID: techIDs[0],
		StartTime:  start.Add(-time.Hour),
		EndTime:    end.Add(time.Hour),
		Reason:     &reason,
	}).Error, "insert unavailability %s", unavailabilityID)

	t.Cleanup(func() {
		db := provider.GetDB(context.Background())
		deleteWhere(t, db, &model.ResourceAllocation{}, "resource_id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Appointment{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.ResourceUnavailability{}, "id = ?", unavailabilityID)
		deleteWhere(t, db, &model.TechnicianWorkSchedule{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.TechnicianQualification{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.Technician{}, "resource_id IN ?", techIDs)
		deleteWhere(t, db, &model.ServiceBayWorkSchedule{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBayServiceType{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBay{}, "resource_id IN ?", bayIDs)
		deleteWhere(t, db, &model.Resource{}, "id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Vehicle{}, "id = ?", vehicleID)
		deleteWhere(t, db, &model.Customer{}, "id = ?", customerID)
		deleteWhere(t, db, &model.ServiceType{}, "id = ?", serviceTypeID)
		deleteWhere(t, db, &model.DealershipOperatingHours{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.Dealership{}, "id = ?", dealershipID)
	})

	resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(ctx, CreateAppointmentRequest{
		CustomerID:    customerID,
		VehicleID:     vehicleID,
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     start,
	})

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, model.ErrNoEligibleTechnician)

	var persisted int64
	require.NoError(t, provider.GetDB(ctx).Model(&model.Appointment{}).
		Where("dealership_id = ?", dealershipID).Count(&persisted).Error)
	assert.Zero(t, persisted)
}

// TestBookingCreateAppointmentResourcesAlreadyBooked books an hour that an
// earlier customer already holds: a confirmed booking has this exact technician
// and this exact bay reserved for it (`status = 'ACTIVE'` in
// `resource_allocations`). The service answers model.ErrConflict, and the
// dealership ends up with no booking other than the earlier one.
//
// If only one of the two resources were taken, the service would answer
// "no technician available" or "no bay available" before trying to save
// anything, and the booking would never reach the database. This test takes
// both, which is the only way a pre-booked slot produces a conflict error.
func TestBookingCreateAppointmentResourcesAlreadyBooked(t *testing.T) {
	store, provider := openTestStore(t)
	ctx := context.Background()

	loc := bookingStoreZone(t)
	start := time.Date(2027, 1, 4, 10, 0, 0, 0, loc)
	end := start.Add(60 * time.Minute)

	dealershipID := uuid.New()
	serviceTypeID := uuid.New()
	customerID := uuid.New()
	vehicleID := uuid.New()
	techIDs := []uuid.UUID{uuid.New()}
	bayIDs := []uuid.UUID{uuid.New()}
	resourceIDs := append(techIDs, bayIDs...)

	db := provider.GetDB(ctx)
	insertDealership(t, db, dealershipID)
	insertOperatingHours(t, db, dealershipID)
	insertServiceType(t, db, serviceTypeID)
	insertCustomer(t, db, customerID)
	insertVehicle(t, db, vehicleID, customerID)
	insertTechnician(t, db, techIDs[0], dealershipID, serviceTypeID)
	insertServiceBay(t, db, bayIDs[0], dealershipID, serviceTypeID)

	// An earlier customer booked this exact technician and bay for this hour.
	competitorID := uuid.New()
	insertCompetingBooking(t, db, competitorID, dealershipID, customerID, vehicleID, serviceTypeID, start, end, resourceIDs...)

	t.Cleanup(func() {
		db := provider.GetDB(context.Background())
		deleteWhere(t, db, &model.ResourceAllocation{}, "resource_id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Appointment{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.ResourceUnavailability{}, "resource_id IN ?", resourceIDs)
		deleteWhere(t, db, &model.TechnicianWorkSchedule{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.TechnicianQualification{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.Technician{}, "resource_id IN ?", techIDs)
		deleteWhere(t, db, &model.ServiceBayWorkSchedule{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBayServiceType{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBay{}, "resource_id IN ?", bayIDs)
		deleteWhere(t, db, &model.Resource{}, "id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Vehicle{}, "id = ?", vehicleID)
		deleteWhere(t, db, &model.Customer{}, "id = ?", customerID)
		deleteWhere(t, db, &model.ServiceType{}, "id = ?", serviceTypeID)
		deleteWhere(t, db, &model.DealershipOperatingHours{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.Dealership{}, "id = ?", dealershipID)
	})

	resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(ctx, CreateAppointmentRequest{
		CustomerID:    customerID,
		VehicleID:     vehicleID,
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     start,
	})

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, model.ErrConflict)

	// The failed booking saved nothing: the dealership still holds only the
	// earlier booking, and that booking keeps both of its reservations.
	var appointments int64
	require.NoError(t, provider.GetDB(ctx).Model(&model.Appointment{}).
		Where("dealership_id = ?", dealershipID).Count(&appointments).Error)
	assert.Equal(t, int64(1), appointments, "a booking that lost to an earlier one must not be saved")

	var competitorAllocations int64
	require.NoError(t, provider.GetDB(ctx).Model(&model.ResourceAllocation{}).
		Where("appointment_id = ? AND status = 'ACTIVE'", competitorID).Count(&competitorAllocations).Error)
	assert.Equal(t, int64(2), competitorAllocations, "the winning booking must be untouched")
}

// TestBookingCreateAppointmentUsesTheFreeTechnician gives the dealership two
// technicians and lets an earlier booking take only the first one for the
// hour. The customer is booked with the second technician and the bay, and
// exactly one new appointment is saved.
func TestBookingCreateAppointmentUsesTheFreeTechnician(t *testing.T) {
	store, provider := openTestStore(t)
	ctx := context.Background()

	loc := bookingStoreZone(t)
	start := time.Date(2027, 1, 4, 10, 0, 0, 0, loc)
	end := start.Add(60 * time.Minute)

	dealershipID := uuid.New()
	serviceTypeID := uuid.New()
	customerID := uuid.New()
	vehicleID := uuid.New()
	blockedTechID := uuid.New()
	freeTechID := uuid.New()
	techIDs := []uuid.UUID{blockedTechID, freeTechID}
	bayIDs := []uuid.UUID{uuid.New()}
	resourceIDs := append(techIDs, bayIDs...)

	db := provider.GetDB(ctx)
	insertDealership(t, db, dealershipID)
	insertOperatingHours(t, db, dealershipID)
	insertServiceType(t, db, serviceTypeID)
	insertCustomer(t, db, customerID)
	insertVehicle(t, db, vehicleID, customerID)
	insertTechnician(t, db, blockedTechID, dealershipID, serviceTypeID)
	insertTechnician(t, db, freeTechID, dealershipID, serviceTypeID)
	insertServiceBay(t, db, bayIDs[0], dealershipID, serviceTypeID)

	// The earlier booking took only the first technician. The second one and
	// the bay stay free.
	competitorID := uuid.New()
	insertCompetingBooking(t, db, competitorID, dealershipID, customerID, vehicleID, serviceTypeID, start, end, blockedTechID)

	t.Cleanup(func() {
		db := provider.GetDB(context.Background())
		deleteWhere(t, db, &model.ResourceAllocation{}, "resource_id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Appointment{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.ResourceUnavailability{}, "resource_id IN ?", resourceIDs)
		deleteWhere(t, db, &model.TechnicianWorkSchedule{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.TechnicianQualification{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.Technician{}, "resource_id IN ?", techIDs)
		deleteWhere(t, db, &model.ServiceBayWorkSchedule{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBayServiceType{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBay{}, "resource_id IN ?", bayIDs)
		deleteWhere(t, db, &model.Resource{}, "id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Vehicle{}, "id = ?", vehicleID)
		deleteWhere(t, db, &model.Customer{}, "id = ?", customerID)
		deleteWhere(t, db, &model.ServiceType{}, "id = ?", serviceTypeID)
		deleteWhere(t, db, &model.DealershipOperatingHours{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.Dealership{}, "id = ?", dealershipID)
	})

	resp, err := NewBooking(store, zerolog.Nop()).CreateAppointment(ctx, CreateAppointmentRequest{
		CustomerID:    customerID,
		VehicleID:     vehicleID,
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     start,
	})

	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, freeTechID, resp.Resources.TechnicianID, "the free technician must win the booking")
	assert.Equal(t, bayIDs[0], resp.Resources.ServiceBayID)

	// Exactly one appointment was added: the dealership now holds the earlier
	// booking plus this one, and nothing else.
	var booked int64
	require.NoError(t, provider.GetDB(ctx).Model(&model.Appointment{}).
		Where("dealership_id = ? AND id <> ?", dealershipID, competitorID).Count(&booked).Error)
	assert.Equal(t, int64(1), booked)

	// The new appointment really locks the free technician and the bay.
	_, allocations, err := store.GetAppointment(ctx, resp.ID)
	require.NoError(t, err)
	require.Len(t, allocations, 2)
	byType := map[string]uuid.UUID{}
	for _, alloc := range allocations {
		assert.Equal(t, "ACTIVE", alloc.Status)
		byType[alloc.ResourceType] = alloc.ResourceID
	}
	assert.Equal(t, freeTechID, byType["TECHNICIAN"])
	assert.Equal(t, bayIDs[0], byType["SERVICE_BAY"])
}

// TestBookingCancelAppointmentReleasesResources books the 10:00 hour, cancels
// it, and cancels the same appointment again: the second cancel is not an
// error and changes nothing. The cancellation frees the technician and the
// bay, so booking the same hour a second time succeeds.
func TestBookingCancelAppointmentReleasesResources(t *testing.T) {
	store, provider := openTestStore(t)
	ctx := context.Background()

	loc := bookingStoreZone(t)
	start := time.Date(2027, 1, 4, 10, 0, 0, 0, loc)

	dealershipID := uuid.New()
	serviceTypeID := uuid.New()
	customerID := uuid.New()
	vehicleID := uuid.New()
	techIDs := []uuid.UUID{uuid.New()}
	bayIDs := []uuid.UUID{uuid.New()}
	resourceIDs := append(techIDs, bayIDs...)

	db := provider.GetDB(ctx)
	insertDealership(t, db, dealershipID)
	insertOperatingHours(t, db, dealershipID)
	insertServiceType(t, db, serviceTypeID)
	insertCustomer(t, db, customerID)
	insertVehicle(t, db, vehicleID, customerID)
	insertTechnician(t, db, techIDs[0], dealershipID, serviceTypeID)
	insertServiceBay(t, db, bayIDs[0], dealershipID, serviceTypeID)

	t.Cleanup(func() {
		db := provider.GetDB(context.Background())
		deleteWhere(t, db, &model.ResourceAllocation{}, "resource_id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Appointment{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.ResourceUnavailability{}, "resource_id IN ?", resourceIDs)
		deleteWhere(t, db, &model.TechnicianWorkSchedule{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.TechnicianQualification{}, "technician_id IN ?", techIDs)
		deleteWhere(t, db, &model.Technician{}, "resource_id IN ?", techIDs)
		deleteWhere(t, db, &model.ServiceBayWorkSchedule{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBayServiceType{}, "service_bay_id IN ?", bayIDs)
		deleteWhere(t, db, &model.ServiceBay{}, "resource_id IN ?", bayIDs)
		deleteWhere(t, db, &model.Resource{}, "id IN ?", resourceIDs)
		deleteWhere(t, db, &model.Vehicle{}, "id = ?", vehicleID)
		deleteWhere(t, db, &model.Customer{}, "id = ?", customerID)
		deleteWhere(t, db, &model.ServiceType{}, "id = ?", serviceTypeID)
		deleteWhere(t, db, &model.DealershipOperatingHours{}, "dealership_id = ?", dealershipID)
		deleteWhere(t, db, &model.Dealership{}, "id = ?", dealershipID)
	})

	svc := NewBooking(store, zerolog.Nop())
	req := CreateAppointmentRequest{
		CustomerID:    customerID,
		VehicleID:     vehicleID,
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     start,
	}

	first, err := svc.CreateAppointment(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, first)

	// Both cancels succeed. The first cancels the appointment. The second
	// changes nothing.
	require.NoError(t, svc.CancelAppointment(ctx, first.ID))
	require.NoError(t, svc.CancelAppointment(ctx, first.ID))

	// The same hour is free again, so the re-book must succeed. Only active
	// reservations (`status = 'ACTIVE'` in `resource_allocations`) block an
	// hour, and the cancelled ones no longer count.
	second, err := svc.CreateAppointment(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, second)
	assert.NotEqual(t, first.ID, second.ID)

	// The re-booked appointment again holds the technician and the bay with
	// two active reservations.
	_, allocations, err := store.GetAppointment(ctx, second.ID)
	require.NoError(t, err)
	require.Len(t, allocations, 2)
	byType := map[string]uuid.UUID{}
	for _, alloc := range allocations {
		assert.Equal(t, "ACTIVE", alloc.Status)
		byType[alloc.ResourceType] = alloc.ResourceID
	}
	assert.Equal(t, techIDs[0], byType["TECHNICIAN"])
	assert.Equal(t, bayIDs[0], byType["SERVICE_BAY"])
}
