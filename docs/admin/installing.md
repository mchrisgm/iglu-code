# Installing Iglu

Iglu is one program, `iglu-server`, and a Postgres 18 database. It runs on a host of its
own, next to the Proxmox cluster, either in containers or as a systemd service. This page
takes that host from empty to the first sign-in and puts it behind the firm's reverse proxy.
For one person on a home server, read [Iglu at home](home.md) instead.

## Before you start

- **A Linux host with two addresses:** one on the firm's network, and one on the igloo
  subnet (`10.77.0.2` by default), where igloos reach Iglu. [Igloo network](network.md)
  has the subnet, the gateway and the firewall. Without the second address people can
  sign in, but no igloo can start.
- **The Proxmox cluster's firewall turned on**, which it is not by default.
  [Turn it on](network.md#turn-on-the-clusters-firewall-first) has the rules that Iglu needs.
- **Three names in DNS** pointing at the reverse proxy: Iglu's own, such as
  `iglu.firm.example`, a wildcard for [workspaces](workspaces.md), such as
  `*.ws.iglu.firm.example`, and, if people may host sites, a wildcard for the
  [web zone](hosting.md) in internal DNS only.
- **TLS certificates** for those names. Iglu speaks plain HTTP to the reverse proxy.
- **A company sign-in**: an app registration in [Microsoft Entra](sign-in-microsoft.md), or an
  application at [another OpenID Connect provider](sign-in-oidc.md). Next to it, if people use
  GitHub, a [GitHub App](sign-in-github.md).
- **An encryption key**, made with `openssl rand -base64 32` and kept in the firm's vault.
  Read [Key custody](platform-backups.md#key-custody) first: without it the stored secrets
  cannot be read again.

There is no published image or package yet, so build from a copy of the repository:
`make build` needs Go and Node 22 and puts the programs in `bin/`; the container image
needs only Docker.

## The environment file

Both ways read `/etc/iglu/iglu.env`. Create it with mode `0600`, owned by root. This is a
working start; the [README](../../README.md#environment) lists every variable.

```sh
IGLU_BASE_URL=https://iglu.firm.example
IGLU_WORKSPACE_DOMAIN=ws.iglu.firm.example
IGLU_ENC_KEYS=k1:<the key you made>

# Sign-in, and who is an admin at first. Without Entra, see
# docs/admin/sign-in-oidc.md#a-new-installation-without-entra
ENTRA_TENANT_ID=<directory ID>
ENTRA_CLIENT_ID=<application ID>
IGLU_ENTRA_CLIENT_SECRET=<client secret>
IGLU_BOOTSTRAP_ADMIN_UPNS=you@firm.example

# The reverse proxy, as Iglu sees it
TRUSTED_PROXY_CIDRS=10.0.5.10/32

# What Iglu keeps on disk. Put /var/lib/iglu on an encrypted volume, and have it
# checked: docs/admin/storage-encryption.md
AUDIT_ARCHIVE_DIR=/var/lib/iglu/audit
IGLU_DOWNLOAD_STAGING_PATH=/var/lib/iglu/downloads
IGLU_FORENSIC_EXPORT_PATH=/var/lib/iglu/forensics
RUNTIME_STORE_DIR=/var/lib/iglu/runtimes
```

`TRUSTED_PROXY_CIDRS`, `ENTRA_TENANT_ID`, `IGLU_DOWNLOAD_STAGING_PATH` and the others under [First values of
settings](../../README.md#first-values-of-settings) count at the first start only. After
that, change them in Admin → Settings.

**Or answer the questions in a browser.** With no environment file and an unused database, Iglu shows a
setup assistant at `http://<host>:8787` to computers in a private network. Choose **My team or company**: it
asks for Iglu's address, the workspace domain, the sign-in and its first admin, and Proxmox, and tries them before it saves
them. What it asks for is then not needed in the file, and a variable that is set there goes first. The encryption key is made in
`/var/lib/iglu/enc-keys`; put a copy in the vault. Whoever opens the page first can set Iglu up, so set
`IGLU_SETUP_CODE` in the file, which the assistant then asks for.

Some variables name files, such as the [iglu-hostd](iglu-hostd.md#connecting-iglu)
certificates. Put those files under `/var/lib/iglu` too, readable by the user Iglu runs as:
the container sees no other folder of the host.

## With Docker Compose

`deploy/docker-compose.yml` runs Iglu and its own Postgres under the profile `iglu`.

1. Make the folders. Iglu runs as user 65532 in its container.

   ```sh
   install -d -o 65532 -g 65532 -m 0700 /var/lib/iglu /var/lib/iglu/{audit,downloads,forensics,runtimes}
   ```

2. Choose the database password, in a second file that only Compose reads. Keep it to
   letters and digits, because it goes into a URL:

   ```sh
   umask 077; echo "IGLU_DB_PASSWORD=$(openssl rand -hex 24)" > /etc/iglu/compose.env
   ```

3. Build and start:

   ```sh
   docker compose -f deploy/docker-compose.yml --env-file /etc/iglu/compose.env --profile iglu up -d --build iglu
   ```

   Name the service `iglu` as above: without it, Compose also starts the development
   database.

4. Check it: `curl localhost:8787/readyz` names each check, and
   `docker compose … logs iglu` says which sign-in providers are on.

The container uses the host's network, because Iglu needs the address on the igloo
subnet. Its file system is read-only apart from `/var/lib/iglu`. The database listens on
`127.0.0.1:5433` and keeps its files in `/var/lib/iglu-db` (`IGLU_DB_DIR` changes that).

The profile `windows` adds `guacd`, for the desktops of [Windows igloos](windows-igloos.md#2-run-guacd). The profile `collab`
adds the server that joins editors for [live collaboration](collaboration.md#2-run-the-collaboration-server).

Run `iglu-admin` in the same image:

```sh
docker compose -f deploy/docker-compose.yml --env-file /etc/iglu/compose.env --profile iglu \
  run --rm --entrypoint /usr/local/bin/iglu-admin iglu verify-audit
```

[Imported language versions](runtimes.md) are scanned with Trivy, which the image does not
hold. Install Trivy on the host and add this to a Compose override file:

```yaml
services:
  iglu:
    environment:
      TRIVY_CACHE_DIR: /var/lib/iglu/trivy
    volumes:
      - /usr/local/bin/trivy:/usr/local/bin/trivy:ro
```

## With systemd

1. Install Postgres 18 on this host or another, and make a database and a role that owns
   it. Add its address to `/etc/iglu/iglu.env`:

   ```sh
   IGLU_DATABASE_URL=postgres://iglu:<password>@db.firm.example:5432/iglu?sslmode=verify-full
   ```

2. Install the programs, the user, the unit and the folders:

   ```sh
   install -m 0755 bin/iglu-server bin/iglu-admin /usr/local/bin/
   useradd --system --home-dir /var/lib/iglu --shell /usr/sbin/nologin iglu
   install -m 0644 deploy/iglu-server.service /etc/systemd/system/
   install -d -o iglu -g iglu -m 0700 /var/lib/iglu /var/lib/iglu/{audit,downloads,forensics,runtimes}
   systemctl daemon-reload
   systemctl enable --now iglu-server
   ```

3. Check it: `curl localhost:8787/readyz` names each check, and
   `journalctl -u iglu-server` says which sign-in providers are on.

The unit runs Iglu as `iglu` with a read-only system. It can write to `/var/lib/iglu` and
`/var/log/iglu` only, so keep every path in the environment file under those two.
`iglu-admin` reads the same variables, so run it with the environment file loaded:

```sh
set -a; . /etc/iglu/iglu.env; set +a; iglu-admin verify-audit
```

## Behind the firm's reverse proxy

Iglu expects the firm's TLS reverse proxy in front of it. Everything a browser opens, the
app, workspaces and hosted sites, goes to one port, 8787, and Iglu tells them apart by the
`Host` header. The proxy has to:

- **serve HTTPS** for all three names, with a wildcard certificate for the workspace domain
  and one for the web zone;
- **keep the `Host` header** as the browser sent it;
- **pass WebSocket upgrades**, which editors, terminals and the live console use, and leave
  a quiet connection open for at least an hour;
- **not limit request bodies.** Iglu sets its own limits, and people upload files into
  their igloos;
- **set `X-Forwarded-For`** to the address of the client.

In nginx that is:

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 443 ssl;
    server_name iglu.firm.example *.ws.iglu.firm.example *.apps.firm.internal;
    ssl_certificate     /etc/nginx/iglu.crt;
    ssl_certificate_key /etc/nginx/iglu.key;

    location / {
        proxy_pass http://10.0.5.20:8787;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_read_timeout 1h;
        proxy_send_timeout 1h;
        client_max_body_size 0;
    }
}
```

Then tell Iglu which addresses the proxy calls from, in `system.trusted_proxy_cidrs`
(`TRUSTED_PROXY_CIDRS` at the first start). **Until you do, everyone appears to come from
the proxy's address:** people share one rate limit, and the audit log records the proxy
instead of the person. Name the proxy alone, not a whole network, because Iglu believes
whatever `X-Forwarded-For` those addresses send.

Between the proxy and Iglu the traffic is not encrypted. Put the proxy on the same host, or
on a network only the two share, and let nothing but the proxy reach port 8787. Never
forward the web zone from a proxy that faces the internet.

To check it, open Iglu through the proxy and look at your own sign-in in Admin → Audit log:
its address should be your computer's. Then open an igloo's terminal and leave it for ten
minutes: it should still answer.

## The first sign-in

Sign in with the account in `IGLU_BOOTSTRAP_ADMIN_UPNS`. Every admin page shows how much of
the setup is done, and Admin → **Setup** walks through the rest: connecting
[Proxmox](proxmox.md), the starter configuration, a second admin, the first template and the
security defaults. Once two people hold the admin role, take `IGLU_BOOTSTRAP_ADMIN_UPNS` out
of the environment file and restart Iglu.

Before anyone does real work, set up [platform backups](platform-backups.md) and try a
restore.

## Prometheus and Grafana

If the firm has neither, the profile `monitoring` runs both on this host, with Iglu's
dashboard and alert rules loaded. Iglu must let this host read its metrics:

```sh
echo 'METRICS_ALLOW_CIDRS=127.0.0.1/32' >> /etc/iglu/iglu.env   # then restart Iglu
docker compose -f deploy/docker-compose.yml --profile monitoring up -d prometheus grafana
```

They listen on `127.0.0.1:9090` and `127.0.0.1:3000` only. Grafana's first sign-in is
`admin` with the password `admin`, which it asks you to change. If the reverse proxy runs on
this host too, block `/metrics` there, because its requests also come from `127.0.0.1`
unless it is a trusted proxy. Alerts show in Prometheus; to have them sent anywhere, add
the firm's Alertmanager to `deploy/prometheus/prometheus.yml`. More in
[Metrics](metrics.md).

## Upgrading

[Upgrading Iglu](upgrading.md) moves a server to a new release, and back when it does not work.
