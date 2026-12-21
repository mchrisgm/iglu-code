# Code quality

Iglu runs the firm's lint and format checks on every commit made in an igloo (spec
§12.21). A **code-quality profile** says which checks run and holds the firm's
`ruff.toml` and prettier config. Policies choose a profile (`code_quality.profile`;
empty means the firm default, `firm`) and a mode (`code_quality.mode`: `off`, `warn` or
`enforce`).

## Profiles

Admins with `settings.manage` create and change profiles under **Admin → Code quality**
(or `/api/admin/code-quality-profiles`). Each profile's page shows its checks in the
order they run, its configs, and the exact pre-commit config igloos get, with a
**History** tab like other governed objects. Changes go through change approval (four-eyes) and
are audited as `code_quality_profile.create` and `code_quality_profile.change`. Anyone
with `policies.read` can list them, so policy editors can choose one.

A profile holds:

- **Checks**, chosen from Iglu's catalogue. They run in this order:

  | Check | What it runs |
  |---|---|
  | `ruff-check` | `ruff check` with the firm `ruff.toml` |
  | `ruff-format` | `ruff format --check` with the firm `ruff.toml` |
  | `prettier` | `prettier --check` with the firm config (JavaScript, TypeScript, JSON, YAML, Markdown, CSS) |
  | `nbstripout` | removes notebook outputs, so data shown in a notebook is not committed |
  | `gitleaks` | secrets in the staged changes |
  | `end-of-file-fixer`, `trailing-whitespace` | the end-of-file and trailing-whitespace fixers |
  | `check-yaml`, `check-json`, `check-toml` | syntax |
  | `check-merge-conflict` | merge-conflict markers |
  | `check-added-large-files` | the large-file guard, at the profile's limit (default 5 MB) |

- **`ruff.toml`** and the **prettier config** (a JSON object).

Iglu writes every check as a `repo: local` hook with `language: system`, using the tools
the template preinstalls. pre-commit therefore never downloads hook code, and the checks
work with the network set to `none`. Each profile's API answer shows the exact
`.pre-commit-config.yaml` Iglu writes for it.

The firm default lists every check, with `line-length = 100` and the `E`, `F`, `I`
and `B` rule sets for ruff. Change it like any other profile.
