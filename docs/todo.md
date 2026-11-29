# TODO

Deferred implementation detail. Work here is planned and specified but not built;
`system-design.md` states behaviour, this file states the code that will produce it.

## Distributed tracing

Not implemented. `go.mod` has no OpenTelemetry module today. The behaviour is designed in `system-design.md` §10.4; the shape of the code is here.

### Dependencies

Add `go.opentelemetry.io/otel`, `go.opentelemetry.io/otel/sdk`, and `go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp`.

### Package layout

- A reusable top-level `tracing/` package, mirroring how `log/` and `metrics/` already work. It builds the provider, installs the text-map propagator, exposes a bounded `Shutdown(ctx)`, and offers `WithTrace(ctx, logger)`.
- The app-specific HTTP middleware lives in `internal/scheduler/tracing.go`, mirroring the split between the generic `metrics/` helpers and the app-specific registration in `internal/scheduler/metrics.go`.
- The same rule as `log/` applies: the generic package must not import the domain.

### Middleware order

`NewMux` must wrap the in-flight gauge, `tracingMiddleware(inFlightMiddleware(mux))`, so the server span covers the gauge, the RED middleware, and the handler.

A Huma middleware then annotates that same span once routing has resolved, because the operation is not known before Huma matches the route.

### Span tree

| Span | Kind | Created in | Name |
| --- | --- | --- | --- |
| Server | Server | `internal/scheduler/tracing.go` http middleware | `{method} {route}`, e.g. `POST /appointments` |
| HTTP operation annotation | none | Huma middleware | sets `http.route` and `keyloop.operation` on the server span |
| Service | Internal | `service.Booking` methods | `Booking.CreateAppointment`, `Booking.CheckAvailability`, `Booking.CancelAppointment`, `Booking.GetAppointment`, `Booking.ListAppointments`, `Booking.ListDealerships`, `Booking.ListServiceTypes` |
| Store | Client | `model.GormStore` methods | `GormStore.FindEligibleTechnicians`, `GormStore.FindEligibleServiceBays`, `GormStore.ListOperatingHours`, `GormStore.GetDealership`, `GormStore.GetServiceType`, `GormStore.GetCustomer`, `GormStore.GetVehicle`, `GormStore.CreateAppointment`, `GormStore.CancelAppointment` |
| Transaction | Internal | inside the store create and cancel path | `db.transaction` |
| Statement | Client | the tracing hook beside the `db/gorm` logger | `db.query` |

### Attributes

- Server span: `http.request.method`, `http.route`, `url.path`, `http.response.status_code`, and `keyloop.operation`.
- `keyloop.operation` carries the Huma `OperationID`, such as `create-appointment` or `health`, which is the same value as the `operation` label of the HTTP metrics in `system-design.md` §10.2.
- Store spans: the domain keys already used as log fields, for example `dealership_id`, `service_type_id`, `start_time`, and `end_time`.
- Statement spans: `db.system` = `postgresql`, `db.operation`, `db.collection.name`, and `elapsed`.
- Caller-supplied free text and unbounded values never become span attributes, for the same cardinality reason as the `unknownOperation` rule in `internal/scheduler/metrics.go`.

### Retries are events, not spans

The bounded candidate-pair retry in `Booking.CreateAppointment` stays inside one trace, so no span is created per attempt.

The service span records an `attempt` event carrying `keyloop.attempt`, `technician_id`, and `service_bay_id`, and a `conflict` event when the exclusion constraint rejects the pair.

The final outcome is recorded in the span attributes `keyloop.outcome`, either `success` or `conflict`, and `keyloop.attempts`.

### Log correlation

The per-function logger described in `system-design.md` §10.1 gains `trace_id` and `span_id` read from `trace.SpanContextFromContext(ctx)`.

`tracing.WithTrace(ctx, logger)` returns the logger unchanged when the context carries no span, so existing tests and the `nil`-service OpenAPI generator keep working.

### Documentation update

`docs/patterns.md` §2 must gain `trace_id` and `span_id` in the same change that implements tracing, because that file currently describes the logger convention without them and would otherwise instruct the coding agent to omit the correlation fields.

### Local stack

Add a Jaeger all-in-one service to `docker-compose.yml` that accepts OTLP/HTTP on port 4318, start it in the `make up` stack, and set `OTEL_EXPORTER_OTLP_ENDPOINT` for the `server` service.

The test flow must not start Jaeger: `make test`, `make harness`, and `make cover` leave the variable unset so the no-op provider is installed.
