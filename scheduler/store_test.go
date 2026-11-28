package scheduler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	gormio "gorm.io/gorm"

	dbprovider "github.com/duongcongtoai/helper/db/gorm"
	"github.com/duongcongtoai/helper/db/migrate"
	dbtest "github.com/duongcongtoai/helper/db/test"
	"github.com/duongcongtoai/helper/internal/seed"
	"github.com/duongcongtoai/helper/scheduler/model"
)

// The store talks to PostgreSQL directly, so its eligibility and atomic-booking
// rules can only be pinned against a real database. Every case below runs
// through newStoreFixture, which seeds the master data and then creates a private
// dealership. Because the eligibility queries filter on resources.dealership_id,
// that dealership isolates one case's fixtures from the seeded technicians and
// bays, so a query result is either "the fixture resource" or "nobody".

// storeDateLayout is the YYYY-MM-DD layout shared by ScheduleWindow.Date and
// technician_qualifications.valid_until.
const storeDateLayout = "2006-01-02"

// storeMonday is the fixed Monday the windows under test are built on. A weekday
// matches the Monday-to-Friday work schedules the fixtures insert, and it stays
// clear of the daylight-saving transitions in Europe/Berlin, which fall on
// Sundays and would make the dealership-local clock strings ambiguous.
var storeMonday = time.Date(2027, 1, 4, 0, 0, 0, 0, storeZone)

// storeZone and storeZoneName are the dealership location used by the fixtures.
// They mirror getNextWeekdayAtHour's tzdata fallback: when the machine has no
// zoneinfo, both the dealership row and the window are derived from UTC, so the
// wall-clock comparisons keep holding.
var storeZone, storeZoneName = func() (*time.Location, string) {
	if loc, err := time.LoadLocation("Europe/Berlin"); err == nil {
		return loc, "Europe/Berlin"
	}
	return time.UTC, "UTC"
}()

// storeFixtureDealershipName tags the dealerships this file creates, so leftover
// rows from an interrupted run are recognisable.
const storeFixtureDealershipName = "Keyloop Store Test Dealership"

// storeFixtureNonce is unique per test-binary run. Combined with the test name it
// gives every case its own dealership id, so two processes executing this file at
// the same time (for example a package-wide run next to a targeted one) can never
// delete or collide with each other's fixture rows.
var storeFixtureNonce = uuid.New()

// storeFixture is a model.GormStore bound to the test database, plus the private
// dealership that isolates one case's rows from everything else.
type storeFixture struct {
	// t is the test the fixtures belong to; helpers report through it.
	t *testing.T
	// ctx is the context every store call in the case uses.
	ctx context.Context
	// provider hands out the GORM session used for fixture writes and assertions.
	provider *dbprovider.GormDB
	// store is the system under test.
	store *model.GormStore
	// dealershipID is the private dealership holding the fixture rows.
	dealershipID uuid.UUID
	// window is the dealership-local schedule window under test: 10:00-11:00 on
	// storeMonday, one hour long so duration assumptions stay readable.
	window model.ScheduleWindow
}

// fixtureWindow returns the schedule window every case queries: 10:00-11:00 on
// storeMonday in the fixture zone. It is computed without touching the database so
// a case table can be built from it before that case's own fixture exists.
func fixtureWindow(t *testing.T) model.ScheduleWindow {
	t.Helper()

	start := time.Date(storeMonday.Year(), storeMonday.Month(), storeMonday.Day(), 10, 0, 0, 0, storeZone)
	w, err := model.NewScheduleWindow(storeZoneName, start, start.Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, int16(1), w.Weekday, "the window must fall on the weekday the fixtures schedule")
	require.Equal(t, "10:00:00", w.StartClock)
	require.Equal(t, "11:00:00", w.EndClock)
	return w
}

// windowDate shifts the window's local calendar date by n days and renders it in
// the YYYY-MM-DD layout valid_until stores. windowDate(t, w, 0) is the window's
// own date, which is what "today" means for the valid_until comparison, and
// windowDate(t, w, -1) is the day before it.
func windowDate(t *testing.T, w model.ScheduleWindow, offsetDays int) string {
	t.Helper()

	day, err := time.Parse(storeDateLayout, w.Date)
	require.NoError(t, err)
	return day.AddDate(0, 0, offsetDays).Format(storeDateLayout)
}

// newStoreFixture opens TEST_DATABASE_URL (or DATABASE_URL, then db/test's
// default), applies migrations, seeds the master data, and returns an isolated
// dealership plus the one-hour window every case queries with. It removes the
// fixture rows both before the dealership is created and in t.Cleanup, so each
// case starts from an empty dealership and the file is rerunnable against a single
// long-lived database. The seeded master data is left in place: seed.SeedData is
// idempotent and shared with the HTTP tests.
func newStoreFixture(t *testing.T) *storeFixture {
	t.Helper()
	ctx := context.Background()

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
	// A missing database fails loudly; a database-backed test never silently passes.
	require.NoError(t, err, "cannot open the test database at %s", dsn)

	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	require.NoError(t, migrate.Up(ctx, sqlDB))

	provider := dbprovider.New(gormDB)
	require.NoError(t, seed.SeedData(ctx, &provider))

	f := &storeFixture{
		t:      t,
		ctx:    ctx,
		store:  model.NewGormStore(&provider),
		window: fixtureWindow(t),
		// One dealership per case, keyed by the case name and a per-run nonce: a
		// case never inherits another case's candidates, and an interrupted run
		// leaves tagged rows behind instead of breaking the next run.
		dealershipID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("keyloop-store-test/"+storeFixtureNonce.String()+"/"+t.Name())),
	}
	f.provider = &provider

	// Best-effort pre-clean: normally a no-op because the id is fresh, but it
	// makes a re-run of the same binary idempotent.
	f.deleteFixtureRows()
	require.NoError(t, f.db().Create(&model.Dealership{
		ID:       f.dealershipID,
		Name:     storeFixtureDealershipName,
		Timezone: storeZoneName,
	}).Error)
	t.Cleanup(f.deleteFixtureRows)

	return f
}

// db returns a fresh GORM session from the fixture's provider.
func (f *storeFixture) db() *gormio.DB {
	return f.provider.GetDB(f.ctx)
}

// deleteFixtureRows removes every row shape a fixture can write under the private
// dealership, in dependency order: allocations first (resource_allocations has no
// cascade from resources), then the appointments that own them, then the
// unavailability records, work schedules, qualifications and subtype links, then
// technicians, bays, resources and finally the dealership. Each entry is a model
// delete through the provider handle, scoped by a subquery on
// resources.dealership_id, so it can never reach the seeded master data.
func (f *storeFixture) deleteFixtureRows() {
	// resourceScope selects the fixture dealership's resource ids.
	const resourceScope = "SELECT id FROM resources WHERE dealership_id = ?"
	// technicianScope selects the fixture dealership's technician ids.
	const technicianScope = "technician_id IN (SELECT resource_id FROM technicians WHERE resource_id IN (" + resourceScope + "))"
	// bayScope selects the fixture dealership's service bay ids.
	const bayScope = "service_bay_id IN (SELECT resource_id FROM service_bays WHERE resource_id IN (" + resourceScope + "))"

	deletes := []struct {
		// label names the table in a cleanup failure.
		label string
		// model is the row type to delete.
		model any
		// where scopes the delete to the fixture dealership.
		where string
	}{
		{"resource_allocations", &model.ResourceAllocation{}, "resource_id IN (" + resourceScope + ")"},
		{"resource_allocations", &model.ResourceAllocation{}, "appointment_id IN (SELECT id FROM appointments WHERE dealership_id = ?)"},
		{"appointments", &model.Appointment{}, "dealership_id = ?"},
		{"resource_unavailability", &model.ResourceUnavailability{}, "resource_id IN (" + resourceScope + ")"},
		{"technician_work_schedule", &model.TechnicianWorkSchedule{}, technicianScope},
		{"service_bay_work_schedule", &model.ServiceBayWorkSchedule{}, bayScope},
		{"technician_qualifications", &model.TechnicianQualification{}, technicianScope},
		{"service_bay_service_types", &model.ServiceBayServiceType{}, bayScope},
		{"technicians", &model.Technician{}, "resource_id IN (" + resourceScope + ")"},
		{"service_bays", &model.ServiceBay{}, "resource_id IN (" + resourceScope + ")"},
		{"resources", &model.Resource{}, "dealership_id = ?"},
		{"dealerships", &model.Dealership{}, "id = ?"},
	}

	for _, entry := range deletes {
		// A fresh handle per statement keeps GORM's conditions from leaking
		// between deletes.
		db := f.db()
		if err := db.Where(entry.where, f.dealershipID).Delete(entry.model).Error; err != nil {
			f.t.Errorf("failed to clean store fixture rows from %s: %v", entry.label, err)
			return
		}
	}
}

// period is a half-open [start, end) range of absolute instants, which is how the
// resource_unavailability rows and the allocation ranges are compared to a window.
type period struct {
	// start is the inclusive lower bound.
	start time.Time
	// end is the exclusive upper bound.
	end time.Time
}

// resourceSpec describes the fixture rows created for one schedulable resource.
type resourceSpec struct {
	// shiftStart is the dealership-local clock time the work-schedule rows for
	// the window weekday open at.
	shiftStart model.ClockTime
	// shiftEnd is the dealership-local clock time the work-schedule rows for the
	// window weekday close at.
	shiftEnd model.ClockTime
	// shiftRows is how many identical work-schedule rows to insert; zero means
	// one. This is the join-multiplying row set SELECT DISTINCT has to collapse:
	// technician_qualifications and service_bay_service_types cannot themselves
	// hold duplicates, because their composite primary key
	// (resource, service_type) rejects a second identical row.
	shiftRows int
	// validUntil is technician_qualifications.valid_until as a YYYY-MM-DD
	// literal; an empty string stores NULL. Bays ignore it.
	validUntil string
	// unavailable, when set, is a resource_unavailability row for the resource.
	unavailable *period
	// blockedStatus is the status of the competing allocation row in blocked,
	// either "ACTIVE" or "CANCELLED"; only an ACTIVE one is expected to exclude
	// the resource from the candidate set.
	blockedStatus string
	// blocked, when set, is the range of an existing allocation for the resource
	// owned by a separate appointment. See blockedStatus for that appointment's
	// status, and createAllocation for how the row is written.
	blocked *period
}

// clock builds a dealership-local wall-clock time for a work-schedule row.
func clock(hour, minute int) model.ClockTime {
	return model.ClockTime{Hour: hour, Minute: minute}
}

// baselineSpec is a resource nothing blocks: a shift wider than the window, one
// work-schedule row, no qualification expiry, no unavailability, no allocation.
func baselineSpec() resourceSpec {
	return resourceSpec{shiftStart: clock(8, 0), shiftEnd: clock(18, 0)}
}

// createResource inserts one ACTIVE resource of resourceType ("TECHNICIAN" or
// "SERVICE_BAY") qualified for the seeded oil-change service type, together with
// the extra rows spec asks for, and returns its resource id.
func (f *storeFixture) createResource(t *testing.T, resourceType string, spec resourceSpec) uuid.UUID {
	t.Helper()
	db := f.db()
	id := uuid.New()

	require.NoError(t, db.Create(&model.Resource{
		ID:           id,
		DealershipID: f.dealershipID,
		ResourceType: resourceType,
		Status:       "ACTIVE",
	}).Error)

	shiftRows := spec.shiftRows
	if shiftRows <= 0 {
		shiftRows = 1
	}

	switch resourceType {
	case "TECHNICIAN":
		require.NoError(t, db.Create(&model.Technician{ResourceID: id, Name: "Store Fixture Technician"}).Error)
		// valid_until is written as a date literal rather than a time.Time so no
		// session timezone conversion can move the stored calendar date.
		require.NoError(t, db.Exec(
			`INSERT INTO technician_qualifications (technician_id, service_type_id, valid_until) VALUES (?, ?, ?)`,
			id, seed.SeedServiceTypeOilChangeID, nullableDate(spec.validUntil),
		).Error)
		for i := 0; i < shiftRows; i++ {
			require.NoError(t, db.Create(&model.TechnicianWorkSchedule{
				ID:           uuid.New(),
				TechnicianID: id,
				Weekday:      f.window.Weekday,
				StartTime:    spec.shiftStart,
				EndTime:      spec.shiftEnd,
			}).Error)
		}
	case "SERVICE_BAY":
		require.NoError(t, db.Create(&model.ServiceBay{
			ResourceID: id,
			Name:       "Store Fixture Bay",
			BayType:    "GENERAL",
		}).Error)
		require.NoError(t, db.Create(&model.ServiceBayServiceType{
			ServiceBayID:  id,
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
		}).Error)
		for i := 0; i < shiftRows; i++ {
			require.NoError(t, db.Create(&model.ServiceBayWorkSchedule{
				ID:           uuid.New(),
				ServiceBayID: id,
				Weekday:      f.window.Weekday,
				StartTime:    spec.shiftStart,
				EndTime:      spec.shiftEnd,
			}).Error)
		}
	default:
		t.Fatalf("unknown resource type %q", resourceType)
	}

	if spec.unavailable != nil {
		reason := "store fixture unavailability"
		require.NoError(t, db.Create(&model.ResourceUnavailability{
			ID:         uuid.New(),
			ResourceID: id,
			StartTime:  spec.unavailable.start,
			EndTime:    spec.unavailable.end,
			Reason:     &reason,
		}).Error)
	}

	if spec.blocked != nil {
		f.createAllocation(t, id, spec.blockedStatus, *spec.blocked)
	}

	return id
}

// nullableDate renders a YYYY-MM-DD fixture value, mapping the empty string to a
// SQL NULL.
func nullableDate(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// rangeLiteral renders p the way the store writes it: a half-open range of UTC
// instants.
func (p period) rangeLiteral() string {
	return fmt.Sprintf("[%s,%s)", p.start.UTC().Format(time.RFC3339Nano), p.end.UTC().Format(time.RFC3339Nano))
}

// createAllocation plants an appointment in the fixture dealership plus one
// allocation of the given status over p for resourceID. The appointment is needed
// because resource_allocations.appointment_id is a NOT NULL foreign key.
func (f *storeFixture) createAllocation(t *testing.T, resourceID uuid.UUID, status string, p period) {
	t.Helper()
	db := f.db()

	minutes := int(p.end.Sub(p.start) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	if status == "" {
		status = "ACTIVE"
	}

	apptID := uuid.New()
	require.NoError(t, db.Exec(
		`INSERT INTO appointments
			(id, customer_id, vehicle_id, dealership_id, service_type_id, start_time, end_time, duration_minutes, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'CONFIRMED')`,
		apptID, seed.SeedCustomerID, seed.SeedVehicle1ID, f.dealershipID, seed.SeedServiceTypeOilChangeID,
		p.start.UTC().Format(time.RFC3339Nano), p.end.UTC().Format(time.RFC3339Nano), minutes,
	).Error)
	require.NoError(t, db.Exec(
		`INSERT INTO resource_allocations (id, appointment_id, resource_id, time_range, status) VALUES (?, ?, ?, ?, ?)`,
		uuid.New(), apptID, resourceID, p.rangeLiteral(), status,
	).Error)
}

// find runs the eligibility query under test for resourceType and fails the test
// if the store returns an error.
func (f *storeFixture) find(t *testing.T, resourceType string) []uuid.UUID {
	t.Helper()

	var ids []uuid.UUID
	var err error
	switch resourceType {
	case "TECHNICIAN":
		ids, err = f.store.FindEligibleTechnicians(f.ctx, f.dealershipID, seed.SeedServiceTypeOilChangeID, f.window)
	case "SERVICE_BAY":
		ids, err = f.store.FindEligibleServiceBays(f.ctx, f.dealershipID, seed.SeedServiceTypeOilChangeID, f.window)
	default:
		t.Fatalf("unknown resource type %q", resourceType)
	}
	require.NoError(t, err)
	return ids
}

// newAppointment builds a CONFIRMED appointment for the window referencing the
// seeded customer, vehicle and service type inside the fixture dealership.
func (f *storeFixture) newAppointment() model.Appointment {
	return model.Appointment{
		ID:              uuid.New(),
		CustomerID:      seed.SeedCustomerID,
		VehicleID:       seed.SeedVehicle1ID,
		DealershipID:    f.dealershipID,
		ServiceTypeID:   seed.SeedServiceTypeOilChangeID,
		StartTime:       f.window.Start,
		EndTime:         f.window.End,
		DurationMinutes: int(f.window.End.Sub(f.window.Start) / time.Minute),
		Status:          "CONFIRMED",
		CreatedAt:       time.Now(),
	}
}

// eligibilityCase is one row of the eligibility table shared by both resource
// kinds. Each case gets its own fixture, so the dealership holds exactly the one
// resource the case inserts and every assertion names that id.
type eligibilityCase struct {
	// name describes the rule and the expected outcome.
	name string
	// spec is the fixture to create.
	spec resourceSpec
	// wantEligible is whether the fixture resource must appear in the result.
	wantEligible bool
	// wantOnlySelf pins the result to exactly the id the case inserted. It is set
	// where the case must also prove the query returns one row per resource,
	// which is the SELECT DISTINCT contract.
	wantOnlySelf bool
}

// runEligibilityCases runs one isolated fixture per case: the fixture deletes the
// private dealership's rows before creating it and again in cleanup, so no case
// inherits another case's technicians, bays, allocations or unavailability
// records. Assertions name the id the case inserted instead of counting rows
// against shared data.
func runEligibilityCases(t *testing.T, resourceType string, cases func(*testing.T, model.ScheduleWindow) []eligibilityCase) {
	t.Helper()

	w := fixtureWindow(t)
	for _, tc := range cases(t, w) {
		t.Run(tc.name, func(t *testing.T) {
			f := newStoreFixture(t)
			require.Equal(t, w, f.window, "the fixture must query the window the case was built for")

			id := f.createResource(t, resourceType, tc.spec)
			got := f.find(t, resourceType)

			if tc.wantEligible {
				assert.Contains(t, got, id, "%s must stay eligible", resourceType)
			} else {
				assert.NotContains(t, got, id, "%s must be excluded", resourceType)
			}
			if tc.wantOnlySelf {
				assert.ElementsMatch(t, []uuid.UUID{id}, got,
					"the isolated dealership holds exactly the %s this case inserted", resourceType)
			}
		})
	}
}

// technicianEligibilityCases pins the technician rules, including the
// resource_unavailability regression: before the fix no query read that table, so
// a technician on leave was still offered for the window.
func technicianEligibilityCases(t *testing.T, w model.ScheduleWindow) []eligibilityCase {
	return []eligibilityCase{
		{name: "nothing blocks a qualified technician", spec: baselineSpec(), wantEligible: true, wantOnlySelf: true},

		// Fix 1: resource_unavailability must be consulted.
		{
			name: "leave overlapping the window excludes the technician",
			spec: withUnavailability(resourceSpec{
				shiftStart: clock(8, 0), shiftEnd: clock(17, 0),
			}, period{start: w.Start.Add(15 * time.Minute), end: w.Start.Add(30 * time.Minute)}),
			wantEligible: false,
		},
		{
			name: "leave covering the whole window excludes the technician",
			spec: withUnavailability(baselineSpec(), period{
				start: w.Start.Add(-time.Hour), end: w.End.Add(time.Hour),
			}),
			wantEligible: false,
		},
		{
			name: "leave starting one second before the window ends excludes the technician",
			spec: withUnavailability(baselineSpec(), period{
				start: w.End.Add(-time.Second), end: w.End.Add(time.Hour),
			}),
			wantEligible: false,
		},
		{
			name: "leave ending one second after the window starts excludes the technician",
			spec: withUnavailability(baselineSpec(), period{
				start: w.Start.Add(-time.Hour), end: w.Start.Add(time.Second),
			}),
			wantEligible: false,
		},
		{
			name: "leave ending exactly at the window start keeps the technician eligible",
			spec: withUnavailability(baselineSpec(), period{
				start: w.Start.Add(-time.Hour), end: w.Start,
			}),
			wantEligible: true, wantOnlySelf: true,
		},
		{
			name: "leave starting exactly at the window end keeps the technician eligible",
			spec: withUnavailability(baselineSpec(), period{
				start: w.End, end: w.End.Add(time.Hour),
			}),
			wantEligible: true, wantOnlySelf: true,
		},

		// DISTINCT over the qualification and work-schedule joins.
		{
			name:         "duplicate join rows collapse to exactly one candidate",
			spec:         resourceSpec{shiftStart: clock(8, 0), shiftEnd: clock(17, 0), shiftRows: 3},
			wantEligible: true, wantOnlySelf: true,
		},

		// valid_until compared against the window's local date.
		{name: "a qualification with no expiry is eligible", spec: baselineSpec(), wantEligible: true, wantOnlySelf: true},
		{
			name:         "a qualification expiring on the window date is eligible",
			spec:         resourceSpec{shiftStart: clock(8, 0), shiftEnd: clock(17, 0), validUntil: windowDate(t, w, 0)},
			wantEligible: true, wantOnlySelf: true,
		},
		{
			name:         "a qualification that expired the day before the window is excluded",
			spec:         resourceSpec{shiftStart: clock(8, 0), shiftEnd: clock(17, 0), validUntil: windowDate(t, w, -1)},
			wantEligible: false,
		},

		// Shift bounds must cover the window inclusive.
		{
			name:         "a shift exactly covering the window is eligible",
			spec:         resourceSpec{shiftStart: clock(10, 0), shiftEnd: clock(11, 0)},
			wantEligible: true, wantOnlySelf: true,
		},
		{
			name:         "a shift one minute short at the start excludes the technician",
			spec:         resourceSpec{shiftStart: clock(10, 1), shiftEnd: clock(11, 0)},
			wantEligible: false,
		},
		{
			name:         "a shift one minute short at the end excludes the technician",
			spec:         resourceSpec{shiftStart: clock(10, 0), shiftEnd: clock(10, 59)},
			wantEligible: false,
		},

		// Allocation status and overlap semantics.
		{
			name: "a cancelled allocation does not block the technician",
			spec: withAllocation(baselineSpec(), "CANCELLED", period{
				start: w.Start, end: w.End,
			}),
			wantEligible: true, wantOnlySelf: true,
		},
		{
			name: "an active allocation overlapping by one second excludes the technician",
			spec: withAllocation(baselineSpec(), "ACTIVE", period{
				start: w.End.Add(-time.Second), end: w.End.Add(time.Hour),
			}),
			wantEligible: false,
		},
		{
			name: "an active allocation ending exactly at the window start does not block the technician",
			spec: withAllocation(baselineSpec(), "ACTIVE", period{
				start: w.Start.Add(-time.Hour), end: w.Start,
			}),
			wantEligible: true, wantOnlySelf: true,
		},
	}
}

// bayEligibilityCases pins the same rules for service bays. Bay maintenance is
// modelled by resource_unavailability too, and the bay queries carry their own
// copy of the NOT EXISTS predicate, so the regression is tested separately.
func bayEligibilityCases(t *testing.T, w model.ScheduleWindow) []eligibilityCase {
	return []eligibilityCase{
		{name: "nothing blocks a qualified bay", spec: baselineSpec(), wantEligible: true, wantOnlySelf: true},

		{
			name: "maintenance overlapping the window excludes the bay",
			spec: withUnavailability(baselineSpec(), period{
				start: w.Start.Add(15 * time.Minute), end: w.Start.Add(30 * time.Minute),
			}),
			wantEligible: false,
		},
		{
			name: "maintenance covering the whole window excludes the bay",
			spec: withUnavailability(baselineSpec(), period{
				start: w.Start.Add(-time.Hour), end: w.End.Add(time.Hour),
			}),
			wantEligible: false,
		},
		{
			name: "maintenance ending exactly at the window start keeps the bay eligible",
			spec: withUnavailability(baselineSpec(), period{
				start: w.Start.Add(-time.Hour), end: w.Start,
			}),
			wantEligible: true, wantOnlySelf: true,
		},
		{
			name: "maintenance starting exactly at the window end keeps the bay eligible",
			spec: withUnavailability(baselineSpec(), period{
				start: w.End, end: w.End.Add(time.Hour),
			}),
			wantEligible: true, wantOnlySelf: true,
		},

		{
			name:         "duplicate join rows collapse to exactly one candidate",
			spec:         resourceSpec{shiftStart: clock(8, 0), shiftEnd: clock(18, 0), shiftRows: 2},
			wantEligible: true, wantOnlySelf: true,
		},

		{
			name:         "a schedule exactly covering the window is eligible",
			spec:         resourceSpec{shiftStart: clock(10, 0), shiftEnd: clock(11, 0)},
			wantEligible: true, wantOnlySelf: true,
		},
		{
			name:         "a schedule one minute short at the start excludes the bay",
			spec:         resourceSpec{shiftStart: clock(10, 1), shiftEnd: clock(11, 0)},
			wantEligible: false,
		},
		{
			name:         "a schedule one minute short at the end excludes the bay",
			spec:         resourceSpec{shiftStart: clock(10, 0), shiftEnd: clock(10, 59)},
			wantEligible: false,
		},

		{
			name: "a cancelled allocation does not block the bay",
			spec: withAllocation(baselineSpec(), "CANCELLED", period{
				start: w.Start, end: w.End,
			}),
			wantEligible: true, wantOnlySelf: true,
		},
		{
			name: "an active allocation overlapping by one second excludes the bay",
			spec: withAllocation(baselineSpec(), "ACTIVE", period{
				start: w.End.Add(-time.Second), end: w.End.Add(time.Hour),
			}),
			wantEligible: false,
		},
		{
			name: "an active allocation ending exactly at the window start does not block the bay",
			spec: withAllocation(baselineSpec(), "ACTIVE", period{
				start: w.Start.Add(-time.Hour), end: w.Start,
			}),
			wantEligible: true, wantOnlySelf: true,
		},
	}
}

// withUnavailability returns a copy of spec carrying an unavailability record.
func withUnavailability(spec resourceSpec, p period) resourceSpec {
	spec.unavailable = &p
	return spec
}

// withAllocation returns a copy of spec carrying a competing allocation row.
func withAllocation(spec resourceSpec, status string, p period) resourceSpec {
	spec.blockedStatus = status
	spec.blocked = &p
	return spec
}

// TestStoreFindEligibleTechnicians asserts the technician eligibility query
// against the database, including the resource_unavailability predicate the query
// used to ignore.
func TestStoreFindEligibleTechnicians(t *testing.T) {
	runEligibilityCases(t, "TECHNICIAN", technicianEligibilityCases)
}

// TestStoreFindEligibleServiceBays asserts the service bay eligibility query
// against the database, including the maintenance predicate the query used to
// ignore.
func TestStoreFindEligibleServiceBays(t *testing.T) {
	runEligibilityCases(t, "SERVICE_BAY", bayEligibilityCases)
}

// TestStoreCreateAppointmentConflict proves the losing side of a concurrent
// booking is a domain conflict. Two bookings of the same technician over the same
// range collide on the no_overlapping_resource_allocations exclusion constraint;
// the raw SQLSTATE 23P01 used to escape the store, so mapError put it in the
// default branch and the client got a 500.
func TestStoreCreateAppointmentConflict(t *testing.T) {
	tests := []struct {
		// name describes which resource the second booking reuses.
		name string
		// reuse picks the resource the losing booking shares with the winner.
		reuse func(winnerTech, winnerBay, altTech, altBay uuid.UUID) (techID, bayID uuid.UUID)
	}{
		{
			name: "the same technician",
			reuse: func(winnerTech, winnerBay, altTech, altBay uuid.UUID) (uuid.UUID, uuid.UUID) {
				return winnerTech, altBay
			},
		},
		{
			name: "the same service bay",
			reuse: func(winnerTech, winnerBay, altTech, altBay uuid.UUID) (uuid.UUID, uuid.UUID) {
				return altTech, winnerBay
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newStoreFixture(t)
			winnerTech := f.createResource(t, "TECHNICIAN", baselineSpec())
			winnerBay := f.createResource(t, "SERVICE_BAY", baselineSpec())
			altTech := f.createResource(t, "TECHNICIAN", baselineSpec())
			altBay := f.createResource(t, "SERVICE_BAY", baselineSpec())

			winner := f.newAppointment()
			require.NoError(t, f.store.CreateAppointment(f.ctx, winner, winnerTech, winnerBay))

			loserTech, loserBay := tc.reuse(winnerTech, winnerBay, altTech, altBay)
			loser := f.newAppointment()
			err := f.store.CreateAppointment(f.ctx, loser, loserTech, loserBay)
			require.Error(t, err, "re-booking a resource over the same range must fail")
			assert.True(t, errors.Is(err, model.ErrConflict),
				"SQLSTATE 23P01 must map to model.ErrConflict, got: %v", err)
			// The wrapper text is pinned too, so the conflict cannot be confused with
			// any other ErrConflict the service produces.
			assert.Equal(t, fmt.Sprintf("resource allocation conflict: %s", model.ErrConflict), err.Error())

			// The 500 branch is what the harness used to hit; a mapped conflict
			// must answer 409 through the same function the handlers call.
			var statusErr *legacyError
			require.True(t, errors.As(mapError(err), &statusErr))
			assert.Equal(t, http.StatusConflict, statusErr.status,
				"a genuine database conflict must not reach the internal-server-error branch")
			assert.Equal(t, err.Error(), statusErr.Message, "the legacy body carries the domain message")

			// The whole transaction rolls back: no orphan appointment row for the
			// loser, and the winner keeps both of its allocations.
			var losers int64
			require.NoError(t, f.db().Table("appointments").Where("id = ?", loser.ID).Count(&losers).Error)
			assert.Zero(t, losers, "the failed create must roll back its appointment row")

			var allocations int64
			require.NoError(t, f.db().Model(&model.ResourceAllocation{}).
				Where("appointment_id = ?", winner.ID).Count(&allocations).Error)
			assert.Equal(t, int64(2), allocations, "the winning booking must be untouched")
		})
	}
}

// TestStoreCreateAppointmentWritesAllocations pins the happy path: one
// appointment row and exactly two ACTIVE allocations, one per resource kind,
// sharing the single time_range the store derives from the appointment window.
func TestStoreCreateAppointmentWritesAllocations(t *testing.T) {
	f := newStoreFixture(t)
	techID := f.createResource(t, "TECHNICIAN", baselineSpec())
	bayID := f.createResource(t, "SERVICE_BAY", baselineSpec())
	otherTechID := f.createResource(t, "TECHNICIAN", baselineSpec())
	otherBayID := f.createResource(t, "SERVICE_BAY", baselineSpec())

	first := f.newAppointment()
	require.NoError(t, f.store.CreateAppointment(f.ctx, first, techID, bayID))

	appt, allocations, err := f.store.GetAppointment(f.ctx, first.ID)
	require.NoError(t, err)
	require.NotNil(t, appt)
	assert.Equal(t, first.ID, appt.ID)
	assert.Equal(t, "CONFIRMED", appt.Status)
	assert.Equal(t, f.window.Start.UTC().Truncate(time.Microsecond), appt.StartTime.UTC().Truncate(time.Microsecond))
	assert.Equal(t, f.window.End.UTC().Truncate(time.Microsecond), appt.EndTime.UTC().Truncate(time.Microsecond))

	require.Len(t, allocations, 2, "one booking locks exactly two resources")
	// PostgreSQL normalises a range's text form on read, so the shared-range
	// contract is asserted between the two rows; the SQL check below proves the
	// stored range is exactly the appointment's window.
	seen := map[string]uuid.UUID{}
	for _, alloc := range allocations {
		assert.Equal(t, first.ID, alloc.AppointmentID)
		assert.Equal(t, "ACTIVE", alloc.Status)
		assert.Equal(t, allocations[0].TimeRange, alloc.TimeRange, "both allocations share one time_range")
		seen[alloc.ResourceType] = alloc.ResourceID
	}
	assert.Equal(t, techID, seen["TECHNICIAN"])
	assert.Equal(t, bayID, seen["SERVICE_BAY"])

	var covering int64
	require.NoError(t, f.db().Raw(
		`SELECT count(*) FROM resource_allocations
		 WHERE appointment_id = ? AND time_range = tstzrange(?, ?, '[)')`,
		first.ID, f.window.Start.UTC().Format(time.RFC3339Nano), f.window.End.UTC().Format(time.RFC3339Nano),
	).Scan(&covering).Error)
	assert.Equal(t, int64(2), covering, "both allocations cover the requested window")

	var appointments int64
	require.NoError(t, f.db().Table("appointments").Where("dealership_id = ?", f.dealershipID).Count(&appointments).Error)
	assert.Equal(t, int64(1), appointments, "exactly one appointment row is written")

	// The constraint is per resource: a disjoint pair over the same appointment
	// window must still book, which is what proves the conflict above came from
	// the reused resource and not from the range alone.
	second := f.newAppointment()
	require.NoError(t, f.store.CreateAppointment(f.ctx, second, otherTechID, otherBayID))
}

// TestStoreFindEligibleHonoursUnavailability shows the two unavailability fixes
// reach the eligibility queries the booking service now composes into its
// availability rule: a technician on leave drops out of the technician
// candidates, which makes the slot unbookable because no technician remains,
// while the bay side is untouched.
func TestStoreFindEligibleHonoursUnavailability(t *testing.T) {
	f := newStoreFixture(t)
	techID := f.createResource(t, "TECHNICIAN", withUnavailability(baselineSpec(), period{
		start: f.window.Start.Add(time.Minute), end: f.window.End.Add(-time.Minute),
	}))
	bayID := f.createResource(t, "SERVICE_BAY", baselineSpec())

	// The isolated dealership holds exactly the on-leave technician, so the
	// technician query must come back with nobody: the service derives
	// available=false from this empty list.
	techIDs, err := f.store.FindEligibleTechnicians(f.ctx, f.dealershipID, seed.SeedServiceTypeOilChangeID, f.window)
	require.NoError(t, err)
	assert.NotContains(t, techIDs, techID)
	assert.Empty(t, techIDs, "a slot whose only technician is on leave has no eligible technicians")

	// The leave only covers the technician: bay eligibility is unchanged, so
	// the composite rule fails on the technician side alone.
	bayIDs, err := f.store.FindEligibleServiceBays(f.ctx, f.dealershipID, seed.SeedServiceTypeOilChangeID, f.window)
	require.NoError(t, err)
	assert.Contains(t, bayIDs, bayID)
}

// allocationRangeRow is one resource_allocations row as PostgreSQL renders it,
// alongside a reference range built from the appointment's own timestamptz
// bounds in the same session.
type allocationRangeRow struct {
	// ResourceID is the technician or bay the allocation locks.
	ResourceID uuid.UUID `gorm:"column:resource_id"`
	// Stored is the persisted time_range in PostgreSQL's text form.
	Stored string `gorm:"column:stored"`
	// Expected is PostgreSQL's own rendering of [start_time,end_time) for the
	// appointment the allocation belongs to.
	Expected string `gorm:"column:expected"`
}

// TestStoreCreateAppointmentPersistsTimeRange pins the adapter's range
// conversion: CreateAppointment must persist, for both resources, a time_range
// equal to the half-open [start,end) range of the appointment's StartTime and
// EndTime. Both sides of the comparison are read back as PostgreSQL text from
// the same session — the stored range and a reference tstzrange composed from
// the appointment row — so the formatting is proven against Postgres's
// normalisation of timestamptz ranges rather than against a Go string, and the
// bracket characters pin lower-inclusive, upper-exclusive bounds.
func TestStoreCreateAppointmentPersistsTimeRange(t *testing.T) {
	f := newStoreFixture(t)
	techID := f.createResource(t, "TECHNICIAN", baselineSpec())
	bayID := f.createResource(t, "SERVICE_BAY", baselineSpec())

	appt := f.newAppointment()
	require.NoError(t, f.store.CreateAppointment(f.ctx, appt, techID, bayID))

	var rows []allocationRangeRow
	require.NoError(t, f.db().Raw(
		`SELECT ra.resource_id, ra.time_range::text AS stored,
		        tstzrange(a.start_time, a.end_time, '[)')::text AS expected
		 FROM resource_allocations ra
		 JOIN appointments a ON a.id = ra.appointment_id
		 WHERE ra.appointment_id = ?
		 ORDER BY ra.resource_id`,
		appt.ID,
	).Scan(&rows).Error)
	require.Len(t, rows, 2, "one booking locks exactly two resources")
	// ORDER BY resource_id sorts by uuid bytes, not by kind, so the pair is
	// matched without assuming which row comes first.
	assert.ElementsMatch(t, []uuid.UUID{techID, bayID}, []uuid.UUID{rows[0].ResourceID, rows[1].ResourceID})

	for _, row := range rows {
		require.NotEmpty(t, row.Stored, "time_range must not read back empty")
		assert.Equal(t, row.Expected, row.Stored,
			"resource %s must hold the appointment's [start,end) range", row.ResourceID)
		assert.True(t, strings.HasPrefix(row.Stored, "["), "the range must be lower-inclusive, got %q", row.Stored)
		assert.True(t, strings.HasSuffix(row.Stored, ")"), "the range must be upper-exclusive, got %q", row.Stored)
	}
}

// countByStatus returns how many rows scoped by where hold each status value, for
// the given model table. Comparing the whole map proves both directions at once:
// the rows moved to the expected status and no row was left in another one.
func (f *storeFixture) countByStatus(t *testing.T, rowModel any, where string, args ...any) map[string]int64 {
	t.Helper()

	// total avoids ROWS, a PostgreSQL keyword, as the aggregate's column name.
	type statusRow struct {
		Status string `gorm:"column:status"`
		Total  int64  `gorm:"column:total"`
	}

	var rows []statusRow
	err := f.db().Model(rowModel).
		Select("status, count(*) AS total").
		Where(where, args...).
		Group("status").
		Scan(&rows).Error
	require.NoError(t, err)

	counts := make(map[string]int64, len(rows))
	for _, row := range rows {
		counts[row.Status] = row.Total
	}
	return counts
}

// TestStoreCancelAppointment pins the cancellation contract the store owns: only
// an unknown id is model.ErrNotFound, which the handler turns into 404, while
// cancelling an already-cancelled appointment succeeds, so a repeated cancel
// answers 204 instead. Every call leaves exactly one CANCELLED appointment row and
// its allocations CANCELLED, which is also what releases the resources.
func TestStoreCancelAppointment(t *testing.T) {
	tests := []struct {
		// name describes how the appointment is cancelled.
		name string
		// unknown cancels an id no appointment row holds.
		unknown bool
		// cancels is how many times CancelAppointment is called in a row.
		cancels int
	}{
		{name: "an unknown id reports ErrNotFound", unknown: true, cancels: 1},
		{name: "the first cancel moves the appointment and both allocations to CANCELLED", cancels: 1},
		{name: "a repeated cancel is idempotent", cancels: 3},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newStoreFixture(t)

			var techID, bayID uuid.UUID
			id := uuid.New()
			if !tc.unknown {
				techID = f.createResource(t, "TECHNICIAN", baselineSpec())
				bayID = f.createResource(t, "SERVICE_BAY", baselineSpec())
				appt := f.newAppointment()
				require.NoError(t, f.store.CreateAppointment(f.ctx, appt, techID, bayID))
				id = appt.ID

				// Nothing is cancelled yet, and the live allocations make both
				// resources ineligible for the same window.
				assert.Equal(t, map[string]int64{"CONFIRMED": 1}, f.countByStatus(t, &model.Appointment{}, "id = ?", id))
				assert.Equal(t, map[string]int64{"ACTIVE": 2}, f.countByStatus(t, &model.ResourceAllocation{}, "appointment_id = ?", id))
				assert.NotContains(t, f.find(t, "TECHNICIAN"), techID)
				assert.NotContains(t, f.find(t, "SERVICE_BAY"), bayID)
			}

			for call := 1; call <= tc.cancels; call++ {
				err := f.store.CancelAppointment(f.ctx, id)
				if tc.unknown {
					require.Error(t, err, "call %d must fail for an unknown id", call)
					assert.True(t, errors.Is(err, model.ErrNotFound),
						"an unknown id must stay ErrNotFound, got: %v", err)
					assert.Equal(t, fmt.Sprintf("appointment %s: %s", id, model.ErrNotFound), err.Error())

					var statusErr *legacyError
					require.True(t, errors.As(mapError(err), &statusErr))
					assert.Equal(t, http.StatusNotFound, statusErr.status,
						"404 stays reserved for an unknown id")
					continue
				}
				require.NoError(t, err, "call %d must succeed", call)
			}

			if tc.unknown {
				assert.Empty(t, f.countByStatus(t, &model.Appointment{}, "id = ?", id))
				return
			}

			// After every call the rows hold one status each: the repeat cancel
			// changed nothing, because the UPDATE assigns the value already stored.
			assert.Equal(t, map[string]int64{"CANCELLED": 1}, f.countByStatus(t, &model.Appointment{}, "id = ?", id))
			assert.Equal(t, map[string]int64{"CANCELLED": 2}, f.countByStatus(t, &model.ResourceAllocation{}, "appointment_id = ?", id))
			assert.Contains(t, f.find(t, "TECHNICIAN"), techID, "the technician is free again")
			assert.Contains(t, f.find(t, "SERVICE_BAY"), bayID, "the service bay is free again")
		})
	}
}
