# Secret scanning

Igloos check commits and pushes for secrets with [gitleaks](https://github.com/gitleaks/gitleaks)
(spec §12.12). The policy field `hygiene.secret_scanning` sets what happens when one is found:

| Mode | On commit and push |
|---|---|
| `off` | nothing is scanned |
| `warn` | the finding is printed, with the secret hidden, and the commit or push goes ahead |
| `block` | the commit or push stops |

It is a requirement: when several policies apply, the strictest mode wins.

## Rules

gitleaks' built-in rules always apply. The firm adds its own in Admin → Settings → Security &
monitoring → **Firm secret-scanning rules** (`hygiene.secret_rules`, four-eyes): each rule has an
id, a description, a regular expression in Go syntax and, optionally, keywords (lower-case words
that must be on the line before the expression is tried, which keeps scans fast). Iglu sends the
rules to every running igloo as a gitleaks config that extends the built-in one.

Each person's own secrets (Profile → My secrets) are flagged too: the agent writes a gitleaks
config that adds one rule per value (`personal-secret-<name>`) to the firm's, in
`/run/iglu/scan`, on tmpfs and readable only by `dev`, and the hooks use it when it is there. In a
Windows igloo it is in `C:\ProgramData\Iglu\run\scan`, encrypted like the [secrets that are files](windows-igloos.md#secrets).
Values shorter than 8 characters are not matched, nor lines shorter than 20 in a file secret,
since they would flag ordinary code.

## How it runs

The template installs gitleaks and a root-owned hook folder set as the system-wide
`core.hooksPath` (in `/etc/gitconfig`), holding the dispatcher as `pre-commit` and `pre-push`.
`pre-commit` scans the staged changes. `pre-push` scans the commits being pushed: for a new
branch, every commit no remote has yet. The same dispatcher then runs the firm's code-quality
checks ([code quality](code-quality.md), which also says [where all this is in Windows](code-quality.md#in-windows-igloos)).

Each finding, warned or blocked, is noted for Iglu with the rule id, file, line, commit and
repository, never the secret. The agent passes the notes to Iglu, which records each one once in
the audit log as `igloo.secret_detected` (`denied` for a blocked commit or push, `success` for a
warned one). These events are what the anomalies feed reads for repeated blocks.

## It is advisory

Inside the igloo this is a safety net, not a control: `git commit --no-verify` and
`git push --no-verify` skip it. Turn on the git host's own protection as the hard control:
[GitHub push protection](https://docs.github.com/en/code-security/secret-scanning/push-protection-for-repositories-and-organizations)
and secret scanning in Azure DevOps (GitHub Advanced Security for Azure DevOps).
