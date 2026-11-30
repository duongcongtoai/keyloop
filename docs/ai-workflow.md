# AI workflow

The repository was built with OpenCode using a role-separated multi-agent
setup configured in `opencode.json`: a planner/orchestrator that never edits
files, an implementer, an isolated verifier, and review critics. Guidance
happens through durable artifacts — role prompts, `AGENTS.md`,
`docs/patterns.md` — instead of re-prompting, so conventions are versioned
with the repo. Every AI-written change must pass deterministic `make`-target
gates before it is accepted.

## Agent collaboration workflow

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

## How each agent works

**principle-engineer** — plans, decides simple vs. complex orchestration, and
writes bounded work orders. It must show the human a delegation plan as a tree
BEFORE dispatching, e.g.:

```text
Request: "add appointment cancellation"   (workflow: simple-orchestration)
├── Subtask 1: domain logic
│   └── internal/scheduler/service/booking.go → Cancel() → validate + Store call
├── Subtask 2: HTTP surface
│   └── internal/scheduler/huma.go → POST /appointments/{id}/cancel → DTOs in service/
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
repo-local profiles, as described in `## Agent profile` below — so conventions are
versioned with the repo.

## Ad-hoc guardrails (custom vibe-coded opencode plugin, not committed here)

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


## Agent profile

See `prompts/README.md`. Roles come from the global config in
`~/.config/opencode/prompts/roles/` and `prompts/profiles/helper/` holds this
repository's profile. Use `principle-engineer` for planning and delegation,
`senior-engineer` for implementation, and `qa-engineer` for verification.
