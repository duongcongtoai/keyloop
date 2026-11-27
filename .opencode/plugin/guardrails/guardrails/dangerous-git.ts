import { GUARDRAIL_PREFIX, IMPLEMENTATION_AGENT } from "../constants"
import { isCommand, isShellTool } from "../utils/command"
import type { GuardrailContext } from "./types"

const DANGEROUS_GIT: Array<{ pattern: RegExp; reason: string }> = [
  { pattern: /\bgit\s+reset\b/, reason: "git reset can discard work in progress" },
  { pattern: /\bgit\s+restore\b/, reason: "git restore can discard work in progress" },
  { pattern: /\bgit\s+checkout\s+(--|\.)(\s|$)/, reason: "checkout of paths discards work in progress" },
  { pattern: /\bgit\s+clean\b/, reason: "git clean deletes untracked files" },
  { pattern: /\bgit\s+push\b.*(--force|-f)\b/, reason: "force-push rewrites shared history" },
  { pattern: /\bgit\s+stash\s+(drop|clear)\b/, reason: "dropping the stash can lose work" },
]

/**
 * Blocks destructive git commands for the implementation agent. Read-only git
 * commands (`status`, `diff`, `log`, `show`) stay allowed.
 */
export class GitGuardrail {
  async check(ctx: GuardrailContext): Promise<void> {
    if (!isShellTool(ctx.toolName)) return
    if (!isCommand(ctx.commandStr, "git")) return
    if (ctx.agentName !== IMPLEMENTATION_AGENT) return

    const command = ctx.commandStr.trim()
    for (const rule of DANGEROUS_GIT) {
      if (!rule.pattern.test(command)) continue
      console.debug(`[helper-guardrails] blocked git command: ${command}`)
      throw new Error(
        `${GUARDRAIL_PREFIX} ${rule.reason}. Diagnose and fix the current changes instead of discarding them.`,
      )
    }
  }
}
