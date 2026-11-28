package service

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	dbprovider "github.com/duongcongtoai/helper/db/gorm"
	"github.com/duongcongtoai/helper/db/migrate"
	dbtest "github.com/duongcongtoai/helper/db/test"
	"github.com/duongcongtoai/helper/scheduler/model"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	gormio "gorm.io/gorm"
)

// The tests in this file drive Booking against the real model.GormStore on a
// live PostgreSQL database, so the eligibility SQL, the tstzrange allocation
// bounds and the conflict path are pinned end to end instead of against the
// fakeStore of booking_test.go.
//
// Every test is self-contained and sequential (never t.Parallel): it generates
// fresh uuids, inserts exactly the rows its scenario needs, calls the service,
// and registers a t.Cleanup that deletes exactly those rows, scoped by the ids
// it generated, in FK-safe order. Nothing is truncated or deleted wholesale,
// so the suite is rerunnable against one long-lived database.

// openTestStore connects to the database named by TEST_DATABASE_URL (falling
// back to DATABASE_URL, then to db/test's default), applies the embedded
// migrations, and returns the real store under test plus a provider the test
// uses for its own fixture writes and cleanup. The connection pool closes when
// the test ends. A missing database fails loudly; these tests never skip.
func openTestStore(t *testing.T) (*model.GormStore, dbprovider.Provider) {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("DATABASE_URL")
	}
	if dsn == "" {
		dsn = dbtest.GetDatabaseURL()
	}

	gormDB, err := gormio.Open(postgres.Open(dsn), &gormio.Config{
		Logger: dbprovider.NewLogger(zerolog.Nop()),
	})
	require.NoError(t, err, "cannot open the test database at %s", dsn)

	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, migrate.Up(context.Background(), sqlDB))

	provider := dbprovider.New(gormDB)
	return model.NewGormStore(&provider), &provider
}

// bookingStoreZone loads Europe/Berlin, the timezone of every dealership these
// tests create.
func bookingStoreZone(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)
	return loc
}

// insertDealership creates the dealership row the tests book against. Its
// timezone matches the zone the request times are built in.
func insertDealership(t *testing.T, db *gormio.DB, id uuid.UUID) {
	t.Helper()
	require.NoError(t, db.Create(&model.Dealership{
		ID:       id,
		Name:     "Keyloop Booking Store Test Dealership",
		Timezone: "Europe/Berlin",
	}).Error, "insert dealership %s", id)
}

// insertOperatingHours creates the dealership's opening times: Monday to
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

// insertVehicle creates a vehicle owned by customerID, so the service's
// vehicle-customer check passes.
func insertVehicle(t *testing.T, db *gormio.DB, id, customerID uuid.UUID) {
	t.Helper()
	require.NoError(t, db.Create(&model.Vehicle{
		ID:                 id,
		CustomerID:         customerID,
		RegistrationNumber: "BS-STORE-1",
	}).Error, "insert vehicle %s", id)
}

// insertTechnician creates one ACTIVE technician resource qualified for
// serviceTypeID with an unexpired qualification and a Monday-to-Friday
// 08:00-17:00 shift, which contains the 10:00-11:00 window the tests book.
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
	// ValidUntil stays nil: a qualification without expiry.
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

// insertServiceBay creates one ACTIVE service bay resource compatible with
// serviceTypeID and scheduled Monday to Friday 08:00-18:00, which contains the
// 10:00-11:00 window the tests book.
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

// insertCompetingBooking plants a CONFIRMED appointment apptID holding one
// ACTIVE allocation per given resource over the half-open window [start, end).
// The time_range literal is written exactly the way GormStore.CreateAppointment
// writes it, so the competing rows are indistinguishable from a real booking:
// this models "another booking got there first" as plain data.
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

// deleteWhere removes exactly the rows a test inserted, scoped by the ids that
// test generated. Cleanup reports failures through t.Errorf and keeps going, so
// one bad statement cannot strand the rows of the remaining deletes.
func deleteWhere(t *testing.T, db *gormio.DB, rowModel any, query string, args ...any) {
	t.Helper()
	if err := db.Where(query, args...).Delete(rowModel).Error; err != nil {
		t.Errorf("cleanup: delete rows of %T: %v", rowModel, err)
	}
}

// TestBookingCreateAppointmentPersistsAllocations books the happy path through
// the real store: the dealership holds a CONFIRMED appointment row, the
// response mirrors it, and both allocations are ACTIVE with a time_range equal
// to the half-open [start, end) range of the appointment window.
func TestBookingCreateAppointmentPersistsAllocations(t *testing.T) {
	store, provider := openTestStore(t)
	ctx := context.Background()

	loc := bookingStoreZone(t)
	start := time.Date(2027, 1, 4, 10, 0, 0, 0, loc) // Monday 10:00, inside every fixture shift.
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

	resp, err := NewBooking(store).CreateAppointment(ctx, CreateAppointmentRequest{
		CustomerID:    customerID,
		VehicleID:     vehicleID,
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     start,
	})
	require.NoError(t, err)
	require.NotNil(t, resp)

	// The response mirrors the request, the 60-minute service type and the
	// single eligible pair.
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

	// The appointment row exists with CONFIRMED status, and it owns exactly
	// two ACTIVE allocations, one per resource kind.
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

	// Both stored ranges equal the appointment's half-open [start, end)
	// tstzrange, compared as PostgreSQL renders it.
	var covering int64
	require.NoError(t, provider.GetDB(ctx).Raw(
		`SELECT count(*) FROM resource_allocations
		 WHERE appointment_id = ? AND status = 'ACTIVE'
		   AND time_range = tstzrange(?, ?, '[)')`,
		resp.ID, start.UTC().Format(time.RFC3339Nano), end.UTC().Format(time.RFC3339Nano),
	).Scan(&covering).Error)
	assert.Equal(t, int64(2), covering, "both allocations cover the requested window")
}

// TestBookingCreateAppointmentNoEligibleTechnician books a slot whose
// dealership has a compatible bay but no technician rows at all: the service
// reports model.ErrNoEligibleTechnician and persists nothing.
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
	// No technician rows: the bay alone cannot satisfy the booking.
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

	resp, err := NewBooking(store).CreateAppointment(ctx, CreateAppointmentRequest{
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
	assert.Equal(t, before, after, "a rejected booking must not change the appointment count")
}

// TestBookingCreateAppointmentNoEligibleBay books a slot whose dealership has
// a qualified technician but no service bay rows: the service reports
// model.ErrNoEligibleBay and persists no appointment.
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
	// No bay rows.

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

	resp, err := NewBooking(store).CreateAppointment(ctx, CreateAppointmentRequest{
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
	assert.Zero(t, persisted, "a rejected booking must not persist an appointment")
}

// TestBookingCreateAppointmentOutsideOperatingHoursStore books 19:00 Monday
// local time although the dealership closes at 18:00: against the real store
// the service reports model.ErrOutsideOperatingHours and persists no
// appointment. (The fake-store sibling keeps the unsuffixed name in
// booking_test.go, which this file must not modify.)
func TestBookingCreateAppointmentOutsideOperatingHoursStore(t *testing.T) {
	store, provider := openTestStore(t)
	ctx := context.Background()

	loc := bookingStoreZone(t)
	// 19:00 Berlin is after the 18:00 closing time, even though the same
	// resources would serve the 10:00 window.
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

	resp, err := NewBooking(store).CreateAppointment(ctx, CreateAppointmentRequest{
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
	assert.Zero(t, persisted, "a booking outside operating hours must not persist an appointment")
}

// TestBookingCreateAppointmentResourceUnavailable books the normal window
// while a resource_unavailability row covers it for the only technician: the
// leave drops the technician from the eligibility read, so the service reports
// model.ErrNoEligibleTechnician even though the bay is free.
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

	// The technician is on leave across the whole window, with slack on both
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

	resp, err := NewBooking(store).CreateAppointment(ctx, CreateAppointmentRequest{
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

// TestBookingCreateAppointmentConflictingAllocation models "another booking
// got there first" as data: a competing CONFIRMED appointment already holds
// ACTIVE allocations over the same window for both the technician and the bay.
// The eligibility reads then return two empty candidate lists, the service
// reports model.ErrConflict, and the dealership holds no appointment besides
// the competitor's: the attempted booking left no row behind.
//
// A competing allocation on only one of the two resources would not reach
// ErrConflict: the same status = 'ACTIVE' overlap predicate that guards the
// exclusion constraint also drops the blocked resource out of the candidate
// list, so the service answers ErrNoEligibleBay or ErrNoEligibleTechnician
// before any write is attempted.
func TestBookingCreateAppointmentConflictingAllocation(t *testing.T) {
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

	// The competitor booked this exact technician and bay for this exact window.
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

	resp, err := NewBooking(store).CreateAppointment(ctx, CreateAppointmentRequest{
		CustomerID:    customerID,
		VehicleID:     vehicleID,
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     start,
	})

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, model.ErrConflict)

	// The attempted appointment is not persisted: the dealership still holds
	// exactly the competitor's appointment, and the competitor keeps both of
	// its ACTIVE allocations.
	var appointments int64
	require.NoError(t, provider.GetDB(ctx).Model(&model.Appointment{}).
		Where("dealership_id = ?", dealershipID).Count(&appointments).Error)
	assert.Equal(t, int64(1), appointments, "a conflicted booking must not persist an appointment")

	var competitorAllocations int64
	require.NoError(t, provider.GetDB(ctx).Model(&model.ResourceAllocation{}).
		Where("appointment_id = ? AND status = 'ACTIVE'", competitorID).Count(&competitorAllocations).Error)
	assert.Equal(t, int64(2), competitorAllocations, "the winning booking must be untouched")
}

// TestBookingCreateAppointmentFallsBackToSecondTechnician gives the dealership
// two technicians and lets a competitor hold only the first one over the
// window. The eligibility read still offers the free technician, so the
// booking succeeds on (second technician, bay) and creates exactly one new
// appointment.
func TestBookingCreateAppointmentFallsBackToSecondTechnician(t *testing.T) {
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

	// The competitor took only the first technician; the second one and the
	// bay stay free.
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

	resp, err := NewBooking(store).CreateAppointment(ctx, CreateAppointmentRequest{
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

	// Exactly one appointment was added: the dealership holds the competitor
	// plus resp.ID and nothing else.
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

// TestBookingCancelAppointmentReleasesResources books the window, cancels the
// appointment twice (the repeat cancel must stay nil, matching the store's
// idempotent contract) and then books the same slot again: the cancellation
// released both resources, so the re-book succeeds and its allocations are
// ACTIVE.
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

	svc := NewBooking(store)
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

	// Both cancels succeed: the first cancels, the second is idempotent.
	require.NoError(t, svc.CancelAppointment(ctx, first.ID))
	require.NoError(t, svc.CancelAppointment(ctx, first.ID))

	// The same slot is free again, so the re-book must succeed against the
	// exclusion constraint that ignores the cancelled allocations.
	second, err := svc.CreateAppointment(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, second)
	assert.NotEqual(t, first.ID, second.ID)

	// The re-booked appointment holds two ACTIVE allocations on the same pair.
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
