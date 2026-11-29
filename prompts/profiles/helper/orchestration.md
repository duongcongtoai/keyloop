# keyloop Repository Profile — Orchestration

This repository is the keyloop service, whose `log`, `metrics`, and `db` packages
are reusable libraries. It contains only the
`log`, `metrics`, and `db` packages, plus domain packages that live under
`internal/` and are therefore not importable outside the module, and must not
import company-internal APIs.

## Layout

```
log/                  zerolog logger
metrics/              Prometheus registration and naming helpers
db/cmd/               connection-pool configuration and flags
db/gorm/              GORM provider, transaction context, logger
db/metrics/           sql.DB stats collector
db/test/              integration-test database URL helper
db/util/              enum mapper
internal/${domain}/model/     place to store model layer belonging to $domain
internal/${domain}/service/   place to store service layer logic belonging to $domain
internal/${domain}/           composition root: adapters and port assertions
migrations/           place to store migrations file 
```

## Commands

- Check: `make lint`
- Compile: `go build ./...` (`make build` is blocked by the guardian)
- Target tests: `RUN=<TestName> make test`; full suite `make test`
- Database-backed tests: `make test` (the Makefile exports `DATABASE_URL`) or `DATABASE_URL=<dsn> make test`.
- Never run raw `go test ...`

## Orchestration rules

- Delegate implementation to `senior-engineer` and verification to
  `qa-engineer`; keep the parent session for planning and review.
- The repository is small and dependency-light. Do not add a dependency for a
  one-line helper.
- Any new package must have a clear boundary and a short package comment.
- Verify compilation with `go build ./...`; delegate test execution to `qa-engineer` and keep the parent session for planning and review.
- Read `docs/patterns.md` before changing an existing package.

## Verification

Use the commands above. Do not run the full suite from the parent session when it
can be delegated to `qa-engineer`.
