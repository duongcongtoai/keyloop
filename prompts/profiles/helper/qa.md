# helper Repository Profile — QA

This repository is a standalone Go module. Verification is local and
dependency-light.

## Commands

- Format check: `gofmt -l .` (must print nothing)
- Vet: `go vet ./...`
- Build: `go build ./...`
- Unit tests: `go test ./...`

## Integration tests

Database-backed tests require a Postgres instance:

```bash
TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/postgres' go test ./db/...
```

If `TEST_DATABASE_URL` is unset, report that integration tests were skipped or
could not run; do not claim they passed.

## Reporting

Return the compact PASS/FAIL format from the QA role:

- commands run
- packages tested
- failures with the exact assertion/error and the relevant stack frames
- whether integration tests ran or were skipped

Do not paste full test logs or dependency download output.
