/** Agents whose shell commands are monitored in this repository. */
export const MONITORING_AGENTS = ["principle-engineer", "senior-engineer", "qa-engineer"]

/** The implementation agent that must not destroy work in progress. */
export const IMPLEMENTATION_AGENT = "senior-engineer"

/** Prefix used in every guardrail error so the hook can rethrow only blocks. */
export const GUARDRAIL_PREFIX = "[Guardrail]"

/** Consecutive identical calls tolerated before the loop guard blocks. */
export const CONSECUTIVE_CALL_LIMIT = 3

/** Consecutive test failures tolerated before the test guard blocks a rerun. */
export const TEST_FAILURE_LIMIT = 3

/** Tools that materialize a subagent run and return its final report. */
export const DELEGATION_TOOLS = ["subagent", "task"]

/** Agents that delegate implementation work. */
export const PRINCIPAL_AGENTS = ["principle-engineer", "principal-engineer"]

/** The implementation agent whose added declarations must be documented. */
export const SENIOR_ENGINEER_AGENT = "senior-engineer"

/** Automatic godoc re-prompts sent to a subagent before the guardrail gives up. */
export const MAX_GODOC_ATTEMPTS = 3
