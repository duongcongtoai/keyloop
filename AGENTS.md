# keyloop repository guide

The keyloop repository: Go module `github.com/duongcongtoai/keyloop`.

Read `docs/patterns.md` before changing an existing package. It is the source
for layout, conventions, and invariants; this file only routes to it.

## Layout

See `docs/patterns.md` §1.

## Commands

`make help` is authoritative for which targets exist; do not enumerate them in the
docs. The two commands are `make test` (or `RUN=<TestName> make test`) — never run
`go test` directly — and `make up` for the running app.

`make test`, `make harness` and `make cover` build `./cmd/server` on the host and use
Docker only for Postgres. `make up` runs the app in Docker so Prometheus can scrape
`server:8080/metrics` in-network. Keep that split: the test flow must never depend on
the image.

`make harness` is the HTTP-level acceptance gate. The gate is Go only: `cmd/harness`
builds, starts, waits for, and stops the server itself, so no shell script is involved.
`go run ./cmd/harness -url <base>` runs the same scenarios against a server that is
already running. Do not use ad-hoc `curl` or Python scripts as acceptance evidence; add
missing assertions to `cmd/harness` or `internal/scheduler/huma_test.go`.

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

