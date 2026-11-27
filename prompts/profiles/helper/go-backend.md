# helper Repository Profile — Go Library

This repository is a standalone Go helper module. Follow the patterns below and
the detail in `docs/patterns.md`.

## Package boundaries

- `log` depends only on `zerolog`.
- `metrics` depends only on Prometheus and gRPC/protobuf.
- `db` subpackages may depend on GORM, pgx, and `metrics`, but must not depend on
  `log` or on each other in a cycle.
- `db/queue` owns queue behaviour and queue metrics; `db/gorm` owns connection
  setup and transaction context.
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
- Queue workers must respect `context.Context` cancellation and the configured
  concurrency.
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
- The queue namespace is `helper_queue`; the canary namespace is
  `helper_canary`.

## Database and queue

- Use `db/cmd.Config` for pool settings and `db/gorm.OpenAndInitializeDB` for
  opening read-write and optional read-only connections.
- Register `db/metrics.NewStatsCollector` for connection-pool metrics.
- Queue tables use the schema documented in `docs/patterns.md`; do not rename
  columns without a migration.
- Queue states are `QUEUED`, `IN_PROGRESS`, and `ABANDONED`.
- Preserve lease, retry, abandon, retention, and wake-on-enqueue semantics.

## Testing

- Add table-driven unit tests next to the package.
- The test protocol is `RUN=<TestName> make test`; use `make test` for the whole suite. Never run raw `go test ...`.
- Integration tests read `TEST_DATABASE_URL` and live under `./db/...`; run them with `TEST_DATABASE_URL=... RUN=<TestName> make test` or `make test-db`.
- Before reporting done: `gofmt -w .`, then `make check`, then `RUN=<TestName> make test` (or `make test` for the full suite).

## Dependencies

- Prefer the standard library.
- Do not add a dependency for a one-line helper.
- Keep `go.mod` tidy; run `go mod tidy` after import changes.
