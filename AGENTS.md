# helper repository guide

Standalone Go helper module: `github.com/duongcongtoai/helper`.

Read `docs/patterns.md` before changing an existing package. It is the source
for layout, conventions, and invariants; this file only routes to it.

## Layout

See `docs/patterns.md` §1.

## Commands

`make help` lists the active targets; `README.md` §Development covers the common
ones. Never run `go test ...` directly; use `make test` or
`RUN=<TestName> make test`.

The build/test chain is active, plus the stack wrappers `up` and `down`: `build`,
`lint`, `test`, `db-up`, `db-down`, `migrate-up`, `seed`, `harness`, `cover`, `up`,
`down`, and `help`. Every other target — `all`, `db`, `db-reset`, `clean`, `test-db`,
`server`, `openapi`, `migrate-down`, `migrate-status`, `migrate-version`,
`migrate-new`, and `logs` — is preserved, commented out, in the `Temporarily disabled`
block at the end of the Makefile. Re-enable one by uncommenting its recipe and its
`.PHONY` entry; do not delete target text. `metrics` is gone for good.

`make test`, `make harness`, and `make cover` need Docker for Postgres only: `make
seed` runs `cmd/seed` host-side against `DATABASE_URL`, so it applies the migrations
and writes the development data without building the `keyloop/server` image; the server
does not seed on boot. `make harness` depends on `seed`. `make up` builds the image and
starts the containerized server together with Prometheus, and `make down` stops those
two containers and keeps Postgres; while `make server` and `make logs` stay disabled,
follow the app with `docker compose logs -f server prometheus` and seed in a container
with `docker compose run --rm seed`. The split is deliberate: the app runs in Docker so
the Prometheus scrape reaches `server:8080/metrics` in-network, while `make test`,
`make harness`, and `make cover` still build and run `./cmd/server` locally and must
not depend on the image.

`make harness` is the HTTP-level acceptance gate. Its prerequisites start Postgres,
apply migrations, and seed the development data; the gate itself starts and stops the
server and runs the 8-scenario client harness.
The gate is Go only: `cmd/harness` builds, starts, waits for, and stops the server
itself, so no shell script is involved. `go run ./cmd/harness -url <base>` runs the
same scenarios against a server that is already running.
Do not use ad-hoc `curl` or Python scripts as acceptance evidence; add missing
assertions to `cmd/harness` or `internal/scheduler/huma_test.go`.

`make cover` is the coverage entry point: it runs `make test` and the harness, and
merges the two text profiles with `cmd/covermerge` into `cover-combined.out`.

## HTTP API specification

The API is generated code-first with Huma v2; routes are registered in
`internal/scheduler/huma.go`.

- Route registration and Huma configuration live in `internal/scheduler/huma.go`;
  request/response types stay in `internal/scheduler/service`.
- Huma serves `/openapi.json`, `/openapi.yaml`, `/openapi-3.0.json`,
  `/openapi-3.0.yaml`, `/docs`, and `/schemas/{name}`.
- `openapi/openapi.json` is generated; never edit it by hand.
- After changing a route, DTO, query parameter, or status code, run
  `make openapi` and commit `openapi/openapi.json`.

## Guardrails

See `README.md` §Guardrails. The plugin in `.opencode/plugin/guardrails` may
be absent from a checkout; the rules still apply.

## Conventions

`docs/patterns.md` §§2-12 cover logging, metrics, database access, errors,
context and concurrency, testing, dependencies, Go style, the change
checklist, migrations, and request/response types.

