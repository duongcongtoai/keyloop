# Agent prompts

This repository uses the global role definitions and supplies only its own
profile.

- Roles come from the global config: `~/.config/opencode/prompts/roles/`.
  They are not copied here; a role change applies to every project.
- `profiles/helper/` — this repository's commands and conventions.

`opencode.json` composes a global role with a local profile using `{file:...}`:

```jsonc
"system": "{file:~/.config/opencode/prompts/roles/senior-engineer.md}\n\n{file:./prompts/profiles/helper/go-backend.md}"
```

Path rules:

- a relative path resolves against the config file that declares it;
- `~/` expands to the home directory;
- a missing file, or an unset `{env:...}` variable, substitutes an empty string
  silently, so verify after editing.

Verify composition after a change:

```bash
opencode debug agents | jq -r '.[] | select(.id=="qa-engineer") | "\(.system|length)"'
```

When editing a role, change the global copy. When editing a repository
convention, change only `profiles/helper/`.

Permissions are defined in the agent definition, not repeated as prose
forbidden lists in these files. The QA role and profile describe behavior; the
agent's permission block enforces it.
