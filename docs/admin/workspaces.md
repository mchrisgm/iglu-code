# Workspaces

Each running igloo's workspace (its code-server) opens at an address of its own:

```
https://<short id>.<IGLU_WORKSPACE_DOMAIN>/
```

The short id is 12 lowercase letters and digits, shown in the address bar. A separate
host keeps code-server's JavaScript, extension webviews and anything the igloo serves
off Iglu's own origin, so none of it can call Iglu's API with the person's session
(spec §20).

## Set it up

1. Choose a domain that is not a parent of Iglu's own host, such as
   `ws.iglu.firm.example` for Iglu at `iglu.firm.example`.
2. Add a wildcard DNS record, `*.ws.iglu.firm.example`, pointing at the reverse proxy in
   front of Iglu.
3. Give the reverse proxy a wildcard TLS certificate for `*.ws.iglu.firm.example`, and
   have it forward those hosts to Iglu's main listener (port 8787) with the original
   `Host` header and WebSocket upgrades passed through.
4. Start Iglu with `IGLU_WORKSPACE_DOMAIN=ws.iglu.firm.example`.

Iglu refuses to start without `IGLU_WORKSPACE_DOMAIN`, except in mock mode and with
`IGLU_ALLOW_INSECURE_DEV=1`.

## How a person gets in

- **Open** on a running igloo's card goes to `/api/igloos/{id}/open` on Iglu. For the
  igloo's owner, Iglu mints a one-time ticket that lasts 30 seconds and works only for
  that person, their sign-in, that igloo and that browser, and sends them to the
  workspace host. It is audited as `igloo.open`.
- The workspace host burns the ticket and sets its own cookie, `__Host-iglu-ws`
  (HttpOnly, Secure, SameSite=Lax), for that igloo only, for at most 8 hours. Iglu keeps
  only hashes of tickets and cookies.
- Every 5 minutes the cookie is checked again: it stops working when the person signs
  out of Iglu, their session ends or they are suspended, or the igloo changes hands.
  Open WebSocket connections and answers still streaming are checked every 30 seconds
  and closed then, so the
  editor disconnects within 30 seconds of signing out, a quarantine or a network cut.
- Workspace requests get a request ID and an access log line like the API's, and each
  address may make 3,000 a minute.
- Anyone else, and any address that is not a running igloo of theirs, gets "Nothing to
  open here" (404). A stopped or saved igloo shows that it is stopped, with a link back
  to the dashboard; one that is starting or stopping refreshes until it settles. The cookie
  shows this for as long as it lasts, but lets nobody in once the igloo runs again: they
  open it from Iglu.
- WebSocket connections are refused unless they come from the workspace's own address.
- Iglu's own cookies and `Authorization` headers never reach the igloo. Workspace pages
  cannot be framed by another site.

## Activity and idle stop

Iglu records when someone last used a workspace, at most once a minute per igloo:
any request other than an app's own health polls, and any WebSocket message larger
than a heartbeat. code-server keeps its WebSocket busy with keep-alives even when
nobody is there, so those do not count.

When an igloo's `igloos.idle_stop_minutes` is set, the owner gets a notice 10 minutes
before the limit ("An idle igloo stops soon"); opening the workspace counts as use.
At the limit Iglu saves and stops it (`igloo.park`, with the reason) and tells the
owner. Resume starts it again where it was. The time counts from the later of the
last use and the igloo's start, so an igloo that was just started is never stopped
straight away.

## What the proxy refuses

- **Port preview** (`/proxy/<port>/` and `/absproxy/<port>/`) unless the owner's
  `hosting.enabled` is on.
- **Reading files through code-server** when `features.file_download` is not `on`:
  VS Code's `/vscode-remote-resource` serves any file by path, so then it may serve only
  code-server's own files (such as built-in extensions' icons), and any response
  marked as a download (`Content-Disposition: attachment`) is refused. code-server's
  own download and upload switches are set from the same settings
  (`disable-file-downloads`, `disable-file-uploads`).

Uploads have no HTTP route of their own in code-server: they go over VS Code's
WebSocket, so code-server's `disable-file-uploads` is what stops them.

## Path workspaces (development only)

`IGLU_ALLOW_PATH_WORKSPACES=1` serves workspaces at `/w/<short id>/` on Iglu's own
address instead, so `make demo` and local development need no wildcard DNS. Iglu accepts
it only with `IGLU_MOCK=1` or `IGLU_ALLOW_INSECURE_DEV=1`.

**Do not use it with real users or data.** A workspace on the main origin runs its
JavaScript next to Iglu's: any page an igloo serves, or any code-server extension, could
read Iglu's pages and call its API as the person who opened it. The ticket and cookie
checks still apply, but the origin no longer separates the two.

In mock mode the workspace is a page naming the igloo instead of code-server.
