# Iglu

A governed, self-hosted cloud workspace platform on Proxmox. Employees sign in with
Microsoft or GitHub, pick a repository, and get an isolated container ("igloo") with
an editor in the browser. IT controls who may do what through groups and policies, and
every action is audited.

It also runs [at home](docs/admin/home.md), for one person: no accounts, everything switched on,
and a setup assistant in the browser.

Iglu is being built tier by tier from its specification. [STATUS.md](STATUS.md) shows
what exists today and what comes next.

## Architecture

Iglu is one Go program with a Postgres database. It serves the web app, creates igloos on a
Proxmox cluster, stands between every igloo and the outside, and records what happens.

```mermaid
flowchart LR
    browser["Browser"] -->|HTTPS| proxy["The firm's reverse proxy"]
    proxy -->|":8787: app, workspaces, hosted sites"| iglu["iglu-server"]
    iglu --- db[("Postgres")]

    subgraph cluster["Proxmox cluster"]
        hostd["iglu-hostd on each node"]
        subgraph net["Igloo network: everything not allowed is dropped"]
            igloo["Igloo (LXC): editor and iglu-agent"]
        end
        gateway["Igloo gateway"]
    end

    iglu -->|API token| pve["Proxmox API"] --> igloo
    iglu -->|mutual TLS :8790| hostd -->|mounts drives| igloo
    iglu -->|workspace and agent| igloo
    igloo -->|":8788: enrolment, credentials"| iglu
    igloo -->|":3128: egress proxy, allowed hosts only"| iglu
    igloo --> gateway -->|attached sources only| data[("Databases")]

    iglu --> idp["Entra ID and Graph, GitHub"]
    iglu --> vault["Azure Key Vault, HashiCorp Vault or OpenBao"]
    iglu -->|for igloos| outside["GitHub, Azure DevOps, package mirrors, HTTPS data sources"]
```

An igloo never holds a password that outlives it: Iglu hands out short-lived credentials for
git and data, and the [threat model](docs/threat-model.md) says what each boundary protects.

## Setup

For yourself on a home server, read [Iglu at home](docs/admin/home.md): run one script on your Proxmox
server, open the link that it prints and answer a few questions. For a company, in this order. Each guide names what it needs from the one before.

1. **Install Iglu** on a host with Postgres, in containers or under systemd, behind the firm's
   TLS reverse proxy: [Installing](docs/admin/installing.md). It covers DNS and
   certificates for Iglu's own address, the workspace domain and the hosting web zone; more on
   those is in [Workspaces](docs/admin/workspaces.md) and
   [Hosted sites](docs/admin/hosting.md), short names included.
2. **Sign-in.** Register Iglu in Microsoft Entra: redirect URIs, API permissions, the Azure
   DevOps scope, groups, one tenant, assignment required and conditional access
   ([Sign in with Microsoft](docs/admin/sign-in-microsoft.md)). People can also sign in with
   another OpenID Connect provider ([guide](docs/admin/sign-in-oidc.md)). Make the firm's GitHub App
   ([Sign in with GitHub](docs/admin/sign-in-github.md)). Its webhooks are optional and make
   pull request environments quicker ([Webhooks](docs/admin/pr-environments.md#webhooks)).
3. **Proxmox.** The pool, the token's role (`scripts/create-proxmox-role.sh`), storage and
   backup storage: [Proxmox](docs/admin/proxmox.md).
4. **The igloo network.** The bridge, the gateway and its nftables rules, the resolver and the
   cluster firewall, with a script that proves an igloo cannot get out:
   [Igloo network](docs/admin/network.md).
5. **`iglu-hostd`** and its certificates on every node, which network drives need:
   [iglu-hostd](docs/admin/iglu-hostd.md).
6. **A secrets store**, for the secrets igloos get: Azure Key Vault, HashiCorp Vault or
   OpenBao. See [Secrets](docs/admin/secrets.md).
7. **Package mirrors:** [Package registries](docs/admin/packages.md), and
   [language versions](docs/admin/runtimes.md) for igloos.
8. **Data sources**, with notes on drivers per type, and what a network drive needs on the
   nodes and the file server: [Data sources](docs/admin/data-sources.md).
9. **Groups, policies and roles.** The [admin guide](docs/admin-guide.md) has worked examples.
10. **The `iglu` command**, for people who want an igloo's ports or their sites on their own
    computer: [The iglu command](docs/admin/command-line.md).
11. **The SSH gateway**, for people who want their own VS Code or terminal in their igloos:
    [Local editors over SSH](docs/admin/local-editor.md).
12. **Settings sync and dotfiles**, for people who want their own editor and shell setup in each
    igloo: [Settings sync and dotfiles](docs/admin/settings-sync.md). A dotfiles script runs with
    the person's own rights in the igloo and no more.
13. **AI assistants that work in Iglu as their person**: they make igloos, write and run code in
    them, and publish and share. People point an assistant at `<your Iglu address>/mcp` and sign in.
    It is off until you allow it for a group, because what an assistant reads goes to the AI service
    it uses: [Iglu for AI assistants](docs/admin/mcp.md).

## Operations

| Topic | Guide |
|---|---|
| Building templates, scanning them and the monthly rebuild | [Template versions](docs/admin/templates.md) |
| Igloos that are virtual machines: allowing them, saving running programs, what differs | [Virtual machine igloos](docs/admin/vm-igloos.md) |
| Working in one igloo together | [Live collaboration](docs/admin/collaboration.md) |
| Igloos with Windows: licences, the desktop gateway, building the template, recording | [Windows igloos](docs/admin/windows-igloos.md), [Licensing decisions for IT](#licensing-decisions-for-it) |
| Igloos with a graphics card: preparing the nodes, sharing or splitting cards, policies, driver updates | [Graphics cards](docs/admin/gpu.md) |
| Letting people share the igloos they set up as templates | [Team templates](docs/admin/team-templates.md) |
| Making tickets of requests and problem reports, and deciding on them there | [Ticketing](docs/admin/ticketing.md) |
| Every environment variable | [Environment](#environment), below |
| Running behind the firm's reverse proxy | [Installing](docs/admin/installing.md#behind-the-firms-reverse-proxy) |
| Backing up and restoring Iglu: database, `IGLU_ENC_KEYS`, the backup encryption key | [Platform backups](docs/admin/platform-backups.md) |
| Backing up and restoring igloos | [Igloo backups](docs/admin/backups.md) |
| Moving igloos saved for long to cheaper storage | [The archive](docs/admin/archive.md) |
| Upgrading Iglu, and going back | [Upgrading](docs/admin/upgrading.md) |
| When someone leaves | [Offboarding](docs/admin/offboarding.md) |
| Incidents: freeze, emergency stop, quarantine, forensic export | [Operations](docs/admin/operations.md), [Break-glass account](docs/admin/break-glass.md) |
| Encrypting disks and backups, and the Encryption status card | [Encryption at rest](docs/admin/storage-encryption.md) |
| Every key: where it is, who holds it, how to replace it | [Key register](#key-register), below |
| Rotating the keys of Iglu's own encryption | [Encryption keys](docs/admin/encryption-keys.md) |
| Running two or more Iglu servers, with Postgres, the load balancer and the address for igloos | [High availability](docs/admin/high-availability.md) |
| When the whole site is lost | [Disaster recovery runbook](docs/dr-runbook.md) |
| Setting up a cluster: network, shared storage, gateway pair, node labels | [Cluster](docs/admin/cluster.md), [More than one node](docs/admin/network.md#more-than-one-node) |
| Draining and patching nodes, and a node that fails | [Cluster](docs/admin/cluster.md) |
| Monitoring and alerts | [Alerts](docs/admin/alerts.md), [Metrics](docs/admin/metrics.md), [Live console](docs/admin/live-console.md), [Status page](docs/admin/status-page.md) |
| Personal data, retention, and requests from people about theirs | [Privacy pack](docs/privacy.md), [Privacy and records](docs/admin/privacy.md) |
| The audit log and its event names | [Audit log](docs/admin/audit.md), [audit events](docs/audit-events.md) |

Every admin page is listed in the [admin guide](docs/admin-guide.md). People who use igloos
have the [user guide](docs/user-guide.md), which is also what the help panel shows.

## Development

You need Go (the version in `go.mod`; older Go toolchains fetch it automatically),
[golangci-lint](https://golangci-lint.run/docs/welcome/install/) 2.16.0, and Docker
with Compose for the development Postgres. The web app in `web/` needs Node 22; `make`
installs its packages. The browser tests need Playwright's Chromium once:
`cd web && npx playwright install chromium`.

```sh
make lint test audit   # what CI runs; `test` starts Postgres for you
make test-idp          # sign-in, SCIM and secrets against a real authentik and OpenBao in containers
make test-proxmox      # igloos on a real Proxmox VE, which it installs in a virtual machine; needs Linux with /dev/kvm, QEMU and root
make build             # static binaries in ./bin
make generate          # after editing api/openapi.yaml, the registry, migrations/ or queries/
make demo              # Iglu in mock mode with demo data on http://localhost:8787/; needs nothing but Docker
make demo-fresh        # the same as a new installation, with the setup wizard half done
make demo-oidc         # the same for a firm without Microsoft, which signs in with its own provider
make demo-home         # Iglu for one person at home; the passcode is 246810
make demo-first-start  # the setup assistant of a new installation, on an empty database each time
make db-down           # stop Postgres and discard its data
```

To work on the web app, run `make demo` in one terminal and `npm --prefix web run dev`
in another, then open the address the second prints; it passes API calls to the first.
`/design-system` shows the colour, type, spacing and motion tokens in
`web/src/styles/tokens.css` and the components in `web/src/components`. Every screen
is built from these only.

To run the server against the development database:

```sh
make db-up build
export IGLU_ENC_KEYS="k1:$(openssl rand -base64 32)"   # keep this value: see Environment
export IGLU_BASE_URL=http://localhost:8787 IGLU_ALLOW_INSECURE_DEV=1 IGLU_ALLOW_PATH_WORKSPACES=1   # local development only
IGLU_DATABASE_URL='postgres://iglu:iglu@127.0.0.1:5432/iglu?sslmode=disable' ./bin/iglu-server
```

It applies its migrations on startup and listens on port 8787. Open
<http://localhost:8787/> for the web app, which is built into the binary. A plain
`go build` needs `make web-build` once first, because the build output is not committed. The tables are
described in [docs/data-model.md](docs/data-model.md).

```sh
curl localhost:8787/healthz   # {"status":"ok"}: the process is up
curl localhost:8787/readyz    # 200 or 503, with each dependency check by name
```

`/readyz` checks the database, that migrations are current, Proxmox (at most every
30 s), the signing keys of Microsoft and of the OpenID Connect provider when people sign in
with them (at most every 5 minutes), and that every background worker beat in the last 2
minutes. It names failing checks
but never says why; admins with `system.read` see the causes, the versions in use and
each worker's last good run under Admin → System status.

In mock mode (`make demo`) both sign-in providers are simulated: open
<http://localhost:8787/>, choose a provider, then pick one of the demo people.
The first start seeds the demo organisation: All Staff, Technology, Developers
(Alice, Kim), Research, Analysts (Bob, Kim, Maya, Sam), Trading (Pete) and
Contractors (Hugo, through GitHub), with their policies, a secrets catalogue and
Alice's own `OPENAI_API_KEY` under Profile → My secrets. It also adds igloos for Alice,
Bob and Kim, Alice's hosted sites and projects, package mirrors and egress sets, the
`team_lead` role (Maya's) and `data_steward`, a data-handling tutorial that opens trades
PROD, Bob's progress through it all, a status page with an incident and planned
maintenance, a simulated ServiceNow and Jira whose [tickets](docs/admin/ticketing.md#trying-it) you can
decide at `/mock/tickets`, an identity provider that [sends its people by SCIM](docs/admin/scim.md#trying-it) from
`/mock/scim`, and a bundle in [deploy/demo](deploy/demo/README.md) to try the import
wizard with. The running igloos send a few made-up requests through the egress proxy, so
the live console and their Network tabs have something to show. All of this is written
once: after that it is yours to change, and what you delete stays deleted. To start
again, run `make db-down`.

`make demo-fresh` is the same without the demo data, on its own database, with the setup
wizard half done. `make demo-oidc` is a firm that has nothing from Microsoft: people sign in
with "Firm ID", a simulated OpenID Connect provider, or with GitHub. `make demo-home` is [Iglu at home](docs/admin/home.md) with
some igloos, and `make demo-first-start` opens the setup assistant with a simulated Proxmox. Stop one demo before
you start another, as they all use port 8787.

Every route is defined first in [api/openapi.yaml](api/openapi.yaml). After editing
it, run `make generate`; a test fails if the code and that file disagree.

### Environment

| Variable | Default | Description |
|---|---|---|
| `IGLU_DATABASE_URL` | none (required) | Postgres connection URL. With this alone and an unused database, Iglu shows its [first start](docs/admin/home.md#the-first-start) in the browser, and keeps what it collects there. Bootstrap only: it cannot be changed from the dashboard. Each server opens up to 20 connections, so keep Postgres' `max_connections` above 20 for each server; `pool_max_conns` in the URL raises it. |
| `IGLU_ENC_KEYS` | none (required, except in mock mode and after a first start in the browser, which makes them) | Keys that encrypt stored secrets such as sign-in tokens: comma-separated `id:key` entries, newest first, each key 32 random bytes in base64 (`openssl rand -base64 32`). To rotate, follow [Encryption keys](docs/admin/encryption-keys.md). Back these up apart from the database: without them the stored secrets cannot be read. |
| `IGLU_DATA_DIR` | `/var/lib/iglu` | The folder where the first start in the browser puts the encryption keys, in `enc-keys`. Not used when `IGLU_ENC_KEYS` is set. |
| `IGLU_SETUP_CODE` | none | A code that the first start in the browser asks for, so that nobody else in the network can set this Iglu up. Of no use afterwards. See [Iglu at home](docs/admin/home.md#the-first-start). |
| `IGLU_BASE_URL` | none (required, except in mock mode, at home and after a first start in the browser) | The address people open Iglu at, such as `https://iglu.firm.example`: scheme and host only. It must be HTTPS. Sign-in providers send people back to addresses under it. |
| `IGLU_ENTRA_CLIENT_SECRET` | none | The client secret of Iglu's Microsoft Entra app registration. See [Sign in with Microsoft](docs/admin/sign-in-microsoft.md). |
| `IGLU_ENTRA_PUSH_CLIENT_SECRET` | none | The client secret of the push app, the second Microsoft Entra app registration that lets igloos push to Azure DevOps (`identity.entra_push_client_id`). Unset, igloos clone and fetch from Azure DevOps but cannot push. See [Sign in with Microsoft](docs/admin/sign-in-microsoft.md). |
| `IGLU_OIDC_CLIENT_SECRET` | none | The client secret of Iglu's application at the firm's own OpenID Connect provider, such as Okta or authentik. See [Sign in with OpenID Connect](docs/admin/sign-in-oidc.md). |
| `IGLU_GITHUB_CLIENT_SECRET` | none | The client secret of the firm's GitHub App. See [Sign in with GitHub](docs/admin/sign-in-github.md). Your GitHub organisation should require two-factor authentication and SAML single sign-on. |
| `IGLU_GITHUB_APP_KEY_FILE` | none | The path of a private key (`.pem`) of the firm's GitHub App, which Iglu protects the branches of new repositories with. The secret named in `source.github_app_key_ref` goes first. See [Protect branches of new repositories](docs/admin/sign-in-github.md#protect-branches-of-new-repositories). |
| `IGLU_HOSTD_NODES` | none | Each Proxmox node's `iglu-hostd`: `node=management IP` pairs separated by commas, such as `pve1=10.0.10.11,pve2=10.0.10.12`. Needed for network drives and for ending open data connections. See [iglu-hostd](docs/admin/iglu-hostd.md#connecting-iglu). |
| `IGLU_HOSTD_CA`, `IGLU_HOSTD_CERT`, `IGLU_HOSTD_KEY` | none | Paths to `ca.crt`, `iglu.crt` and `iglu.key` from `scripts/install-hostd.sh`; required with `IGLU_HOSTD_NODES`. |
| `IGLU_DATA_AWS_ACCESS_KEY_ID`, `IGLU_DATA_AWS_SECRET_ACCESS_KEY` | none | Iglu's own AWS (or S3-compatible) key, used to assume the role of an `s3` data source that names `role_arn` and no service account. See [Data sources](docs/admin/data-sources.md#credentials-for-igloos). |
| `IGLU_PVE_TOKEN_SECRET` | none | The secret of the Proxmox API token named in `cluster.pve_token_id`. Needed once `cluster.pve_url` is set. See [Proxmox](docs/admin/proxmox.md). |
| `IGLU_PVE_CA` | none | The certificate, in PEM, that Iglu checks the Proxmox server against. The first start in the browser and Home settings save one for a server whose certificate the computer does not trust. |
| `IGLU_PVE_BUILD_TOKEN_SECRET` | none | Read by `iglu-admin template build` only: the secret of the Proxmox API token named in `templates.build_token_id`, unless `templates.build_token_ref` names it in the secrets store. See [Virtual machine templates](docs/admin/templates.md#virtual-machine-templates). |
| `IGLU_FORENSIC_EXPORT_PATH` | none (mock mode: a folder in the temporary directory) | Where forensic bundles of quarantined igloos are written on the Iglu host. Put it on an encrypted volume. Unset, exports are refused. See [Operations](docs/admin/operations.md#quarantine). |
| `ROLE_MAP` | none | Gives built-in roles to groups of the company sign-in at the first start: comma-separated `role=group` entries with an Entra group's object ID, such as `admin=0f1e2d3c-…`, or `oidc:` and a group of the OpenID Connect provider, such as `admin=oidc:iglu-admins`. Read once; after that roles are managed in Iglu. See [Roles and admins](docs/admin/roles.md). In mock mode it defaults to the demo cast's roles. |
| `IGLU_BOOTSTRAP_ADMIN_UPNS` | none | Emergency admin list: the accounts at the company sign-in that hold the `admin` role whatever roles are stored, as comma-separated Microsoft sign-in names (UPNs) or `oidc:<subject ID>` for the OpenID Connect provider. For first setup and for getting back in; Iglu logs a warning at every use. Remove it afterwards. See [Roles and admins](docs/admin/roles.md). |
| `AUDIT_LOG_FILE` | none | An absolute path, such as `/var/log/iglu/audit.jsonl`, that receives a copy of every audit event as one JSON line, for a SIEM to pick up. Lines carry user IDs, not names or addresses. Each day the file is renamed with its date (`audit-2026-12-18.jsonl`). Give each Iglu instance its own path. See [Audit log](docs/admin/audit.md). |
| `AZURE_KEYVAULT_URL` | none | The Azure Key Vault Iglu reads secrets from, such as `https://firm-iglu.vault.azure.net`. Iglu signs in to it with `AZURE_TENANT_ID`, `AZURE_CLIENT_ID` and either `AZURE_CLIENT_SECRET` or `AZURE_CLIENT_CERTIFICATE_PATH` (with `AZURE_CLIENT_CERTIFICATE_PASSWORD` if the file has one); with neither, it uses the machine's managed identity (a user-assigned one when `AZURE_CLIENT_ID` is set). With neither this nor `IGLU_VAULT_ADDR`, igloos get no catalogue secrets; with both, Iglu does not start. See [Secrets](docs/admin/secrets.md#azure-key-vault). |
| `IGLU_VAULT_ADDR` | none | The HashiCorp Vault or OpenBao Iglu reads secrets from in place of Azure Key Vault, such as `https://vault.firm.example:8200`. https only, without a path. See [Secrets](docs/admin/secrets.md#hashicorp-vault-or-openbao). |
| `IGLU_VAULT_MOUNT` | `secret` | The path the store's key/value engine (version 2) is mounted at. |
| `IGLU_VAULT_PREFIX` | `iglu/` | The path in front of every secret's name. `/` for none. |
| `IGLU_VAULT_ROLE_ID` | none | The role ID of the AppRole Iglu signs in with. Required with `IGLU_VAULT_ADDR`. |
| `IGLU_VAULT_SECRET_ID_FILE` | none | The path of a file that holds the AppRole's secret ID and that only Iglu can read. Required with `IGLU_VAULT_ADDR`. Read again at each sign-in, so a new secret ID needs no restart. |
| `IGLU_VAULT_CA_FILE` | the system's authorities | The path of the certificate authority (PEM) that signed the store's certificate. |
| `IGLU_VAULT_NAMESPACE` | none | The namespace that holds Iglu's secrets and AppRole, such as `admin/iglu`, in a store that has namespaces. |
| `METRICS_TOKEN` | none | Lets a caller that sends `Authorization: Bearer <token>` read `/metrics`. At least 32 characters (`openssl rand -hex 32`). With neither this nor `METRICS_ALLOW_CIDRS` set, `/metrics` answers 404. See [Metrics](docs/admin/metrics.md). |
| `METRICS_ALLOW_CIDRS` | none (this machine, in mock mode) | Address ranges that may read `/metrics` without a token, comma-separated, such as `10.0.5.12/32`. |
| `AUDIT_ARCHIVE_DIR` | none | An absolute path to an existing folder for audit archive files. Unset, old audit events are kept forever. Back this folder up: it is the only copy of purged events. See [Audit log](docs/admin/audit.md). |
| `IGLU_ALERT_WEBHOOK_SECRET` | none | Signs the alerts Iglu sends to the alert webhook, set in **Settings → Security & monitoring**. At least 32 characters (`openssl rand -hex 32`). Without it nothing is sent. See [Alerts](docs/admin/alerts.md#the-webhook). |
| `IGLU_COLLAB_KEY` | none | Signs the passes by which the collaboration server knows people who work in one igloo together. At least 32 characters (`openssl rand -hex 32`), and the same on the collaboration server. Without it nobody shares VS Code; the other apps are shared. See [Live collaboration](docs/admin/collaboration.md). |
| `GEOIP_DATABASE_FILE` | none | The path of a country database in `.mmdb` format, such as the free GeoLite2 Country or DB-IP Country Lite. With it, a sign-in from a new country raises an alert; without it, one from a new address range does. Read at start. |
| `IGLU_WORKSPACE_DOMAIN` | none (required, except in mock mode, at home and with `IGLU_ALLOW_INSECURE_DEV`) | The domain igloos' workspaces are served under, such as `ws.iglu.firm.example`: each igloo opens at `https://<short id>.ws.iglu.firm.example/`. It needs a wildcard DNS record (`*.ws.iglu.firm.example`) pointing at Iglu's reverse proxy and a wildcard TLS certificate for it. Keep it off the main address's cookie scope: not a parent of `IGLU_BASE_URL`'s host. See [Workspaces](docs/admin/workspaces.md). |
| `IGLU_HOME_PORTS` | `8800-8899` | [At home](docs/admin/home.md#where-apps-and-websites-open) and without `IGLU_WORKSPACE_DOMAIN`: the ports on which Iglu serves igloos' apps and hosted sites, each on its own. At most 1000, and not Iglu's own port or that of the SSH gateway. |
| `IGLU_ALLOW_PATH_WORKSPACES` | off | `1` serves workspaces at `/w/<short id>/` on Iglu's own address instead. Only with `IGLU_MOCK=1` or `IGLU_ALLOW_INSECURE_DEV=1`: a workspace on the main origin runs its JavaScript next to Iglu's, so it could call Iglu's API as you. Never with real users or data. |
| `IGLU_SHORT_NAME_ADDR` | none | Where Iglu listens on plain HTTP for bare site names, such as `:80` on the internal interface. It only redirects `http://myriskapp/` to `https://myriskapp.<web zone>/`. Unset, short names are not served. See [Hosted sites](docs/admin/hosting.md#short-names). |
| `SSH_GATEWAY_PORT` | `2222` | The port Iglu listens on for people's own editors and terminals. `off` runs Iglu without its SSH gateway. In mock mode it listens on this machine only. See [Local editors over SSH](docs/admin/local-editor.md). |
| `IGLU_RELEASE_DIR` | `/usr/local/share/iglu/release` | Where the signed `iglu-agent` and `iglu-hostd` of this release are. Igloos and nodes update themselves from there. See [Upgrading](docs/admin/upgrading.md). |
| `PGBACKUP_URL` | none | Only for `iglu-admin upgrade run`: where `pg_basebackup` copies the database from first, such as `postgres://backup:<password>@db.firm.example:5432/`. The role needs `REPLICATION`. See [Upgrading](docs/admin/upgrading.md#backups). |
| `IGLU_BACKUP_COMMAND` | none | Only for `iglu-admin upgrade run`: a shell command of your own that backs the database up in place of `pg_basebackup`. |
| `IGLU_ALLOW_INSECURE_DEV` | off | `1` accepts a plain-HTTP `IGLU_BASE_URL`, and a red bar on every page says so. For local development only, never with real users or data. |
| `IGLU_MOCK` | off | `1` simulates every external system (identity provider, Proxmox, source control and the rest). For demos and tests only, never with real users or data. |
| `IGLU_DEMO` | off | Only with `IGLU_MOCK=1`. `1` adds the demo data: igloos, hosted sites, projects, package mirrors, roles, tutorial progress and status posts. `fresh` leaves the setup wizard half done instead. `oidc` makes it a firm without Microsoft and needs `COMPANY_PROVIDER=oidc` and `LOGIN_PROVIDERS=oidc,github`. `home` is one person at home, and `first-start` opens the first start in the browser. Each is written once per database. `make demo` sets `1`, `make demo-fresh` sets `fresh`, `make demo-oidc` sets `oidc`, and so on. |
| `IGLU_TEST_DATABASE_URL` | the compose database | Tests only. A Postgres server on which the tests may create and drop databases. |

#### First values of settings

Everything else is a setting stored in the database
([settings reference](docs/settings-reference.md)). These variables give a setting its
first value: they apply only when nothing is stored yet, and after that the stored value
wins. A value that is not valid stops the server from starting.

<!-- seed-table:start (generated from internal/registry by `make generate`) -->
| Variable | Default | Gives the first value of |
|---|---|---|
| `IGLU_DISPLAY_TZ` | `"UTC"` | `system.display_tz`: The IANA time zone, such as Europe/London, that Iglu shows times in and reads data access hours windows in. An unknown name counts as UTC. |
| `TRUSTED_PROXY_CIDRS` | `[]` | `system.trusted_proxy_cidrs`: Networks of the reverse proxies in front of Iglu. Only from these does Iglu believe the X-Forwarded-For header when it works out a client's address, which feeds rate limits, audit and login checks. Leave empty when clients connect directly. |
| `COMPANY_PROVIDER` | `"microsoft"` | `identity.company_provider`: The one provider that says who works at the firm. Admin roles and group ownership count only in its sessions, and losing the account there suspends the person. GitHub cannot be the company sign-in. The value home, for one person on a home server, is set by the first start only. |
| `LOGIN_PROVIDERS` | `["microsoft","github"]` | `identity.login_providers`: Which providers people may sign in with. A provider is offered only if it is listed here and has been configured. OpenID Connect (oidc) can be added once Test sign-in has passed with its settings below. In home mode the one value is home, the owner's passcode. |
| `ENTRA_TENANT_ID` | `""` | `identity.entra_tenant_id`: The directory (tenant) ID of the firm's Microsoft Entra tenant. Only accounts from this tenant can sign in with Microsoft. Leave empty to keep Microsoft sign-in off. |
| `ENTRA_CLIENT_ID` | `""` | `identity.entra_client_id`: The application (client) ID of Iglu's app registration in Microsoft Entra. Its client secret is set in the environment as IGLU_ENTRA_CLIENT_SECRET. After a change everyone who uses Microsoft signs in again, and who has not done so within a day is suspended until they do. |
| `GITHUB_CLIENT_ID` | `""` | `identity.github_client_id`: The client ID of the firm's GitHub App (not its app ID). Its client secret is set in the environment as IGLU_GITHUB_CLIENT_SECRET. After a change everyone who uses GitHub signs in with it again within a day, or loses it until they do. Leave empty to keep GitHub sign-in off. |
| `GITHUB_ORGS` | `[]` | `identity.github_orgs`: The firm's GitHub organisations. Only an active member of at least one of them can sign in with GitHub, checked at every sign-in. With none listed, GitHub sign-in is off. |
| `OIDC_NAME` | `"Company account"` | `identity.oidc_name`: What people call the firm's own sign-in, such as Okta. The sign-in page then says Sign in with Okta. |
| `OIDC_ISSUER` | `""` | `identity.oidc_issuer`: The issuer address of the firm's OpenID Connect provider, exactly as its discovery document writes it, such as https://firm.okta.com. Two providers can use the same ID for different people, so while people have accounts at one issuer, changing it to another needs a confirmation and disables those accounts. Leave empty to keep it off. |
| `OIDC_CLIENT_ID` | `""` | `identity.oidc_client_id`: The client ID of Iglu's application at that provider. Its client secret is set in the environment as IGLU_OIDC_CLIENT_SECRET. |
| `ADO_ORGS` | `[]` | `source.ado_orgs`: The firm's Azure DevOps organisations. People who signed in with Microsoft see the repositories Azure DevOps lets them see in these organisations, so Iglu asks them to consent to reading Azure DevOps code. With none listed, Azure DevOps is off. |
| `TRUSTED_REPO_PATTERNS` | `[]` | `source.trusted_repo_patterns`: The repositories whose .iglu.yml or devcontainer.json may shape the igloos made from them, as globs over org/repo or org/project/repo, such as firm/*. Whoever can change such a repository chooses what its setup runs in those igloos, so list only repositories the firm controls. People also need the Repository settings files policy. With none listed, no file is honoured. |
| `ALLOW_FORK_PRS` | `false` | `source.allow_fork_prs`: Whether a pull request igloo may be made for a pull request that comes from another repository. Its code may be from somebody who may not write to the repository, and it runs in the igloo of whoever opens it. |
| `PR_IGLOO_GRACE_HOURS` | `24` | `source.pr_igloo_grace_hours`: How many hours after a pull request is merged or closed its igloos are deleted. They are saved and stopped at once, and kept when their owner keeps them, when they hold work that is not pushed, and while they are on legal hold. |
| `SUSPENDED_DELETE_DAYS` | `14` | `identity.suspended_delete_days`: How many days after a person is suspended their igloos are deleted. Igloos on legal hold are kept. Reinstating the person before then keeps them. |
| `CPU_OVERCOMMIT` | `3` | `capacity.cpu_overcommit`: How many igloo cores Iglu admits for each physical core on the cluster. Above this, a create, start or resume waits for capacity. |
| `MEM_OVERCOMMIT` | `1` | `capacity.mem_overcommit`: How much igloo memory Iglu admits for each byte of memory on the cluster. 1 admits no more than the cluster has. |
| `DISK_CEILING_PCT` | `85` | `capacity.disk_ceiling_pct`: The share of the igloo storage that igloos' disks may take up. A new igloo that would go past it waits for capacity. |
| `MAX_RUNNING_IGLOOS_GLOBAL` | `0` | `capacity.max_running_igloos_global`: How many igloos may run at once across the whole cluster. 0 sets no cap beyond CPU, memory and disk. |
| `MIGRATE_MAX_GB` | `20` | `igloos.migrate_max_gb`: "Move to new template" copies the igloo's work folder to the new igloo. A folder larger than this is refused before anything is made; its owner can make it smaller first. |
| `TRANSFER_REQUIRES_REPO_ACCESS` | `false` | `igloos.transfer_requires_repo_access`: Whether an igloo can only be transferred to someone who can use all the repositories Iglu cloned into it, checked with their own GitHub or Azure DevOps account. When off, they get the files either way and are told what they can't fetch or push. |
| `RUNTIME_STORE_DIR` | `""` | `runtimes.store_dir`: The folder on the Iglu host where imported language and tool versions are kept, by checksum, and served to igloos. Put it on encrypted storage. Empty means nothing can be imported. |
| `DEFAULT_COST_CENTRE` | `"UNALLOCATED"` | `usage.default_cost_centre`: Who pays for an igloo whose billing group has no cost centre and whose owner has none in the directory. A change counts from the next hour. |
| `ALERT_WEBHOOK_URL` | `""` | `alerts.webhook_url`: The HTTPS address Iglu also sends each new alert to, as signed JSON: the firm's SIEM or a chat channel. The address may hold a token, so it is never shown again. The server must have IGLU_ALERT_WEBHOOK_SECRET, which signs what is sent. Empty sends nothing. |
| `AI_GATEWAY_URL` | `""` | `ai.gateway_url`: The address of the firm's AI gateway, such as https://ai.firm.example. With it set and gateway-only mode on, igloos reach AI providers only through the gateway. |
| `VULN_BLOCK_SEVERITY` | `"critical"` | `templates.vuln_block_severity`: When a vulnerability scan finds something of this severity or worse that has a fix available, the template version is marked deprecated and admins are told. People can still make igloos from a deprecated version; blocking it stays an admin's decision. Choose none to switch this off. |
| `ADMIN_UPN_PATTERN` | `""` | `admins.admin_upn_pattern`: A regular expression, such as ^adm-.*@firm\.com$. When set, roles count only for a company account whose sign-in name (the UPN at Microsoft) matches it, whatever its letter case, so admins use a separate privileged account for administration. Roles assigned to other accounts stay in place but are inactive. Leave empty to let roles count for every account. |
| `ADMIN_SESSION_HOURS` | `4` | `admins.admin_session_hours`: How many hours after signing in a session that holds a role ends, however active it is. Such a session also ends after 15 minutes without use. The general session lifetime and idle timeout still apply where they are shorter. A change applies to sessions that already exist. |
| `MIN_ADMINS` | `2` | `admins.min_admins`: How many people must hold the admin role at all times. Iglu refuses to take the role away from someone when fewer would be left. People who cannot use the role do not count: suspended people, accounts outside the admin account rule, and roles that are scoped, expired or eligible (switched on only for a few hours at a time). |
| `REQUIRE_FOUR_EYES` | `true` | `admins.require_four_eyes`: When on, a change to policies, roles, settings marked for it and the catalogues waits as a change request until someone else with the approver role approves it. Turn it off only in a small deployment that cannot spare a second person: every change then applies at once, and the admin pages say so. Until two people can approve, Iglu is in bootstrap mode and changes apply at once whatever this says. |
| `REQUIRE_ENCRYPTED_STORAGE` | `false` | `storage.require_encrypted`: Iglu makes igloos only on nodes whose igloo storage was found encrypted in the last 7 days, and does not start when that storage, the backup or archive storage or a folder of its own was not. Iglu refuses to turn this on until every one of them is. |
| `IGLU_DOWNLOAD_STAGING_PATH` | `""` | `storage.staging_path`: The absolute path of the folder on the Iglu host where files wait while a download is approved. Put it on an encrypted volume, and with several Iglu servers on one they share. Empty means nobody can ask for a download, and direct ones pass through the system's temporary folder. Files waiting in the old folder do not move along. |
| `IGLU_COLLAB_URL` | `""` | `collab.server_url`: The address of the Open Collaboration server that joins the editors of people who work in one igloo together, such as http://127.0.0.1:8100 on Iglu's own host. An igloo reaches this one address, wherever it leads, only while someone is invited into it, and never with no network access. The server must have IGLU_COLLAB_KEY. Empty shares everything in an igloo but VS Code. |
| `IGLU_GUACD` | `"127.0.0.1:4822"` | `desktop.guacd_address`: The host name and port of guacd, Apache Guacamole's gateway, which shows a Windows igloo's desktop in the browser. The connection between Iglu and guacd is not encrypted, so run guacd on Iglu's own host, or on a network that only the two use. |
| `IGLU_DESKTOP_PATH` | `""` | `desktop.shared_path`: The absolute path of a folder where guacd writes recorded desktop sessions, and where files wait on their way between a browser and a Windows igloo. Iglu and guacd must both reach it by this path and run as the same user. Put it on an encrypted volume of its own, and with several Iglu servers on one they share. While it is empty, a desktop that must be recorded does not open, and no files move. Earlier recordings stay in their old folder. |
| `PVE_URL` | `""` | `cluster.pve_url`: The address of the Proxmox VE API, such as https://pve1.firm.example:8006. Iglu creates and runs igloos through it. The API token's secret is set in the environment as IGLU_PVE_TOKEN_SECRET. Leave empty until Proxmox is connected; no igloo can be created before. |
| `PVE_TOKEN_ID` | `""` | `cluster.pve_token_id`: The API token Iglu signs in to Proxmox with, written user@realm!token-name. Give it only the privileges in the admin guide, on the igloo pool. |
| `PVE_VERIFY_TLS` | `true` | `cluster.pve_verify_tls`: When on, Iglu checks the Proxmox API's certificate against the system's trusted roots, or against the CA bundle below if one is set. Turn it off only on a test cluster: anyone between Iglu and Proxmox could then read the API token. |
| `PVE_CA_BUNDLE` | `""` | `cluster.pve_ca_file`: Path, on the Iglu server, of a PEM file with the certificate authority that signed the Proxmox API's certificate. Leave empty to use the system's trusted roots. |
| `PVE_STORAGE` | `""` | `cluster.pve_storage`: The Proxmox storage igloo disks are created on. It must hold snapshots and clones, as save points need: ZFS, LVM-thin or Ceph RBD. Iglu refuses to start with any other kind. |
| `PVE_POOL` | `"iglu"` | `cluster.pve_pool`: The Proxmox resource pool igloos are created in. Iglu's API token should have rights on this pool only. |
| `PVE_VMID_RANGE` | `"20000-29999"` | `cluster.pve_vmid_range`: The Proxmox VM ids Iglu may give igloos, written first-last. Keep the range clear of other guests on the cluster. |
| `BACKUP_STORAGE` | `""` | `backup.storage`: The Proxmox storage igloo backups go to: a Proxmox Backup Server storage with client-side encryption, or vzdump onto an encrypted target. Leave empty for no igloo backups. |
| `PVE_ARCHIVE_STORAGE` | `""` | `saving.archive_storage`: The Proxmox storage saved igloos are moved to after a policy's Archive after. Use a Proxmox Backup Server storage with client-side encryption, for archives only, that every node can reach: on a single node's storage an igloo can resume on that node alone. Leave empty to archive nothing. Archives made before a change stay where they are. |
| `IGLU_SUBNET` | `"10.77.0.0/22"` | `network.igloo_subnet`: The IPv4 network igloos get their fixed addresses from, such as 10.77.0.0/22. The gateway, Iglu's internal address and the resolver are never given to an igloo. Changing it does not move igloos that already have an address. |
| `PVE_BRIDGE` | `"vmbr1"` | `network.igloo_bridge`: The Proxmox bridge (or SDN VNet) igloos are attached to. It must carry only igloo traffic. |
| `IGLU_GATEWAY_IP` | `"10.77.0.1"` | `network.igloo_gateway`: The igloo gateway's address on the igloo subnet: the only route out, which forwards only to Iglu's services. |
| `SNAT_PER_IGLOO` | `true` | `network.snat_per_igloo`: On, the igloo gateway translates all igloos to one address towards your services. Off, you route the igloo subnet in your network and services see each igloo's address. Apply it with iglu-admin gateway-config. |
| `IGLU_EGRESS_SNAT_IP` | `""` | `network.egress_snat_ip`: The one address the gateway gives igloo traffic when it translates, for service owners to allowlist. Apply it with iglu-admin gateway-config. |
| `INTERNAL_LISTENER_IP` | `"10.77.0.2"` | `network.iglu_internal_ip`: The address on the igloo subnet where Iglu's internal listener and egress proxy answer igloos. Igloos may reach only this address, the resolver and their attached data sources; only this address may reach an igloo's agent and apps. |
| `IGLU_DNS` | `"10.77.0.1"` | `network.igloo_dns`: The DNS resolver igloos use. It should answer public names and only the internal names in the data source catalogue. |
| `EGRESS_MBPS_PER_IGLOO` | `50` | `network.egress_mbps_per_igloo`: The bandwidth each igloo gets through the egress proxy, shared by all its connections in both directions. |
| `EGRESS_MAX_CONNECTIONS_PER_IGLOO` | `200` | `network.egress_max_connections_per_igloo`: How many connections an igloo may hold open through the egress proxy. More are refused as too_many_connections. |
| `DATA_ALLOWED_CIDRS` | `[]` | `data.allowed_cidrs`: Every data source's servers must lie inside these networks, so nobody can grant a whole private range. Sources reached over HTTPS through the egress proxy are checked by host name instead. Empty allows none. |
| `DATA_PROD_REQUIRES_APPROVAL` | `true` | `data.prod_requires_approval`: Every rule for a production source needs at least the owner's approval, whatever the policy says. |
| `DATA_PROD_DENY_OPEN_NETWORK` | `true` | `data.prod_deny_open_network`: Igloos with open internet cannot attach production sources. |
| `DATA_RW_ON_PROD_ALLOWED` | `false` | `data.rw_on_prod_allowed`: Whether any rule may give read-write access to a production source. Off caps every production rule at read. |
| `SHARE_DENY_GLOBS` | `["*.pem","*.key","*.p12","*.pfx","*.jks","*.kdbx","*.ovpn","id_rsa*","id_dsa*","id_ecdsa*","id_ed25519*",".netrc","_netrc",".npmrc",".pypirc",".git-credentials",".pgpass",".aws",".azure",".gcloud",".ssh",".gnupg",".kube",".docker","*.env","credentials.json","secrets.*"]` | `sharing.deny_globs`: Name patterns of files and folders that a read-only share and support access never show, whatever the letter case. * stands for any characters and ? for one. A pattern with a / is matched from the work folder down, one without on every name. .git and .env files are always hidden. |
| `SHARE_STARTS_IGLOO` | `false` | `sharing.share_starts_igloo`: Whether opening someone's shared files starts their saved igloo. The start counts against the owner's limits. When off, the viewer is told that the owner must start it. |
| `AUDIT_RETENTION_DAYS` | `2555` | `privacy.retention_audit_days`: How many days audit events are kept. Older events are copied to an archive file, behind a signed checkpoint, and then deleted from the database. |
| `COMMAND_AUDIT_RETENTION_DAYS` | `180` | `privacy.retention_command_events_days`: How many days the commands recorded in igloos' terminals are kept, where command audit applies. |
| `IGLU_DOWNLOAD_REQUEST_TTL_HOURS` | `72` | `downloads.request_ttl_hours`: How many hours a download request waits for a decision before it expires and its files are deleted. A change counts for requests made after it. |
| `PVE_EXPORT_STORAGE` | `""` | `igloos.export_storage`: The Proxmox storage that full igloo exports are written to and imported from: a directory storage on an encrypted path of the hosts, that holds nothing else. Leave empty to have no full exports or imports. Exports made before a change stay where they are. |
<!-- seed-table:end -->

`make build` also builds `bin/iglu-agent`, the agent that runs inside every igloo
([Proxmox](docs/admin/proxmox.md#the-agent)), `bin/iglu-hostd`, `bin/iglu-data` for the
templates, and `bin/iglu-admin`, the tool for the Iglu host. With `RELEASE_KEY=<file>` it signs
the agent and `iglu-hostd` too, so that Iglu can [update them](docs/admin/upgrading.md). `iglu-admin` reads
`IGLU_DATABASE_URL` and `IGLU_ENC_KEYS` like the server:

| Command | What it does |
|---|---|
| `breakglass setup`, `enable`, `disable` | The [break-glass account](docs/admin/break-glass.md) |
| `company-provider microsoft`, `oidc` | Changes the [company sign-in](docs/admin/sign-in-oidc.md#when-nobody-can-sign-in-as-an-admin) when nobody can do it in Settings |
| `rotate-keys` | Seals stored secrets with the newest [encryption key](docs/admin/encryption-keys.md) |
| `emergency-stop` | Stops igloos when the web app cannot ([Operations](docs/admin/operations.md#from-the-host)) |
| `verify-audit`, `verify-audit-archive FILE...` | Checks the [audit log](docs/admin/audit.md) in the database, or in archive files |
| `upgrade check`, `run`, `rollback` | Moves this server to [a new release](docs/admin/upgrading.md), and back |
| `orphans` | Lists [containers without an igloo](docs/admin/proxmox.md#at-startup) |
| `template register`, `template import-scan` | Registers a [template build](docs/admin/proxmox.md#templates-and-enrolment), and stores its [scan](docs/admin/templates.md#vulnerability-scans) |
| `internal-ca` | Prints the certificate authority that templates must trust |
| `resolver-config` | Writes the internal names igloos may resolve ([Igloo network](docs/admin/network.md#the-resolver)) |
| `gateway-config` | Prints the [igloo gateway's rules](docs/admin/network.md) with the address translation the settings ask for |
| `runtimes export` | Writes the [language versions](docs/admin/runtimes.md) for the template build |
| `status post` | Writes the [status page](docs/admin/status-page.md#a-copy-that-outlives-iglu) somewhere that outlives Iglu |

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md).
Report vulnerabilities privately, as [SECURITY.md](SECURITY.md) describes. Changes are
listed in [CHANGELOG.md](CHANGELOG.md).

## Settings

Everything configurable is declared in one registry, `internal/registry`. The
generated [settings reference](docs/settings-reference.md) lists every setting with
its type, default and flags.

Someone who may see the platform's state (`system.read`, which every admin role
has) can read the same list and the values in force over the API:
`GET /api/admin/settings/registry` and `GET /api/admin/settings?category=`. Each
value says whether it differs from the default, who changed it and when, and
whether it has left its first-start value from the environment.

An admin (`settings.manage`) changes values with `PATCH /api/admin/settings`,
for example `{"changes":[{"key":"admins.min_admins","value":3}]}`; send
`"reset":true` instead of a value to go back to the default. Several changes are
checked together and stored together or not at all, and they are in force at
once.

In the dashboard, **Admin → Settings** lists every setting by category with the
value in force, and finds one by name, key or description. An admin changes
values there too: each change joins a list, **Review changes** shows it as From
and To, and saving applies the whole list at once. A changed setting can be
reset to its default.

The **System** category also lists the values Iglu takes from its environment
(the database connection, the encryption keys, the sign-in secrets and so on).
They are read-only there and marked **Set in environment**; the values
themselves are never sent to the browser.

## Roles and permissions

Administering Iglu is built on permissions grouped into roles. The generated
[permissions reference](docs/roles-and-permissions.md) lists every permission and the
built-in roles. The first roles are given with `ROLE_MAP`; see
[Roles and admins](docs/admin/roles.md).

We recommend giving roles to Entra groups managed with Privileged Identity Management
(PIM): a person then holds an Iglu role only while they have activated the group in
Entra. See [Roles through Entra PIM groups](docs/admin/roles.md#roles-through-entra-pim-groups).

## Decisions

Recorded in [docs/DECISIONS.md](docs/DECISIONS.md).

**Azure DevOps scope.** Iglu reads Azure DevOps as the signed-in person with the
delegated scope `499b84ac-1321-427f-aa17-267ca6975798/vso.code` (Code, read), the scope
Microsoft documents for listing repositories and branches and for cloning. Pushing from
igloos uses `vso.code_write` through a second app registration, the push app
(`identity.entra_push_client_id`), which only people allowed to push link. Microsoft
puts every scope a person consented to into each token for a resource, so asking the
sign-in app for write would make everyone's tokens writable (D-132, D-169). Creating an
Azure DevOps repository needs `vso.code_manage`, which the push app asks only from people
whose policies allow `projects.create_repos` with an Azure DevOps location.

**GitHub App permission for new repositories.** If people may make repositories from
projects, the GitHub App needs the repository permission **Administration: Read and
write**: creating a repository and adding a team to it both require it. The
[GitHub sign-in guide](docs/admin/sign-in-github.md) lists the calls.

**Matching GitHub sign-ins by email.** People can be set up before their first sign-in
([invitations](docs/admin/invitations.md)); GitHub-only people are matched on the login an
admin enters. `identity.match_github_by_email` is off by default. Turned on, a verified
GitHub email in the firm's domains also claims an email-only invitation, so anyone in the
firm's GitHub organisation who can add such an address to their account could take another
person's invitation, with its groups and roles. Keep it off unless the firm manages those
GitHub accounts.

## Hard and advisory controls

A policy field marked **hard** is enforced where the user cannot reach it: by the
server, the hypervisor's firewall, the egress proxy or the credentials Iglu issues.
One marked **advisory** is best effort, because people control their own igloo and
could work around it (spec §5.6). The table is generated from the settings registry.

<!-- control-table:start (generated from internal/registry by `make generate`) -->
| Policy field | What it controls | Control |
|---|---|---|
| `igloos.max_igloos` | Igloos per person | hard |
| `igloos.max_running_igloos` | Running igloos per person | hard |
| `igloos.max_pr_igloos` | Pull request igloos per person | hard |
| `igloos.cores` | Cores per igloo | hard |
| `igloos.memory_mb` | Memory per igloo | hard |
| `igloos.disk_gb` | Disk per igloo | hard |
| `igloos.max_lifetime_days` | Igloo lifetime | hard |
| `igloos.idle_stop_minutes` | Stop when idle after | hard |
| `igloos.naming_rule` | Igloo naming rules | hard |
| `igloos.allowed_templates` | Templates | hard |
| `network.network_mode` | Network access | hard |
| `network.egress_sets` | Egress sets | hard |
| `network.extra_domains` | Extra domains | hard |
| `features.terminal` | Terminal | advisory |
| `features.extensions` | Editor extensions | advisory |
| `features.extension_allowlist` | Extension allowlist | advisory |
| `features.sudo` | Administrator rights in the igloo | hard |
| `features.docker` | Docker | hard |
| `features.snapshots` | Save points | hard |
| `features.reset` | Reset | hard |
| `features.file_upload` | File upload | hard |
| `features.file_download` | File download | hard |
| `features.duplicate` | Duplicate igloos | hard |
| `features.transfer` | Transfer igloos | hard |
| `features.export` | Export igloos | hard |
| `audit.command_audit` | Command audit | advisory |
| `audit.session_recording` | Desktop session recording | hard |
| `hygiene.secret_scanning` | Secret scanning | advisory |
| `sharing.share_view` | Share files read only | hard |
| `sharing.share_scope` | Share with | hard |
| `sharing.share_max_days` | Longest share | hard |
| `sync.settings_sync` | Settings sync | hard |
| `sync.dotfiles` | Dotfiles | hard |
| `sync.local_ide` | Local editor | hard |
| `budget.hard_budget_stop` | Stop at the budget | hard |
| `packages.package_profiles` | Package profiles | hard |
| `packages.package_config_locked` | Lock package settings | advisory |
| `packages.allow_public_registries` | Public registries | hard |
| `source.providers` | Source providers | hard |
| `source.git_push` | Push to repositories | hard |
| `source.repo_allow_patterns` | Repositories | hard |
| `source.pr_environments` | Pull request igloos | hard |
| `source.repo_config` | Repository settings files | hard |
| `projects.enabled` | Projects | hard |
| `projects.max_projects` | Projects per person | hard |
| `projects.create_repos` | Create repositories | hard |
| `projects.repo_locations` | Repository locations | hard |
| `projects.repo_templates` | Repository templates | hard |
| `projects.naming_rules` | Naming rules | hard |
| `projects.allowed_visibility` | Repository visibility | hard |
| `projects.collaborators` | Project collaborators | hard |
| `workspace.apps` | Workspace apps | hard |
| `workspace.kinds` | Igloo kinds | hard |
| `workspace.windows_templates` | Windows templates | hard |
| `gpu.mode` | GPU | hard |
| `gpu.models` | GPU models | hard |
| `gpu.max_per_igloo` | GPUs per igloo | hard |
| `gpu.max_running_hours` | GPU hours per run | hard |
| `templates.publish_team` | Publish team templates | hard |
| `templates.max_team_templates` | Team templates | hard |
| `templates.naming_rule` | Team template naming rules | hard |
| `templates.require_tutorials` | Tutorials before publishing | hard |
| `collab.collaboration` | Live collaboration | hard |
| `collab.audience` | Collaborate with | hard |
| `collab.pair_terminal` | Guest terminals | hard |
| `collab.max_minutes` | Longest session | hard |
| `collab.require_tutorials` | Tutorials before collaborating | hard |
| `saving.autosave_interval_hours` | Autosave every | hard |
| `saving.save_points_max` | Named save points | hard |
| `saving.archive_after_days` | Archive after | hard |
| `saving.archive_retention_days` | Keep archives for | hard |
| `saving.vm_ram_snapshots` | Save running programs | hard |
| `jobs.jobs` | Jobs | hard |
| `jobs.max_concurrent_jobs` | Jobs at once | hard |
| `jobs.max_job_runtime_hours` | Longest job | hard |
| `jobs.max_schedules` | Schedules | hard |
| `hosting.enabled` | Hosting | hard |
| `hosting.site_types` | Site types | hard |
| `hosting.managed_processes` | Managed site processes | hard |
| `hosting.max_exposure` | Widest audience | hard |
| `hosting.audience` | Audience picker | hard |
| `hosting.audience_groups` | Audience groups | hard |
| `hosting.max_sites` | Sites per person | hard |
| `hosting.keep_awake` | Keep awake | hard |
| `hosting.wake_on_request` | Wake on request | hard |
| `hosting.naming_rule` | Site naming rules | hard |
| `hosting.local_forward` | Local forwarding | hard |
| `ai.ai_providers` | AI providers | hard |
| `ai.mcp` | Iglu for AI assistants | hard |
| `ai.mcp_logs` | Job logs for AI assistants | hard |
| `secrets.secret_names` | Secrets | hard |
| `secrets.personal` | Personal secrets | hard |
| `secrets.max_personal` | Personal secrets per person | hard |
| `workspace.default_app` | Default app | advisory |
| `workspace.vm_sizes` | Virtual machine sizes | hard |
| `hosting.ports` | Site ports | hard |
| `hosting.max_days` | Longest share | hard |
| `hosting.require_tutorials` | Tutorials before firm-wide sharing | hard |
| `runtimes.allowed` | Language versions | hard |
| `runtimes.defaults` | Default language versions | advisory |
| `runtimes.auto_patch` | Patch versions automatically | hard |
| `code_quality.profile` | Code-quality profile | hard |
| `code_quality.mode` | Code-quality checks | advisory |
| `upgrades.release_channel` | Release channel | hard |
| `backup.schedule` | Igloo backups | hard |
| `backup.retention` | Backups kept | hard |
| `learning.required_tutorials` | Required tutorials | hard |
| `learning.recert_days` | Retake tutorials every | hard |
| `learning.practice_igloos` | Practice igloos | hard |
| `learning.nudges` | Learning nudges | hard |
| `learning.samples` | Guided samples | hard |
| `data.data_access` | Data access rules | hard |
| `data.data_access_restrict` | Data access limits | hard |
| `data.download_from_drives` | Download from drives | hard |
| `features.download_approval` | Download approval | hard |
| `defaults.dialog` | Pre-selected dialog values | advisory |
| `defaults.pr_size` | Size of pull request igloos | advisory |
<!-- control-table:end -->

Secret scanning is one of the advisory ones: the hooks in the igloo catch a secret before it
is committed or pushed, but `git commit --no-verify` skips them. Turn on
[GitHub push protection](https://docs.github.com/en/code-security/secret-scanning/push-protection-for-repositories-and-organizations)
and Azure DevOps secret scanning (GitHub Advanced Security for Azure DevOps) as the hard
control. See [Secret scanning](docs/admin/secret-scanning.md).

### Other soft limits

Two more limits are not policy fields, so the table cannot show them:

- **Copy and paste.** Anyone who can see text in an editor or a terminal in the browser can
  copy it out, type it out or photograph it. Iglu controls files, not the clipboard: limit
  who can see the data in the first place.
- **"Read" with a person's own sign-in.** When a source is reached with the person's own
  password or Entra token, what they may change is decided by the rights the database gives
  them; Iglu's "read" is then a label. For a source that must not change, use a service
  account with read-only rights.

## Data sources

With a service account, the database or share sees Iglu's account, not the person:
Iglu's data broker log is the record of who connected, so give each source its own
service account. Turn on the source's own auditing too. The gateway either gives
all igloos one address or is routed so each keeps its own, and files copied off a
drive are controlled by the download level. Both are explained in the admin guide,
under [activity](docs/admin/data-sources.md#activity) and
[network drives](docs/admin/data-sources.md#network-drives).

## Network limits

Igloos reach the outside only through Iglu's egress proxy, and an igloo gateway that
drops everything else (spec §7). The setup, the gateway's nftables configuration
([`deploy/igloo-gateway.nft`](deploy/igloo-gateway.nft)), the Proxmox cluster IPSets
and the check that proves an igloo cannot reach an internal address it was not granted
([`scripts/verify-network.sh`](scripts/verify-network.sh)) are in
[Igloo network](docs/admin/network.md). What this does not do:

- **No content inspection.** The proxy decides on the host and port it is asked for
  and never reads TLS, so it cannot see what is sent to an allowed host.
- **DNS answers are restricted, not inspected.** Igloos use the resolver in
  `network.igloo_dns`, which should answer public names and only the internal names of
  data sources, and the proxy refuses any name that resolves to an internal address.
  Nothing reads the queries themselves, so data could leave in DNS lookups.
- **Hosted sites are for the firm's network only.** The web zone (`hosting.web_zone`)
  must exist only in internal DNS and must never be published or forwarded by an
  internet-facing proxy. `scripts/verify-network.sh edge <address>`, run from outside,
  checks that no site answers. See [Hosted sites](docs/admin/hosting.md).
- **SSH to git hosts is blocked.** Igloos clone and push over HTTPS only.
- **An allowed domain can still carry data out.** Anything an igloo may reach, such as
  a code host or a package registry, can be used to send data the firm did not mean to
  share. Keep allowlists short, and use the audit log and the per-minute traffic
  counts to look for unusual use.

## Storage options

Igloo disks need a storage with snapshots and clones, because save points are snapshots.

| Storage | Holds | Moving an igloo (drain) | When a node fails |
|---|---|---|---|
| Ceph RBD (recommended) | Igloo disks and templates | Only the configuration moves; a restart of seconds | Recover, or Proxmox HA, restarts it elsewhere with its disk |
| NFS | Igloo backups, not igloo disks (no snapshots) | Not affected | Backups stay readable from the other nodes |
| Local ZFS | Igloo disks and templates, on each node | Offline copy of the whole disk; with Proxmox storage replication (`pvesr`), only what changed since the last run | The disk is gone with the node, so Recover restores the newest backup |

Replication is set up in Proxmox, per container (Datacenter → Replication); Iglu neither
creates nor checks the jobs, and Recover does not use a replica. More in
[Cluster](docs/admin/cluster.md).

## Backup and restore

Iglu backs up igloos through Proxmox ([Igloo backups](docs/admin/backups.md)). Backing up
Iglu itself, its database and keys, is yours to set up: [Platform
backups](docs/admin/platform-backups.md). At home that is a page in Iglu
([Backups](docs/admin/home.md#backups)). Every week Iglu restores three igloos' backups in a pool of
their own to check that they work.

## High availability

Run two or more Iglu servers behind the firm's load balancer, and one can fail without anyone
noticing for longer than a reconnect. They share a Postgres with a synchronous standby (Patroni, or
the firm's managed Postgres), a few folders, and one address on the igloo network that keepalived
moves between them. One of them leads and does the work that must happen once; if it stops, another
takes over within 20 seconds. [High availability](docs/admin/high-availability.md) has the topology,
the configuration for each part, and a way to test it.

## Disaster recovery

If the whole site is lost, Iglu can come back at a second one from its synced backups. In short:

1. stand Iglu up there from the release binaries, with the first site shut off;
2. restore Postgres, or promote the standby;
3. import the newest configuration bundle, only if the database cannot be recovered;
4. `iglu-admin dr point` leads Iglu to that site's Proxmox cluster;
5. `iglu-admin dr restore` brings the igloos back in order: priority groups first, then the most recently
   used.

`iglu-admin dr check` says at any time what is ready. The [disaster recovery
runbook](docs/dr-runbook.md) has every step, what to prepare, how to rehearse it and how to go back.
**Igloos without a backup schedule do not come back.**

## Key register

Every key Iglu works with. The holder is a suggestion: write the names in your own copy, and keep a
copy of each key marked *vault* in the firm's vault, apart from backups.

| Key | Where it lives | Holder | Replace it by | If it is lost |
|---|---|---|---|---|
| `IGLU_ENC_KEYS`, for secrets in the database (*vault*) | The Iglu servers' environment, or `/var/lib/iglu/enc-keys` after a first start in the browser | Platform team | Adding a new key in front and running `iglu-admin rotate-keys` ([guide](docs/admin/encryption-keys.md#rotating-a-key)) | Stored sign-ins, agent tokens, people's secrets and published sites cannot be read again. Names in the audit log are gone for good |
| Disk keys of ZFS or LUKS (*vault*) | A file only root reads on each node and on the Iglu host, or sealed by the TPM | Infrastructure team | `zfs change-key`, or `cryptsetup luksAddKey` and then `luksRemoveKey` ([guide](docs/admin/storage-encryption.md)) | Everything on those disks |
| Proxmox Backup Server encryption key (*vault* and an offline copy) | `/etc/pve/priv/storage/<storage>.enc` on the cluster | Infrastructure team | A new key in Datacenter → Storage. Older backups still need the old one, so keep it until they have expired | Every backup made with it |
| Private key of the GitHub App | The secrets store (`source.github_app_key_ref`), or the file in `IGLU_GITHUB_APP_KEY_FILE` | Owners of the GitHub organisation | Making a second key in the App's settings, changing the secret, then deleting the first | Nothing: make a new one. Until then new repositories get no branch protection |
| Client secrets of the GitHub App, of the firm's OpenID Connect provider and of Entra (sign-in app and push app) | `IGLU_GITHUB_CLIENT_SECRET`, `IGLU_OIDC_CLIENT_SECRET`, `IGLU_ENTRA_CLIENT_SECRET`, `IGLU_ENTRA_PUSH_CLIENT_SECRET` | Identity team | Adding a second secret at the provider, changing the environment, restarting, then deleting the first. Entra's expire, so note the date | Nobody can sign in with that provider, or push to Azure DevOps, until a new one is set |
| Entra secret or certificate Iglu opens Key Vault with | `AZURE_CLIENT_SECRET`, or the file in `AZURE_CLIENT_CERTIFICATE_PATH` | Identity team | The same way | Igloos get no secrets from Key Vault until a new one is set |
| Service identity for Azure DevOps | The secrets store (`source.ado_identity_secret_ref`) | Identity team | The same way | New Azure DevOps repositories get no branch policies until a new one is set |
| Proxmox API token | `IGLU_PVE_TOKEN_SECRET` | Infrastructure team | Making a second token for the same Proxmox user, changing `cluster.pve_token_id` and the environment, then deleting the first ([guide](docs/admin/proxmox.md#create-the-api-token)) | Iglu cannot start or stop igloos until a new one is set |
| Proxmox API token for template builds | The secrets store (`templates.build_token_ref`) or `IGLU_PVE_BUILD_TOKEN_SECRET` | Infrastructure team | As above, for the user `iglu-build@pve` and `templates.build_token_id` | Virtual machine templates cannot be built until a new one is set |
| Secret ID Iglu opens HashiCorp Vault or OpenBao with | The file in `IGLU_VAULT_SECRET_ID_FILE` | Platform team | Making a second secret ID for the AppRole, putting it in the file, then destroying the first ([guide](docs/admin/secrets.md#hashicorp-vault-or-openbao)) | Igloos get no secrets from the store until a new one is in the file |
| The agent TLS CA: Iglu's internal CA, which signs the certificate igloo agents check when they reach Iglu | The database, sealed with `IGLU_ENC_KEYS`. Valid 10 years | Nobody: Iglu makes it and it never leaves | It cannot be replaced in place: a new one means new templates | Every template needs the new CA and a rebuild ([guide](docs/admin/proxmox.md#templates-and-enrolment)), and agents in running igloos no longer trust Iglu |
| CA of `iglu-hostd` (`ca.key`), offline (*vault*) | Where `scripts/install-hostd.sh ca` was run, never on a node or on Iglu | Infrastructure team | Making a new CA and installing each node again ([guide](docs/admin/iglu-hostd.md#certificates)). Certificates last 825 days | No certificate for a new node, until a new CA is on all of them |
| Key that signs configuration exports and forensic bundles | The secrets store (`configio.signing_key_ref`), or the database, sealed | Platform team | A new seed in the secret ([guide](docs/admin/config-export.md#the-signing-key)) | New bundles are signed by a new key, and importing one signed by the old key asks for an extra confirmation |
| Token of the configuration repository | The secrets store (`configio.git_token_ref`) | Platform team | Making a second token, changing the secret, then deleting the first | Changes are committed once a new one is set |
| Secrets of the webhooks Iglu receives from GitHub and Azure DevOps | The secrets store (`source.github_webhook_secret_ref`, `source.ado_webhook_secret_ref`) | Platform team | Changing the secret in the store and the webhook at the provider together | Iglu refuses their events, and hears of closed pull requests within 10 minutes instead of at once |
| Secret that signs what Iglu sends to the alert webhook | `IGLU_ALERT_WEBHOOK_SECRET` | Security team | Changing it on the servers and at the receiver together | Alerts reach nobody outside Iglu until a new one is set |
| Key of the collaboration server | `IGLU_COLLAB_KEY` | Platform team | Changing it on the Iglu servers and restarting them and the collaboration servers together | Editors that people share close and join again with new passes |
| Host key of the SSH gateway | The database, sealed | Nobody: Iglu makes it | Not needed while the database is safe | People's SSH programs warn once that the gateway's key has changed |

## Patching Proxmox nodes

Patch one node at a time: drain it in Admin → Cluster, run `scripts/patch-node.sh` on it
once it is in maintenance, then return it to service. Running igloos get 10 minutes'
notice and restart on another node. The full runbook is in
[docs/admin/cluster.md](docs/admin/cluster.md#kernel-patching-runbook).

## Command audit

Iglu can record what people type in their igloos' terminals, when a policy asks for it. **A
person can get around it by starting a shell that is not recorded**, so it deters and helps an
investigation, and is no guarantee. It is also monitoring of staff: review it with HR and legal
before you turn it on. [Command audit](docs/admin/command-audit.md) says what is recorded, who can
read it and what it misses.

In a Windows igloo the screen is recorded in place of commands ([Windows igloos](docs/admin/windows-igloos.md#recording)).

## Licensing decisions for IT

Linux igloos need no licence from Microsoft. [Windows igloos](docs/admin/windows-igloos.md) do, and whoever runs
Iglu has to settle it before the first one. Microsoft counts them as virtual desktops on your own servers. This is
a summary to prepare that talk with your licence partner. Your agreement and Microsoft's
[Product Terms](https://www.microsoft.com/licensing/terms/) decide.

**1. Windows 11 or Windows Server, and who holds the licence?**

| Choice | What it takes | Fits | `windows.licensing_model` |
|---|---|---|---|
| Windows 11, for each person | A subscription that includes virtual desktops: Windows Enterprise E3 or E5, Microsoft 365 F3, E3 or E5, or Windows VDA E3 or E5 | Most firms. Microsoft's guidance lets a licensed person use up to four virtual machines, from any device | `subscription_per_person` |
| Windows 11, for each device | Windows VDA for the device people sit at, or Windows Enterprise on it with Software Assurance | Shared computers with many users | `vda_per_device` |
| Windows Server | Windows Server for the cores of every node it may run on, with a client access licence (CAL) for Windows Server and one for Remote Desktop Services (RDS), for each person or device | Programs that run on a server edition, where you own those licences already | `server_rds` |

Microsoft explains the first two in [Windows 11 licensing for virtual
desktops](https://www.microsoft.com/licensing/guidance/Windows-11-Licensing-for-Virtual-Desktops), and the last in
[RDS client access licences](https://learn.microsoft.com/windows-server/remote/remote-desktop-services/rds-client-access-license).

**2. How will Windows be activated?** Igloos join no domain and are not registered in Entra. Iglu lets them reach a Key
Management Service (KMS) of your own. Name its address in `windows.activation_server`.

**3. How many igloos do the licences cover?** Enter it in `windows.licences`. Iglu counts the Windows igloos, saved
ones too, and warns admins when there are more. It does not ask Microsoft, and it does not stop anyone.

**4. What else is in the template?** Office, Excel add-ins and vendors' programs have terms of their own for virtual
desktops.

## Alerts

Iglu checks 18 rules every minute, and tells the security team when one fires: possible crypto
mining, far more data than usual, a sign-in from a new country. One of them acts by itself: an
igloo that contacts a mining pool is quarantined. Change the limits, or turn a rule off, in
**Admin → Alerts → Rules**. [Alerts](docs/admin/alerts.md) lists the rules and says how to send
alerts to a SIEM or a chat channel.

## Not implemented

Iglu is built in three tiers (spec §0). All three are
built; the gaps they leave are listed under "Known gaps" in [STATUS.md](STATUS.md), each
with its decision or issue.

Kerberos sign-in to data sources (§8.2) is a future option and is not offered.

**Out of scope:** email and Teams delivery of notifications (§22); only the alert
webhook (§17.4) sends anything outside Iglu.

Progress, and the smaller gaps inside finished features, are in [STATUS.md](STATUS.md).

## Licence

[Apache-2.0](LICENSE).
