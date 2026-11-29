# Coding patterns

Patterns for this repository's packages. Read this before changing any package.

## 1. Package layout

```
log/               one package, one file, no internal dependencies
metrics/           root registration helpers and name validation
db/cmd/            configuration and flags, no database handle
db/gorm/           connection setup, transaction context, logger
db/metrics/        database/sql pool metrics
db/test/           integration-test helpers
db/util/           small pure helpers
db/migrate/        Goose wrapper (Up, Down, Status, Version)
migrations/        embedded Goose SQL migrations
cmd/migrate/       migration CLI
cmd/seed/          explicit seeding CLI: migrations plus the development data
cmd/openapi/       OpenAPI document generator
cmd/harness/       acceptance gate: builds and starts a server, then runs the scenarios
cmd/covermerge/    merges the unit-test and harness text coverage profiles
internal/harness/  the eight HTTP acceptance scenarios and their report
internal/seed/     seed UUID constants and SeedData, importable without the server
openapi/           generated OpenAPI document (committed)
Dockerfile         multi-stage image: golang:1.27-bookworm build, alpine:3.22 runtime,
                   builds /keyloop-server and /keyloop-seed
.dockerignore      keeps coverage profiles and docs out of the build context
monitoring/        Prometheus scrape configuration for the containerized stack
internal/scheduler/         composition root: HTTP handler, port assertions
internal/scheduler/model/   domain entities, value types, and the GORM repository
internal/scheduler/service/ booking orchestration, request/response types, Store port
```

Domains live under `internal/`. A domain follows the same shape:
`internal/${domain}/model/` holds entities, pure rules, and the repository
implementation, `internal/${domain}/service/` holds orchestration, the
`Store` port, and the request/response types the HTTP layer uses, and
`internal/${domain}/` is the composition root that wires adapters around them.
The dependency direction is
`internal/${domain} -> internal/${domain}/service -> internal/${domain}/model`;
see section 12 for the request/response rules.

Acceptance testing has one entry point. `cmd/harness` owns the process lifecycle of
managed mode - build `./cmd/server`, pick a free loopback port, start it, wait for
`/health`, shut it down, and print the log tail on failure - while
`internal/harness` owns only the scenario content and its report. Because the two
are separate, `cmd/harness -url http://host:port` runs the same scenarios against a
deployed server without importing any process management.

Rules:

- Repository tooling is Go. Acceptance orchestration belongs in `cmd/harness`; do
  not reintroduce a shell script for the gate.
- Seeding is explicit. `internal/seed` holds the seed identifiers and `SeedData`,
  `cmd/seed` (run by `make seed`) is the only seeding path, and the server never
  seeds on boot. `make seed` is host-side and reads `DATABASE_URL`, so the chain
  works with only Postgres from Docker and no `keyloop/server` image; that DSN must
  stay reachable for `make test` too. The image also carries `/keyloop-seed`, and
  the Compose `seed` service is the containerized form of the same one-shot whose
  target database is the in-network `DATABASE_URL`. Clients that need the
  identifiers import `internal/seed`, not the domain root.
- A package must not import a sibling package just for a type. Put shared types
  in the lower-level package.
- `log` is dependency-light; do not make it import `metrics` or `db`.
- `metrics` may be imported by `db`, but not the other way around.
- A domain's `model` package must not import `service` or the domain root;
  `service` may import `model`; the root may import both.
- Keep functions deterministic and context-aware.

## 2. Logging

`log.NewLogger(level)` returns a `zerolog.Logger` with:

- parsed level, falling back to debug on an invalid value
- UTC timestamps in RFC3339
- no colour, for containers and log collectors

### Every event names its function

Every event carries `func`, the Go function name, receiver-qualified for
methods: `"main"`, `"fail"`, `"Booking.CreateAppointment"`. Use the source name,
never a package path, a file name, or a value resolved at runtime.

### Every event carries its function's context

An event has to be readable on its own. Before a function logs anything, derive
a logger holding `func` and everything the function already knows that a reader
needs:

```go
log := s.logger.With().
    Str("func", "Booking.CreateAppointment").
    Str("dealership_id", req.DealershipID.String()).
    Str("service_type_id", req.ServiceTypeID.String()).
    Time("start_time", req.StartTime).
    Logger()
```

Each event then adds only what is specific to it:

```go
log.Info().Int("attempt", attempt).Msg("job started")
log.Error().Str("reason", reason).Err(err).Msg("booking rejected")
```

- Seed the fields with the identifiers, request parameter values, counts,
  durations, and state transitions the function holds, so the line identifies
  the request and the step it reached.
- `attempt` is an example of such a value, not a required field. Add whatever
  this function knows.
- The test: could an operator tell which request, which entity, and which step
  produced this line without reading the source? If not, the event is
  incomplete.
- Never log user-supplied free text, secrets, tokens, passwords, or full DSNs.
  `func` never comes from input.

### A derived logger stays inside its function

A logger built with `.With()` belongs to the function that built it. A logger
handed to the HTTP mux, the GORM adapter, or a worker stays bare, because those
components add their own `func` and two `func` fields in one event is a bug. In
`cmd/server`, `main` derives its own logger for its own events and passes the
bare one on.

### An error is logged where it is thrown, immediately

An error returned by a call - a third-party library, a database driver, any
network call - is logged in the branch that receives it, before it is wrapped
and returned. Deferring the log to a caller is not allowed: if the caller exits,
times out, or drops the error, the record is lost.

```go
rows, err := db.QueryContext(ctx, query)
if err != nil {
    log.Debug().Err(err).Msg("list appointments failed")
    return nil, fmt.Errorf("list appointments: %w", err)
}
```

The level follows the priority of the error:

| Situation | Level | .Err | What happens next |
| --- | --- | --- | --- |
| Captured, and this layer recovers, retries, or translates it | Debug | yes | wrapped and returned, or retried |
| Captured, and this layer decides it is terminal | Error | yes | returned to the caller |
| Retry succeeded after earlier failures | Info | no | continue |
| Business rejection produced here, such as validation or a conflict | no log, the metric records it | no | returned as a sentinel |
| Unclassified error reaching the top boundary | Error | yes | mapped to a response or a non-zero exit |

Rules:

- One event per capture. A caller that receives an error which was already
  logged wraps it with `%w` and does not log it again. Silent propagation of a
  foreign error - `if err != nil { return err }` with no event - is a defect.
- Exactly one `Error` event per failure: the layer that stops trying emits it.
  Layers that keep going emit `Debug`, which is what makes a retry loop legible.
- When a function retries, `attempt` belongs on the per-attempt `Debug` events
  and on the final `Error`.
- Application code uses `.Msg` with fields. `Msgf` is allowed only for a message
  a library hands over already formatted, as GORM does in `db/gorm`.

### Message style

Lowercase, no trailing period. The message names the event; the fields carry
the data:

```go
logger.Error().Str("func", "fail").Err(err).Msg("request failed")
```

Do not log secrets, tokens, passwords, or full DSNs.

The GORM logger follows the same rules:

```go
logger := gorm.NewLogger(log, gorm.WithSlowThreshold(200*time.Millisecond))
db, err := gorm.OpenAndInitializeDB(ctx, dsn, "", gormConfig, cfg)
```

## 3. Metrics

Build names from three parts:

```go
ns := metrics.Namespace("app")
component := ns.Component("db")
counter := metrics.MustRegisterCounterVec(
    component.Name("queries"),
    "Number of executed queries",
    "table", "result",
)
```

Rules:

- Valid characters: letters, digits, `_`, `:`. Do not start with a digit.
- `MustRegister*` panics on an invalid name; that is intentional, because an
  invalid metric name is a programming error.
- Use `metrics.ResultSuccess` and `metrics.ResultFailure` for result labels.
- Keep labels low-cardinality. Never put IDs, versions, or free text in labels.
- `MustRegisterHistogramVec` uses `prometheus.DefBuckets`; the helper cannot be
  given a custom bucket set.
- A metric family that needs custom buckets uses `prometheus.NewHistogramVec`
  directly, then `prometheus.MustRegister`.

## 4. Database and GORM

### Pool configuration

`db/cmd.Config` holds the pool settings and exposes pflags:

```go
var cfg cmd.Config
cfg.AddFlags(flagSet)
```

Defaults: 2 idle, 50 open, 2h lifetime, 30m idle time, named-field selects on.
A process that exposes no flags takes the same values from `cmd.Default()` rather
than from the zero `Config`, whose `MaxOpenConns` of 0 means an unlimited pool.

### Opening

`db/gorm.OpenAndInitializeDB`:

1. opens the read-write DSN with exponential backoff;
2. applies the pool configuration;
3. registers the read-write `sql.DB` stats collector;
4. optionally opens and instruments a read-only DSN;
5. returns a `GormDB` provider.

### Transactions

Always read the database through the provider:

```go
db := provider.GetDB(ctx)
```

A domain's concrete repository lives in the domain's `model` package, for
example `internal/scheduler/model/store.go`, and the `service` package only declares the
`Store` port it needs, so the port assertion belongs in the composition root.

`Transaction` stores the transaction in the context, so nested calls use it:

```go
err := provider.Transaction(ctx, func(ctx context.Context) error {
    return provider.GetDB(ctx).Create(&row).Error
})
```

`HasTransaction(ctx)` reports whether the context already carries a transaction.

### Read-only

`GetReadOnlyDB(ctx)` returns the read-only handle unless a transaction is active;
then it returns the transaction handle. Never use the read-only handle for
writes.

### Logger

`db/gorm.NewLogger` maps GORM levels to `zerolog`, records `elapsed`, `sql`, and
`rows`, and logs slow queries. `WithShowRecordNotFound` opts into logging
`ErrRecordNotFound`.

## 5. Errors

- Wrap with context: `fmt.Errorf("open database: %w", err)`.
- Use `errors.Is` / `errors.As` at boundaries.
- Do not panic on input. The only intentional panics are the
  `metrics.MustRegister*` name checks.
- Do not return a shared sentinel error when a wrapped error carries more
  context.

## 6. Context and concurrency

- `context.Context` is the first parameter on anything that does I/O.
- Do not store a `context.Context` in a struct.
- Protect shared maps and counters with a mutex.
- Do not share GORM sessions across goroutines; take a fresh handle from the
  provider in each goroutine.

## 7. Testing

- Prefer table-driven tests.
- Unit tests live next to the package as `_test.go`.
- Database-backed tests use `db/test.GetDatabaseURL()`, which reads
  `DATABASE_URL`.
- A database test must fail clearly when the URL is unavailable; never silently
  pass.
- Coverage is produced by `make cover`: `make test` writes `cover-basic.out`, and the
  harness writes `cover-harness.out` from the server it manages. That server is
  built with `go build -cover`, so its counters land in a `GOCOVERDIR` directory
  which `go tool covdata textfmt` turns into a text profile.
- `cmd/covermerge` merges those two text profiles into `cover-combined.out`, and
  is standard-library only by design: `go tool covdata merge` combines binary
  directories and `go tool cover` cannot merge text profiles, so there is no
  third-party merge tool to reach for.
- Run the full verification:

```bash
make lint
RUN=<TestName> make test   # or make test for the full suite
```

## 8. Dependencies

- Standard library first.
- Do not add a dependency for a one-line helper.
- Keep `go.mod` tidy with `go mod tidy`.
- The library must not import company-internal modules.

## 9. Go style

- Use snake_case file names, for example `dbstats.go`, `enum_mapper.go`.
- Every exported identifier has a doc comment that starts with its name.
- Multi-file packages have a package comment in `doc.go` or the main file.
- Prefer small interfaces and concrete return types. Accept interfaces only at
  the boundary that needs them.
- Avoid `init()` except for metric registration, and keep registration in one
  `var` block so the metric set is visible in one place.
- Use `errors.Is` and `errors.As`; do not compare error strings.
- Keep functions short and flat. Prefer early returns.
- Use Conventional Commits: `feat:`, `fix:`, `chore:`, `docs:`, `test:`.

## 10. Change checklist

Before opening a change:

- [ ] `make lint` passes.
- [ ] `go build ./...` passes.
- [ ] `RUN=<TestName> make test` (or `make test`) passes.
- [ ] New exported API has a doc comment and a test.
- [ ] Every caught error is logged where it was captured, and each event carries
  `func` plus the context of its function.

## 11. Migrations

- SQL migrations live in `migrations/` and use Goose markers:

```sql
-- +goose Up
CREATE TABLE ...

-- +goose Down
DROP TABLE ...
```

- `migrations/embed.go` embeds the files; the migration binary does not need
  a checkout of the SQL directory at runtime.
- `db/migrate` wraps Goose so an application can call `migrate.Up(ctx, db)` on
  startup. `cmd/migrate` is the CLI used by the Makefile.
- Never edit an applied migration. Add a new numbered file with
  `make migrate-new name=<snake_case_name>`.
- Every migration has a Down section.
- The development database is Docker Compose:

```bash
make db-up        # start Postgres, wait for health, apply migrations
make migrate-up   # apply pending migrations
make seed         # host-side: migrations plus the development data
```

- `DATABASE_URL` is the single DSN variable for every command and test. The
  Makefile's `DATABASE_URL ?=` line is the development default; docker-compose
  sets the in-network value for containers.
- Database-backed tests read `DATABASE_URL`: run `RUN=<TestName> make test`, or
  point elsewhere with `DATABASE_URL=<dsn> make test`.
- Every new table must be introduced by a numbered migration file. Do not rename
  an existing column, such as `id`, `created_at`, or `status`, without adding a
  new migration that renames it.

## 12. Request and response types

A request or response type is a transport shape, not a domain entity. It lives
in the domain's `service` package, next to the method that accepts or returns
it. There is no separate transport or `api` package, and no command/query
indirection: handlers decode a request, call the service, and encode the
response.

```
internal/${domain}/model     entities, pure value types (no json tags)
internal/${domain}/service   orchestration, Store port, request/response types, mappers
internal/${domain}/          composition root: HTTP handler, adapters
```

Rules:

- `model` must contain no `json` struct tags and no request/response types.
- A request or response struct must not embed, alias, or hold a `model.*`
  field. Enumerate the fields, duplicating them from the entity when the
  shapes coincide, and map field by field in one small function:

  ```go
  // wrong: couples the wire contract to the entity
  type AppointmentResponse struct {
      model.Appointment
      TechnicianID uuid.UUID
  }

  // right: explicit fields, explicit mapping
  func newAppointmentResponse(
      a model.Appointment, techID, bayID uuid.UUID,
  ) AppointmentResponse {
      return AppointmentResponse{ID: a.ID, Status: a.Status /* ... */}
  }
  ```

- Keep the wire contract in the struct tags, not in the entity. A payload
  rename is then a one-line change in `service`.
- Validation splits by concern: wire format (UUID syntax, RFC3339, query
  parameters) is handled where the request is decoded; business rules (vehicle
  belongs to the customer, time outside operating hours) live in `service`;
  HTTP status mapping stays in the handler using `errors.Is` against the domain
  sentinel errors.

Enforce the boundary with:

```bash
# no transport shapes in the domain
grep -rn 'json:"' --include='*.go' internal/${domain}/model  # must print nothing

# no entity embedded in a request/response struct
grep -rn 'model\.' --include='*.go' internal/${domain}/service/response.go
# only mapper bodies and function parameters may match, never a struct field
```

The `scheduler` domain follows these rules: its request/response types live in
`internal/scheduler/service`, and `internal/scheduler/model` carries no `json` tags.
