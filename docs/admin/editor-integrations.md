# Iglu inside the editor

Iglu's editor integrations (spec §12.20) run inside the igloo, next to the
editor. They read what they show from the igloo's agent and never act for the
user themselves: anything with side effects opens Iglu in the browser.

## The agent socket

The agent serves a local socket at `/run/iglu/agent.sock`, mode 0660, group
`dev`, so only root and the `dev` user can connect. In a Windows igloo it is the named pipe `\\.\pipe\iglu-agent`, for the
igloo's user and administrators, because Node.js opens no socket files there. Both speak HTTP:

| Route | What it does |
|---|---|
| `GET /v1/igloo` | The igloo: name, state, template version and any newer version, apps, size, when an idle stop is due, deep links, the attached data sources (metadata, variable names, snippets), the sources that can be asked for, listening ports, sites, required tutorials, jobs, and repository pins an allowed version stands in for. `503 not_ready` until Iglu has sent it. |
| `POST /v1/keep-working` | Counts as use of the igloo, as the idle-stop warning's **Keep working** does. Iglu reads it at its next reconcile pass. |
| `POST /v1/data-test` | Tries an attached source as `dev` would (`{"source": "<slug>"}`), the same check as the Data card's **Test from the igloo**. It only reads. |
| `POST /v1/data-credential` | Gives the `iglu-data` helper and the `iglu_data` module the live credential of an attached source, which Iglu's data broker checks and audits (§8.6). |
| `POST /v1/tutorial-event` | Records a step of an in-editor tutorial as done (§29.3). |

`GET /v1/igloo` holds no credential: data sources carry metadata, environment
variable names and snippets only. `POST /v1/data-credential` does hand out live
data credentials, to any process that can connect, which is any process in group
`dev`: that is how code in the igloo signs in to its data. The editors never
call it. No route finishes, hosts, renames, requests or reports anything.

Iglu sends the information on each reconcile pass when the agent's copy
differs (the agent reports a hash of what it holds in `GET /status`), so an
agent that restarts is told again within a pass. The agent adds the listening
ports, the pin fallbacks and "patching" when it answers. A quarantine sends
"under review" at once. Jobs are listed with their next run and last result, and not at
all when the owner may not run any.

## Deep links

Each action with side effects is a link into Iglu, tagged `source=editor`:

| Action | Link |
|---|---|
| Open the igloo's page | `<IGLU_BASE_URL>/igloos/<id>?source=editor` |
| Finish | `…/igloos/<id>?action=finish&source=editor` |
| Settings | `…/igloos/<id>?action=settings&source=editor` |
| Save points | `…/igloos/<id>?action=save-points&source=editor` |
| Downloads, unless file download is off | `…/igloos/<id>?tab=downloads&source=editor` |
| Name this port | `…/igloos/<id>?action=host-port&port=<port>&source=editor` |
| Run now, for a job | `…/igloos/<id>?action=run-job&job=<job>&source=editor` |
| Rename a site | `…/igloos/<id>?action=rename-site&site=<name>&source=editor` |
| Request access to a source | `…/igloos/<id>?action=request-access&data=<slug>&source=editor` |
| A required tutorial | `<IGLU_BASE_URL>/learn/<id>?source=editor` |
| Help | `<IGLU_BASE_URL>/?help=1&source=editor` |
| Report a problem | `…/igloos/<id>?action=report-problem&source=editor` |

Finish, Settings and Save points go through the Dashboard, which opens that dialog on the
igloo's card, or says why it cannot (Finish on a stopped igloo, for example).
The port, site, data and problem links open the dialog on the igloo's own page, filled
in, for the person to send. The address is then cleared so a reload does not
open it again. What the dialog sends carries `Iglu-Source: editor`, and Iglu
adds `source: editor` to the details of every audit event the request writes.
No other value is accepted.

The action runs in the browser under the signed-in user's own session, with
all the normal checks, so a collaboration guest in the same container cannot
finish or publish as the owner through the editor.

## In mock mode

With `IGLU_MOCK=1` (`make demo`) each mock igloo has its own agent socket. The
server logs its path (`mock.editor_socket`), and the igloo's mock workspace page
shows it with what it holds. Start VS Code or code-server with Iglu's extension,
or JupyterLab with the Iglu sidebar, with `IGLU_AGENT_SOCKET=<that path>`, on the
machine the server runs on.

## The VS Code extension

`clients/vscode-iglu` is Iglu's extension for code-server. `npm run package` there
builds `iglu.vsix`. It adds:

- **Status bar**: the igloo's name, state and "idle stop in 25 min". Ten minutes before an
  idle stop it warns once, with **Keep working**, which counts as use. Beside it,
  **Downloads** opens the igloo's Downloads panel in Iglu, unless file download is off.
- **Hosted sites** in the status bar, while the igloo hosts any: it opens the Hosting tab.
- **Iglu view** in the activity bar:
  - **Igloo**: apps, size, template version and any newer version, and Finish…,
    Settings, Save points and Downloads (deep links).
  - **Data**: the attached sources with environment, mode and status; Copy snippet
    (Python, R, SQL), Test connection and Copy environment variable names; and
    Request access for sources that can be asked for.
  - **Hosting**: detected ports with their process and Name this port…, and the
    igloo's sites with Open and Rename.
  - **Jobs**: each job's next run and last result, and Run now, which asks first in Iglu.
  - **Learn**: the "Get started in your igloo" walkthrough and the owner's required
    tutorials, each opening in Iglu.
  - **Help**: Iglu's help panel, keyboard shortcuts and a link to the igloo in Iglu.
- **Commands**: "Iglu: Finish…", "Iglu: Insert data snippet", "Iglu: Keep working",
  "Iglu: Name this port…", "Iglu: Test connection", "Iglu: Help", "Iglu: Settings",
  "Iglu: Save points", "Iglu: Downloads", "Iglu: Open the igloo in Iglu".
- **Formatters**: ruff for Python, prettier for JavaScript, TypeScript, JSON, CSS,
  Markdown and YAML (spec §12.21), as defaults the user can change.

Panels follow the editor theme and are VS Code tree views, so they work from the
keyboard and with screen readers.

## The JupyterLab extension

`clients/jupyterlab-iglu` is a Python package holding a prebuilt JupyterLab 4
extension and a small server extension. `python -m build --wheel` there builds
`jupyterlab_iglu-<version>-py3-none-any.whl`; installing the wheel turns both on.
It adds:

- **Iglu sidebar** (left side, "Iglu"): the igloo's name, apps, size, template
  version, state, idle-stop time and the Finish…, Settings, Save points and Downloads deep links;
  **Data** with Insert snippet (adds a cell below the current one), Copy snippet,
  Test connection and Copy variable names; **Request access**; **Hosting**, **Jobs**,
  **Learn** and **Help** as in VS Code.
- **Idle warning**: ten minutes before an idle stop, a JupyterLab notification with
  **Keep working**, which counts as use.
- **Commands** in the palette: "Iglu: Insert data snippet", "Iglu: Name this port"
  and "Iglu: Keep working".
- **`%iglu` magic**: `%load_ext jupyterlab_iglu`, then `%iglu` prints the igloo and
  `%iglu sources` its data sources. It reads the agent socket from the kernel.

The browser cannot reach the agent socket, so the server extension forwards three
routes, `<base_url>/iglu/igloo`, `<base_url>/iglu/keep-working` and
`<base_url>/iglu/data-test`, to it. They need
the same sign-in as the rest of JupyterLab.

![The Iglu sidebar in JupyterLab with the idle warning](../screenshots/jupyterlab-sidebar-desktop.png)

## The RStudio addin

`clients/igluaddin` is an R package. `R CMD build clients/igluaddin` makes
`igluaddin_<version>.tar.gz`, and `R CMD INSTALL` installs it. It needs `jsonlite`,
`rstudioapi` and the `curl` command, which every template has. Two entries appear in
RStudio's **Addins** menu:

- **Insert data snippet**: inserts the R code for an attached data source at the
  cursor, asking which source when there are several.
- **Finish**: opens the igloo's Finish dialog in Iglu in a new browser tab.

Open-source RStudio has no sidebar API, so the addin shows no panels and no idle
warning. The spec asks only for these two addins in RStudio.

## How igloos get them

`make clients` builds all three, and `scripts/build-template.sh` installs them in every
template it builds (see [templates](templates.md)):

- the VS Code extension into code-server for `dev`;
- the JupyterLab wheel into the template's Python, with `%iglu` loaded in every
  IPython kernel of that Python (`<venv>/etc/ipython/ipython_config.py`);
- the RStudio addin's source package in `/opt/iglu/clients/`. R comes from the runtime
  store, so the agent installs the addin, with `jsonlite` and `rstudioapi` from the
  firm's CRAN profile, into each R version it applies.

New versions arrive with template rebuilds, and in running igloos with the [agent
rollout](upgrading.md#agents): the agent checks their signatures and installs them before it starts
as the new agent. An editor that is open uses the new extension after it is reloaded.

## Which extensions may be installed

A policy sets `features.extensions`: `none`, `allowlist` (the ids in
`features.extension_allowlist`) or `marketplace` (any). The agent writes the result to
VS Code's `extensions.allowed` in code-server's machine settings
(`~/.local/share/code-server/Machine/settings.json`), leaving the rest of that file alone,
and code-server refuses to install anything else from the Extensions view or a `.vsix`.
What the template came with is always allowed (`/opt/iglu/extensions`, written when the
template is built). AI providers add to it or are kept out
([AI assistants](ai-assistants.md#provider-extensions)).

A change reaches a running igloo within a reconcile pass. An extension installed before
stays. The control is advisory, as the policy editor says: the file belongs to the person,
and `code-server --install-extension` in a terminal does not read it. The egress proxy is
what keeps an AI provider out.
