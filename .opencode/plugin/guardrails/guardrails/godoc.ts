import { execFile } from "node:child_process"
import { existsSync, mkdtempSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import {
  DELEGATION_TOOLS,
  MAX_GODOC_ATTEMPTS,
  PRINCIPAL_AGENTS,
  SENIOR_ENGINEER_AGENT,
} from "../constants"
import { formatGodocFailure, runGodocchecker } from "../utils/godocchecker"
import type { ExecuteAfterEvent, GuardrailContext } from "./types"

export interface GodocGuardrailOptions {
  /** Explicit path to the godocchecker binary. */
  binary?: string
  timeoutMs?: number
  /** When true, a missing/broken checker blocks the hand-back instead of failing open. */
  failClosed?: boolean
  exportedOnly?: boolean
  requireNamePrefix?: boolean
}

export interface GodocGuardrailDeps {
  /** Resume a finished subagent session with a new instruction. */
  promptChild?: (sessionID: string, text: string) => Promise<void>
}

interface Baseline {
  repoDir: string
  base: string
  /** Files already untracked before the delegation; excluded from the check. */
  untracked: string[]
  parentSessionID: string
  childSessionID?: string
  startedAt: number
  /** Automatic re-prompts already sent to the child. */
  attempts: number
  /** Last violation set we re-prompted for, to avoid duplicate prompts. */
  lastSignature?: string
}

interface DelegationInput {
  agent?: string
  sessionID?: string
  background?: boolean
}

/**
 * Requires declarations added by senior-engineer to have a godoc comment.
 *
 * `before` records a git baseline for the delegation. Synchronous delegations
 * are checked in `after`; asynchronous ones are tracked and checked by
 * `onSessionFinished` when the child session completes. On violations the same
 * subagent is re-prompted with the report instead of handing bad output back to
 * the principal.
 */
export class GodocGuardrail {
  private pending = new Map<string, Baseline>()
  private byChildSession = new Map<string, Baseline>()

  constructor(
    private readonly options: GodocGuardrailOptions = {},
    private readonly deps: GodocGuardrailDeps = {},
  ) {}

  async before(ctx: GuardrailContext, callID: string): Promise<void> {
    if (!DELEGATION_TOOLS.includes(ctx.toolName)) {
      return
    }

    if (!PRINCIPAL_AGENTS.includes(normalizeAgent(ctx.agentName))) {
      return
    }

    const delegation = extractDelegationInput(ctx.rawInput)
    if (!delegation || normalizeAgent(delegation.agent) !== SENIOR_ENGINEER_AGENT) {
      return
    }

    if (!ctx.workdir) {
      return
    }

    if (!existsSync(join(ctx.workdir, "go.mod"))) {
      return
    }

    const existing = delegation.sessionID ? this.byChildSession.get(delegation.sessionID) : undefined
    if (existing) {
      this.pending.set(callID, existing)
      return
    }

    try {
      const captured = await captureBaseline(ctx.workdir)
      const baseline: Baseline = {
        repoDir: ctx.workdir,
        base: captured.base,
        untracked: captured.untracked,
        parentSessionID: ctx.sessionID,
        childSessionID: delegation.sessionID,
        startedAt: Date.now(),
        attempts: 0,
      }
      this.pending.set(callID, baseline)
      if (baseline.childSessionID) {
        this.byChildSession.set(baseline.childSessionID, baseline)
      }
    } catch (err) {
      // Never block a delegation because the baseline could not be captured.
      console.error("[helper-guardrails] godoc guardrail: could not capture baseline:", err)
    }
  }

  async after(ctx: GuardrailContext, callID: string, event: ExecuteAfterEvent): Promise<void> {
    const baseline = this.pending.get(callID)
    this.pending.delete(callID)

    if (!baseline) {
      return
    }

    // Remember the child session id for async delegations and future continuations.
    const reportedSessionID = event.result?.metadata?.sessionID
    if (typeof reportedSessionID === "string" && !baseline.childSessionID) {
      baseline.childSessionID = reportedSessionID
    }

    // A background delegation returns before the child has done any work. Keep the
    // baseline and let `onSessionFinished` run the check when the child submits.
    if (event.result?.metadata?.status === "running") {
      this.track(baseline)
      return
    }

    if (event.status !== "completed") {
      this.drop(baseline)
      return
    }

    if (!existsSync(baseline.repoDir)) {
      this.drop(baseline)
      return
    }

    const run = await runGodocchecker({
      repo: baseline.repoDir,
      base: baseline.base,
      binary: this.options.binary,
      timeoutMs: this.options.timeoutMs,
      exportedOnly: this.options.exportedOnly,
      requireNamePrefix: this.options.requireNamePrefix,
      exclude: baseline.untracked,
    })

    if (run.kind === "passed") {
      this.drop(baseline)
      return
    }

    if (run.kind === "skipped") {
      const message = `[Guardrail] godoc check could not run: ${run.reason}`
      if (this.options.failClosed) {
        console.error(message)
        this.drop(baseline)
        throw new Error(message)
      }
      console.error(`[helper-guardrails] godoc guardrail skipped: ${run.reason}`)
      this.drop(baseline)
      return
    }

    const message = formatGodocFailure(run.result)
    console.error(message)

    const signature = violationSignature(run.result)
    if (signature === baseline.lastSignature) {
      // Already re-prompted for this exact state; wait for the child to change it.
      this.track(baseline)
      return
    }
    baseline.lastSignature = signature

    if (await this.reprompt(baseline, message)) {
      // The principal consumes the tool result, so replace the rejected report
      // with a note that the subagent is still fixing the godoc comments.
      if (event.result && typeof event.result === "object") {
        event.result = {
          ...event.result,
          content: `[Guardrail] senior-engineer's result was rejected because newly added declarations lack godoc. It has been re-prompted automatically and is fixing them now.\n\n${message}`,
        }
      }
      return
    }

    this.drop(baseline)
    if (event.result && typeof event.result === "object") {
      event.result = { ...event.result, content: message }
    }
    throw new Error(message)
  }

  /**
   * Runs the godoc check when a tracked subagent session finishes. On failure,
   * the same subagent is re-prompted with the report so it fixes the docs before
   * the principal acts on the result.
   */
  async onSessionFinished(sessionID: string): Promise<void> {
    const baseline = this.byChildSession.get(sessionID)
    if (!baseline) {
      return
    }

    if (!existsSync(baseline.repoDir)) {
      this.drop(baseline)
      return
    }

    const run = await runGodocchecker({
      repo: baseline.repoDir,
      base: baseline.base,
      binary: this.options.binary,
      timeoutMs: this.options.timeoutMs,
      exportedOnly: this.options.exportedOnly,
      requireNamePrefix: this.options.requireNamePrefix,
      exclude: baseline.untracked,
    })

    if (run.kind === "passed") {
      this.drop(baseline)
      return
    }

    if (run.kind === "skipped") {
      const message = `[Guardrail] godoc check could not run: ${run.reason}`
      if (this.options.failClosed) {
        console.error(message)
        this.drop(baseline)
        throw new Error(message)
      }
      console.error(`[helper-guardrails] godoc guardrail skipped: ${run.reason}`)
      this.drop(baseline)
      return
    }

    const message = formatGodocFailure(run.result)
    console.error(message)

    const signature = violationSignature(run.result)
    if (signature === baseline.lastSignature) {
      return
    }
    baseline.lastSignature = signature

    if (await this.reprompt(baseline, message)) {
      return
    }

    this.drop(baseline)
    console.error(
      `[helper-guardrails] godoc guardrail: giving up on ${sessionID} after ${baseline.attempts} re-prompt(s)`,
    )
  }

  /** Sends the failure report back into the subagent session. */
  private async reprompt(baseline: Baseline, message: string): Promise<boolean> {
    const childSessionID = baseline.childSessionID
    if (!childSessionID || !this.deps.promptChild) {
      return false
    }
    if (baseline.attempts >= MAX_GODOC_ATTEMPTS) {
      return false
    }

    baseline.attempts += 1
    this.track(baseline)

    try {
      await this.deps.promptChild(
        childSessionID,
        `The godoc guardrail rejected your last report. Add a godoc comment above every declaration you added (starting with the declaration name), then report again.\n\n${message}`,
      )
      return true
    } catch (err) {
      console.error("[helper-guardrails] godoc guardrail: could not re-prompt subagent:", err)
      return false
    }
  }

  private track(baseline: Baseline): void {
    if (baseline.childSessionID) {
      this.byChildSession.set(baseline.childSessionID, baseline)
    }
  }

  private drop(baseline: Baseline): void {
    if (baseline.childSessionID) {
      this.byChildSession.delete(baseline.childSessionID)
    }
  }
}

function normalizeAgent(value: unknown): string {
  return typeof value === "string" ? value.trim().toLowerCase() : ""
}

function violationSignature(result: { violations: Array<{ file: string; line: number; name: string; kind: string }> }): string {
  return result.violations.map((v) => `${v.file}:${v.line}:${v.name}:${v.kind}`).join("|")
}

function extractDelegationInput(rawInput: unknown): DelegationInput | undefined {
  let value = rawInput
  if (typeof value === "string") {
    try {
      value = JSON.parse(value)
    } catch {
      return undefined
    }
  }

  if (!value || typeof value !== "object") {
    return undefined
  }

  const record = value as Record<string, unknown>
  const agent = record.agent ?? record.subagent_type ?? record.subagentType
  const sessionID = record.sessionID ?? record.sessionId ?? record.session_id
  const background = record.background

  return {
    agent: typeof agent === "string" ? agent : undefined,
    sessionID: typeof sessionID === "string" ? sessionID : undefined,
    background: background === true,
  }
}

async function git(
  repoDir: string,
  args: string[],
  env?: Record<string, string | undefined>,
): Promise<string> {
  return new Promise<string>((resolve, reject) => {
    execFile("git", args, { cwd: repoDir, timeout: 15_000, env: env ? { ...process.env, ...env } : process.env }, (error, stdout) => {
      if (error) {
        reject(error)
        return
      }
      resolve(String(stdout || ""))
    })
  })
}

/**
 * Returns a tree object that represents the working tree before the delegation.
 *
 * A temporary index lets `git add -A` + `git write-tree` snapshot tracked and
 * untracked files without touching the real index and without requiring an
 * initial commit. That makes the guardrail usable in a repository that has not
 * been committed yet.
 */
async function captureBaseline(repoDir: string): Promise<{ base: string; untracked: string[] }> {
  const scratch = mkdtempSync(join(tmpdir(), "helper-godoc-"))
  const index = join(scratch, "index")
  try {
    await git(repoDir, ["add", "-A"], { GIT_INDEX_FILE: index })
    const tree = (await git(repoDir, ["write-tree"], { GIT_INDEX_FILE: index })).trim()
    if (tree) return { base: tree, untracked: [] }
  } catch {
    // Fall through to EMPTY.
  } finally {
    rmSync(scratch, { recursive: true, force: true })
  }
  return { base: "EMPTY", untracked: [] }
}
