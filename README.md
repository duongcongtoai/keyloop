# helper

Personal Go helper library with three reusable areas and one example service:

- `log/` — `zerolog` console logger.
- `metrics/` — Prometheus registration helpers, metric-name validation,
  canary metrics, and a gRPC message-size interceptor.
- `db/` — GORM provider, connection-pool metrics, test helpers, and an enum
  mapper.
- `scheduler/` — appointment-scheduling REST service built on the helpers
  above.

## Scheduler

- `scheduler/model/` — entities, `ClockTime`, schedule rules, and the GORM
  repository; no json tags.
- `scheduler/service/` — booking orchestration, request/response types, `Store`
  port.
- `scheduler/` — composition root: HTTP handler, `Store` port assertions.
- `internal/seed/` — the fixed seed identifiers and `SeedData`, used by `cmd/seed`,
  the harness, and the tests.

```bash
make migrate-up  # or: make db-reset
make seed        # apply migrations and seed the development data
make server      # run the REST API
make harness     # start the server, run the 8-scenario client harness, stop the server
```

Run `make seed` once after `make db-up`; `make server` no longer seeds on boot.
`make harness` depends on `seed`, so the acceptance gate always starts from the
seeded master data.

`make harness` starts Postgres if needed, applies migrations, starts the server
on `127.0.0.1:18080`, runs the harness, and stops the server.

`make openapi` regenerates the committed `openapi/openapi.json` from the Huma
route registrations.

## Development

```bash
make lint
go build ./...
make test
```

`make lint` formats, tidies modules, and vets. Tests run through `make test`;
use `RUN=<TestName> make test` for a single test. `make test-db` starts Postgres,
applies migrations, and runs database tests.

See `AGENTS.md` for the repository guide and `docs/patterns.md` for the coding
patterns.

## Coverage

```bash
make cover   # unit tests plus the HTTP scenarios, merged into one profile
```

`make cover` runs `make test`, which writes `make_test.out` from the unit tests, and
then runs the harness with `-coverprofile cover-harness.out`. In managed mode the
harness builds the server with `-cover`, so the counters the server collects in
`GOCOVERDIR` are converted with `go tool covdata textfmt` and that profile covers
the eight HTTP scenarios. `cmd/covermerge` folds the two text profiles into
`cover-combined.out` — blocks are keyed by file and source range, and in `mode: set`
a block either profile covered stays covered — and the target ends by printing the
combined total.

```bash
go tool cover -func=cover-combined.out   # percentage per function
go tool cover -html=cover-combined.out   # annotated source in a browser
```

The file names are variables (`make cover COVER_HARNESS=... COVER_COMBINED=...`)
and all three profiles are gitignored.

## Migrations

SQL migrations live in the top-level `migrations/` directory and use Goose annotations:

```sql
-- +goose Up
CREATE TABLE ...

-- +goose Down
DROP TABLE ...
```

- `migrations/embed.go` embeds the SQL files into the binary.
- `db/migrate/` wraps Goose (`Up`, `Down`, `Status`, `Version`).
- `cmd/migrate/` is the CLI used by the Makefile.
- An application can call `migrate.Up(ctx, db)` during startup for automatic
  migration.

Commands:

```bash
make db-up            # start Postgres and apply every pending migration
make db-down          # stop Postgres
make db-reset         # drop the volume and rebuild a migrated database
make migrate-up       # apply pending migrations
make migrate-down     # roll back STEPS migrations (default 1)
make migrate-status   # applied and pending migrations
make migrate-version  # current version
make migrate-new name=create_appointments
make test-db          # start Postgres, migrate, and run database tests
```

The development database listens on `localhost:55432` and uses database
`keyloop`. Override with `DB_PORT` or `DATABASE_URL`.

## AI Collaboration Narrative

This work was done with OpenCode using a role-separated multi-agent setup
configured in `opencode.json`: a planner/orchestrator that never edits files, an
implementer, an isolated verifier, and review critics. Guidance happens through
durable artifacts — role prompts, `AGENTS.md`, `docs/patterns.md` — instead of
re-prompting, so conventions are versioned with the repo. Every AI-written change
must pass deterministic `make`-target gates before it is accepted.

### Agent collaboration workflow

The `default_agent` is `principle-engineer`: it decomposes work and delegates to
child agents. Verification and review are structurally separated from
implementation — no agent grades its own homework.

```text
                         human (you)
                    request  ▲   │ decisions, escalation replies,
                             │   ▼ final sign-off
              ┌──────────────────────────────┐
              │     principle-engineer       │  default agent; plans,
              │  (plan · decompose · delegate│  decomposes, delegates;
              │           — never edits)     │  owns architectural calls
              └───┬───────────┬──────────┬───┘
        work order│           │digest    │findings
                  ▼           │          │
      ┌───────────────┐       │   ┌──────┴──────────┐
      │ senior-       │ report │   │ critic /        │
      │ engineer      ├───────►│   │ critic-advanced │
      │ writes code + │        │   │ tiered review   │
      │ table-driven  │        │   └──────┬──────────┘
      │ tests         │        │          │ approve /
      └───────┬───────┘        │          │ request changes
              │ compile+test   │          │
              ▼                │   (escalate to deep review for
      ┌───────────────┐        │    schema/concurrency/security)
      │ qa-engineer   ├────────┘
      │ read-only:    │  runs in ISOLATED child session,
      │ lint/test/    │  returns compact PASS/FAIL digest
      │ harness smoke │  so raw output never pollutes context
      └───────────────┘
```

### Ad-hoc guardrails (global, not committed here)

Mechanical rules are enforced by a personal OpenCode plugin (`toai-guardian`)
that lives in the global config (`~/.config/opencode/plugin/`), deliberately NOT
vendored into this repo. Prose rules get ignored under pressure, so the plugin
enforces them at the tool-call boundary — unsafe or lazy commands are blocked
before they run.

- `dangerous-git` — blocks destructive git subcommands (`reset`, `restore`,
  `checkout`, `clean`, `stash`), including ones wrapped inside `bash -c` strings,
  because an agent that panics after a bad edit can silently erase hours of
  uncommitted work.
- `golang-test` — intercepts raw `go test` invocations and forces `make test` /
  `RUN=<TestName> make test`, so there is one canonical test entry point with the
  right flags and env instead of ad-hoc invocations that silently skip race or DB
  setup.
- `godocchecker` — checks that new/changed exported identifiers carry doc comments
  (structured violation reports), keeping the library's public API documented as it
  grows.
- `consecutive-calls` — detects repeated identical tool calls, which usually means
  an agent is looping on the same failing command instead of reasoning about the
  failure.
- `test-effort` — caps self-healing test-fix attempts, forcing escalation to the
  planner/human instead of endless retries or weakening assertions just to go
  green.

The setup also enforces an anti-cheating rule: the planner must not patch files
with `sed`/scripts, and acceptance evidence must come from `make harness` /
committed tests, never ad-hoc `curl` or throwaway Python.

### How each agent works

**principle-engineer** — plans, decides simple vs. complex orchestration, and
writes bounded work orders. It must show the human a delegation plan as a tree
BEFORE dispatching, e.g.:

```text
Request: "add appointment cancellation"   (workflow: simple-orchestration)
├── Subtask 1: domain logic
│   └── scheduler/service/booking.go → Cancel() → validate + Store call
├── Subtask 2: HTTP surface
│   └── scheduler/huma.go → POST /appointments/{id}/cancel → DTOs in service/
└── Verification: RUN=TestCancel make test → make harness (new scenario 9)
```

**senior-engineer** — receives the work order (goal, context, relevant code,
approach, acceptance criteria), implements it, writes table-driven tests, and
self-verifies locally. It runs at a temperature-0.1 model variant (`#precise`)
because codegen benefits from determinism.

**qa-engineer** — a hard contract: verify, never modify. It runs linters, the full
test suite, and the 8-scenario HTTP harness in an isolated child session, then
returns only a compact PASS/FAIL digest (failing test, diff, minimal trace) to
prevent context pollution. It is bound by truthfulness rules — failures are
reported as-is.

**critic / critic-advanced** — tiered review: Tier 1 is mandatory for all changes;
Tier 2 runs for schema/concurrency/security or when Tier 1 returns ESCALATE.
Rejected feedback loops back to senior-engineer until approval.

Prompts come from global roles (`~/.config/opencode/prompts/roles/`) composed with
repo-local profiles, as described in `# Agent profile` below — so conventions are
versioned with the repo.

# Agent profile

See `prompts/README.md`. Roles come from the global config in
`~/.config/opencode/prompts/roles/` and `prompts/profiles/helper/` holds this
repository's profile. Use `principle-engineer` for planning and delegation,
`senior-engineer` for implementation, and `qa-engineer` for verification.
