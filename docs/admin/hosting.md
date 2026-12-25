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

A short name works only on devices that search the web zone, which usually means those the firm
manages. On other devices, a phone for example, people need the full name, so share that.

## Site names

A name is 3 to 40 lowercase letters, digits and hyphens. To govern names further, add
[naming rules](projects.md#naming-rules) that apply to sites and name them in a policy's
`hosting.naming_rule`. A name must then follow one of the person's rules; with none,
any free name will do. A *locked* rule asks for its whole template (`{group}-{name}`
means the slug of one of the person's groups, a hyphen, then anything); a rule that is
*editable within the rule* asks only for the template's fixed start. Sites named before
a rule keep their names.

## How a viewer gets in

- The edge sends a viewer without a site cookie to `/sites/open` on Iglu. Iglu signs
  them in if needed (any sign-in provider; firm-wide sites need the company account),
  checks that the site is shared with them, and sends them back with a one-time ticket
  that lasts 30 seconds and works only for that person, their sign-in, that site and
  that browser.
- The site's host burns the ticket and sets its own cookie, `__Host-iglu-site`
  (HttpOnly, Secure, SameSite=Lax), for that site only, for at most 8 hours. Iglu keeps
  only hashes of tickets and cookies.
- The cookie is checked again every 5 minutes, and at once after any change to a site
  (within 15 seconds when the change was made through another Iglu server).
  It stops working when the viewer signs out of Iglu, their session ends, or the site
  stops being shared with them. Open WebSocket connections and answers still streaming
  (server-sent events, long polls, downloads) are checked each minute and closed then, and also when the site is paused or suspended or its igloo is
  quarantined or has its network cut.

## Inside the igloo

- **Live port.** The owner picks a port from the servers the agent sees listening, or
  types one. Apps that listen only on `127.0.0.1` work as they are: the agent relays
  its relay port (40000–40999) to them.
- **Live folder.** The agent serves a folder inside the work folder on a port from
  41000–41999: the site's index file (`index.html` unless changed) for a folder and, with
  **Single-page app** on, the root one for unknown paths without an extension (published
  snapshots follow the same two options), never a listing, never a dotfile, and no symlink out
  of the folder. Edits show at once.
- **Managed process.** For a live port, the owner can give a command (a list of
  arguments, never a shell line), a folder and environment variables. The agent runs
  it as `iglu-site-<id>` (systemd, as `dev`), restarts it after a crash, and starts it
  again when the igloo resumes. Its logs are in the journal. The host dialog asks for the
  folder and the variables once a start command is given.
- Each served site gets one firewall rule: Iglu's host may reach its relay or static
  port, nothing else. Ports 22, 3389, 8080–8089, 8788 and 40000–41999 can never be hosted.
- In a [Windows igloo](windows-igloos.md#jobs-sites-and-tunnels) the agent starts a managed process as the igloo's user
  and starts it again five seconds after it ends. Its log is a file of at most 10 MB in the agent's own folder.

## What the edge does to traffic

- Requests reach the site without Iglu's own cookies or an `X-Iglu-Viewer` header the
  browser sent. With **Pass identity** on, the edge adds
  `X-Iglu-Viewer: upn=<sign-in name>; name=<display name>` (URL-encoded).
- Responses lose `Server` and `X-Powered-By`, and any cookie that names a `Domain` or
  poses as one of Iglu's. Every response gets `frame-ancestors 'none'` (or Iglu's own
  address, with **Allow embedding**), `X-Content-Type-Options: nosniff`, a referrer
  policy and HSTS. Static sites get a strict content security policy that allows only
  the site itself and the sources in `hosting.static_csp_sources` the owner picked.
- A WebSocket, and any request but `GET` and `HEAD`, is refused unless the site's own
  page makes it. Another site's page can still load an address of this one as whoever is
  looking, so an app must never change anything on a `GET`.
- A site that is paused, suspended, ended, asleep, waking or not answering shows Iglu's
  own page saying so. With **Wake on request**, opening a sleeping site starts its igloo.

## What owners see

An igloo's page has a **Hosting** tab. It lists the servers the agent sees listening in
the igloo, each with **Preview** (the port through the owner's own workspace session, at
`/proxy/<port>/`, before anyone else can see it) and **Name it…**, the sites the igloo
already has, and **Host a folder**. The host dialog only offers the site types, ports,
audiences and end dates the owner's hosting settings allow, and says in one sentence who
will be able to open the site. It also sets **Allow embedding in Iglu pages** and, for static
sites, which of `hosting.static_csp_sources` the pages may load from. An owner can't find or newly name someone across an
information barrier from them, and anyone already named who comes to stand across one
can't open the site.

Each site has its own page: the address with Copy and a QR code for a phone on the firm
network, Change, Publish (snapshots), Pause or Resume, Revoke, the last 24 hours of
requests and errors, who opened it, published versions with rollback, the last 200
requests and, for a managed process, its logs. Sites also show in the editor's Iglu panel.
The last requests are kept in each Iglu server's memory: with more than one server, the
page shows only those served by the server that answered it. The hourly counts and the
list of viewers cover them all.

Publishing runs the data-loss scan of the owner's download rules (`dlp_scan`) over the
files. Matches never block: the site page lists them, masked, and the `site.publish`
audit event records them. The igloo has 15 minutes to hand its folder over.

When the igloo's downloads need approval, the button says **Ask to publish…** and the files
wait for the owner's download approvers. See
[Publishing a site](downloads.md#publishing-a-site).

The edge checks each viewer again every 5 minutes, and at their next request after a
change to groups, policies, grants, settings, project members, barriers, an account's
status or their sign-in.

## What keeps a site in step

Once a minute Iglu checks every site against its igloo and its owner's settings
(D-334):

- A site ends, and its name goes on cooldown, when its end date passes, when it is
  revoked, or when its igloo is deleted. The owner is warned a day before the end.
- A site is suspended while its igloo is quarantined, an emergency stop covers it
  (until its freeze is lifted), or its owner loses hosting, the
  site's type, managed processes or the port, and comes back by itself once that ends:
  paused, if its owner had paused it. A suspension an admin made is only lifted by an admin.
- A site wider than the owner's settings now allow is narrowed (audience, end date, keep
  awake, wake on request), and the owner is told. Somebody in its audience who is
  suspended, or a group that was deleted, lets nobody in and narrows nothing.

Health checks ask each live site's health path every `hosting.health_check_interval`.
Three failures in a row mark it **down** and tell the owner once; a site whose igloo is
stopped shows **asleep**. A site with keep awake stops its igloo's idle stop while it is
shared ([below](#keeping-an-igloo-awake)). Each day Iglu writes one `site.access_summary` audit event per site and viewer.

### Keeping an igloo awake

An owner ticks **Keep awake** on a site. What that does depends on `hosting.keep_awake`, which a
policy sets and the owner can lower for one igloo:

| Value | What it allows |
|---|---|
| `off` | Nothing: the igloo stops when idle, and its sites sleep |
| `while_shared` | The igloo stays up while such a site is shared with someone |
| `always_on` | It stays up for such a site, also a private one |

`always_on` needs a [budget](usage.md#budgets) on the igloo's billing group or a group above it.
Without one it works as `while_shared`. When that budget is used up and stops starts for the
owner, the igloo goes back to its idle stop.

## On the owner's computer

`iglu up` opens a person's sites at `http://<name>.localhost:7700` on their own computer, past
the edge and its sign-in, because only the owner of the igloo can. See
[The iglu command](command-line.md).

## Admin actions

People with `hosting.read_all` see every site under **Admin → Hosting**. Those with
`hosting.revoke_any` narrow a site's audience or end date, suspend it or revoke it, each
with a reason the owner is shown. `hosting.names.manage` reserves names for a team.
`hosting.inspect` opens any site as an administrator: it needs a reason, is audited as
`site.inspect`, and tells the owner unless it is marked a security investigation.

The **Sites** view filters by everything, shown to the firm, expiring within a week,
down, kept awake, and in igloos with confidential or restricted data attached. The **Names** view lists reserved names, and lets
`hosting.names.manage` reserve or release one.

## Training before firm-wide sharing

The policy field `hosting.require_tutorials` lists tutorials a person must pass before their
sites may be shown to the whole firm. Until then their sites are capped at Iglu users, and the
igloo's Hosting tab says which tutorial unlocks firm-wide sharing, with a Start button. A pass
that lapses (`learning.recert_days`) caps the site again until it is retaken.
