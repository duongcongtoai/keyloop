# helper repository guide

Standalone Go helper module: `github.com/duongcongtoai/helper`.

Read `docs/patterns.md` before changing an existing package.

## Layout

- `log/` — zerolog logger.
- `metrics/` — Prometheus registration, naming, canary, gRPC message sizes.
- `db/cmd/` — connection-pool configuration and flags.
- `db/gorm/` — GORM provider, transaction context, logger.
- `db/metrics/` — `sql.DB` pool metrics.
- `db/queue/` — Postgres-backed work queue.
- `db/test/` — integration-test database URL helper.
- `db/util/` — enum mapper.
- `db/migrations/` — embedded Goose SQL migrations.
- `db/migrate/` — Goose wrapper (`Up`, `Down`, `Status`, `Version`).
- `cmd/migrate/` — migration CLI.

## Commands

```bash
make check      # gofmt + go vet
go build ./...   # compile every package
make test       # go test ./...
make db-up      # start Postgres and apply migrations
make db-reset   # drop the volume and rebuild a migrated database
make migrate-up # apply pending migrations
make migrate-status
make test-db    # start Postgres, migrate, and run database tests
make godoc      # build the godoc checker
make godoc-check # audit exported declarations for doc comments
```

`make test` accepts `RUN=<TestName>` for a single test. Never run `go test ...` directly; use `make test` or `RUN=<TestName> make test`.

## Guardrails

`.opencode/plugin/guardrails` is a project plugin that demonstrates guardrails:

- `dangerous-git` — blocks `git reset`, `git restore`, path checkout,
  `git clean`, force-push, and stash drops for `senior-engineer`.
- `makefile` — blocks bare `make` and `make all`; use an explicit target.
- `consecutive-calls` — blocks the third identical tool call in a row.
- `test-repeat` — blocks re-running the same test command without a source
  change, and after repeated failures.
- `godoc` — requires newly added declarations to have a doc comment; on
  violations it re-prompts `senior-engineer` with the report.

The plugin is loaded automatically from the repository.

## Invariants

- Keep packages acyclic: `log` and `metrics` are leaves; `db` may import
  `metrics`, not the reverse.
- Do not add a dependency for a one-line helper.
- Use `context.Context` for I/O; use `db/gorm.Provider.GetDB(ctx)` so
  transactions in the context are honoured.
- Do not log secrets, tokens, passwords, or full DSNs.
- Metric names use `metrics.Namespace(...).Component(...).Name(...)` and
  low-cardinality labels only.
- Queue states, columns, and metric names are compatibility contracts; change
  them only with a migration and a clear reason.
- Never edit an applied migration. Add a new versioned file with
  `make migrate-new name=<snake_case_name>`.
- Every schema change has an Up and a Down section.
- Migrations are embedded; run `make migrate-up` or `make db-reset` to verify
  them locally.
- Use Conventional Commits (`feat:`, `fix:`, `chore:`, `docs:`, `test:`).

## Agent profile

This repository has a project-level agent profile:

- `opencode.json` composes the global roles in
  `~/.config/opencode/prompts/roles/` with `prompts/profiles/helper/`.
- `prompts/profiles/helper/orchestration.md` — planning and delegation.
- `prompts/profiles/helper/go-backend.md` — library conventions.
- `prompts/profiles/helper/qa.md` — verification commands.

Use `principle-engineer` for planning/delegation, `senior-engineer` for
implementation, and `qa-engineer` for verification.
