import { CONSECUTIVE_CALL_LIMIT, GUARDRAIL_PREFIX } from "../constants"
import type { GuardrailContext } from "./types"

/** Blocks the same tool call repeated verbatim by the same agent. */
export class ConsecutiveCallsGuardrail {
  private tracker = new Map<string, { signature: string; count: number }>()

  async check(ctx: GuardrailContext): Promise<void> {
    if (!ctx.monitoringAgents.includes(ctx.agentName)) return

    const serialized =
      typeof ctx.rawInput === "string" ? ctx.rawInput : JSON.stringify(ctx.rawInput ?? {})
    const signature = `${ctx.toolName}:${serialized.trim()}`
    const key = `${ctx.sessionID}:${ctx.agentName}`
    const existing = this.tracker.get(key)

    if (existing && existing.signature === signature) {
      existing.count += 1
    } else {
      this.tracker.set(key, { signature, count: 1 })
    }

    const count = this.tracker.get(key)!.count
    if (count < CONSECUTIVE_CALL_LIMIT) return

    await ctx.interrupt().catch(() => {})
    throw new Error(
      `${GUARDRAIL_PREFIX} Detected ${CONSECUTIVE_CALL_LIMIT} consecutive identical calls to '${ctx.toolName}'. Back off and change the approach.`,
    )
  }
}
