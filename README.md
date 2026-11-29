# Unified appointment scheduler

Appointment-scheduling REST service built with Huma v2, GORM, and PostgreSQL,
with three reusable packages in the same module: `log`, `metrics`, and `db`.

- `log/` — `zerolog` console logger.
- `metrics/` — Prometheus registration functions and metric-name validation.
- `db/` — GORM provider, connection-pool metrics, test utilities, enum mapper.
- `internal/scheduler/` — the service: `model/` (entities, schedule rules, GORM
  repository), `service/` (booking, DTOs), HTTP wiring; `internal/seed/` holds seed data.

The domain lives under `internal/`; only the three packages are importable.

## Setup

Prerequisites: Go ≥ 1.27 and Docker with the compose plugin.

```bash
make db-up    # Postgres on localhost:55432, every migration applied
make seed     # load the development data
```

`DATABASE_URL` is the only connection-string variable; its default lives in the Makefile.

## Build and test

```bash
make build                        # go build ./...
make lint                         # gofmt, go mod tidy, go vet
make test                         # the whole suite
RUN=<TestName> make test          # a single test
DATABASE_URL=<dsn> make test      # against another database
```

`make test` is the only test entry point. Database-backed tests read
`DATABASE_URL` and fail clearly when Postgres is not reachable.

## How the basics are covered

- **Unit and database tests inside the packages** — table-driven; the
  concurrent-write race tests in `internal/scheduler/model` hit the real Postgres exclusion constraint.
- **`make harness` is the HTTP-level acceptance gate** — Go builds the server,
  starts it, waits for readiness, runs the eight scenarios, shuts it down, and
  exits non-zero if any fails:
  1. **Health Check** — `GET /health` returns 200; `/metrics` carries the scheduler's Prometheus families.
  2. **Reference Data** — the seeded dealerships and service types are listed.
  3. **Availability Check** — `GET /availability` reports a free slot.
  4. **Create Appointment** — `POST /appointments` books a technician and a bay.
  5. **Fetch & List Appointments** — fetch by id and the customer listing reflect the booking.
  6. **Concurrent Booking Conflict** — two simultaneous bookings for one slot: exactly one 201 and one 409.
  7. **Business Rules Validation** — vehicle-customer mismatch and an out-of-hours slot are rejected with 422.
  8. **Cancellation & Resource Release** — cancelling frees the resources and the exact slot re-books.
- `make cover` merges both layers' coverage; see Coverage.

## Try the API by hand

```bash
make up    # build the image, start db, server, prometheus, and jaeger
```

Open **http://localhost:8081/docs** for the Huma docs UI; `/openapi.json`,
`/health`, and `/metrics` are served alongside, the Prometheus UI is at
http://localhost:9090, and the Jaeger trace UI is at http://localhost:16686.
Seed with `docker compose run --rm seed`; `make down` stops server, Prometheus,
and Jaeger and keeps Postgres. After changing a route or DTO,
`make openapi` regenerates the committed `openapi/openapi.json`.

## Migrations

SQL migrations live in `migrations/` and use Goose annotations:

```sql
-- +goose Up
CREATE TABLE ...

-- +goose Down
DROP TABLE ...
```

- `migrations/embed.go` embeds the SQL files into the binary.
- `db/migrate/` wraps Goose (`Up`, `Down`, `Status`, `Version`); `cmd/migrate/` is the CLI the Makefile calls.
- An application can call `migrate.Up(ctx, db)` during startup.

```bash
make db-up            # start Postgres and apply every pending migration
make db-down          # stop Postgres, the API server, Prometheus, and Jaeger
make db-reset         # drop the volumes and rebuild the database
make migrate-up       # apply pending migrations
make migrate-new name=create_appointments  # next numbered migration file
```

The development database is `keyloop` on `localhost:55432`; `DATABASE_URL` is
the only connection-string variable and commands fail when it is unset —
override it alone to point at another database. The migration invariants live
in `docs/patterns.md` §11.

## Coverage

`make cover` runs `make test` and the harness and merges both profiles into `cover-combined.out`:

```bash
go tool cover -func=cover-combined.out   # percentage per function
go tool cover -html=cover-combined.out   # annotated source in a browser
```

## AI workflow

The repository is developed with a role-separated multi-agent OpenCode setup:
a planner that never edits, an implementer, an isolated verifier, and tiered
review critics, with every change gated by the `make` targets above. See
[`docs/ai-workflow.md`](docs/ai-workflow.md) for the narrative, diagram, and guardrails.
