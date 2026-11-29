package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/duongcongtoai/keyloop/metrics"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The names of the scheduler metric families under test. They are asserted
// literally, so renaming a registered family fails a test instead of silently
// exporting something else.

const (
	// appointmentsFamily is the appointment creation counter family.
	appointmentsFamily = "keyloop_scheduler_appointments_total"

	// availabilityChecksFam is the availability decision counter family.
	availabilityChecksFam = "keyloop_scheduler_availability_checks_total"

	// cancellationsFamily is the cancellation counter family.
	cancellationsFamily = "keyloop_scheduler_cancellations_total"

	// allocationSearchFamily is the eligibility lookup latency histogram family.
	allocationSearchFamily = "keyloop_scheduler_allocation_search_duration_seconds"
)

// samples returns the exposition lines of collector whose sample belongs to the
// given metric name, i.e. the family itself for a counter or gauge and
// "<family>_count" for a histogram.
//
// The collectors are package-level vars, so metrics.MustRegister* bound them to
// prometheus.DefaultRegisterer during package initialisation, before any test
// could swap it the way db/gorm.WithTestRegistry does. Registering them again on
// a throwaway registry is the equivalent isolation: the scrape below reads only
// the collector under test, and the caller resets it first.
func samples(t *testing.T, collector prometheus.Collector, name string) []string {
	t.Helper()

	registry := prometheus.NewRegistry()
	require.NoError(t, registry.Register(collector))

	recorder := httptest.NewRecorder()
	promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(
		recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, recorder.Code)

	var got []string
	for _, line := range strings.Split(recorder.Body.String(), "\n") {
		if strings.HasPrefix(line, name+"{") {
			got = append(got, line)
		}
	}
	return got
}

// assertSamples checks that the family holds exactly the given exposition
// samples, so an unexpected extra or missing label set fails the case.
func assertSamples(t *testing.T, collector prometheus.Collector, family string, want ...string) {
	t.Helper()
	assert.Equal(t, want, samples(t, collector, family), "unexpected samples in %s", family)
}

// TestAppointmentReasonClassification pins the closed mapping from a returned
// error to a reason label value. Every model sentinel has its own value, a
// wrapped sentinel classifies like the sentinel itself (which proves the match
// runs on errors.Is and never on error text), and anything unrecognised is
// "internal" so a failure can never disappear from the metric.
func TestAppointmentReasonClassification(t *testing.T) {
	tests := []struct {
		// name describes the error under test.
		name string
		// err is the error CreateAppointment returned.
		err error
		// want is the expected reason label value.
		want string
	}{
		{name: "nil is success", err: nil, want: reasonSuccess},
		{name: "invalid input", err: model.ErrInvalidInput, want: reasonInvalidInput},
		{name: "wrapped invalid input", err: fmt.Errorf("window: %w", model.ErrInvalidInput), want: reasonInvalidInput},
		{name: "conflict", err: model.ErrConflict, want: reasonConflict},
		{name: "wrapped conflict", err: fmt.Errorf("all pairs: %w", model.ErrConflict), want: reasonConflict},
		{name: "not found", err: model.ErrNotFound, want: reasonNotFound},
		{name: "no eligible technician", err: model.ErrNoEligibleTechnician, want: reasonNoEligibleTechnician},
		{name: "no eligible bay", err: model.ErrNoEligibleBay, want: reasonNoEligibleBay},
		{name: "outside operating hours", err: model.ErrOutsideOperatingHours, want: reasonOutsideOperatingHours},
		{name: "vehicle customer mismatch", err: model.ErrVehicleCustomerMismatch, want: reasonVehicleCustomerMismatch},
		{name: "an unknown error is internal", err: errors.New("driver down"), want: reasonInternal},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, appointmentReason(tc.err))
		})
	}
}

// TestResultLabel covers the shared result projection the counters use.
func TestResultLabel(t *testing.T) {
	tests := []struct {
		// name describes the outcome.
		name string
		// err is the error the call returned.
		err error
		// want is the expected result label value.
		want string
	}{
		{name: "no error is success", err: nil, want: metrics.ResultSuccess},
		{name: "any error is failure", err: errors.New("boom"), want: metrics.ResultFailure},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, resultLabel(tc.err))
		})
	}
}

// TestCreateAppointmentMetrics proves CreateAppointment records exactly one
// appointments_total increment per call, labelled with the result and the
// classified reason, and that it times only the eligibility lookups it ran.
func TestCreateAppointmentMetrics(t *testing.T) {
	tests := []struct {
		// name describes the booking outcome.
		name string
		// prepare adjusts the happy-path fake store to produce the outcome.
		prepare func(f *bookingFixture, store *fakeStore)
		// techIDs is the candidate technician list the store returns.
		techIDs []uuid.UUID
		// bayIDs is the candidate service bay list the store returns.
		bayIDs []uuid.UUID
		// wantResult is the expected result label value.
		wantResult string
		// wantReason is the expected reason label value.
		wantReason string
		// wantSamples are the expected allocation-search count samples.
		wantSamples []string
	}{
		{
			name:        "a booked appointment",
			techIDs:     []uuid.UUID{uuid.New()},
			bayIDs:      []uuid.UUID{uuid.New()},
			wantResult:  metrics.ResultSuccess,
			wantReason:  reasonSuccess,
			wantSamples: searchSamples(lookupTechnician, lookupBay),
		},
		{
			// Both candidate lists are empty, which the service reports as a
			// plain conflict rather than a resource-specific failure.
			name:        "no technician and no bay is a conflict",
			wantResult:  metrics.ResultFailure,
			wantReason:  reasonConflict,
			wantSamples: searchSamples(lookupTechnician, lookupBay),
		},
		{
			name:        "no technician",
			bayIDs:      []uuid.UUID{uuid.New()},
			wantResult:  metrics.ResultFailure,
			wantReason:  reasonNoEligibleTechnician,
			wantSamples: searchSamples(lookupTechnician, lookupBay),
		},
		{
			name:        "no bay",
			techIDs:     []uuid.UUID{uuid.New()},
			wantResult:  metrics.ResultFailure,
			wantReason:  reasonNoEligibleBay,
			wantSamples: searchSamples(lookupTechnician, lookupBay),
		},
		{
			name: "every candidate pair conflicts",
			prepare: func(_ *bookingFixture, store *fakeStore) {
				store.createAppointment = func(context.Context, model.Appointment, uuid.UUID, uuid.UUID) error {
					return model.ErrConflict
				}
			},
			techIDs:     []uuid.UUID{uuid.New()},
			bayIDs:      []uuid.UUID{uuid.New()},
			wantResult:  metrics.ResultFailure,
			wantReason:  reasonConflict,
			wantSamples: searchSamples(lookupTechnician, lookupBay),
		},
		{
			name: "a missing customer is not found",
			prepare: func(_ *bookingFixture, store *fakeStore) {
				store.getCustomer = func(context.Context, uuid.UUID) (*model.Customer, error) {
					return nil, model.ErrNotFound
				}
			},
			wantResult:  metrics.ResultFailure,
			wantReason:  reasonNotFound,
			wantSamples: nil,
		},
		{
			name: "an unknown timezone is invalid input",
			prepare: func(_ *bookingFixture, store *fakeStore) {
				store.getDealership = func(_ context.Context, id uuid.UUID) (*model.Dealership, error) {
					return &model.Dealership{ID: id, Timezone: "Mars/Olympus"}, nil
				}
			},
			wantResult:  metrics.ResultFailure,
			wantReason:  reasonInvalidInput,
			wantSamples: nil,
		},
		{
			name: "outside operating hours",
			// The fixture store reads f.hours when the method runs, so clearing
			// the hours after the store is built takes effect.
			prepare:     func(f *bookingFixture, _ *fakeStore) { f.hours = nil },
			techIDs:     []uuid.UUID{uuid.New()},
			bayIDs:      []uuid.UUID{uuid.New()},
			wantResult:  metrics.ResultFailure,
			wantReason:  reasonOutsideOperatingHours,
			wantSamples: nil,
		},
		{
			name: "the vehicle belongs to somebody else",
			prepare: func(_ *bookingFixture, store *fakeStore) {
				store.getVehicle = func(_ context.Context, id uuid.UUID) (*model.Vehicle, error) {
					return &model.Vehicle{ID: id, CustomerID: uuid.New()}, nil
				}
			},
			wantResult:  metrics.ResultFailure,
			wantReason:  reasonVehicleCustomerMismatch,
			wantSamples: nil,
		},
		{
			name: "a store failure is internal",
			prepare: func(_ *bookingFixture, store *fakeStore) {
				store.getServiceType = func(context.Context, uuid.UUID) (*model.ServiceType, error) {
					return nil, errStore
				}
			},
			wantResult:  metrics.ResultFailure,
			wantReason:  reasonInternal,
			wantSamples: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			appointmentsTotal.Reset()
			allocationSearchDuration.Reset()

			f := newBookingFixture(t)
			store := f.store(tc.techIDs, tc.bayIDs)
			if tc.prepare != nil {
				tc.prepare(f, store)
			}

			_, err := NewBooking(store, zerolog.Nop()).CreateAppointment(context.Background(), f.createRequest())
			if tc.wantResult == metrics.ResultSuccess {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}

			assertSamples(t, appointmentsTotal, appointmentsFamily,
				fmt.Sprintf("%s{reason=%q,result=%q} 1", appointmentsFamily, tc.wantReason, tc.wantResult))
			assertSamples(t, allocationSearchDuration, allocationSearchFamily+"_count", tc.wantSamples...)
		})
	}
}

// searchSamples builds the expected allocation-search count samples, one per
// lookup label value, in the alphabetical order the exposition sorts them in.
func searchSamples(lookups ...string) []string {
	slices.Sort(lookups)
	want := make([]string, 0, len(lookups))
	for _, lookup := range lookups {
		want = append(want, fmt.Sprintf("%s_count{lookup=%q} 1", allocationSearchFamily, lookup))
	}
	return want
}

// TestCheckAvailabilityMetrics proves CheckAvailability records exactly one
// availability_checks_total increment per call, including the calls that fail
// before deciding, and that the label is the decision the response carries.
func TestCheckAvailabilityMetrics(t *testing.T) {
	tests := []struct {
		// name describes the availability outcome.
		name string
		// prepare adjusts the happy-path fake store.
		prepare func(f *bookingFixture, store *fakeStore)
		// techIDs is the candidate technician list the store returns.
		techIDs []uuid.UUID
		// bayIDs is the candidate service bay list the store returns.
		bayIDs []uuid.UUID
		// wantAvailable is the expected available label value.
		wantAvailable string
		// wantSamples are the expected allocation-search count samples.
		wantSamples []string
		// wantErr reports whether the call must return an error.
		wantErr bool
	}{
		{
			name:          "a free slot",
			techIDs:       []uuid.UUID{uuid.New()},
			bayIDs:        []uuid.UUID{uuid.New()},
			wantAvailable: "true",
			wantSamples:   searchSamples(lookupTechnician, lookupBay),
		},
		{
			name:          "no technician",
			bayIDs:        []uuid.UUID{uuid.New()},
			wantAvailable: "false",
			wantSamples:   searchSamples(lookupTechnician, lookupBay),
		},
		{
			name:          "outside operating hours",
			prepare:       func(f *bookingFixture, _ *fakeStore) { f.hours = nil },
			techIDs:       []uuid.UUID{uuid.New()},
			bayIDs:        []uuid.UUID{uuid.New()},
			wantAvailable: "false",
			wantSamples:   nil,
		},
		{
			name: "a store failure counts as unavailable",
			prepare: func(_ *bookingFixture, store *fakeStore) {
				store.getDealership = func(context.Context, uuid.UUID) (*model.Dealership, error) {
					return nil, errStore
				}
			},
			wantAvailable: "false",
			wantSamples:   nil,
			wantErr:       true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			availabilityChecksTotal.Reset()
			allocationSearchDuration.Reset()

			f := newBookingFixture(t)
			store := f.store(tc.techIDs, tc.bayIDs)
			if tc.prepare != nil {
				tc.prepare(f, store)
			}

			_, err := NewBooking(store, zerolog.Nop()).CheckAvailability(context.Background(), f.checkRequest())
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			assertSamples(t, availabilityChecksTotal, availabilityChecksFam,
				fmt.Sprintf("%s{available=%q} 1", availabilityChecksFam, tc.wantAvailable))
			assertSamples(t, allocationSearchDuration, allocationSearchFamily+"_count", tc.wantSamples...)
		})
	}
}

// TestCancelAppointmentMetrics proves CancelAppointment records exactly one
// cancellations_total increment per call, labelled with the shared result
// values, whether the failure came from the lookup or from the write.
func TestCancelAppointmentMetrics(t *testing.T) {
	tests := []struct {
		// name describes the cancellation outcome.
		name string
		// prepare adjusts the fake store.
		prepare func(store *fakeStore)
		// wantResult is the expected result label value.
		wantResult string
	}{
		{
			name:       "a cancelled appointment",
			wantResult: metrics.ResultSuccess,
		},
		{
			name: "a missing appointment",
			prepare: func(store *fakeStore) {
				store.getAppointment = func(context.Context, uuid.UUID) (*model.Appointment, []model.ResourceAllocation, error) {
					return nil, nil, model.ErrNotFound
				}
			},
			wantResult: metrics.ResultFailure,
		},
		{
			name: "the write fails",
			prepare: func(store *fakeStore) {
				store.cancelAppointment = func(context.Context, uuid.UUID) error { return errStore }
			},
			wantResult: metrics.ResultFailure,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cancellationsTotal.Reset()

			store := &fakeStore{
				getAppointment: func(_ context.Context, id uuid.UUID) (*model.Appointment, []model.ResourceAllocation, error) {
					return &model.Appointment{ID: id}, nil, nil
				},
				cancelAppointment: func(context.Context, uuid.UUID) error { return nil },
			}
			if tc.prepare != nil {
				tc.prepare(store)
			}

			err := NewBooking(store, zerolog.Nop()).CancelAppointment(context.Background(), uuid.New())

			assertSamples(t, cancellationsTotal, cancellationsFamily,
				fmt.Sprintf("%s{result=%q} 1", cancellationsFamily, tc.wantResult))
			if tc.wantResult == metrics.ResultFailure {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
