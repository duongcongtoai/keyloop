package tracing

import (
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// The endpoints Middleware does not trace. Both are polled by infrastructure
// rather than issued by a user: the Docker Compose healthcheck of the server
// container hits /health every 2 seconds, and Prometheus scrapes /metrics every
// 15 (monitoring/prometheus.yml). Together that is roughly 30k spans a day in
// the in-memory Jaeger of `make up`, which buries the request traces someone
// opens the UI to read. Anyone tempted to drop the filter has to weigh these
// two callers first.
const (
	healthPath  = "/health"
	metricsPath = "/metrics"
)

// Middleware wraps next in an OpenTelemetry server span.
//
// otelhttp does the work rather than a hand-rolled span: it extracts the W3C
// trace context from the request headers, starts a SpanKindServer span, records
// http.request.method, url.path, and http.response.status_code, and ends the
// span on the way out. It sets the status only after the handler it wraps
// returns, so recoverSpans, which Middleware installs inside the otelhttp
// handler, is what marks a panicking handler as an error and re-panics
// unchanged.
//
// The inbound trace context is honoured, so a request that arrives with a
// traceparent continues that trace instead of starting a new one. That is the
// point of the propagation design, so the option that would force a fresh root
// span per request, otelhttp.WithPublicEndpointFn, is deliberately not used.
//
// The route is unknown here because the framework matches it further down the
// chain, so the span is named by spanName and renamed by the HTTP layer once the
// operation exists.
func Middleware(next http.Handler) http.Handler {
	return otelhttp.NewHandler(
		recoverSpans(next),
		defaultServiceName,
		otelhttp.WithSpanNameFormatter(spanName),
		otelhttp.WithFilter(isUserRequest),
	)
}

// recoverSpans marks a panicking handler as an error on the span and re-panics.
//
// Without it the server span ends with no status and no
// http.response.status_code, because otelhttp only writes those after the
// handler returns. The span comes from the request context: Middleware nests
// this handler inside the otelhttp one, so the server span exists by the time
// next runs.
//
// The split with the SDK is deliberate. otel/sdk adds the exception event when a
// span ends while a panic unwinds through it, and it never sets a status, so this
// wrapper supplies only the status. Recording the error here too would put two
// exception events on one span.
//
// The recovered value is re-panicked unchanged, so net/http keeps its current
// connection-level behaviour of closing the connection and logging the stack.
func recoverSpans(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}

			trace.SpanFromContext(r.Context()).SetStatus(codes.Error, "panic")

			panic(recovered)
		}()

		next.ServeHTTP(w, r)
	})
}

// isUserRequest reports whether a request deserves a span: everything does,
// except the healthcheck and scrape endpoints named above.
func isUserRequest(r *http.Request) bool {
	switch r.URL.Path {
	case healthPath, metricsPath:
		return false
	default:
		return true
	}
}

// spanName names the server span. A request matched by the mux is named after
// r.Pattern, which already carries the method, and a routed Huma request is
// renamed to "{method} {route}" by the HTTP layer further down. An unmatched
// request is named after the method alone: the raw path would let a scanner or a
// fuzzer fill the backend's operation index with one unique name per request.
func spanName(_ string, r *http.Request) string {
	if r.Pattern != "" {
		return r.Pattern
	}
	return r.Method
}
