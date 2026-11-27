import { GUARDRAIL_PREFIX } from "../constants"
import { isShellTool } from "../utils/command"
import type { GuardrailContext } from "./types"

const ALLOWED_DEFAULT_TARGETS = new Set(["build", "test", "check", "fmt", "tidy", "test-db"])

function segments(command: string): string[] {
  return command
    .split(/&&|\|\||;|\||\n/)
    .map((part) => part.trim())
    .filter(Boolean)
}

function tokens(segment: string): string[] {
  return segment.split(/\s+/).filter(Boolean)
}

/**
 * Blocks the bare `make` target because it runs the full local pipeline. An
 * explicit target (`make build`, `make test`, `make check`, ...) is allowed.
 */
export function checkMakefileGuardrail(ctx: GuardrailContext): void {
  if (!isShellTool(ctx.toolName)) return
  if (!ctx.monitoringAgents.includes(ctx.agentName)) return

  for (const segment of segments(ctx.commandStr)) {
    const parts = tokens(segment)
    if (parts[0] !== "make") continue

    const targets = parts.slice(1).filter((part) => !part.startsWith("-"))
    if (targets.length === 0 || targets[0] === "all") {
      throw new Error(
        `${GUARDRAIL_PREFIX} Bare \`make\` runs the whole pipeline. Use an explicit target: ${[
          ...ALLOWED_DEFAULT_TARGETS,
        ].join(", ")}.`,
      )
    }
  }
}
