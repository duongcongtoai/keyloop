# helper repository guide

Standalone Go helper module: `github.com/duongcongtoai/helper`.

Read `docs/patterns.md` before changing an existing package. It is the source
for layout, conventions, and invariants; this file only routes to it.

## Layout

See `docs/patterns.md` §1.

## Commands

`make help` lists every target; `README.md` §Development covers the common
ones. Never run `go test ...` directly; use `make test` or
`RUN=<TestName> make test`.

`make seed` applies the migrations and writes the development data; the server
does not seed on boot. `make harness` depends on `seed`.

`make harness` is the HTTP-level acceptance gate. It starts Postgres, applies
migrations, seeds the development data, starts and stops the server, and runs the
8-scenario client harness.
The gate is Go only: `cmd/harness` builds, starts, waits for, and stops the server
itself, so no shell script is involved. `go run ./cmd/harness -url <base>` runs the
same scenarios against a server that is already running.
Do not use ad-hoc `curl` or Python scripts as acceptance evidence; add missing
assertions to `cmd/harness` or `scheduler/handler_test.go`.

## HTTP API specification

The API is generated code-first with Huma v2; routes are registered in
`scheduler/huma.go`.

- Route registration and Huma configuration live in `scheduler/huma.go` in
  the root `scheduler` package; request/response types stay in
  `scheduler/service`.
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

## Agent profile

See `prompts/README.md`. Roles come from the global config in
`~/.config/opencode/prompts/roles/` and `prompts/profiles/helper/` holds this
repository's profile. Use `principle-engineer` for planning and delegation,
`senior-engineer` for implementation, and `qa-engineer` for verification.
