export interface GuardrailContext {
  sessionID: string
  agentName: string
  toolName: string
  rawInput: unknown
  commandStr: string
  workdir: string
  monitoringAgents: string[]
  interrupt: () => Promise<void>
}

/** Payload of the `execute.after` hook (subset we rely on). */
export interface ExecuteAfterEvent {
  status: "completed" | "error"
  result?: any
  error?: unknown
}
