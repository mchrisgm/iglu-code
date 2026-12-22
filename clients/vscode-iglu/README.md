# Iglu for VS Code

Iglu's own extension for code-server in igloos (spec §12.20). It shows the igloo's
state in the status bar, warns ten minutes before an idle stop with **Keep working**,
and adds an **Iglu** view with the igloo, its data sources, sites, jobs and tutorials.

It reads everything from the igloo's agent on `/run/iglu/agent.sock` and never acts
for you: Finish, Settings, Save points, Downloads and the other actions open Iglu in your browser,
where your own session and Iglu's checks apply.

It also makes ruff the default formatter for Python and prettier for JavaScript,
TypeScript, JSON, CSS, Markdown and YAML, reading the firm's configs from
`/etc/iglu/code-quality` (`ruff.configuration` and `prettier.configPath`). The igloo
template installs both extensions from Open VSX.

## Building

    npm ci
    npm test
    npm run package   # writes iglu.vsix
