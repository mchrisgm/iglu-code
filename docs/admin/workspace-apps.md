# Workspace apps

Each igloo runs one or more workspace apps (spec §12.15). People choose them in the
new-igloo dialog and can change them later in Edit settings.

| App | What runs | Port in the igloo |
|---|---|---|
| `vscode` | code-server | 8080 |
| `jupyterlab` | JupyterLab with `jupyter-collaboration` | 8082 |
| `rstudio` | RStudio Server (open source) | 8083 |
| `terminal` | ttyd, a terminal in the browser | 8084 |
| `desktop` | Windows igloos only, through Guacamole (P2) | n/a |

Ports 8080 to 8089 are for the agent (8081) and the apps. The igloo's firewall lets only
the Iglu host reach them.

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

## Mock mode

The mock `base` template ships code-server, JupyterLab, RStudio Server and the terminal.
Dev-Standard allows code-server and the terminal. Analyst-Notebook allows JupyterLab,
RStudio and code-server, with JupyterLab first.
