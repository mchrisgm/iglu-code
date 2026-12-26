# High availability

Iglu runs as two or more servers behind the firm's load balancer (spec §15.3). They hold
nothing of their own: what they share is in Postgres and in a few folders. When one stops,
people stay signed in and igloos keep running, and the others carry on.

```mermaid
flowchart LR
    people["People's browsers"] --> lb["Load balancer"]
    lb --> a["Iglu server 1"] & b["Iglu server 2"]
    a & b --> pg[("Postgres<br/>primary and standby")]
    a & b --> files[("Shared folders")]
    igloos["Igloos"] --> vip["10.77.0.2<br/>shared address"]
    vip --> a
    vip -.->|when server 1 fails| b
```

Two servers are enough for most firms. Put them on different hosts, and not on the Proxmox
nodes that hold the igloos.

## Postgres

One Postgres is a single point of failure, so make it highly available first. Use the firm's
managed Postgres with a synchronous standby, or [Patroni](https://patroni.readthedocs.io) with
three machines: a primary, a standby, and a third member for the vote (etcd alone will do).

- **Replicate synchronously.** Otherwise a failover can lose the last seconds, such as an
  approval or an audit event that Iglu already confirmed. With Patroni:

  ```sh
  patronictl edit-config --set synchronous_mode=true --set synchronous_node_count=1
  ```

  With that, Patroni promotes only a standby that has every transaction. When no standby is left it
  carries on without one. `synchronous_mode_strict=true` stops all writes instead, and with them
  Iglu, until a standby is back.
- **Name every member in `IGLU_DATABASE_URL`** and ask for the one that takes writes, so that
  Iglu follows a failover by itself:

  ```sh
  IGLU_DATABASE_URL=postgres://iglu:<password>@pg1.firm.example:5432,pg2.firm.example:5432/iglu?sslmode=verify-full&target_session_attrs=read-write
  ```

  An address that always leads to the primary, such as HAProxy that asks Patroni's
  `GET /primary` on port 8008, works too.
- **Connect directly, or through a pooler in session mode.** Iglu keeps a lock and listens for
  changes on connections of its own, which PgBouncer's transaction mode breaks.

After a failover, Iglu answers with errors for the seconds the switch takes, then goes on. A
few things start empty, because they are not written to the standby: the log lines in the live
console, rate limits and [credentials kept for one session](platform-backups.md#what-to-back-up),
which people type again.

`/readyz` says what Iglu is connected to in `database_role`: `primary`, `replica` or
`unreachable`. Anything but `primary` fails the `database` check.

## The servers

Install each server as in [Installing](installing.md), with **the same version and the same
environment file**: the same `IGLU_ENC_KEYS`, the same database and the same `iglu-hostd`
certificates. Two servers with different keys cannot read each other's secrets.
If the first server was set up in the browser, copy its `/var/lib/iglu/enc-keys` to the others, or put what is in it
into `IGLU_ENC_KEYS`. Keep their clocks
right with NTP.

### Folders they share

Mount these at the same path on every server, from storage that survives the loss of one, such
as NFS on the firm's filer. Encrypt it like the server's own disk, and [check it on the file
server](storage-encryption.md#the-check).

| Variable or setting | Why |
|---|---|
| `storage.staging_path` | A file asked for through one server is downloaded through any |
| `runtimes.store_dir` | Igloos fetch language versions from the server that answers |
| `IGLU_FORENSIC_EXPORT_PATH` | Bundles are written by the server that answers |
| `AUDIT_ARCHIVE_DIR` | One server at a time archives; the archive should be in one place |
| `desktop.shared_path` | A desktop recorded through one server is played through any. Each server has [its own guacd](windows-igloos.md#2-run-guacd) |
| `configio.backup_path`, `status.static_export_path` | Written by the server that leads, whichever that is |

Every minute the servers compare the first five, by the small file `.iglu-volume` that Iglu keeps in
each. When one server uses another folder, the worker `shared-folders` fails in Admin →
System status and names the folder.

`AUDIT_LOG_FILE` is each server's own copy of the same events. Collect one of them.

### Programs beside each server

Run `guacd` for [Windows desktops](windows-igloos.md#2-run-guacd) and the
[collaboration server](collaboration.md#2-run-the-collaboration-server) on every server that has Iglu, with the same settings and
the same `IGLU_COLLAB_KEY`. Both keep nothing. Someone invited to look at a desktop sees it once they reach the server that the owner's
browser is connected to. The page tries every few seconds, so spreading by turn gets them there.

### The load balancer

Send people to any server; they need not stay on the same one. In front of
[what the reverse proxy does](installing.md#behind-the-firms-reverse-proxy) with one server, add:

- **a health check on `GET /readyz?check=database`**, every 5 seconds, taking a server out after
  three failures. Do not use `/readyz` without the check. It also fails when Proxmox or Microsoft
  is down, which every server notices at once, and the load balancer would then take all of them
  out;
- **even spreading**, by turn or by fewest connections. The limit of 300 requests a minute from one
  address is split evenly between the servers, so with two servers and people pinned to one of
  them, an office behind one address gets half;
- **port 2222** (`SSH_GATEWAY_PORT`), passed through as TCP, if people use
  [local editors](local-editor.md). All servers have the same host key.

In HAProxy:

```haproxy
backend iglu
    balance leastconn
    option httpchk GET /readyz?check=database
    default-server inter 5s fall 3 rise 2 on-marked-down shutdown-sessions
    timeout server 1h
    timeout tunnel 1h
    server iglu1 10.0.5.20:8787 check
    server iglu2 10.0.5.21:8787 check
```

`on-marked-down shutdown-sessions` closes the connections to a server that hangs, so editors and
terminals reconnect through another one at once.

### The address for igloos

Igloos know one address for Iglu, `network.iglu_internal_ip`, where its internal listener and
egress proxy answer. The servers share it through keepalived: one holds it, and another takes it
over within a few seconds when that one fails.

1. Bring igloos made before this version of Iglu to a current agent. An older agent takes calls
   from `10.77.0.2` alone and refuses both servers. [Build a
   new version](templates.md#building-a-template) of each template, and let the owners [move their
   igloos to it](templates.md#move-to-new-template). `iglu_agent_versions` in [metrics](metrics.md) shows which versions still run.
2. Give each server an address of its own on the igloo subnet, such as `10.77.0.4` and
   `10.77.0.5`. If the first server has `10.77.0.2` itself, move it to `10.77.0.4`: `10.77.0.2`
   becomes the shared one, and templates need no change.
3. In Admin → Settings → Network & egress, put both in **Addresses of the Iglu servers**
   (`network.iglu_server_ips`). A server connects to igloos from its own address, so every igloo's
   firewall has to let both in. Restart Iglu and wait for the next reconcile pass, which changes the
   firewalls. Iglu does not start on a host whose address is missing from the list. An igloo's
   agent asks Iglu for the list when an address it does not know calls, and every five minutes.
4. Let a server listen on the address while another holds it:

   ```sh
   echo 'net.ipv4.ip_nonlocal_bind = 1' > /etc/sysctl.d/60-iglu.conf && sysctl --system
   ```

5. Install keepalived and [`deploy/keepalived-servers.conf`](../../deploy/keepalived-servers.conf)
   on each, with your interface and address and a different `priority`.

Connections through the egress proxy that are open when the address moves drop, and tools in igloos
make them again. The [igloo gateway](network.md#more-than-one-node) is a pair of its own.

## Adding the second server

1. Make Postgres and the folders ready, and move the first server to them.
2. Prepare the igloo network as above, on the first server too.
3. Start the second server. Admin → System status lists both within ten seconds and says which one
   **leads**.
4. Add it to the load balancer.
5. **Try it.** Open an igloo and the live console, then stop the server that leads
   (`systemctl stop iglu-server`). Both should reconnect, System status should show the other one
   leading, and `curl` in the igloo's terminal should still reach an allowed site.

## How the servers divide the work

Every server answers people and igloos. Work that must happen once, such as reconciling igloos,
sampling the cluster, reminders, backups and alerts, is done by the one that leads. It holds a lock in
Postgres for as long as its connection lives. When it stops, another leads within 5 seconds; when it
vanishes, within 20. The alert rule `IgluNoLeader` fires when nobody leads for 2 minutes.

A change made through one server reaches the others within a second, through Postgres
notifications: a setting, a policy, a suspended person, a revoked session, a killed tunnel, a new
site. Each server also looks again regularly, in case a notification is lost.

Sign-ins, AI tool calls, downloads and approval decisions are counted for all servers together. The
limits per hosted site, per igloo on the internal listener and per workspace connection count on
each server.

When a server fails:

- editors, terminals, hosted sites and the live console reconnect by themselves, and nothing in the
  igloos is lost;
- an igloo it was creating, starting or saving at that moment shows an error after about 20 minutes,
  and its owner can try again;
- an emergency stop it was carrying out is taken over by another within half a minute;
- an upload in progress has to be started again.

Upgrade the servers one at a time, as in [Upgrading](upgrading.md#several-servers).

If the whole site is lost, see the [disaster recovery runbook](../dr-runbook.md).
