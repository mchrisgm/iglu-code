# Iglu inside the editor

Iglu's editor integrations (spec §12.20) run inside the igloo, next to the
editor. They read what they show from the igloo's agent and never act for the
user themselves: anything with side effects opens Iglu in the browser.

## The agent socket

The agent serves a local socket at `/run/iglu/agent.sock`, mode 0660, group
`dev`, so only root and the `dev` user can connect. It speaks HTTP:

| Route | What it does |
|---|---|
| `GET /v1/igloo` | The igloo: name, template version and any newer version, apps, size, when an idle stop is due, deep links, and the attached data sources, ports, sites, jobs and tutorials. `503 not_ready` until Iglu has sent it. |
| `POST /v1/keep-working` | Counts as use of the igloo, as the idle-stop warning's **Keep working** does. Iglu reads it at its next reconcile pass. |

There are no other routes. The socket never holds credentials: data sources
carry metadata, environment variable names and snippets only.

Iglu sends the information on each reconcile pass when the agent's copy
differs (the agent reports a hash of what it holds in `GET /status`), so an
agent that restarts is told again within a pass. Data sources, ports, sites,
jobs and tutorials are empty lists until those features send them.

## Deep links

Each action with side effects is a link into Iglu, tagged `source=editor`:

| Action | Link |
|---|---|
| Open the igloo's page | `<IGLU_BASE_URL>/igloos/<id>?source=editor` |
| Finish | `…/igloos/<id>?action=finish&source=editor` |
| Settings | `…/igloos/<id>?action=settings&source=editor` |
| Save points | `…/igloos/<id>?action=save-points&source=editor` |

Report a problem (§13.5) joins the list when that feature lands. A deep link
to an action goes through the Dashboard, which opens that dialog on the
igloo's card, or says why it cannot (Finish on a stopped igloo, for example),
and clears the address so a reload does not open it again. What the dialog
sends carries `Iglu-Source: editor`, and Iglu adds `source: editor` to the
details of every audit event the request writes. No other value is accepted.

The action runs in the browser under the signed-in user's own session, with
all the normal checks, so a collaboration guest in the same container cannot
finish or publish as the owner through the editor.
