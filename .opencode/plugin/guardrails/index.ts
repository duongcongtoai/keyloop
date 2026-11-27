import { Plugin } from "@opencode/plugin"
import { GUARDRAIL_PREFIX, MONITORING_AGENTS } from "./constants"
import { ConsecutiveCallsGuardrail } from "./guardrails/consecutive-calls"
import { GitGuardrail } from "./guardrails/dangerous-git"
import { GodocGuardrail, type GodocGuardrailOptions } from "./guardrails/godoc"
import { checkMakefileGuardrail } from "./guardrails/makefile"
import { TestRepeatGuardrail } from "./guardrails/test-repeat"
import type { ExecuteAfterEvent, GuardrailContext } from "./guardrails/types"
import { extractCommand, extractWorkdir } from "./utils/command"

function isGuardrailError(err: unknown): boolean {
  return err instanceof Error && err.message.startsWith(GUARDRAIL_PREFIX)
}

export default Plugin.define({
  id: "helper-guardrails",
  async setup(ctx) {
    const consecutive = new ConsecutiveCallsGuardrail()
    const git = new GitGuardrail()
    const tests = new TestRepeatGuardrail()
    const godoc = new GodocGuardrail(readGodocOptions((ctx as any).options), {
      promptChild: async (sessionID, text) => {
        await ctx.session.prompt({
          sessionID: sessionID as any,
          text,
          delivery: "queue",
        })
      },
    })

    // Background delegations finish after the tool call returns. Re-check the
    // child session when it completes so the guardrail still sees the report.
    const godocEventsController = new AbortController()
    void (async () => {
      try {
        for await (const event of ctx.event.subscribe()) {
          if (godocEventsController.signal.aborted) break
          if (event.type !== "session.execution.succeeded") continue
          try {
            await godoc.onSessionFinished(event.data.sessionID)
          } catch (err) {
            if (isGuardrailError(err)) console.error((err as Error).message)
            else console.error("[helper-guardrails] godoc finished check error:", err)
          }
        }
      } catch (err: any) {
        if (err?.name !== "AbortError") {
          console.error("[helper-guardrails] godoc event subscription error:", err)
        }
      }
    })()

    const beforeRegistration = await ctx.tool.hook("execute.before", async (event: any) => {
      const sessionID = event.sessionID
      if (!sessionID) return

      const rawInput = event.input
      const commandStr = extractCommand(rawInput)

      let sessionDir: string | undefined
      try {
        const info: any = await ctx.session.get({ sessionID })
        sessionDir = info?.data?.location?.directory ?? info?.location?.directory
      } catch {
        // The session may not be resolvable yet; use the plugin location.
      }

      const guardrail: GuardrailContext = {
        sessionID,
        agentName: event.agent || "unknown",
        toolName: event.tool || "unknown",
        rawInput,
        commandStr,
        workdir: extractWorkdir(rawInput, sessionDir || (ctx as any).location?.directory),
        monitoringAgents: MONITORING_AGENTS,
        interrupt: async () => {
          await ctx.session.interrupt({ sessionID })
        },
      }

      try {
        await consecutive.check(guardrail)
        await git.check(guardrail)
        checkMakefileGuardrail(guardrail)
        tests.before(guardrail)
        await godoc.before(guardrail, event.id || "")
      } catch (err) {
        if (isGuardrailError(err)) throw err
        console.error("[helper-guardrails] before hook error:", err)
      }
    })

    const afterRegistration = await ctx.tool.hook("execute.after", async (event: any) => {
      const sessionID = event.sessionID
      if (!sessionID) return

      const rawInput = event.input
      let sessionDir: string | undefined
      try {
        const info: any = await ctx.session.get({ sessionID })
        sessionDir = info?.data?.location?.directory ?? info?.location?.directory
      } catch {
        // Keep the fallback.
      }

      const guardrail: GuardrailContext = {
        sessionID,
        agentName: event.agent || "unknown",
        toolName: event.tool || "unknown",
        rawInput,
        commandStr: extractCommand(rawInput),
        workdir: extractWorkdir(rawInput, sessionDir || (ctx as any).location?.directory),
        monitoringAgents: MONITORING_AGENTS,
        interrupt: async () => {
          await ctx.session.interrupt({ sessionID })
        },
      }

      const afterEvent: ExecuteAfterEvent = {
        status: event.status === "error" ? "error" : "completed",
        result: event.result,
        error: event.error,
      }

      try {
        tests.after(guardrail, afterEvent)
        await godoc.after(guardrail, event.id || "", afterEvent)
      } catch (err) {
        if (isGuardrailError(err)) throw err
        console.error("[helper-guardrails] after hook error:", err)
      }
    })

    return async () => {
      godocEventsController.abort()
      await beforeRegistration.dispose().catch(() => {})
      await afterRegistration.dispose().catch(() => {})
    }
  },
})

function readGodocOptions(options: Record<string, any> | undefined): GodocGuardrailOptions {
  const raw = options?.godocchecker
  if (!raw || typeof raw !== "object") return {}
  return {
    binary: typeof raw.binary === "string" ? raw.binary : undefined,
    timeoutMs: typeof raw.timeoutMs === "number" ? raw.timeoutMs : undefined,
    failClosed: raw.failClosed === true,
    exportedOnly: raw.exportedOnly === true,
    requireNamePrefix: raw.requireNamePrefix !== false,
  }
}
