package model_test

// The tests in this file drive GormStore.CreateAppointment against a real
// PostgreSQL database, past the service layer, so the exclusion constraint on
// resource_allocations is the only thing standing between two writers. That is
// the only way to reach the 23P01 branches in the two allocation inserts: a
// booking made through the service first filters already-taken technicians and
// bays out of the candidate lists, so a pre-booked resource never reaches the
// insert at all.

import (
	"context"
	"errors"
	"sync"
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

// raceCallTimeout bounds a single CreateAppointment attempt. A writer that
// loses the race waits for the winner to commit, so the bound only has to cover
// one ordinary transaction.
const raceCallTimeout = 10 * time.Second

// openRaceStore opens the database named by DATABASE_URL, applies the migrations,
// and returns the real store plus the provider the subtest uses to create and
// remove its own rows. The pool closes when the subtest ends. An unset
// DATABASE_URL or a database that cannot be reached fails the test; it is never
// skipped.
func openRaceStore(t *testing.T) (*model.GormStore, dbprovider.Provider) {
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

// raceZone loads Europe/Berlin, the timezone of the dealership every race
// subtest creates.
func raceZone(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err, "test requires the IANA database")
	return loc
}

// createRaceBase inserts the four rows every appointment needs to satisfy its
// foreign keys: a dealership, a 60-minute service type, a customer, and that
// customer's vehicle. The returned ids are the ones the cleanup deletes by.
func createRaceBase(t *testing.T, db *gormio.DB, dealershipID, serviceTypeID, customerID, vehicleID uuid.UUID) {
	t.Helper()

	require.NoError(t, db.Create(&model.Dealership{
		ID:       dealershipID,
		Name:     "Keyloop Store Race Dealership",
		Timezone: "Europe/Berlin",
	}).Error, "insert dealership %s", dealershipID)
	require.NoError(t, db.Create(&model.ServiceType{
		ID:              serviceTypeID,
		Name:            "Store Race Oil Change",
		DurationMinutes: 60,
	}).Error, "insert service type %s", serviceTypeID)
	require.NoError(t, db.Create(&model.Customer{
		ID:   customerID,
		Name: "Store Race Customer",
	}).Error, "insert customer %s", customerID)
	require.NoError(t, db.Create(&model.Vehicle{
		ID:                 vehicleID,
		CustomerID:         customerID,
		RegistrationNumber: "SR-1",
	}).Error, "insert vehicle %s", vehicleID)
}

// createRaceResource inserts one ACTIVE resource row of the given type
// ("TECHNICIAN" or "SERVICE_BAY"). Nothing on the CreateAppointment path reads
// technicians or service_bays, so the parent resource row is all the fixture
// needs.
func createRaceResource(t *testing.T, db *gormio.DB, dealershipID, resourceID uuid.UUID, resourceType string) {
	t.Helper()
	require.NoError(t, db.Create(&model.Resource{
		ID:           resourceID,
		DealershipID: dealershipID,
		ResourceType: resourceType,
		Status:       "ACTIVE",
	}).Error, "insert %s resource %s", resourceType, resourceID)
}

// newRaceAppointments builds the two appointment values the writers submit. The
// store inserts them, so the subtest must not: a pre-inserted row would make the
// winner fail on the primary key instead of the exclusion constraint.
func newRaceAppointments(apptIDs []uuid.UUID, dealershipID, serviceTypeID, customerID, vehicleID uuid.UUID, start, end time.Time) []model.Appointment {
	appts := make([]model.Appointment, len(apptIDs))
	for i, id := range apptIDs {
		appts[i] = model.Appointment{
			ID:              id,
			CustomerID:      customerID,
			VehicleID:       vehicleID,
			DealershipID:    dealershipID,
			ServiceTypeID:   serviceTypeID,
			StartTime:       start,
			EndTime:         end,
			DurationMinutes: int(end.Sub(start) / time.Minute),
			Status:          "CONFIRMED",
			CreatedAt:       time.Now(),
		}
	}
	return appts
}

// deleteRaceRows removes the rows one subtest created, scoped to the ids that
// subtest generated. A failing delete is reported and the rest still run.
func deleteRaceRows(t *testing.T, db *gormio.DB, rowModel any, query string, args ...any) {
	t.Helper()
	if err := db.Where(query, args...).Delete(rowModel).Error; err != nil {
		t.Errorf("cleanup: delete rows of %T: %v", rowModel, err)
	}
}

// raceCreateAppointment releases both writers at the same instant and returns
// one error per appointment, in the order of appts. Each attempt runs in its own
// context and its own transaction, taken fresh from the provider, so no GORM
// session is shared between the goroutines.
func raceCreateAppointment(ctx context.Context, store *model.GormStore, appts []model.Appointment, techIDs, bayIDs []uuid.UUID) []error {
	start := make(chan struct{})
	errs := make([]error, len(appts))

	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			<-start
			callCtx, cancel := context.WithTimeout(ctx, raceCallTimeout)
			defer cancel()
			errs[i] = store.CreateAppointment(callCtx, appts[i], techIDs[i], bayIDs[i])
		})
	}
	close(start)
	wg.Wait()

	return errs
}

// assertRaceOutcome checks what the database holds once both writers have
// returned: exactly one succeeded and exactly one lost with model.ErrConflict,
// only the winner's appointment exists in the dealership, the winner holds
// exactly two ACTIVE allocations, and nothing anywhere still references the
// loser. uniqueResourceIDs[i] is the resource only writer i could use, so its
// being empty proves the loser's whole transaction was rolled back.
func assertRaceOutcome(t *testing.T, db *gormio.DB, dealershipID uuid.UUID, appts []model.Appointment, techIDs, bayIDs, uniqueResourceIDs []uuid.UUID, errs []error) {
	t.Helper()

	// 1. One winner, one loser. Both errors are printed, so an outcome the test
	// did not expect (a timeout, say) is visible without a rerun.
	var nilCount, conflictCount int
	for _, err := range errs {
		if err == nil {
			nilCount++
		}
		if errors.Is(err, model.ErrConflict) {
			conflictCount++
		}
	}
	require.Equal(t, 1, nilCount, "exactly one writer must succeed; errors: %v", errs)
	require.Equal(t, 1, conflictCount, "exactly one writer must fail with ErrConflict; errors: %v", errs)

	winner, loser := 1, 0
	if errs[0] == nil {
		winner, loser = 0, 1
	}
	t.Logf("writer %d won; writer %d lost with: %v", winner, loser, errs[loser])

	// 2. Exactly one appointment row survives, and it is the winner's.
	var persisted []model.Appointment
	require.NoError(t, db.Where("dealership_id = ?", dealershipID).Find(&persisted).Error)
	require.Len(t, persisted, 1, "only the winner's appointment may exist; errors: %v", errs)
	assert.Equal(t, appts[winner].ID, persisted[0].ID)

	// 3. Exactly two ACTIVE allocations, both owned by the winner, on the
	// winner's technician and the winner's bay.
	resourceIDs := append(append([]uuid.UUID{}, techIDs...), bayIDs...)
	var active []model.ResourceAllocation
	require.NoError(t, db.Where("status = 'ACTIVE' AND resource_id IN ?", resourceIDs).Find(&active).Error)
	require.Len(t, active, 2, "the winner must hold exactly two active allocations; errors: %v", errs)
	allocated := map[uuid.UUID]bool{}
	for _, alloc := range active {
		assert.Equal(t, appts[winner].ID, alloc.AppointmentID,
			"allocation on resource %s must belong to the winner", alloc.ResourceID)
		allocated[alloc.ResourceID] = true
	}
	assert.True(t, allocated[techIDs[winner]], "the winner must hold its technician %s", techIDs[winner])
	assert.True(t, allocated[bayIDs[winner]], "the winner must hold its bay %s", bayIDs[winner])

	// 4. Nothing references the loser: neither its appointment nor any
	// allocation. In the shared-bay case the technician allocation was already
	// inserted when the bay insert failed, so this is the rollback assertion.
	var loserAppointments int64
	require.NoError(t, db.Model(&model.Appointment{}).Where("id = ?", appts[loser].ID).Count(&loserAppointments).Error)
	assert.Zero(t, loserAppointments, "the loser's appointment %s must be rolled back", appts[loser].ID)

	var loserAllocations int64
	require.NoError(t, db.Model(&model.ResourceAllocation{}).Where("appointment_id = ?", appts[loser].ID).Count(&loserAllocations).Error)
	assert.Zero(t, loserAllocations, "the loser must keep no allocation, not even one written before the conflict")

	// 5. The resource only the loser wanted stays completely unallocated.
	var uniqueAllocations int64
	require.NoError(t, db.Model(&model.ResourceAllocation{}).Where("resource_id = ?", uniqueResourceIDs[loser]).Count(&uniqueAllocations).Error)
	assert.Zero(t, uniqueAllocations, "the loser's exclusive resource %s must have no allocation at all", uniqueResourceIDs[loser])
}

// TestStoreCreateAppointmentRace makes two writers book the same hour of the
// same resource at the same time, so no_overlapping_resource_allocations (SQLSTATE
// 23P01) fires inside CreateAppointment and the loser gets model.ErrConflict.
// Both subtests call the store directly: the service would have filtered the
// contended resource out of its candidate lists before it ever reached an
// insert, so a race is the only way to exercise those error branches.
//
// The "same service bay" subtest also proves the transaction rolls back work it
// had already written: the loser's technician allocation succeeds, the bay
// allocation after it does not, and assertion 4 and 5 then require the
// technician allocation to be gone.
//
// On determinism: the outcome does not depend on the goroutines actually
// overlapping. If one transaction finishes first, the second one's insert on the
// contended resource blocks on the first, and reports 23P01 as soon as the first
// commits. The channel that releases both writers only makes genuine overlap
// likely; no assertion looks at timing.
func TestStoreCreateAppointmentRace(t *testing.T) {
	// Both writers want the one technician. They use different bays, so the
	// first insert inside the transaction is the one that conflicts.
	t.Run("same technician", func(t *testing.T) {
		store, provider := openRaceStore(t)
		db := provider.GetDB(context.Background())

		loc := raceZone(t)
		start := time.Date(2027, 1, 4, 10, 0, 0, 0, loc)
		end := start.Add(60 * time.Minute)

		dealershipID := uuid.New()
		serviceTypeID := uuid.New()
		customerID := uuid.New()
		vehicleID := uuid.New()
		sharedTechID := uuid.New()
		techIDs := []uuid.UUID{sharedTechID, sharedTechID}
		bayIDs := []uuid.UUID{uuid.New(), uuid.New()}
		// The bays are what each writer has to itself.
		uniqueResourceIDs := bayIDs
		resourceIDs := []uuid.UUID{sharedTechID, bayIDs[0], bayIDs[1]}
		apptIDs := []uuid.UUID{uuid.New(), uuid.New()}

		t.Cleanup(func() {
			db := provider.GetDB(context.Background())
			deleteRaceRows(t, db, &model.ResourceAllocation{}, "appointment_id IN ?", apptIDs)
			deleteRaceRows(t, db, &model.ResourceAllocation{}, "resource_id IN ?", resourceIDs)
			deleteRaceRows(t, db, &model.Appointment{}, "id IN ?", apptIDs)
			deleteRaceRows(t, db, &model.Resource{}, "id IN ?", resourceIDs)
			deleteRaceRows(t, db, &model.Vehicle{}, "id = ?", vehicleID)
			deleteRaceRows(t, db, &model.Customer{}, "id = ?", customerID)
			deleteRaceRows(t, db, &model.ServiceType{}, "id = ?", serviceTypeID)
			deleteRaceRows(t, db, &model.Dealership{}, "id = ?", dealershipID)
		})

		createRaceBase(t, db, dealershipID, serviceTypeID, customerID, vehicleID)
		createRaceResource(t, db, dealershipID, sharedTechID, "TECHNICIAN")
		for _, bayID := range bayIDs {
			createRaceResource(t, db, dealershipID, bayID, "SERVICE_BAY")
		}
		appts := newRaceAppointments(apptIDs, dealershipID, serviceTypeID, customerID, vehicleID, start, end)

		errs := raceCreateAppointment(context.Background(), store, appts, techIDs, bayIDs)

		assertRaceOutcome(t, provider.GetDB(context.Background()), dealershipID, appts, techIDs, bayIDs, uniqueResourceIDs, errs)
	})

	// Both writers want the one bay. Each gets its own technician first, so the
	// conflict happens on the second insert, after a row was already written.
	t.Run("same service bay", func(t *testing.T) {
		store, provider := openRaceStore(t)
		db := provider.GetDB(context.Background())

		loc := raceZone(t)
		start := time.Date(2027, 1, 4, 10, 0, 0, 0, loc)
		end := start.Add(60 * time.Minute)

		dealershipID := uuid.New()
		serviceTypeID := uuid.New()
		customerID := uuid.New()
		vehicleID := uuid.New()
		sharedBayID := uuid.New()
		techIDs := []uuid.UUID{uuid.New(), uuid.New()}
		bayIDs := []uuid.UUID{sharedBayID, sharedBayID}
		// The technicians are what each writer has to itself.
		uniqueResourceIDs := techIDs
		resourceIDs := []uuid.UUID{techIDs[0], techIDs[1], sharedBayID}
		apptIDs := []uuid.UUID{uuid.New(), uuid.New()}

		t.Cleanup(func() {
			db := provider.GetDB(context.Background())
			deleteRaceRows(t, db, &model.ResourceAllocation{}, "appointment_id IN ?", apptIDs)
			deleteRaceRows(t, db, &model.ResourceAllocation{}, "resource_id IN ?", resourceIDs)
			deleteRaceRows(t, db, &model.Appointment{}, "id IN ?", apptIDs)
			deleteRaceRows(t, db, &model.Resource{}, "id IN ?", resourceIDs)
			deleteRaceRows(t, db, &model.Vehicle{}, "id = ?", vehicleID)
			deleteRaceRows(t, db, &model.Customer{}, "id = ?", customerID)
			deleteRaceRows(t, db, &model.ServiceType{}, "id = ?", serviceTypeID)
			deleteRaceRows(t, db, &model.Dealership{}, "id = ?", dealershipID)
		})

		createRaceBase(t, db, dealershipID, serviceTypeID, customerID, vehicleID)
		for _, techID := range techIDs {
			createRaceResource(t, db, dealershipID, techID, "TECHNICIAN")
		}
		createRaceResource(t, db, dealershipID, sharedBayID, "SERVICE_BAY")
		appts := newRaceAppointments(apptIDs, dealershipID, serviceTypeID, customerID, vehicleID, start, end)

		errs := raceCreateAppointment(context.Background(), store, appts, techIDs, bayIDs)

		assertRaceOutcome(t, provider.GetDB(context.Background()), dealershipID, appts, techIDs, bayIDs, uniqueResourceIDs, errs)
	})
}
