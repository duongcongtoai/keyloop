package scheduler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/duongcongtoai/keyloop/metrics"
)

// unknownOperation is the single fixed operation label value used when Huma has
// no operation for a request. The raw request path is never a label value: it
// is unbounded and would let a scanner blow up metric cardinality.
const unknownOperation = "unknown"

// The HTTP RED metrics of the scheduler service. Registration lives in one var
// block so the exported HTTP metric set is visible in one place. The families
// are keyloop_http_requests_total, keyloop_http_request_duration_seconds, and
// keyloop_http_requests_in_flight.
//
// requestDuration uses prometheus.DefBuckets, which is what patterns.md
// prescribes; a custom bucket set would need prometheus.NewHistogramVec
// directly.
var (
	// httpName is the shared keyloop_http prefix of the families below.
	httpName = metrics.Namespace("keyloop").Component("http")

	// requestDuration observes handler latency in seconds.
	requestDuration = metrics.MustRegisterHistogramVec(
		httpName.Name("request_duration_seconds"),
		"Histogram of HTTP request latencies in seconds by operation, method, and status code.",
		"operation", "method", "status",
	)

	// requestsTotal counts completed HTTP requests per operation.
	requestsTotal = metrics.MustRegisterCounterVec(
		httpName.Name("requests_total"),
		"Total number of HTTP requests by operation, method, and status code.",
		"operation", "method", "status",
	)

	// requestsInFlight gauges the requests the server is serving right now.
	requestsInFlight = metrics.MustRegisterGauge(
		httpName.Name("requests_in_flight"),
		"Number of HTTP requests currently being served.",
	)
)

// inFlightMiddleware increments requestsInFlight for the whole lifetime of a
// request, including the routes Huma does not own (/metrics, /docs, the
// OpenAPI documents, and unmatched paths). The decrement is deferred so a
// panicking handler cannot leak a count.
func inFlightMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestsInFlight.Inc()
		defer requestsInFlight.Dec()
		next.ServeHTTP(w, r)
	})
}

// redMiddleware builds the Huma middleware that records rate and duration for
// every registered operation. Huma applies it inside huma.Register's handler
// chain, so unmatched paths and the built-in OpenAPI/docs routes are never
// observed here; only the in-flight gauge sees them. The status label is read
// after next returns, because that is when Huma has written the final status.
func redMiddleware() func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		start := time.Now()
		next(ctx)

		operation, method, status := redLabels(ctx)
		seconds := time.Since(start).Seconds()
		requestDuration.WithLabelValues(operation, method, status).Observe(seconds)
		requestsTotal.WithLabelValues(operation, method, status).Inc()
	}
}

// redLabels projects a Huma request context onto the three low-cardinality
// label values of the RED metrics: the operation ID, the HTTP method, and the
// response status as text. A missing operation falls back to the fixed
// unknownOperation value rather than the request path, and a status Huma never
// set is the 200 net/http writes by default.
func redLabels(ctx huma.Context) (operation, method, status string) {
	operation = unknownOperation
	method = ctx.Method()
	if op := ctx.Operation(); op != nil {
		if op.OperationID != "" {
			operation = op.OperationID
		}
		if op.Method != "" {
			method = op.Method
		}
	}

	code := ctx.Status()
	if code == 0 {
		code = http.StatusOK
	}
	return operation, method, strconv.Itoa(code)
}
