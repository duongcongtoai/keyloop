export const SHELL_TOOLS = ["bash", "shell"]

export function isShellTool(tool: string): boolean {
  return SHELL_TOOLS.includes(tool)
}

export function extractCommand(rawInput: unknown): string {
  if (typeof rawInput === "string") return rawInput
  if (rawInput && typeof rawInput === "object") {
    if ("command" in rawInput && typeof (rawInput as any).command === "string") {
      return (rawInput as any).command
    }
    return JSON.stringify(rawInput)
  }
  return ""
}

export function extractWorkdir(rawInput: unknown, fallbackDir?: string): string {
  if (
    rawInput &&
    typeof rawInput === "object" &&
    "workdir" in rawInput &&
    typeof (rawInput as any).workdir === "string" &&
    (rawInput as any).workdir.trim() !== ""
  ) {
    return (rawInput as any).workdir
  }
  return fallbackDir || process.cwd()
}

export function isCommand(commandStr: string, prefix: string): boolean {
  const trimmed = commandStr.trim()
  return (
    trimmed === prefix ||
    trimmed.startsWith(`${prefix} `) ||
    trimmed.includes(` ${prefix} `) ||
    trimmed.includes(`&& ${prefix} `) ||
    trimmed.includes(`; ${prefix} `) ||
    trimmed.includes(`| ${prefix} `) ||
    trimmed.includes(`\n${prefix} `)
  )
}

/** True when the command invokes a test runner this repository uses. */
export function isTestCommand(commandStr: string): boolean {
  return /(^|[;&|]\s*)(go\s+test|make\s+test)(\s|$)/.test(commandStr)
}

/** True when a command is likely to change source or dependencies. */
export function isSourceMutation(commandStr: string): boolean {
  const value = commandStr.trim()
  return (
    /(^|[;&|]\s*)(go\s+mod\s+tidy|go\s+get|go\s+generate|git\s+apply|patch|sed\s+-i|perl\s+-pi)/.test(
      value,
    ) || /(^|[;&|]\s*)make\s+(fmt|tidy)(\s|$)/.test(value)
  )
}
