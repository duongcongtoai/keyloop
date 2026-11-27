import { execFile } from "node:child_process"
import { existsSync } from "node:fs"
import { delimiter, join } from "node:path"
import { fileURLToPath } from "node:url"

export const DEFAULT_GODOC_TIMEOUT_MS = 60_000

export interface GodocViolation {
  file: string
  line: number
  column: number
  declaration: "func" | "method" | "type" | "field" | "const" | "var" | "interface_method"
  name: string
  receiver: string | null
  parent: string | null
  exported: boolean
  kind: string
  message: string
  suggestion: string
}

export interface GodocCheckResult {
  version: number
  repo: string
  base: string
  head: string
  status: "passed" | "failed"
  summary: {
    files_scanned: number
    new_declarations: number
    documented: number
    violations: number
  }
  violations: GodocViolation[]
  skipped?: { file: string; reason: string }[]
}

export type GodocRunResult =
  | { kind: "passed"; result: GodocCheckResult }
  | { kind: "failed"; result: GodocCheckResult }
  | { kind: "skipped"; reason: string }

export interface GodocRunnerOptions {
  repo: string
  base: string
  binary?: string
  timeoutMs?: number
  exportedOnly?: boolean
  requireNamePrefix?: boolean
  /** Extra exact paths to exclude (for example files that were already untracked at baseline). */
  exclude?: string[]
  env?: Record<string, string | undefined>
}

function bundledBinaryPath(): string {
  try {
    return fileURLToPath(new URL("../godocchecker/godocchecker", import.meta.url))
  } catch {
    return ""
  }
}

/**
 * Resolve the godocchecker binary in this order:
 * explicit option -> $GODOCCHECKER_PATH -> binary bundled next to the module -> $PATH.
 */
export function resolveGodoccheckerBinary(explicit?: string): string | undefined {
  const direct = [explicit, process.env.GODOCCHECKER_PATH, bundledBinaryPath()].filter(
    (candidate): candidate is string => Boolean(candidate),
  )

  for (const candidate of direct) {
    if (existsSync(candidate)) {
      return candidate
    }
  }

  const pathEnv = process.env.PATH || ""
  for (const dir of pathEnv.split(delimiter)) {
    if (!dir) {
      continue
    }
    const candidate = join(dir, "godocchecker")
    if (existsSync(candidate)) {
      return candidate
    }
  }

  return undefined
}

export function formatGodocFailure(result: GodocCheckResult, limit = 20): string {
  const lines: string[] = []
  lines.push("[Guardrail] senior-engineer returned work with undocumented declarations.")
  lines.push(
    `${result.summary.violations} newly added declaration(s) lack godoc (base ${shortRev(result.base)} -> ${shortRev(
      result.head,
    )}):`,
  )

  for (let i = 0; i < result.violations.length; i++) {
    if (i >= limit) {
      lines.push(`  ... and ${result.violations.length - limit} more`)
      break
    }
    const violation = result.violations[i]
    lines.push(`  - ${violation.file}:${violation.line} ${displayName(violation)} - ${violation.message}`)
  }

  lines.push(
    "Re-delegate to senior-engineer: add a godoc comment above each declaration (starting with the declaration name), then report again.",
  )

  return lines.join("\n")
}

function displayName(violation: GodocViolation): string {
  if (violation.receiver) {
    return `(${violation.receiver}).${violation.name}`
  }
  if (violation.parent) {
    return `${violation.parent}.${violation.name}`
  }
  return violation.name
}

function shortRev(rev: string): string {
  if (!rev) {
    return "?"
  }
  if (rev === "WORKTREE") {
    return "worktree"
  }
  return rev.length > 7 ? rev.slice(0, 7) : rev
}

export function runGodocchecker(options: GodocRunnerOptions): Promise<GodocRunResult> {
  const binary = resolveGodoccheckerBinary(options.binary)
  if (!binary) {
    return Promise.resolve({
      kind: "skipped",
      reason:
        "godocchecker binary not found; build it with `make godoc` at the repository root or set $GODOCCHECKER_PATH",
    })
  }

  const timeoutMs = options.timeoutMs ?? DEFAULT_GODOC_TIMEOUT_MS
  const args = [
    "check",
    "--repo",
    options.repo,
    "--base",
    options.base,
    "--head",
    "WORKTREE",
    "--format",
    "json",
    "--timeout",
    `${Math.max(1000, Math.floor(timeoutMs))}ms`,
  ]

  args.push("--exclude", ".opencode/**")

  if (options.exportedOnly) {
    args.push("--exported-only")
  }
  if (options.requireNamePrefix === false) {
    args.push("--require-name-prefix=false")
  }
  for (const excluded of options.exclude ?? []) {
    if (excluded) {
      args.push("--exclude", excluded)
    }
  }

  return new Promise<GodocRunResult>((resolve) => {
    execFile(
      binary,
      args,
      {
        cwd: options.repo,
        timeout: timeoutMs + 10_000,
        maxBuffer: 16 * 1024 * 1024,
        env: options.env ? { ...process.env, ...options.env } : process.env,
      },
      (error, stdout, stderr) => {
        const raw = String(stdout || "").trim()
        let parsed: GodocCheckResult | undefined
        if (raw) {
          try {
            parsed = JSON.parse(raw) as GodocCheckResult
          } catch {
            parsed = undefined
          }
        }

        if (parsed) {
          if (parsed.status === "failed") {
            resolve({ kind: "failed", result: parsed })
            return
          }
          resolve({ kind: "passed", result: parsed })
          return
        }

        if (error) {
          const err = error as { code?: string; killed?: boolean; signal?: string; message?: string }
          if (err.code === "ENOENT") {
            resolve({ kind: "skipped", reason: `godocchecker binary is not executable: ${binary}` })
            return
          }
          if (err.killed || err.signal) {
            resolve({ kind: "skipped", reason: `godocchecker timed out after ${timeoutMs}ms` })
            return
          }
          const detail = String(stderr || "").trim() || err.message || "unknown error"
          resolve({ kind: "skipped", reason: `godocchecker failed: ${detail}` })
          return
        }

        resolve({ kind: "skipped", reason: "godocchecker produced no output" })
      },
    )
  })
}
