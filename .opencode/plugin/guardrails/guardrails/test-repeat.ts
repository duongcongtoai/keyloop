import { GUARDRAIL_PREFIX, TEST_FAILURE_LIMIT } from "../constants"
import { isShellTool, isSourceMutation, isTestCommand } from "../utils/command"
import type { ExecuteAfterEvent, GuardrailContext } from "./types"

interface SessionState {
  lastTestKey?: string
  failures: number
}

const EDIT_TOOLS = ["edit", "write", "patch", "multiedit"]

/**
 * Stops two low-value loops:
 *
 * 1. Re-running the same test command without a source/dependency change.
 * 2. Re-running tests after repeated failures without fixing the cause.
 */
export class TestRepeatGuardrail {
  private states = new Map<string, SessionState>()

  before(ctx: GuardrailContext): void {
    if (!ctx.monitoringAgents.includes(ctx.agentName)) return

    const state = this.state(ctx)
    const mutating =
      EDIT_TOOLS.includes(ctx.toolName) ||
      (isShellTool(ctx.toolName) && isSourceMutation(ctx.commandStr))

    if (mutating) {
      state.lastTestKey = undefined
      return
    }

    if (!isShellTool(ctx.toolName) || !isTestCommand(ctx.commandStr)) return

    const key = ctx.commandStr.trim()
    if (state.failures >= TEST_FAILURE_LIMIT) {
      throw new Error(
        `${GUARDRAIL_PREFIX} The same test suite has failed ${state.failures} times. Fix the failure before running it again.`,
      )
    }
    if (state.lastTestKey === key) {
      throw new Error(
        `${GUARDRAIL_PREFIX} The same test command already ran since the last source change. Edit the code or use a narrower test.`,
      )
    }
    state.lastTestKey = key
  }

  after(ctx: GuardrailContext, event: ExecuteAfterEvent): void {
    if (!ctx.monitoringAgents.includes(ctx.agentName)) return
    if (!isShellTool(ctx.toolName) || !isTestCommand(ctx.commandStr)) return

    const state = this.state(ctx)
    if (event.status === "error") {
      state.failures += 1
    } else {
      state.failures = 0
    }
  }

  private state(ctx: GuardrailContext): SessionState {
    let state = this.states.get(ctx.sessionID)
    if (!state) {
      state = { failures: 0 }
      this.states.set(ctx.sessionID, state)
    }
    return state
  }
}
