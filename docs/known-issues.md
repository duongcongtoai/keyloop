# Known issues and decisions

Living record of problems observed while building the scheduler. Each entry
states the symptom, why it matters, and the rule that prevents recurrence.

## 1. HTTP contracts verified with ad-hoc Python instead of committed tests

Symptom: after running `cmd/harness`, implementation sessions repeatedly ran
inline `python3 - <<'PY'` blocks against `curl` output to compare JSON key
structures, and reported the printed result as verification.

Why it matters:

- the script is not committed, so neither CI nor the next agent can re-run the
  assertion;
- every session invents its own comparison (key sets, lower-cased keys, byte
  equality), so results are not comparable across changes;
- "verified" in a chat transcript is not evidence in the repository, and a
  regression that the script covered silently becomes unverified.

Rule: HTTP-level assertions belong in `scheduler/handler_test.go` or
`cmd/harness`. An inline script is acceptable for diagnosis only, never as the
acceptance gate. If a comparison is worth performing twice, it becomes a Go
test. `make harness` now owns the server lifecycle and is the acceptance gate.

## 2. OpenAPI generation was documented before it existed

Status: resolved — the generator and Makefile targets exist; see "Decision" below.

Symptom: `AGENTS.md` states that input/output types live in `scheduler/httpapi`,
that `make openapi` and `make openapi-check` exist, and that
`openapi/openapi.json` is generated and committed. None of these exist in the
tree.

Why it matters: agents read `AGENTS.md` first and treat it as fact, then try to
import a missing package or run a missing target. The plan file already carries
`Status: proposed`, but the instruction file does not.

Rule: `AGENTS.md` describes the current tree. Planned work stays in
`docs/api-spec-plan.md` under its proposed status and is promoted only after the
implementation lands and the claims are re-verified.

## 3. Adopting Huma changes the request validation contract

Symptom: it is easy to treat the router change as "the same API plus a spec".
Verified with huma v2.41.0. The `With Huma` column is the approved contract
after the error override recorded in the decisions section below, not raw Huma
output:

| Request | Today | With Huma |
| --- | --- | --- |
| unknown body field | 400 `{"error":"invalid request body: ..."}` | 400 problem+json, `unexpected property` |
| duplicate JSON key | accepted, last value wins | 400 `duplicate object key` |
| wrong field type | 400 | 400 problem+json |
| malformed query or path UUID | 400 `{"error":"..."}` | 400 problem+json with `location` |

Validation status is deliberately rewritten from Huma's 422 to 400 so existing
clients keep working; duplicate-key rejection is still a new failure mode.

Why it matters: clients that send unknown fields get a problem+json body instead
of `{"error": "..."}`, and clients that send duplicate keys start failing; the
status codes the harness asserts stay 400.

Rule: treat the router migration as a breaking change. Update
`scheduler/handler_test.go`, `cmd/harness`, and the OpenAPI document in the same
commit, and state the change in the commit message.

## Decision: route registration lives in `scheduler/huma.go`

- Huma configuration, `Register`, `NewMux`, and the domain-error mapping live in
  a single file, `scheduler/huma.go`, in the root `scheduler` package.
- There is no `scheduler/httpapi` package. The request/response types stay in
  `scheduler/service`; Huma input/output wrappers reference them.
- `cmd/server` calls `scheduler.NewMux(...)`; `cmd/openapi` calls
  `scheduler.NewConfig()` and `scheduler.Register(...)` with a nil service.

Rationale: one transport location per domain, no recreation of the
`scheduler/api` shape that was removed, and no exception needed in
`docs/patterns.md` section 13.

Related decisions:

- Domain errors keep `{"error": "..."}`; validation errors keep the
  problem+json body but return 400.
- The generated spec lives at `openapi/openapi.json`, not `api/openapi.json`.
- The 400 rewrite is scoped by the call path rather than by inspecting statuses:
  handler-returned `huma.StatusError` values are written directly with
  `se.GetStatus()` and never reach `huma.NewError`, while validation and body
  decoding do, so the override cannot touch the domain 404, 409, or
  business-rule 422.
