# Coding patterns

Patterns copied and adapted from the original `log-helper`, `metrics-helper`,
and `db-helper` modules. Follow these when changing the library.

## 1. Package layout

```
log/          one package, one file, no internal dependencies
metrics/      root registration helpers + canary/ + grpc/
db/cmd/       configuration and flags, no database handle
db/gorm/      connection setup, transaction context, logger
db/metrics/   database/sql pool metrics
db/queue/     queue schema, worker loop, leases, retention, metrics
db/test/      integration-test helpers
db/util/      small pure helpers
```

Rules:

- A package must not import a sibling package just for a type. Put shared types
  in the lower-level package.
- `log` is dependency-light; do not make it import `metrics` or `db`.
- `metrics` may be imported by `db`, but not the other way around.
- Keep functions deterministic and context-aware.

## 2. Logging

`log.NewLogger(level)` returns a `zerolog.Logger` with:

- parsed level, falling back to debug on an invalid value
- UTC timestamps in RFC3339
- no colour, for containers and log collectors

Use structured fields:

```go
logger.Info().
    Str("table", table).
    Int("attempt", attempt).
    Msg("queue item started")
```

Do not log secrets, tokens, passwords, or full DSNs. Log an error once, at the
boundary that can act on it.

The GORM logger follows the same rules:

```go
logger := gorm.NewLogger(log, gorm.WithSlowThreshold(200*time.Millisecond))
db, err := gorm.OpenAndInitializeDB(ctx, dsn, "", gormConfig, cfg)
```

## 3. Metrics

Build names from three parts:

```go
ns := metrics.Namespace("app")
component := ns.Component("queue")
counter := metrics.MustRegisterCounterVec(
    component.Name("processed"),
    "Number of processed items",
    "table", "result",
)
```

Rules:

- Valid characters: letters, digits, `_`, `:`. Do not start with a digit.
- `MustRegister*` panics on an invalid name; that is intentional, because an
  invalid metric name is a programming error.
- Use `metrics.ResultSuccess` and `metrics.ResultFailure` for result labels.
- Keep labels low-cardinality. Never put IDs, versions, or free text in labels.
- A metric family that needs custom buckets uses `prometheus.NewHistogramVec`
  directly, then `prometheus.MustRegister`, as the queue latency metrics do.
- The queue namespace is `helper_queue`; the canary namespace is
  `helper_canary`.

## 4. Database and GORM

### Pool configuration

`db/cmd.Config` holds the pool settings and exposes pflags:

```go
var cfg cmd.Config
cfg.AddFlags(flagSet)
```

Defaults: 2 idle, 50 open, 2h lifetime, 30m idle time, named-field selects on.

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

## 5. Queue

### Schema

The queue table uses these columns:

| Column | Meaning |
| --- | --- |
| `id` | queue item ID, primary key |
| `record_id` | domain record the item refers to |
| `queue_status` | `QUEUED`, `IN_PROGRESS`, `ABANDONED` |
| `priority` | higher runs first |
| `attempts` | attempts so far |
| `do_not_execute_before` | optional delay |
| `created_at` | creation time |
| `last_modified_at` | update time |
| `started_at` | when the current attempt started |
| `expires_at` | lease deadline |

### States

- `QUEUED` — waiting; eligible when `do_not_execute_before` is unset or past.
- `IN_PROGRESS` — leased by a worker until `expires_at`.
- `ABANDONED` — attempts exhausted; retained for `AbandonedRetention`.

### Enqueue

```go
q := queue.New(db, queue.Config{TableName: "jobs"})
err := q.Enqueue(ctx, recordID, queue.WithPriority(10))
```

Options include priority, delay, and a do-not-execute-before time.

### Worker loop

- claim one item atomically, set `IN_PROGRESS`, `started_at`, `expires_at`;
- run the handler with the configured concurrency;
- on success mark the item done or delete it;
- on failure increment attempts and either requeue or mark `ABANDONED` at
  `MaxAttempts`;
- an expired `IN_PROGRESS` item is garbage-collected and returned to the queue.

### Wake on enqueue

`WakeOnEnqueue` sends a PostgreSQL `NOTIFY` on a channel named after the table;
workers `LISTEN` on it so an idle worker wakes immediately. The notification is
only a hint: items are still claimed from the table. Each listener holds one
dedicated connection outside the GORM pool, so keep this opt-in and monitor
connection usage.

### Metrics

The queue publishes processed, waiting, in-progress, total, oldest-waiting age,
stats-request, panic, garbage, enqueued, started, wait-time, and duration
metrics. Keep the namespace and label names stable: dashboards depend on them.

## 6. Errors

- Wrap with context: `fmt.Errorf("open database: %w", err)`.
- Use `errors.Is` / `errors.As` at boundaries.
- Do not panic on input. The only intentional panics are the
  `metrics.MustRegister*` name checks.
- Do not return a shared sentinel error when a wrapped error carries more
  context.

## 7. Context and concurrency

- `context.Context` is the first parameter on anything that does I/O.
- Do not store a `context.Context` in a struct.
- Protect shared maps and counters with a mutex.
- Do not share GORM sessions across goroutines; take a fresh handle from the
  provider in each goroutine.
- Queue workers must stop on `ctx.Done()`.

## 8. Testing

- Prefer table-driven tests.
- Unit tests live next to the package as `_test.go`.
- Database-backed tests use `db/test.GetDatabaseURL()`, which reads
  `TEST_DATABASE_URL`.
- A database test must skip or fail clearly when the URL is unavailable; never
  silently pass.
- Run the full verification:

```bash
gofmt -l .
make check
RUN=<TestName> make test   # or make test for the full suite
```

## 9. Dependencies

- Standard library first.
- Do not add a dependency for a one-line helper.
- Keep `go.mod` tidy with `go mod tidy`.
- The library must not import company-internal modules.

## 10. Go style

- Use snake_case file names, for example `dbstats.go`, `enum_mapper.go`.
- Every exported identifier has a doc comment that starts with its name.
- New declarations require a doc comment; the `godoc` guardrail checks them on
  delegation. Run `make godoc-check` for a whole-repository audit of exported
  declarations.
- Multi-file packages have a package comment in `doc.go` or the main file.
- Prefer small interfaces and concrete return types. Accept interfaces only at
  the boundary that needs them.
- Avoid `init()` except for metric registration, and keep registration in one
  `var` block so the metric set is visible in one place.
- Use `errors.Is` and `errors.As`; do not compare error strings.
- Keep functions short and flat. Prefer early returns.
- Format with `gofmt`; do not hand-align code.
- Use Conventional Commits: `feat:`, `fix:`, `chore:`, `docs:`, `test:`.

## 11. Change checklist

Before opening a change:

- [ ] `gofmt -l .` prints nothing.
- [ ] `make check` passes.
- [ ] `go build ./...` passes.
- [ ] `RUN=<TestName> make test` (or `make test`) passes.
- [ ] No company-internal imports.
- [ ] New exported API has a doc comment and a test.
- [ ] Metric names and queue columns are unchanged, or the change is documented
      as a compatibility break with a migration.

## 12. Migrations

- SQL migrations live in `db/migrations/` and use Goose markers:

```sql
-- +goose Up
CREATE TABLE ...

-- +goose Down
DROP TABLE ...
```

- `db/migrations/embed.go` embeds the files; the migration binary does not need
  a checkout of the SQL directory at runtime.
- `db/migrate` wraps Goose so an application can call `migrate.Up(ctx, db)` on
  startup. `cmd/migrate` is the CLI used by the Makefile.
- Never edit an applied migration. Add a new numbered file with
  `make migrate-new name=<snake_case_name>`.
- Every migration has a Down section. `make migrate-down` rolls back one
  migration by default; pass `STEPS=n` for more.
- The development database is Docker Compose:

```bash
make db-up      # start Postgres, wait for health, apply migrations
make db-reset   # drop the volume, recreate, apply migrations
make test-db    # db-up + database tests
```

- `DATABASE_URL` overrides the default
  `postgres://postgres:postgres@localhost:55432/keyloop?sslmode=disable`.
- A new table that the queue helper owns must match
  `queue.GenerateGooseStructureMigrations`; do not rename its columns.
