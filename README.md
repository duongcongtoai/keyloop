# helper

Personal Go helper library with three reusable areas and one example service:

- `log/` — `zerolog` console logger.
- `metrics/` — Prometheus registration helpers, metric-name validation,
  canary metrics, and a gRPC message-size interceptor.
- `db/` — GORM provider, connection-pool metrics, test helpers, and an enum
  mapper.
- `scheduler/` — appointment-scheduling REST service built on the helpers
  above.

## Scheduler

- `scheduler/model/` — entities, `ClockTime`, schedule rules, and the GORM
  repository; no json tags.
- `scheduler/service/` — booking orchestration, request/response types, `Store`
  port.
- `scheduler/` — composition root: HTTP handler, `Store` port assertions.
- `internal/seed/` — the fixed seed identifiers and `SeedData`, used by `cmd/seed`,
  the harness, and the tests.

```bash
make migrate-up  # or: make db-reset
make seed        # apply migrations and seed the development data
make server      # run the REST API
make harness     # start the server, run the 8-scenario client harness, stop the server
```

Run `make seed` once after `make db-up`; `make server` no longer seeds on boot.
`make harness` depends on `seed`, so the acceptance gate always starts from the
seeded master data.

`make harness` starts Postgres if needed, applies migrations, starts the server
on `127.0.0.1:18080`, runs the harness, and stops the server.

`make openapi` regenerates the committed `openapi/openapi.json` from the Huma
route registrations.

## Development

```bash
make lint
go build ./...
make test
```

`make lint` formats, tidies modules, and vets. Tests run through `make test`;
use `RUN=<TestName> make test` for a single test. `make test-db` starts Postgres,
applies migrations, and runs database tests.

See `AGENTS.md` for the repository guide and `docs/patterns.md` for the coding
patterns.

## Coverage

```bash
make cover   # unit tests plus the HTTP scenarios, merged into one profile
```

`make cover` runs `make test`, which writes `make_test.out` from the unit tests, and
then runs the harness with `-coverprofile cover-harness.out`. In managed mode the
harness builds the server with `-cover`, so the counters the server collects in
`GOCOVERDIR` are converted with `go tool covdata textfmt` and that profile covers
the eight HTTP scenarios. `cmd/covermerge` folds the two text profiles into
`cover-combined.out` — blocks are keyed by file and source range, and in `mode: set`
a block either profile covered stays covered — and the target ends by printing the
combined total.

```bash
go tool cover -func=cover-combined.out   # percentage per function
go tool cover -html=cover-combined.out   # annotated source in a browser
```

The file names are variables (`make cover COVER_HARNESS=... COVER_COMBINED=...`)
and all three profiles are gitignored.

## Migrations

SQL migrations live in the top-level `migrations/` directory and use Goose annotations:

```sql
-- +goose Up
CREATE TABLE ...

-- +goose Down
DROP TABLE ...
```

- `migrations/embed.go` embeds the SQL files into the binary.
- `db/migrate/` wraps Goose (`Up`, `Down`, `Status`, `Version`).
- `cmd/migrate/` is the CLI used by the Makefile.
- An application can call `migrate.Up(ctx, db)` during startup for automatic
  migration.

Commands:

```bash
make db-up            # start Postgres and apply every pending migration
make db-down          # stop Postgres
make db-reset         # drop the volume and rebuild a migrated database
make migrate-up       # apply pending migrations
make migrate-down     # roll back STEPS migrations (default 1)
make migrate-status   # applied and pending migrations
make migrate-version  # current version
make migrate-new name=create_appointments
make test-db          # start Postgres, migrate, and run database tests
```

The development database listens on `localhost:55432` and uses database
`keyloop`. Override with `DB_PORT` or `DATABASE_URL`.

# Agent profile

See `prompts/README.md`. Roles come from the global config in
`~/.config/opencode/prompts/roles/` and `prompts/profiles/helper/` holds this
repository's profile. Use `principle-engineer` for planning and delegation,
`senior-engineer` for implementation, and `qa-engineer` for verification.
