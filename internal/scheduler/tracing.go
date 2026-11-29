package scheduler

import (
	"github.com/danielgtaylor/huma/v2"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// The span attributes the HTTP layer adds once Huma has resolved a route.
//
// routeAttr is the literal semantic-convention key rather than an import of a
// semconv package: it is exactly the key tracing.Middleware's otelhttp handler
// already records, so the two layers write one attribute and not two spellings
// of it. operationAttr carries the Huma OperationID, the same value the
// keyloop_http_* metrics use as their operation label, so traces and metrics
// join on it (system-design.md §10.2).
const (
	// routeAttr names the matched route template, for example /appointments/{id}.
	routeAttr = "http.route"

	// operationAttr names the Huma operation ID of the matched route.
	operationAttr = "keyloop.operation"
)

// tracingMiddleware builds the Huma middleware that names and annotates the
// server span tracing.Middleware started for the request.
//
// Huma runs middleware after routing, so ctx.Operation() is populated here
// while it is not at the net/http layer. That is what lets the span carry the
// route template instead of the concrete URL: renaming POST /appointments and
// GET /appointments/123 to the same name keeps span cardinality bounded, the
// same reason internal/scheduler/metrics.go refuses the raw path as a label
// value.
//
// The span is annotated and then handed to next: nothing is recorded on the way
// out, because otelhttp already sets the status and ends it.
func tracingMiddleware() func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		annotateServerSpan(ctx)
		next(ctx)
	}
}

// annotateServerSpan renames the span in ctx to "{method} {route}" and records
// the operation ID and route template on it.
//
// The span may be a non-recording one: with no OTLP endpoint configured the
// process keeps its default provider, and SetName and SetAttributes on such a
// span do nothing rather than panic. A request Huma could not route has no
// operation, so the span keeps the bounded name otelhttp gave it.
func annotateServerSpan(ctx huma.Context) {
	op := ctx.Operation()
	if op == nil || op.Path == "" {
		return
	}

	span := trace.SpanFromContext(ctx.Context())
	span.SetName(ctx.Method() + " " + op.Path)
	span.SetAttributes(
		attribute.String(operationAttr, op.OperationID),
		attribute.String(routeAttr, op.Path),
	)
}
