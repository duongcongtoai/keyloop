package seed

// The cases in this file run SeedData against a real PostgreSQL database, because
// the behaviour they pin down is entirely database behaviour: deleting an
// appointment has to cascade through resource_allocations (ON DELETE CASCADE) so
// that no ACTIVE row survives to collide with the next run through the partial
// exclusion constraint no_overlapping_resource_allocations. An in-memory test
// cannot observe either of those.
//
// Every case books its own rows and deletes them again from t.Cleanup, so the
// database is left holding only the master data SeedData writes.

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	dbprovider "github.com/duongcongtoai/helper/db/gorm"
	"github.com/duongcongtoai/helper/db/migrate"
	dbtest "github.com/duongcongtoai/helper/db/test"
	"github.com/duongcongtoai/helper/internal/scheduler/model"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	gormio "gorm.io/gorm"
)

// seedTestDatabaseURL resolves the DSN the same way the repository's other
// database-backed tests describe it: TEST_DATABASE_URL first, then DATABASE_URL
// (which is what `make test` exports), then the db/test default. A missing
// database makes the case fail when it opens the connection; it never silently
// passes.
func seedTestDatabaseURL() string {
	if value := os.Getenv("TEST_DATABASE_URL"); value != "" {
		return value
	}
	if value := os.Getenv("DATABASE_URL"); value != "" {
		return value
	}
	return dbtest.GetDatabaseURL()
}

// openSeedTestDB opens the database named by seedTestDatabaseURL, applies the
// migrations, and returns a provider the cases hand to SeedData plus the handle
// they count rows with. The pool closes when the test ends.
func openSeedTestDB(t *testing.T) (dbprovider.Provider, *gormio.DB) {
	t.Helper()

	dsn := seedTestDatabaseURL()

	gormDB, err := gormio.Open(postgres.Open(dsn), &gormio.Config{
		Logger: dbprovider.NewLogger(zerolog.Nop()),
	})
	require.NoError(t, err, "cannot open the test database at %s", dsn)

	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, migrate.Up(context.Background(), sqlDB))

	provider := dbprovider.New(gormDB)
	return &provider, gormDB
}

// seedSlot is one confirmed appointment of the seeded dealership together with the
// single ACTIVE allocation that holds a resource for it. It stands in for a
// booking a previous `make harness` run left behind.
type seedSlot struct {
	// appointmentID is the primary key of the appointment row book inserts. The
	// helpers delete by it, so the case that owns a slot always can.
	appointmentID uuid.UUID
	// resourceID is the seeded resource the ACTIVE allocation holds: one of the
	// technician or service-bay ids SeedData creates.
	resourceID uuid.UUID
	// start is the inclusive lower bound of the booked hour, and the start_time of
	// the appointment row.
	start time.Time
	// end is the exclusive upper bound of the booked hour, one hour after start,
	// and the end_time of the appointment row.
	end time.Time
}

// newSeedSlot builds a slot of one hour starting at start on resourceID.
func newSeedSlot(resourceID uuid.UUID, start time.Time) seedSlot {
	return seedSlot{
		appointmentID: uuid.New(),
		resourceID:    resourceID,
		start:         start,
		end:           start.Add(time.Hour),
	}
}

// book writes slot as one transaction: the appointment row and its ACTIVE
// allocation, in the shape a real booking writes them. The allocation is the row
// the exclusion constraint looks at, so it has to be a genuine tstzrange over the
// booked hour.
//
// Bookings go through provider.Transaction rather than the bare handle so the two
// rows land atomically, the way the store writes them. SeedData cannot run inside
// that transaction: the helper provider opens a fresh transaction instead of
// joining the one in the context, so a nested SeedData would block on the
// uncommitted fixture rows and could not see them either. Every case therefore
// commits its booking first and then calls SeedData.
func book(t *testing.T, provider dbprovider.Provider, slot seedSlot) {
	t.Helper()

	timeRange := fmt.Sprintf("[%s,%s)", slot.start.UTC().Format(time.RFC3339Nano), slot.end.UTC().Format(time.RFC3339Nano))

	err := provider.Transaction(context.Background(), func(txCtx context.Context) error {
		db := provider.GetDB(txCtx)
		if err := db.Create(&model.Appointment{
			ID:              slot.appointmentID,
			CustomerID:      SeedCustomerID,
			VehicleID:       SeedVehicle1ID,
			DealershipID:    SeedDealershipID,
			ServiceTypeID:   SeedServiceTypeOilChangeID,
			StartTime:       slot.start,
			EndTime:         slot.end,
			DurationMinutes: int(slot.end.Sub(slot.start) / time.Minute),
			Status:          "CONFIRMED",
			CreatedAt:       time.Now(),
		}).Error; err != nil {
			return fmt.Errorf("failed to insert appointment %s: %w", slot.appointmentID, err)
		}
		if err := db.Create(&model.ResourceAllocation{
			ID:            uuid.New(),
			AppointmentID: slot.appointmentID,
			ResourceID:    slot.resourceID,
			TimeRange:     timeRange,
			Status:        "ACTIVE",
		}).Error; err != nil {
			return fmt.Errorf("failed to insert allocation on resource %s: %w", slot.resourceID, err)
		}
		return nil
	})
	require.NoError(t, err, "book appointment %s on resource %s", slot.appointmentID, slot.resourceID)
}

// unbook removes the two rows book wrote. It runs from t.Cleanup even when a case
// failed, so a failing case cannot leave an ACTIVE allocation for the next one.
func unbook(t *testing.T, provider dbprovider.Provider, slot seedSlot) {
	t.Helper()

	db := provider.GetDB(context.Background())
	if err := db.Where("appointment_id = ?", slot.appointmentID).Delete(&model.ResourceAllocation{}).Error; err != nil {
		t.Errorf("cleanup: delete allocations of appointment %s: %v", slot.appointmentID, err)
	}
	if err := db.Where("id = ?", slot.appointmentID).Delete(&model.Appointment{}).Error; err != nil {
		t.Errorf("cleanup: delete appointment %s: %v", slot.appointmentID, err)
	}
}

// countDealershipAppointments returns how many appointments the seeded dealership
// holds.
func countDealershipAppointments(t *testing.T, db *gormio.DB) int64 {
	t.Helper()

	var count int64
	require.NoError(t, db.Model(&model.Appointment{}).
		Where("dealership_id = ?", SeedDealershipID).Count(&count).Error)
	return count
}

// countAllocationsForAppointment returns how many resource_allocations rows still
// reference the appointment, whatever their status. A non-zero answer after
// SeedData means the cascade did not fire.
func countAllocationsForAppointment(t *testing.T, db *gormio.DB, appointmentID uuid.UUID) int64 {
	t.Helper()

	var count int64
	require.NoError(t, db.Model(&model.ResourceAllocation{}).
		Where("appointment_id = ?", appointmentID).Count(&count).Error)
	return count
}

// countActiveAllocations returns how many ACTIVE allocations still hold any of the
// given resources. This is the count the next run's inserts collide with.
func countActiveAllocations(t *testing.T, db *gormio.DB, resourceIDs []uuid.UUID) int64 {
	t.Helper()

	var count int64
	require.NoError(t, db.Model(&model.ResourceAllocation{}).
		Where("status = 'ACTIVE' AND resource_id IN ?", resourceIDs).Count(&count).Error)
	return count
}

// TestSeedDataClearsPriorBookings pins the defect that made `make harness` fail on
// its second run: SeedData cleaned up the seeded schedules but never the seeded
// dealership's bookings, so the near-future slots the first run occupied stayed
// taken and the second run reported scheduling conflicts.
//
// The three cases cover, in order: seeding twice still succeeds, a booking made
// after seeding is gone once SeedData runs again (both the appointment and, through
// the cascade, its allocation), and the slot that booking held can be allocated
// again afterwards. The last two fail without the appointments delete in SeedData:
// the counts stay at one, and re-inserting the same (resource_id, time_range) pair
// as an ACTIVE allocation raises 23P01.
func TestSeedDataClearsPriorBookings(t *testing.T) {
	provider, db := openSeedTestDB(t)
	ctx := context.Background()

	// A near-future hour, rounded so the two cases that must collide use exactly the
	// same range. The harness books the window around now plus a fortnight, and the
	// constraint only cares about overlap, not about how far ahead the slot is.
	start := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Hour)

	seededResourceIDs := []uuid.UUID{SeedTech1ID, SeedTech2ID, SeedBay1ID, SeedBay2ID}

	cases := []struct {
		// name is the subtest name, so a failure names the behaviour that broke.
		name string
		// run is the whole case: its bookings, the re-seeding, and the assertions.
		run func(t *testing.T)
	}{
		{
			name: "seeding twice succeeds and keeps one copy of the master data",
			run: func(t *testing.T) {
				require.NoError(t, SeedData(ctx, provider), "first seeding")
				require.NoError(t, SeedData(ctx, provider), "second seeding must not fail")

				var technicians int64
				require.NoError(t, db.Model(&model.Technician{}).
					Where("resource_id IN ?", []uuid.UUID{SeedTech1ID, SeedTech2ID}).
					Count(&technicians).Error)
				assert.Equal(t, int64(2), technicians, "re-seeding must not duplicate the seeded technicians")
			},
		},
		{
			name: "a booking made after seeding is removed by the next seeding",
			run: func(t *testing.T) {
				require.NoError(t, SeedData(ctx, provider))

				slot := newSeedSlot(SeedTech1ID, start)
				t.Cleanup(func() { unbook(t, provider, slot) })
				book(t, provider, slot)

				// The fixture really landed, so a zero below is SeedData's doing.
				require.Equal(t, int64(1), countDealershipAppointments(t, db))
				require.Equal(t, int64(1), countActiveAllocations(t, db, []uuid.UUID{slot.resourceID}))

				require.NoError(t, SeedData(ctx, provider), "seeding over an existing booking")

				assert.Zero(t, countDealershipAppointments(t, db),
					"seeding must clear the seeded dealership's bookings from previous runs")
				assert.Zero(t, countAllocationsForAppointment(t, db, slot.appointmentID),
					"deleting the appointment must cascade to its resource_allocations rows")
				assert.Zero(t, countActiveAllocations(t, db, seededResourceIDs),
					"no ACTIVE allocation may survive on a seeded resource to block the next run")
			},
		},
		{
			name: "a slot occupied before seeding is free to allocate again after it",
			run: func(t *testing.T) {
				require.NoError(t, SeedData(ctx, provider))

				held := newSeedSlot(SeedBay1ID, start)
				t.Cleanup(func() { unbook(t, provider, held) })
				book(t, provider, held)

				require.NoError(t, SeedData(ctx, provider), "seeding over an existing booking")

				// The exact same resource over the exact same hour, under a different
				// appointment. With the old booking still present this insert is
				// rejected by no_overlapping_resource_allocations (SQLSTATE 23P01),
				// which is the error the second harness run used to surface.
				fresh := newSeedSlot(SeedBay1ID, start)
				t.Cleanup(func() { unbook(t, provider, fresh) })
				book(t, provider, fresh)

				assert.Equal(t, int64(1), countActiveAllocations(t, db, []uuid.UUID{SeedBay1ID}),
					"only the new booking may hold the bay for that hour")
				assert.Zero(t, countAllocationsForAppointment(t, db, held.appointmentID),
					"the booking made before re-seeding must be gone")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, tc.run)
	}
}
