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

## How igloos run the checks

Each igloo's owner gets the profile named by the `code_quality.profile` policy field (empty
means the firm default) and the mode from `code_quality.mode`:

| Mode | On commit |
|---|---|
| `off` | the firm's checks do not run |
| `warn` | the checks run and print what failed; the commit goes ahead |
| `enforce` | a failed check stops the commit and prints how to fix it |

The reconciler sends the profile to the igloo's agent whenever it changes. The agent writes
it under `/etc/iglu/code-quality/` (root-owned, readable by everyone). Git in the igloo uses
a root-owned hook directory (`core.hooksPath`, set system-wide), whose `pre-commit`
dispatcher runs the firm's checks first and then the repository's own
`.pre-commit-config.yaml`, if it has one. A repository hook that names a remote `repo:`
needs that repository mirrored in the firm's registries, or rewritten as a local hook; the
dispatcher says so when the download fails.

A policy that names a profile that no longer exists gets the firm default, and the server
logs `igloos.code_quality_profile_missing`.

These checks guide people; they are not a security boundary. A developer can still commit
with `git commit --no-verify`, and the CI templates run the same checks again.

## What the template installs

Every template flavour ships the tools the checks use, pinned in
`deploy/template/provision.sh` and listed under `tools` in the build manifest: pre-commit,
pre-commit-hooks, ruff, nbstripout, prettier (on Debian's Node.js) and gitleaks. The
dispatcher is installed at `/usr/local/lib/iglu/hooks/pre-commit` and set with
`git config --system core.hooksPath`.

Editors read the same firm files:

- VS Code: the ruff (`charliermarsh.ruff`) and prettier (`esbenp.prettier-vscode`)
  extensions are the default formatters, set by the Iglu extension to use
  `/etc/iglu/code-quality/ruff.toml` and `prettierrc.json`.
- JupyterLab (Python flavours): `jupyterlab-code-formatter` formats cells with ruff (fixes,
  then format) and the firm `ruff.toml`.

### In Windows igloos

Windows igloos run the same dispatcher, with the shell that Git for Windows brings, and the same versions of the
tools (`deploy/packer/windows/setup.ps1`). They come with the template, so build it again for igloos you made
before. Only the places differ:

| What | Where |
|---|---|
| The dispatcher | `C:\Program Files\Iglu\hooks` |
| The tools | `C:\Program Files\Iglu\tools`, last on the PATH |
| The firm's files | `C:\ProgramData\Iglu\public\code-quality`, which the igloo's user can read and not change |

VS Code on the desktop formats with the same files.

## Pull request checks

Local hooks are advisory: `git commit --no-verify` skips them. The hard control is the same
check on pull requests. The Iglu repository ships two templates:

- `ci/github-actions.yml`: copy it to `.github/workflows/code-quality.yml`.
- `ci/azure-pipelines.yml`: add it as a pipeline and set it as a build validation policy.

Both read the firm's files from `.iglu/code-quality/` in the repository
(`pre-commit-config.yaml`, `ruff.toml` and `prettierrc.json`, copied from the profile page;
Iglu's repository starters add them). A starter gets those, the firm's `gitleaks.toml`, and at
the root a `ruff.toml`, `.prettierrc` and `.pre-commit-config.yaml` of the same local hooks,
all from the profile of the person whose igloo makes the first commit; a file the starter
already has is kept. The templates install the tool versions the igloo template
pins, stage the pull request's changes as one commit would, and run the firm's checks the
way the commit hook does in enforce mode, so secrets and large files are judged on the
changes and not on the whole history. Branch protection can then require the check.

## Blocked commits report

Admin → Code quality → **Blocked commits** (`GET /api/admin/code-quality/report`, needs
`igloos.read_all`) counts the commits the firm's checks stopped in enforce mode over the last
12 weeks, per week and per group of the person committing. Iglu only receives counts: the
dispatcher notes a timestamp in the igloo's `/var/spool/iglu-hooks/blocks` (`C:\ProgramData\Iglu\hooks` in Windows), and the agent
reports the count per day. Warn-mode failures are not counted, and `--no-verify` commits
never reach the hook.

In mock mode, Developers enforce the firm default, Analysts get an `analysts` profile in warn
mode, and Alice has a few weeks of blocked commits to show in the report.
