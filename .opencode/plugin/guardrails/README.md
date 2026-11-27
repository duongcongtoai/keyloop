# helper guardrails

Demonstration guardrails for this repository. The plugin is discovered from
`.opencode/plugin/guardrails` and needs no global configuration.

## Rules

| Guardrail | Applies to | Blocks |
| --- | --- | --- |
| `dangerous-git` | `senior-engineer` | `git reset`, `git restore`, path checkout, `git clean`, force-push, stash drop/clear |
| `makefile` | monitored agents | bare `make`, `make all` |
| `consecutive-calls` | monitored agents | the third identical tool call in a row |
| `test-repeat` | monitored agents | the same test command twice without a source change; tests after repeated failures |
| `godoc` | delegations to `senior-engineer` | newly added declarations without a doc comment; the child is re-prompted |

Monitored agents: `principle-engineer`, `senior-engineer`, `qa-engineer`.

## Try it

With the repository open:

```text
# as senior-engineer
run: make all
→ [Guardrail] Bare `make` runs the whole pipeline. Use an explicit target: ...

run: git reset --hard
→ [Guardrail] git reset can discard work in progress...

run: go test ./...
run: go test ./...
→ [Guardrail] The same test command already ran since the last source change...
```

## Godoc checker

Build the checker before using the godoc guardrail:

```bash
make godoc
```

The guardrail snapshots the worktree with a temporary git index, runs
`godocchecker` after the delegation, and re-prompts `senior-engineer` with the
report when declarations lack a comment. The whole-repository audit is:

```bash
make godoc-check
```

## Design

All blocks are raised from `execute.before`. The hook rethrows only messages
starting with `[Guardrail]`, so unrelated plugin errors never break a tool call.

`test-repeat` records the last test command per session and resets it on an edit
or a source-mutating command (`go mod tidy`, `go get`, `go generate`,
`make fmt`, ...). Failures are counted in `execute.after` and reset by a passing
test run.

`godoc` captures a baseline tree with a temporary index, so it works in a
repository without commits. The checker ignores `.opencode/**`; it checks
declarations added by the subagent, not the plugin sources.
