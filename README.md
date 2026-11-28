# helper

Personal Go helper library with three reusable areas and one example service:

- `log/` — `zerolog` console logger.
- `metrics/` — Prometheus registration helpers, metric-name validation,
  canary metrics, and a gRPC message-size interceptor.
- `db/` — GORM provider, connection-pool metrics, a Postgres-backed work
  queue, queue metrics, test helpers, and an enum mapper.
- `scheduler/` — appointment-scheduling REST service built on the helpers
  above.

## Scheduler

- `scheduler/model/` — entities, `ClockTime`, schedule rules; no json tags.
- `scheduler/service/` — booking orchestration, request/response types, `Store`
  port.
- `scheduler/` — composition root: `GormStore`, HTTP handler, seed data.

```bash
make migrate-up  # or: make db-reset
make server      # run the REST API
make harness     # start the server, run the 8-scenario client harness, stop the server
```

`make harness` starts Postgres if needed, applies migrations, starts the server
on `127.0.0.1:18080`, runs the harness, and stops the server. Postgres rejects
overlapping bookings for one resource with a GiST exclusion constraint on
`resource_allocations`, so concurrent requests cannot double book.

`make openapi` regenerates the committed `openapi/openapi.json` from the Huma
route registrations, and `make openapi-check` verifies that file is current.

## Excluded on purpose

- `db/gorm/geo` depended on proprietary API types.
- `db/util/iam` was IAM-specific.
- `db/queue/goose-queue-cli` was a project-specific CLI.
- The original enum mapper error type was replaced with `fmt.Errorf`.

## Notes

- The queue metric namespace is `helper_queue`.
- The canary metric namespace is `helper_canary`.
- `db/test.GetDatabaseURL` reads `TEST_DATABASE_URL` instead of hardcoding a CI
  Postgres host.
- Integration tests that require Postgres were not copied.

## Use

```go
import (
    "github.com/duongcongtoai/helper/log"
    "github.com/duongcongtoai/helper/metrics"
    "github.com/duongcongtoai/helper/db/gorm"
)
```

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



## Licensing

This is a personal extraction. Review the original modules' licensing terms
before publishing or redistributing.
