# helper Repository Profile — Go Library

This repository is the keyloop service, whose `db`, `log`, and `metrics` packages
are reusable libraries. Follow the patterns below and the detail in
`docs/patterns.md`.

## Package boundaries

- `log` depends only on `zerolog`.
- `metrics` depends only on Prometheus. The canary and gRPC helpers were deleted;
  do not reintroduce them.
- `db` subpackages may depend on GORM, pgx, and `metrics`, but must not depend on
  `log` or on each other in a cycle.
- Do not introduce company-internal imports. The module must build with the
  dependencies in `go.mod` only.

## Error handling

- Return errors; wrap with context using `fmt.Errorf("...: %w", err)`.
- Do not panic on ordinary input. The `metrics.MustRegister*` helpers panic on an
  invalid metric name by design; document and test that contract.
- Log an error once, at the boundary that can act on it. Do not log and return
  the same error at every layer.

## Context and concurrency

- Accept `context.Context` as the first argument for anything that does I/O.
- Use `db/gorm.Provider.GetDB(ctx)` so a transaction in the context is honoured.
- Guard mutable state with a mutex; do not share GORM sessions across goroutines.

## Logging

- Use `log.NewLogger(level)` for a UTC, RFC3339, colourless `zerolog` logger.
- Prefer structured fields over formatted messages.
- Do not log secrets, tokens, passwords, or full DSNs.
- `db/gorm.NewLogger` is the database logger; use `WithSlowThreshold` and
  `WithShowRecordNotFound` instead of ad-hoc logging.

## Metrics

- Build names with `metrics.Namespace("app").Component("component").Name("name")`.
- Names may contain letters, digits, `_`, and `:`; they may not start with a
  digit. `MustRegister*` panics when the name is invalid.
- Use `metrics.ResultSuccess` and `metrics.ResultFailure` for result labels.
- Keep label cardinality low. Do not put versions, IDs, or unbounded values in
  labels.

## Database

- Use `db/cmd.Config` for pool settings and `db/gorm.OpenAndInitializeDB` for
  opening read-write and optional read-only connections.
- Register `db/metrics.NewStatsCollector` for connection-pool metrics.

## Testing

- Add table-driven unit tests next to the package.
- The test protocol is `RUN=<TestName> make test`; use `make test` for the whole suite. Never run raw `go test ...`.
- Database-backed tests read `DATABASE_URL`; run them with `RUN=<TestName> make test`, or `DATABASE_URL=<dsn> make test` to point elsewhere.
- Before reporting done: `make lint`, then `RUN=<TestName> make test` (or `make test` for the full suite).

## Dependencies

- Prefer the standard library.
- Do not add a dependency for a one-line helper.
- Keep `go.mod` tidy; run `go mod tidy` after import changes.

## Documentation

Keep guideline documents such as AGENTS.md and README.md short and concise. Do not
pollute them with intermediate, task-local context.
