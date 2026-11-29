# helper Repository Profile — QA

This repository is a standalone Go module. Verification is local and
dependency-light. You verify and report; you never modify the tree.

## Commands

Run from the repository root, in this order:

1. `RUN=<TestName> make test` for one test; `make test` for the suite. Never run raw `go test ...`; the repository protocol is `make test`.
2. Database-backed tests: `RUN=<TestName> make test`. `make test` exports `DATABASE_URL` from the Makefile default, so a reachable Postgres (`make db-up`) is all they need.
3. `make harness` — start Postgres, apply migrations, seed the development data,
   build and start the server on a free loopback port the harness picks itself (the
   target passes no `-port`), run the 8-scenario client harness, and stop the server.

## Integration tests

Database-backed tests read `DATABASE_URL`, and nothing falls back to a hard-coded
DSN, so they need a reachable Postgres. `make test` exports the Makefile default:

```bash
make db-up
make test
```

Or for targeted tests, against a database other than the default:

```bash
DATABASE_URL=<dsn> RUN=TestFoo make test
```

When `DATABASE_URL` is unset or the database is unreachable, those tests fail with
a clear message rather than skip: report that they could not run and do not claim
they passed. Never recreate or reset the database to make a test pass.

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
