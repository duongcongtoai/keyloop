# helper Repository Profile — QA

This repository is a standalone Go module. Verification is local and
dependency-light. You verify and report; you never modify the tree.

## Commands

Run from the repository root, in this order:

1. `RUN=<TestName> make test` for one test; `make test` for the suite. Never run raw `go test ...`; the repository protocol is `make test`.
2. Integration tests: `TEST_DATABASE_URL=... RUN=<TestName> make test`, or `make test-db` for `./db/...` only.
3. `make harness` — start Postgres, apply migrations, start the server on
   `127.0.0.1:18080`, run the 8-scenario client harness, and stop the server.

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

## Harness

Run:

```bash
make harness
```

It owns the lifecycle: `make harness` depends on `db-up`, builds and starts the
server, waits for `/health`, runs `cmd/harness`, and stops the server. You do not
need to start a server or set `SERVER_URL` manually.

`make harness` is the HTTP-level acceptance gate. Do not use ad-hoc `curl` or
Python scripts as acceptance evidence. If the harness does not assert something
that matters, report the missing assertion; it belongs in `cmd/harness` or
`internal/scheduler/huma_test.go`, not in a session transcript.

## Reporting

Return the compact PASS/FAIL format from the QA role:

- commands run, with exit status
- packages tested
- failures with the exact assertion/error and the relevant stack frames
- whether integration tests ran or were skipped
- whether `make harness` ran and its summary
- explicit statement that nothing in the worktree was modified

Do not paste full test logs or dependency download output.
