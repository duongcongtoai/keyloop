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

## HTTP API specification

The API is generated code-first with Huma v2. Read
`docs/api-spec-plan.md` before adding or changing a route.

- Input/output types live in `scheduler/httpapi`.
- Huma serves `/openapi.json`, `/openapi.yaml`, `/openapi-3.0.json`,
  `/openapi-3.0.yaml`, `/docs`, and `/schemas/{name}`.
- `api/openapi.json` is generated; never edit it by hand.
- After changing a route, DTO, query parameter, or status code, run
  `make openapi` and commit `api/openapi.json`.
- Run `make openapi-check` before handing work back.

## Guardrails

See `README.md` §Guardrails. The plugin in `.opencode/plugin/guardrails` may
be absent from a checkout; the rules still apply.

## Conventions

`docs/patterns.md` §§2-13 cover logging, metrics, database access, the queue,
errors, context and concurrency, testing, dependencies, Go style, the change
checklist, migrations, and request/response types.

## Agent profile

See `prompts/README.md`. Roles come from the global config in
`~/.config/opencode/prompts/roles/` and `prompts/profiles/helper/` holds this
repository's profile. Use `principle-engineer` for planning and delegation,
`senior-engineer` for implementation, and `qa-engineer` for verification.
