package scheduler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/duongcongtoai/keyloop/internal/scheduler/service"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The names the scheduler HTTP metrics must be exported under. They are written
// out in full so renaming a registered family fails a test instead of silently
// exporting something else.

const (
	// requestsTotalFamily is the counter family of completed HTTP requests.
	requestsTotalFamily = "keyloop_http_requests_total"

	// requestDurationFamily is the histogram family of HTTP request latencies.
	requestDurationFamily = "keyloop_http_request_duration_seconds"

	// requestsInFlightFamily is the gauge family of requests being served.
	requestsInFlightFamily = "keyloop_http_requests_in_flight"
)

// notFoundStore is the service.Store double the HTTP tests run behind. Every
// method fails with model.ErrNotFound, which mapError turns into a deterministic
// 404, so a request reaches a handler and leaves it without touching a database.
// These tests cover HTTP wiring and metrics, never the booking rules, so no
// method needs a configurable return.
type notFoundStore struct{}

// GetDealership always reports a missing dealership.
func (notFoundStore) GetDealership(context.Context, uuid.UUID) (*model.Dealership, error) {
	return nil, model.ErrNotFound
}

// GetServiceType always reports a missing service type.
func (notFoundStore) GetServiceType(context.Context, uuid.UUID) (*model.ServiceType, error) {
	return nil, model.ErrNotFound
}

// GetCustomer always reports a missing customer.
func (notFoundStore) GetCustomer(context.Context, uuid.UUID) (*model.Customer, error) {
	return nil, model.ErrNotFound
}

// GetVehicle always reports a missing vehicle.
func (notFoundStore) GetVehicle(context.Context, uuid.UUID) (*model.Vehicle, error) {
	return nil, model.ErrNotFound
}

// ListOperatingHours always reports a missing dealership.
func (notFoundStore) ListOperatingHours(context.Context, uuid.UUID) ([]model.DealershipOperatingHours, error) {
	return nil, model.ErrNotFound
}

// ListDealerships always reports a missing dealership.
func (notFoundStore) ListDealerships(context.Context) ([]model.Dealership, error) {
	return nil, model.ErrNotFound
}

// ListServiceTypes always reports a missing service type.
func (notFoundStore) ListServiceTypes(context.Context) ([]model.ServiceType, error) {
	return nil, model.ErrNotFound
}

// GetAppointment always reports a missing appointment.
func (notFoundStore) GetAppointment(context.Context, uuid.UUID) (*model.Appointment, []model.ResourceAllocation, error) {
	return nil, nil, model.ErrNotFound
}

// ListAppointmentsWithAllocations always reports a missing appointment.
func (notFoundStore) ListAppointmentsWithAllocations(context.Context, model.AppointmentFilter) ([]model.Appointment, []model.ResourceAllocation, error) {
	return nil, nil, model.ErrNotFound
}

// CancelAppointment always reports a missing appointment.
func (notFoundStore) CancelAppointment(context.Context, uuid.UUID) error { return model.ErrNotFound }

// FindEligibleTechnicians always reports a missing dealership.
func (notFoundStore) FindEligibleTechnicians(context.Context, uuid.UUID, uuid.UUID, model.ScheduleWindow) ([]uuid.UUID, error) {
	return nil, model.ErrNotFound
}

// FindEligibleServiceBays always reports a missing dealership.
func (notFoundStore) FindEligibleServiceBays(context.Context, uuid.UUID, uuid.UUID, model.ScheduleWindow) ([]uuid.UUID, error) {
	return nil, model.ErrNotFound
}

// CreateAppointment always reports a missing dealership.
func (notFoundStore) CreateAppointment(context.Context, model.Appointment, uuid.UUID, uuid.UUID) error {
	return model.ErrNotFound
}

// _ asserts the double still satisfies the port the service needs.
var _ service.Store = notFoundStore{}

// scrape renders a collector on a throwaway registry and returns the exposition.
//
// The metric vars are package-level, so metrics.MustRegister* bound them to
// prometheus.DefaultRegisterer during package initialisation, before any test
// could swap it the way db/gorm.WithTestRegistry does. Re-registering the
// collector on a fresh registry is the equivalent isolation: the scrape sees
// only the collector under test, and the caller resets it first.
func scrape(t *testing.T, collector prometheus.Collector) string {
	t.Helper()

	registry := prometheus.NewRegistry()
	require.NoError(t, registry.Register(collector))

	recorder := httptest.NewRecorder()
	promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(
		recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	return recorder.Body.String()
}

// samples returns the value-bearing exposition lines of collector whose sample
// name, i.e. the part before any label block, equals name.
func samples(t *testing.T, collector prometheus.Collector, name string) []string {
	t.Helper()

	var got []string
	for _, line := range strings.Split(scrape(t, collector), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		sample, _, ok := strings.Cut(line, " ")
		require.True(t, ok, "exposition line %q has no value", line)
		if base, _, _ := strings.Cut(sample, "{"); base == name {
			got = append(got, line)
		}
	}
	return got
}

// TestNewMuxRecordsREDMetrics covers the HTTP RED metrics end to end: a routed
// request produces exactly one requests_total sample and one duration
// observation carrying the operation ID, the method, and the final status, while
// the routes Huma does not own stay out of the families.
func TestNewMuxRecordsREDMetrics(t *testing.T) {
	appointmentID := uuid.New()

	tests := []struct {
		// name describes the request.
		name string
		// method is the request method to serve.
		method string
		// path is the request path to serve.
		path string
		// wantStatus is the HTTP status the client must see.
		wantStatus int
		// wantLabels is the label block of the single expected sample, or empty
		// when the request must not be recorded at all.
		wantLabels string
	}{
		{
			name: "the health probe", method: http.MethodGet, path: "/health", wantStatus: http.StatusOK,
			wantLabels: `method="GET",operation="health",status="200"`,
		},
		{
			name: "a missing appointment", method: http.MethodGet, path: "/appointments/" + appointmentID.String(),
			wantStatus: http.StatusNotFound,
			wantLabels: `method="GET",operation="get-appointment",status="404"`,
		},
		{
			name: "a malformed path parameter", method: http.MethodGet, path: "/appointments/not-a-uuid",
			wantStatus: http.StatusBadRequest,
			wantLabels: `method="GET",operation="get-appointment",status="400"`,
		},
		{
			name: "cancelling a missing appointment", method: http.MethodPatch,
			path: "/appointments/" + appointmentID.String() + "/cancel", wantStatus: http.StatusNotFound,
			wantLabels: `method="PATCH",operation="cancel-appointment",status="404"`,
		},
		{
			name: "an unmatched path is not an operation", method: http.MethodGet, path: "/nope",
			wantStatus: http.StatusNotFound,
		},
		{
			name: "the OpenAPI document is not an operation", method: http.MethodGet, path: "/openapi.json",
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requestsTotal.Reset()
			requestDuration.Reset()

			mux := NewMux(service.NewBooking(notFoundStore{}, zerolog.Nop()), zerolog.Nop())
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, nil))
			require.Equal(t, tc.wantStatus, recorder.Code)

			if tc.wantLabels == "" {
				assert.Empty(t, samples(t, requestsTotal, requestsTotalFamily),
					"only Huma operations may be counted")
				assert.Empty(t, samples(t, requestDuration, requestDurationFamily+"_count"))
				return
			}

			assert.Equal(t, []string{requestsTotalFamily + "{" + tc.wantLabels + "} 1"},
				samples(t, requestsTotal, requestsTotalFamily))
			// The duration sample carries the same labels and one observation;
			// its value is wall-clock time and is asserted separately.
			assert.Equal(t, []string{requestDurationFamily + "_count{" + tc.wantLabels + "} 1"},
				samples(t, requestDuration, requestDurationFamily+"_count"))
		})
	}
}

// TestRequestDurationObservesLatency checks the recorded duration is a real
// observation rather than a constant zero, using a server that answers slowly.
func TestRequestDurationObservesLatency(t *testing.T) {
	requestDuration.Reset()

	mux := NewMux(service.NewBooking(notFoundStore{}, zerolog.Nop()), zerolog.Nop())
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	resp, err := server.Client().Get(server.URL + "/health")
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	sum := samples(t, requestDuration, requestDurationFamily+"_sum")
	require.Len(t, sum, 1)
	_, value, ok := strings.Cut(sum[0], " ")
	require.True(t, ok)
	seconds, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	require.NoError(t, err)
	assert.Greater(t, seconds, 0.0, "an observed latency must be greater than zero: %s", sum[0])
}

// TestInFlightMiddleware pins the gauge that wraps the whole mux: it reads one
// while a request is being served and returns to zero afterwards, including when
// the handler panics, because the decrement is deferred.
func TestInFlightMiddleware(t *testing.T) {
	tests := []struct {
		// name describes the wrapped handler.
		name string
		// serve is the inner handler behaviour.
		serve func(w http.ResponseWriter)
		// wantStatus is the recorded response status, unused when serve panics.
		wantStatus int
		// panics reports whether the inner handler panics.
		panics bool
	}{
		{
			name:       "a handler that writes a status",
			serve:      func(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) },
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "a handler that writes a body",
			serve:      func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"status":"ok"}`)) },
			wantStatus: http.StatusOK,
		},
		{
			name:   "a panicking handler",
			serve:  func(http.ResponseWriter) {},
			panics: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requestsInFlight.Set(0)

			var during []string
			handler := inFlightMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				during = samples(t, requestsInFlight, requestsInFlightFamily)
				if tc.panics {
					panic("boom")
				}
				tc.serve(w)
			}))

			recorder := httptest.NewRecorder()
			serve := func() {
				handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health", nil))
			}
			if tc.panics {
				require.Panics(t, serve)
			} else {
				serve()
				assert.Equal(t, tc.wantStatus, recorder.Code)
			}

			assert.Equal(t, []string{requestsInFlightFamily + " 1"}, during,
				"the gauge must read one while the request is in flight")
			assert.Equal(t, []string{requestsInFlightFamily + " 0"},
				samples(t, requestsInFlight, requestsInFlightFamily),
				"the count must be released when the request ends")
		})
	}
}

// TestNewMuxServesMetricsEndpoint checks /metrics is a plain net/http route that
// exposes the scheduler's own families, and that it stays out of the OpenAPI
// document Huma generates for the same mux.
func TestNewMuxServesMetricsEndpoint(t *testing.T) {
	requestsTotal.Reset()
	requestDuration.Reset()
	requestsInFlight.Set(0)

	mux := NewMux(service.NewBooking(notFoundStore{}, zerolog.Nop()), zerolog.Nop())

	// One routed request so the counters are non-empty.
	health := httptest.NewRecorder()
	mux.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/health", nil))
	require.Equal(t, http.StatusOK, health.Code)

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Header().Get("Content-Type"), "text/plain")

	body := recorder.Body.String()
	assert.Contains(t, body, requestsTotalFamily)
	assert.Contains(t, body, requestDurationFamily)
	assert.Contains(t, body, requestsInFlightFamily)
	assert.Contains(t, body, `operation="health"`)
	assert.NotContains(t, body, `operation="unknown"`,
		"a request that matched an operation must not fall back to the fixed label")

	// /metrics must not be a Huma operation, or the committed OpenAPI document
	// would advertise it.
	spec := httptest.NewRecorder()
	mux.ServeHTTP(spec, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	require.Equal(t, http.StatusOK, spec.Code)
	assert.NotContains(t, spec.Body.String(), `"/metrics"`)
}

// TestRedLabels covers the label projection directly, including the two guards:
// a context with no operation falls back to the fixed unknown value rather than
// the request path, and a status Huma never set is the 200 net/http writes.
func TestRedLabels(t *testing.T) {
	tests := []struct {
		// name describes the context.
		name string
		// ctx is the Huma context to project.
		ctx fakeContext
		// want is the expected operation, method, and status label triple.
		want [3]string
	}{
		{
			name: "a matched operation",
			ctx:  fakeContext{operationID: "health", operationMethod: http.MethodGet, method: http.MethodGet, status: http.StatusCreated},
			want: [3]string{"health", http.MethodGet, "201"},
		},
		{
			name: "no operation falls back to the fixed value",
			ctx:  fakeContext{method: http.MethodPost, status: http.StatusOK},
			want: [3]string{unknownOperation, http.MethodPost, "200"},
		},
		{
			name: "an operation without an ID also falls back",
			ctx:  fakeContext{operationMethod: http.MethodDelete, method: http.MethodDelete, status: http.StatusNoContent},
			want: [3]string{unknownOperation, http.MethodDelete, "204"},
		},
		{
			name: "an unset status is the implicit 200",
			ctx:  fakeContext{operationID: "list-appointments", operationMethod: http.MethodGet, method: http.MethodGet},
			want: [3]string{"list-appointments", http.MethodGet, "200"},
		},
		{
			name: "the operation method wins over the request method",
			ctx:  fakeContext{operationID: "check-availability", operationMethod: http.MethodGet, method: http.MethodHead, status: http.StatusOK},
			want: [3]string{"check-availability", http.MethodGet, "200"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			operation, method, status := redLabels(tc.ctx)
			assert.Equal(t, tc.want, [3]string{operation, method, status})
		})
	}
}

// contextMethods is huma.Context under a name that does not collide with the
// Context method the interface requires: embedding huma.Context directly would
// give the struct a field called Context and shadow the promoted Context()
// method.
type contextMethods = huma.Context

// fakeContext is the minimal huma.Context the label projection reads: only
// Operation, Method, and Status are called, so the embedded interface can stay
// nil and any accidental use of another method panics loudly.
type fakeContext struct {
	// contextMethods supplies the huma.Context methods fakeContext does not
	// override; it stays nil, so calling one panics loudly.
	contextMethods

	// operationID is the OperationID Operation reports; empty makes the
	// operation fall back to the unknown label.
	operationID string

	// operationMethod is the Method Operation reports. Together with an empty
	// operationID it models an unmatched request, where Operation returns nil.
	operationMethod string

	// method is the request method Method returns.
	method string

	// status is the response status Status returns.
	status int
}

// Operation returns the matched operation, or nil for an unmatched request.
func (f fakeContext) Operation() *huma.Operation {
	if f.operationID == "" && f.operationMethod == "" {
		return nil
	}
	return &huma.Operation{OperationID: f.operationID, Method: f.operationMethod}
}

// Method returns the request method.
func (f fakeContext) Method() string { return f.method }

// Status returns the response status.
func (f fakeContext) Status() int { return f.status }

// TestMetricsAreRegisteredOnce proves the var block registers the three families
// on the default registry exactly once, which is what lets several NewMux calls
// share one /metrics handler without a duplicate-registration panic.
func TestMetricsAreRegisteredOnce(t *testing.T) {
	require.NotPanics(t, func() {
		NewMux(service.NewBooking(notFoundStore{}, zerolog.Nop()), zerolog.Nop())
		NewMux(service.NewBooking(notFoundStore{}, zerolog.Nop()), zerolog.Nop())
	})

	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)

	seen := map[string]int{}
	for _, family := range families {
		seen[family.GetName()]++
	}
	for _, name := range []string{requestsTotalFamily, requestDurationFamily, requestsInFlightFamily} {
		assert.Equal(t, 1, seen[name], "%s must be exported exactly once", name)
	}
}
