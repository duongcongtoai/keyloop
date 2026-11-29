# TODO

Remaining work only. Distributed tracing is built: the `tracing/` package, the HTTP server span, the service spans, the store spans, log correlation, and the local Jaeger stack are in the repository and verified end to end through the Jaeger UI.
`system-design.md` §10.4 states the behaviour that ships; this file holds what is still open.

## Distributed tracing

### SQL statement spans

The one level of the span tree in `system-design.md` §10.4 that does not exist yet: a `db.query` client span per SQL statement.

The store's own `GormStore.<Method>` spans are in place, so every booking-path store call is visible; what is missing is the span below each one, for the statement it issues.

What remains is a hook beside the GORM logger in `db/gorm/logger.go` that starts a client span from the statement's context and parents it to the enclosing store span, so one place covers every statement the store runs.

The span carries `db.system` = `postgresql`, `db.operation`, `db.collection.name`, and `elapsed`.

The `elapsed` value should come from the duration the GORM logger already measures in its `Trace` method, rather than timing the statement a second time.

### Verification

Tracing has no automated test, and none should be added to fill that gap: asserting an SDK was configured or a span was recorded tests the library's own plumbing. Verification is manual and end to end: `make up`, send a request to `/dealerships`, and read the trace in the Jaeger UI at `http://localhost:16686`. Not `/health`: `tracing.Middleware` filters that path, and `/metrics`, out of tracing, so a smoke request there produces no span.

## Known gaps

`startServer` calls `log.Fatal` when `ListenAndServe` fails, which exits the process without running `main`'s defers, so the final span batch is not flushed on that path. The three `log.Fatal` calls in `main`'s body that run after `tracing.Setup` (connect to the database, retrieve the underlying `sql.DB`, apply migrations) have the same effect: `zerolog` exits the process from inside the logging call, so the exporter that already exists is never shut down. Only the missing-`DATABASE_URL` fatal precedes the exporter.

The service trusts the inbound `traceparent`: it installs the W3C `TraceContext` propagator and deliberately does not use `otelhttp.WithPublicEndpointFn`, so a caller that sends a trace context decides whether the request is sampled (the sampler is parent-based) and the spans are exported into that caller's trace. Before this leaves localhost, the deployment needs a trusted-proxy boundary or a sampling policy that caps what an arbitrary client can make the service record.

`model.ErrOperatingHoursViolation` is declared but returned by no code path; the live operating-hours rejection uses `model.ErrOutsideOperatingHours`.
