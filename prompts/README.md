# Agent prompts

This repository uses the same role/profile split as the global agent config.

- `roles/` — copies of the generic agent roles. Keep them in sync if the global
  role changes.
- `profiles/helper/` — this repository's commands and conventions.

`opencode.json` composes them with `{file:...}`:

```jsonc
"system": "{file:./prompts/roles/senior-engineer.md}\n\n{file:./prompts/profiles/helper/go-backend.md}"
```

When editing a role, change the global copy first, then copy it here. When
editing a repository convention, change only `profiles/helper/`.
