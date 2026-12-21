# Hosted sites

People can share an app or a folder running in their igloo with colleagues at an
address of its own (spec §24):

```
https://<name>.<web zone>/
```

Sites are for the firm's network only. Iglu's edge router serves them inside the Iglu
process. There is no internet-facing listener and no anonymous access: every viewer
signs in to Iglu, and anyone a site is not shared with gets "There is nothing here"
(a 404), the same as for a name that does not exist.

## Set it up

1. Choose a web zone that lives only in the firm's internal DNS, such as
   `apps.firm.internal`. Use a subdomain of the firm's internal domain or one under
   `.internal`. Never `.local`: it is reserved for multicast DNS (RFC 6762), many
   computers never ask the firm's DNS servers for it, and Iglu refuses it. Keep it off
   Iglu's own cookie scope: not a parent of `IGLU_BASE_URL`'s host.
2. Add a wildcard record, `*.apps.firm.internal`, in **internal DNS only**, pointing at
   the reverse proxy in front of Iglu. Never publish the zone in external DNS, and never
   forward it from an internet-facing proxy.
3. Give the reverse proxy a wildcard TLS certificate for `*.apps.firm.internal` from the
   firm's internal CA, and have it forward those hosts to Iglu's main listener (port
   8787) with the original `Host` header and WebSocket upgrades passed through, as for
   [workspaces](workspaces.md).
4. Set **Settings → Hosting & web names → Web zone** (`hosting.web_zone`) to the zone.
   It is a four-eyes setting. Empty, nothing is hosted.
5. Give people hosting through a policy (`hosting.enabled` and the other `hosting.*`
   fields, see [Policies](policies.md)).
6. From a machine outside the firm's network, run
   `scripts/verify-network.sh edge <public address>` and
   `scripts/verify-network.sh edge <name>.apps.firm.internal`. Every line should say
   `ok`: a site must never answer from outside.

### Short names

With **Short names** (`hosting.short_names`) on, people can type `http://myriskapp/`
in the browser. That needs the firm's DNS search domain to include the web zone and a
plain-HTTP listener: start Iglu with `IGLU_SHORT_NAME_ADDR=:80` (bound to the internal
interface). That listener only ever answers with a redirect to
`https://myriskapp.<web zone>/`, so the sign-in cookie and TLS stay on the full name.

## How a viewer gets in

- The edge sends a viewer without a site cookie to `/sites/open` on Iglu. Iglu signs
  them in if needed (Microsoft or GitHub; firm-wide sites need a firm Microsoft account),
  checks that the site is shared with them, and sends them back with a one-time ticket
  that lasts 30 seconds and works only for that person, their sign-in, that site and
  that browser.
- The site's host burns the ticket and sets its own cookie, `__Host-iglu-site`
  (HttpOnly, Secure, SameSite=Lax), for that site only, for at most 8 hours. Iglu keeps
  only hashes of tickets and cookies.
- The cookie is checked again every 5 minutes, and at once after any change to a site.
  It stops working when the viewer signs out of Iglu, their session ends, or the site
  stops being shared with them. Open WebSocket connections are checked each minute and
  closed then.

## Inside the igloo

- **Live port.** The owner picks a port from the servers the agent sees listening, or
  types one. Apps that listen only on `127.0.0.1` work as they are: the agent relays
  its relay port (40000–40999) to them.
- **Live folder.** The agent serves a folder under `/home/dev/work` on a port from
  41000–41999: `index.html` for a folder, the root `index.html` for unknown paths without
  an extension (single-page apps), never a listing, never a dotfile, and no symlink out
  of the folder. Edits show at once.
- **Managed process.** For a live port, the owner can give a command (a list of
  arguments, never a shell line), a folder and environment variables. The agent runs
  it as `iglu-site-<id>` (systemd, as `dev`), restarts it after a crash, and starts it
  again when the igloo resumes. Its logs are in the journal.
- Each served site gets one firewall rule: Iglu's host may reach its relay or static
  port, nothing else. Ports 22, 8080–8089, 8788 and 40000–41999 can never be hosted.

## What the edge does to traffic

- Requests reach the site without Iglu's own cookies or an `X-Iglu-Viewer` header the
  browser sent. With **Pass identity** on, the edge adds
  `X-Iglu-Viewer: upn=<sign-in name>; name=<display name>` (URL-encoded).
- Responses lose `Server` and `X-Powered-By`, and any cookie that names a `Domain` or
  poses as one of Iglu's. Every response gets `frame-ancestors 'none'` (or Iglu's own
  address, with **Allow embedding**), `X-Content-Type-Options: nosniff`, a referrer
  policy and HSTS. Static sites get a strict content security policy that allows only
  the site itself and the sources in `hosting.static_csp_sources` the owner picked.
- WebSocket upgrades from another origin are refused.
- A site that is paused, suspended, ended, asleep, waking or not answering shows Iglu's
  own page saying so. With **Wake on request**, opening a sleeping site starts its igloo.

## Admin actions

People with `hosting.read_all` see every site under **Admin → Hosting**. Those with
`hosting.revoke_any` narrow a site's audience or end date, suspend it or revoke it, each
with a reason the owner is shown. `hosting.names.manage` reserves names for a team.
`hosting.inspect` opens any site as an administrator: it needs a reason, is audited as
`site.inspect`, and tells the owner unless it is marked a security investigation.
