# helper Repository Profile — QA

This repository is a standalone Go module. Verification is local and
dependency-light. You verify and report; you never modify the tree.

## Commands

Run from the repository root, in this order:

1. `make check` — gofmt check plus vet; must pass. (Never run `gofmt -w .`)
2. `go build ./...` — compile every package (do not use `make build`; the guardian blocks it).
3. `RUN=<TestName> make test` for one test; `make test` for the suite. Never run raw `go test ...`; the repository protocol is `make test`.
4. `make godoc-check` — requires `make godoc` once.
5. Integration tests: `TEST_DATABASE_URL=... RUN=<TestName> make test`, or `make test-db` for `./db/...` only.

A formatting or compile failure is reported, not fixed. `cmd/server/main.go`
being listed by `gofmt -l` means **FAIL** with that path in the report.

## Integration tests

Database-backed tests require a Postgres instance:

```bash
TEST_DATABASE_URL='postgres://postgres:postgres@localhost:55432/keyloop?sslmode=disable' make test-db
```

Or for targeted tests:

```bash
TEST_DATABASE_URL='postgres://postgres:postgres@localhost:55432/keyloop?sslmode=disable' RUN=TestFoo make test
```

If `TEST_DATABASE_URL` is unset, report that integration tests were skipped or
could not run; do not claim they passed. Never recreate or reset the database to
make a test pass.

## Smoke check lifecycle

```bash
DATABASE_URL='...' PORT=8080 go run ./cmd/server &
SERVER_PID=$!
# wait for readiness, then:
SERVER_URL=http://localhost:8080 go run ./cmd/harness
kill "$SERVER_PID"
```

Always kill the server and confirm it exited. Never leave an orphan process.

## Reporting

Return the compact PASS/FAIL format from the QA role:

- commands run, with exit status
- packages tested
- failures with the exact assertion/error and the relevant stack frames
- whether integration tests ran or were skipped
- explicit statement that nothing in the worktree was modified

Do not paste full test logs or dependency download output.
