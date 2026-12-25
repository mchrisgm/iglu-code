# Workspace apps

Each igloo runs one or more workspace apps (spec §12.15). People choose them in the
new-igloo dialog and can change them later in Edit settings.

| App | What runs | Port in the igloo |
|---|---|---|
| `vscode` | code-server | 8080 |
| `jupyterlab` | JupyterLab with `jupyter-collaboration` | 8082 |
| `rstudio` | RStudio Server (open source) | 8083 |
| `terminal` | ttyd, a terminal in the browser | 8084 |
| `desktop` | [Windows igloos](windows-igloos.md) only: Windows' own remote desktop, shown through Guacamole | 3389 |

Ports 8080 to 8089 are for the agent (8081) and the apps. The igloo's firewall lets only
the Iglu host reach them, and port 3389 of a Windows igloo.

## Which apps an igloo gets

An igloo runs the apps that all of these allow:

1. **The policy**: `workspace.apps` is the set a person may choose from.
   `workspace.default_app` suggests which one opens first.
2. **The template**: each template version declares the apps it ships. The dialog only
   offers apps the chosen template has, and creating an igloo with an app the template
   lacks is refused with `app_not_shipped`. Templates registered before apps were
   recorded ship code-server only. A build's manifest records its apps under `apps`.
3. **The igloo's settings**: the person's own pick. The default app goes first and is the
   one **Open** opens.
4. **`features.terminal`**: when it is off, the terminal app is left out.

An igloo with no apps chosen runs code-server, as igloos did before apps could be chosen
(D-432).

## In the images

`deploy/template/provision.sh` installs the apps and writes the ones it installed to the
manifest's `apps`, which `iglu-admin template register` stores on the template:

| Flavour | Apps |
|---|---|
| `base` | `vscode`, `terminal` |
| `python-data` | `vscode`, `jupyterlab` (with `jupyter-collaboration`), `terminal` |
| `data-plus` | `vscode`, `jupyterlab`, `rstudio`, `terminal` |

ttyd is the release's static binary, pinned by SHA-256, because Debian 12 has no package.
RStudio needs R, which comes from the [runtime store](runtimes.md): an igloo that runs
RStudio gets the policy's default R, or the newest allowed, even when its owner chose
none. With no R published for them, the dialog warns that RStudio will not start.

RStudio Server is Posit's Ubuntu 22.04 package, pinned by SHA-256. Its own root service is
masked, since the agent runs `rserver` as `dev`, and it finds R through the runtime
wrapper `/opt/iglu/runtimes/.wrappers/R` (`rsession-which-r`), so it uses the igloo's R
version.

## Running them

The igloo's agent runs each app as a systemd unit as `dev`, enabled so it starts at boot
(`POST /apps/apply`):

| App | Unit | Configuration the agent writes |
|---|---|---|
| `vscode` | `code-server.service` (from the template) | `/etc/iglu/code-server.yaml` |
| `jupyterlab` | `iglu-jupyterlab.service` | `/etc/iglu/jupyter/jupyter_server_config.json`: all addresses, port 8082, `base_url` `/`, no token (`IdentityProvider.token`), remote access allowed |
| `rstudio` | `iglu-rstudio.service`, `rserver` in single-user mode as `dev` | `/etc/rstudio/rserver.conf`: `www-port=8083`, `www-address=0.0.0.0`, `auth-none=1`, `server-user=dev`; `/etc/rstudio/rsession.conf`: `allow-file-downloads`, `allow-file-uploads` |
| `terminal` | `iglu-terminal.service` | `ttyd --port 8084 --interface eth0 --writable bash -l` |

In a [Windows igloo](windows-igloos.md) the desktop always runs, and the agent itself runs `ttyd` with PowerShell when `features.terminal`
is on. Nothing is chosen there.

Apps that are not chosen are stopped and disabled. Iglu pushes the list when an igloo is
built and at each start. The reconcile loop pushes it whenever Edit settings, the
template or the policy changes it, so adding or removing an app needs no restart. Each
change is audited as `igloo.app.add` or `igloo.app.remove`. Each pass also records every
app's health as systemd reports it. An app that is not running is logged with the event
`igloo.app_down`.

## Downloads and uploads

Each app follows `features.file_download` and `features.file_upload`, which are on only
when the setting is fully `on` (with `approval`, files leave through the Downloads panel
only):

| App | Downloads off | Uploads off |
|---|---|---|
| `vscode` | code-server's own flags, and Iglu's proxy refuses file reads | code-server's own flags |
| `jupyterlab` | Iglu's proxy refuses `/files/`, `/nbconvert/` and any `?download` request; the server has no `/files/` handler; the Download menu items are disabled (`/etc/jupyter/labconfig/page_config.json`) | a pre-save hook (`/etc/iglu/jupyter/iglu_jupyter.py`) refuses what the uploader sends, and the plain contents manager is used so chunked uploads hit it too |
| `rstudio` | `allow-file-downloads=0` in `rsession.conf` (Files pane) | `allow-file-uploads=0` |
| `terminal` | no file transfer | no file transfer |

Opening a file in JupyterLab to work on it still reads its content through the contents
API, as any editor must, and images in Markdown cells do not show while downloads are off.

## Opening apps

Each app has its own address under the workspace domain, so cookies and pages of one app
never reach another:

| App | Address |
|---|---|
| `vscode` | `https://<short>.<workspace domain>/` |
| `jupyterlab` | `https://<short>--jupyter.<workspace domain>/` |
| `rstudio` | `https://<short>--rstudio.<workspace domain>/` |
| `terminal` | `https://<short>--terminal.<workspace domain>/` |

**Open** on the igloo card opens the default app (the first in the list). **Other apps**
lists the rest, and marks those that are not running. Both go through
`GET /api/igloos/{id}/open?app=<app>`, which mints a one-time ticket for that app only. A
ticket or session cookie for one app is refused on another app's address, and an address
for an app the igloo does not run answers 404. Opening is audited as `igloo.open` with the
app, the start of the app session as `igloo.app.session_start` and its end as
`igloo.app.session_end` with how long it lasted and its reason: `expired`, `stopped` (the igloo
stopped; open the app again from Iglu after it resumes), `deleted`, `sign_out`, or
`access_ended` when someone's [support access](sharing.md#support-access) or
[collaboration session](collaboration.md) was over. A check each
minute ends them. Both events carry the client's IP address and browser. This log is always on
(spec §12.13).

## Mock mode

The mock `base` template ships code-server, JupyterLab, RStudio Server and the terminal.
Dev-Standard allows code-server and the terminal. Analyst-Notebook allows JupyterLab,
RStudio and code-server, with JupyterLab first.
