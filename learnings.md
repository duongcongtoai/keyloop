## Standardize code structure/convention first is a must
Coding agent (senior-engineer) tried to invent new coding styles:
- where to place file
- error handling 
- how to setup mock

=> document them in docs/pattern.md and update agent definition to use them

## Language used by agent is not unified 

- Invent new terminology
- Human has to re-ask the agent for clarification
- Language, documentation written by agent is too compact and not human friendly

## Too smart coding agent can sometimes be annoying and redundant
Example: 
- during the verification of "harness", agent be extra smart and write python/curl
to again verify things which already done in "harness.go" file.
- there is a problem that test scenario create mock data that conflict with each other => automatically detects
and inject custom context, concept, hack (i.e defer transaction rollback)
=> a unified coding pattern (every test must cleans up themselves)

## Each LLM model requires different setup of prompt/guardrail

The prompt used in this project was supposed to be used by Gemini variation models, and it did not work so well with
the models i was experimenting with (Qwen 3.8 flash mostly), as described:
- Some prompts can be pruned if the model is smart enough
- Principle engineer double-checked the work of senior-engineer, instead of delegating that to qa-engineer, because through out the session
both engineer failed to detect real problems (failing harness test) => it takes the matter into its own hand and dis obey the prompt througout
the rest of the session
=> Add some guardrail onto prinicple-engineer itself, disallowing it to run `make test` etc
