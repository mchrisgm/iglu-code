# Data sources

IT keeps a catalogue of the firm's data sources: file shares, databases, warehouses,
storage and APIs (spec §8.1). Policies say who may use which, and Iglu connects
igloos to them.

## The catalogue

Manage sources with `/api/admin/data-sources` and `catalog.data.manage`; anyone with
`policies.read` can read them, so policy editors can name them in rules. Every
create, change and delete needs a recent sign-in, goes through
[change approval](change-approval.md) and keeps a version in the object's history
(`/api/admin/history/data_source/{slug}`). Changes are audited as
`data_source.create`, `.change` and `.delete`. To disable a source, change it with
`enabled: false`: its owners and everyone with an igloo it is attached to are
told, and every igloo loses it within a minute, bound drives included.
A source with an attachment, a live grant or a pending request cannot be deleted
(`in_use`): disable it instead.

In the web app the catalogue is **Admin → Data sources**: a list you can search and
filter by environment, and a page per source with its facts, **Test connection**
and **Who has access**. Owners and stewards without `policies.read` reach their
source's page from a request or a notice and see only Who has access. List and
read answers carry `people`, the names of the owners and steward by id.

| Field | What it is |
|---|---|
| `slug` | The name rules and igloos use, such as `trades-uat`: 2 to 48 lower-case letters, digits and dashes, fixed once made. |
| `name` | 1 to 100 characters, unique whatever the case. |
| `type` | `smb`, `nfs`, `mssql`, `postgres`, `mysql`, `oracle`, `odbc_generic`, `snowflake`, `databricks`, `azure_blob`, `adls`, `s3` or `http_api`. Fixed once made. |
| `environment` | `dev`, `test`, `uat` or `prod`. |
| `classification` | `public`, `internal`, `confidential` or `restricted`. |
| `owners` | At least one active person; owners approve access requests. |
| `steward` | Optionally, a group. |
| `config` | The type's own settings, below. Fields of other types are dropped. |
| `auth_modes` | How connections authenticate: `service`, `user_password`, `entra_token` or `anonymous`, as the type allows. |
| `secrets` | With `service`: the names of the secrets in the store for read and, optionally, read-write. Iglu never stores the credentials. |
| `discoverable` | Whether everyone sees it listed. Defaults to no for restricted sources and yes for the rest. A listed source that no rule gives a person can still be asked for: an owner decides (and the manager, if a restrict entry says so), under every restrict entry and firm guardrail. |
| `barrier_side` | Optionally, a group: the source is on that group's side of the [information barriers](barriers.md#data-sources), and people on the other side are never given access. |
| `tags`, `docs_url`, `review_due` | For search, documentation and review reminders. |
| `owner_can_grant` | Owners may grant access directly, without a policy change. |
| `enabled` | Off stops new connections. |

### Settings by type

| Type | Settings (defaults in brackets) |
|---|---|
| `smb` | `unc` (`\\server\share\folder`), `domain`, `min_dialect` (3.1.1; 3.0 at the lowest), `seal`, `dfs`, `subpaths_allowed` |
| `nfs` | `server`, `export`, `nfs_version` (4.2, or 4.1), `options` (`ro`, `nosuid`, `nodev`, `noexec`, …), `subpaths_allowed` |
| `mssql` | `host`, `port` (1433), `database`, `encrypt` (Strict, or Mandatory), `trust_server_certificate`, `read_only_intent`, `azure_sql`, `ca_bundle` |
| `postgres` | `host`, `port` (5432), `database`, `sslmode` (verify-full), `target_session_attrs`, `ca_bundle` |
| `mysql` | `host`, `port` (3306), `database`, `tls_mode` (VERIFY_IDENTITY), `ca_bundle` |
| `oracle` | `host`, `port` (1521), `service_name`, `ca_bundle` |
| `odbc_generic` | `host`, `port`, `driver` (`ODBC Driver 18 for SQL Server`, `PostgreSQL Unicode` or `ANSI`, `MariaDB Unicode`, `Oracle 23 ODBC driver`), `dsn` (only the driver's known connection keys, such as `Server`; no credentials) |
| `snowflake` | `account`, `warehouse`, `database`, `schema`, `token_scope` (with `entra_token`) |
| `databricks` | `host`, `http_path`, `catalog`, `schema` |
| `azure_blob`, `adls` | `account`, `container`, `prefix` |
| `s3` | `endpoint` (https), `bucket`, `region`, `prefix`, `role_arn` |
| `http_api` | `base_urls` (https), `auth_style` (bearer, header or none), `header`, `token_scope` (with `entra_token`) |

`ca_bundle` names a CA bundle from the package registries' catalogue. It must exist
when the source is saved, and its certificates go into the trust store of every
igloo with the source attached.

### The data networks

The global setting `data.allowed_cidrs` (environment `DATA_ALLOWED_CIDRS`) lists the
networks a source given by IP address may be in. It is empty by default, which
allows no address, so name the data networks before adding the first source. Host
names are checked when igloos connect. Sources reached over HTTPS through the
egress proxy (Snowflake, Databricks, Azure storage, HTTP APIs) are not firewall
rules, so the setting does not apply to them.

### Export and import

Data sources are part of configuration export and import (§13.4): each is
`data-sources/<slug>.yaml` in a bundle, and **Export as YAML**
(`GET /api/admin/data-sources/{slug}/export`, `config.export`) gives one
source's file. Owners appear by UPN, the steward by group slug, the service
account by its secret's name only. An igloo's configuration file lists
the sources attached to it under `data`. See
[Configuration export and import](config-export.md).

## Asking for access

People see the sources they may use or ask for at `GET /api/data-sources`. When a
policy rule for a source needs approval, they ask with a reason and the number of
days (up to the rule's limit). Any owner of the source approves for the owners;
when the rule also needs the manager, the person's manager decides too, and a
person without a manager cannot ask until one is set. The requester never
decides their own request, and one denial ends it. Deciding needs a recent
sign-in.

An approved request becomes a grant that ends after the days asked. It also stops
counting as soon as no policy rule would let the person ask for it again, so
removing a policy removes the access it gave.

Several grants for one source add up: the widest mode counts, and grants with the same
sign-in open the folders of each. A later one never takes away what an earlier one gave.

## Who has access, and direct grants

`GET /api/data-sources/{slug}/access` lists everyone who may use a source now and
how: through a policy rule that needs no approval, through an approved request, or
through an owner's direct grant, with the person's igloos it is attached to, the
last credential issued to them and the bytes of the last 30 days. Owners, the
steward group and admins who read policies can see it.

The **data access report** (`GET /api/admin/data-access-report`, permission
`data.report.read`, held by auditors and compliance) is the same list for every
source at once: one row per person and way, with mode, sign-in, how it was
obtained (policy and group, or grant and approvers), expiry, last credential,
bytes in the last 30 days and igloos attached. Filter it by `owner`,
`classification` and `environment`; `format=csv` downloads it for a spreadsheet.
Each run is audited (`data.report`). In the web app it is **Admin → Data sources →
Access report**, grouped by source, with the same filters and **Download CSV**.

When a source has **Owners can grant directly** on, its owners can give a person
access without a policy (`POST /api/data-sources/{slug}/grants`) for up to a year,
with a reason that goes in the audit log. Owners cannot grant themselves access.
Owners and data catalogue admins revoke grants with
`DELETE /api/data-sources/{slug}/grants/{id}`.

An [access review](../user-guide.md) over everything also lists every data access
grant in force, for another of the source's owners to keep or remove (the admins
when the only owner holds it). Removing one revokes the grant. A review limited to
groups does not list them.

## Test connection

`POST /api/admin/data-sources/{slug}/test` connects to each of the source's
network targets from Iglu, the same path igloo traffic takes, and runs a cheap
handshake for its type: a Postgres SSLRequest, the MySQL greeting, a SQL Server
prelogin, an SMB 3 negotiate, a TLS handshake for HTTPS sources, or an S3
HEAD bucket. Other types are checked for TCP reachability. It reports, per
target, whether it answered, how long it took and what went wrong. Addresses
outside the data networks are never tried.

Send `{"sign_in": true}` to also sign in with the source's service
credential, fetched from the broker as the owner `iglu-connection-test` (it
shows in the credential issuance log under that name). Postgres sources sign
in, S3 sources sign a HEAD bucket request, and HTTP APIs send the credential to
the base URL. Other types are reported as skipped, which does not fail the
test.

## Attaching data to igloos

People attach sources to their own igloos, in the new-igloo dialog or on the
igloo page's Data section. Iglu checks each one against their policy rules and grants and
the igloo's settings: a rule's conditions (templates, network access, file
download, command audit, hours, how many igloos) must all be met. The Data section
shows each attachment as attached, blocked (with the reason), outside its hours,
or expired. Hours windows are read in the **Display time zone** setting
(`IGLU_DISPLAY_TZ`).

For a drive it also shows the folder, `/mnt/drives/<slug>`, and the space left
on it as the node sees it (an upgraded `iglu-hostd`). On a running igloo its owner can press **Test** beside an attached source. The
igloo then tries it as the person would, with the delivered files and their
credential from the broker: `SELECT 1`, a directory listing or a HEAD request.
It is audited as `data.test`; the credential's issue is audited as usual. It
needs a template built from this version.

When a window ends, the reconcile loop removes the source's firewall rules, the
igloo drops its cached credentials, and the broker issues none until the window
opens again. The igloo's owner is told 15 minutes before the end, once a day. A
drive stays bound, since a bind mount cannot leave a running igloo, but its
folder under `/mnt/drives` is covered by an empty read-only folder until the
window opens (`suspend_mount`). An igloo started outside the window still gets
the drive, closed, so it opens with the window and needs no restart. The cover
holds against the igloo's `dev` user; an igloo with **sudo** on could lift it
from inside, so give drives with hours windows to policies with sudo off.

In the dialog, each source shows its environment (PROD in red) and, once
ticked, any condition the igloo's settings miss, with a button that changes
the setting to meet it. A source that needs approval shows **Ask for access**
instead: the request goes to its owners (and the person's manager when the
rule says so). Asked from an igloo's page, it attaches there once approved. Owners
and managers decide on the **Requests** page, where people also follow their
own requests and can withdraw one still open.

## Personal sign-ins

A source that allows `user_password` uses each person's own account. People
set it in **Profile → Data credentials**: Iglu seals the password with its
keyring and never shows it again, to them or to admins. Unticking **Keep it
for later sessions** keeps it for that browser session only: it is deleted
when the session ends (sign-out, revocation or the session clean-up) and is not
issued after the session expires. So that every Iglu server can issue it, it is
held sealed in a Postgres table of its own that is unlogged: it is never
written to the WAL, so it is in no WAL archive, base backup or replica, and it
is emptied after a database crash or failover (people then enter it again). A
`pg_dump` does include unlogged tables: pass `--no-unlogged-table-data` if you
take one. The audit log records that a sign-in was stored or deleted, never the
user name or password.

## Credentials for igloos

Tools in an igloo ask Iglu's data broker for a source's credential each time.
The broker checks again that the igloo is running, its owner can sign in, the
source is attached and the policy still allows it, and allows 120 credentials
an hour per igloo. Every issuance is audited (`data_credential.issue`) with
the source, mode, auth mode and purpose, never the value.

| Auth mode | What the igloo gets |
|---|---|
| `service` | The secret in the store: a JSON object with `username` and `password` (or `token`, or `access_key_id` and `secret_access_key`), or a plain value, which is the password (the token for `http_api`). |
| `service` on `s3` with `role_arn` | Temporary credentials from STS `AssumeRole`, one hour, with the session named after the owner's sign-in name. Iglu calls STS with the source's service account if it names one, else with `IGLU_DATA_AWS_ACCESS_KEY_ID` and `IGLU_DATA_AWS_SECRET_ACCESS_KEY`. The role's trust policy must allow that key. In read mode Iglu adds a session policy that only lists the bucket and reads objects under `prefix`, so the store must honour session policies (AWS and MinIO do). Make the read service account read-only too. |
| `user_password` | The person's own sign-in from Profile → Data credentials. |
| `entra_token` | A Microsoft access token for the source's resource that acts as the person, valid up to an hour. Azure SQL, Azure storage and Databricks use their standard scopes; Snowflake and APIs use `token_scope`. Iglu's app registration needs delegated permission (and consent) for each resource. |
| `anonymous` | Nothing. |

`entra_token` needs [Microsoft sign-in](sign-in-microsoft.md). Where that is not set up, the source
editor does not offer it for new sources, and a source that has no other way in shows **Needs a
Microsoft account** and cannot be attached. Sources that allow several ways go on with the others.

Inside the igloo, people use the helpers the templates ship:

```sh
iglu-data env trades-uat -- sqlcmd -S "$IGLU_DATA_TRADES_UAT_HOST" -d "$IGLU_DATA_TRADES_UAT_DATABASE"
aws --profile iglu-research-bucket s3 ls s3://research   # credential_process calls iglu-data
```

```python
import iglu_data
conn = iglu_data.connect("trades-uat")   # pyodbc, psycopg, PyMySQL, boto3, Snowflake, Databricks
df = iglu_data.read("refdata", "select * from currencies")
```

`iglu-data` asks the broker through the agent's local socket (group `dev`),
and the agent adds the igloo's token, which only root can read. It keeps the
answer in `/run/iglu/data/<source>.env` (tmpfs, 0600, the `dev` user) until
five minutes before it expires, so tokens are fetched again before they run
out; detaching a source deletes its cached credential at once.

## How attached data reaches an igloo

Every minute, and at once when an attachment, a grant or a source changes, the reconcile
loop checks each attachment again and opens the igloo's firewall to the source's
servers: one outgoing rule per address and port, marked `iglu:<igloo>:data-<slug>`. Host
names are resolved and looked up again every five minutes. A name that does not resolve,
or an address outside the **data networks**, opens nothing: the Data section shows the
attachment as an error with the reason. When access ends (detached, expired, a rule or
condition gone, outside its hours, or the source disabled) the rule goes at once, or
within a minute when only time has passed, and the owner is told. Connections already
open are ended through `iglu-hostd` on the igloo's node (see
[iglu-hostd](iglu-hostd.md#connecting-iglu)); without it they last until they close. An
igloo whose agent does not answer still loses the rule and its drives; only its
connection files wait until the agent answers again.

Sources reached over HTTPS (Snowflake, Databricks, Azure storage, HTTPS
APIs) open no firewall rule: the igloo's egress proxy allows their hosts in
every network mode, and lets them answer with an internal address only inside
the data networks. Iglu also keeps its own entries of the cluster IPSet
`iglu_services`, which the igloo gateway forwards to: give its token the rights
([`IGLU_DATA=1 scripts/create-proxmox-role.sh`](proxmox.md#create-the-api-token)) and leave
entries marked `iglu:data` to Iglu.

Within a minute of an attach or detach, and after a reset or restore puts an
older disk back, the igloo's agent also rewrites its
connection files, which never hold a password or token:

| Type | In the igloo |
|---|---|
| SQL Server, PostgreSQL, MySQL, generic ODBC | ODBC data source `IGLU_<SLUG>` in `/etc/odbc.ini` |
| PostgreSQL | `[<slug>]` in `/etc/iglu/data/pg_service.conf` (`PGSERVICEFILE`) |
| MySQL | `/etc/mysql/conf.d/iglu-<slug>.cnf` |
| Oracle | `IGLU_<SLUG>` in `/etc/iglu/data/oracle/tnsnames.ora` (`TNS_ADMIN`). In a [Windows igloo](windows-igloos.md#data) also an ODBC data source of that name |
| S3 | AWS profile `iglu-<slug>` in `/etc/iglu/data/aws-config`, credentials through `iglu-data` |
| Snowflake, Databricks, Azure storage | `~/.iglu/data/<slug>.json` |
| Every type | `IGLU_DATA_<SLUG>_*` variables in `/etc/profile.d/iglu-data.sh`, and a section in `~/data/README.md` |

### Encryption to databases

These files, and `iglu_data`, apply the source's own encryption setting and check
certificates against the igloo's trust store, which holds the firm's CA bundles. A
connection that does not meet the setting fails instead of falling back:

| Setting | ODBC and the `mysql` and `psql` commands | `iglu_data` (`connect`, `engine`, `read`) |
|---|---|---|
| PostgreSQL `verify-full`, `verify-ca`, `require` | As named. | As named. |
| MySQL `VERIFY_IDENTITY` | Checks the certificate and the host name. | The same. |
| MySQL `VERIFY_CA` | Checks the host name too: the MariaDB clients in the templates cannot check one without the other. | Checks the certificate only. |
| MySQL `REQUIRED` | Encrypts without checking the certificate, and goes on **without encryption** when the server offers none. | Encrypts without checking the certificate; refuses a server that offers none. |

So prefer `VERIFY_IDENTITY`, the default. `iglu_data.url()` gives a URL for tools that
need one, but PyMySQL 1.0 follows it to a MySQL server without encryption; use
`iglu_data.engine()` where you can. SQL Server follows `encrypt`. The Oracle entry is
plain TCP, so turn on Oracle's native network encryption at the server.

The README marks PROD, confidential and restricted sources and shows how to
connect. Shared drives are listed there and mounted at the next restart.

## Activity

Iglu records, per igloo, data source and hour, the connections and the bytes each
way (§8.7). Proxied sources (HTTPS APIs, S3, Blob, Snowflake, Databricks) are
counted by the egress proxy; sources reached directly (databases) are counted by
the igloo gateway's counters, which Iglu reads through iglu-hostd every minute
([network](network.md)). Drives are not counted per igloo: the node mounts them,
so the traffic is the node's and may serve several igloos at once. Hourly rows are kept 25 months,
for metering and the data access report.

By default the gateway gives every igloo one address towards your services
(`IGLU_EGRESS_SNAT_IP`), so a database sees one client. To let DBAs match their
own audit logs (SQL Server Audit, pgaudit) to Iglu's broker log by address and
time, turn `network.snat_per_igloo` off and route the igloo subnet in your network
([network](network.md)); every igloo then shows its own address. Either way, turn on the database's own auditing for
confidential and restricted sources: Iglu sees bytes, not queries.

## Network drives

A container cannot mount SMB or NFS drives itself, so the Proxmox node does it
through [iglu-hostd](iglu-hostd.md), and Proxmox binds the mount into the
igloo at `/mnt/drives/<slug>` (spec §8.5). Before each start Iglu:

1. mounts each attached drive on the igloo's node: one shared mount per
   source and mode (`/srv/iglu/drives/shared/<slug>/<ro|rw>`) for a service
   account, or the igloo's own mount (`/srv/iglu/drives/igloo-<id>/<slug>`)
   for a person's own sign-in, so the file server applies their rights;
2. hands iglu-hostd the sign-in as a credentials file it drops as soon as the
   mount has been tried, and records the issuance with the purpose `mount`;
3. sets the container's drive mount points (`ro=1` for read, `backup=0`,
   `replicate=0`) and removes the ones of drives no longer attached.

A rule or grant that names subpaths gets one mount per subpath, at
`/mnt/drives/<slug>/<subpath>`; with none, the source's allowed subpaths are
mounted; with neither, the whole share. A drive that cannot be mounted (a
missing personal sign-in, a refused password, an unreachable server) is left
out, the igloo still starts, and its Data section says why until the next
start. Proxmox applies mount points only at a start, so a drive attached while
the igloo runs says it appears at the next start; one detached stays until
then. The igloo's own mounts are unmounted when it stops. Drive traffic goes
from the node, not the igloo, so drives open no igloo firewall rule: the nodes
must reach the file servers on TCP 445 (SMB) or 2049 (NFS).

Every minute Iglu asks each node with running igloos for its drive mounts, and
iglu-hostd checks each one still answers (a file-system call with a 5 second
limit). An igloo whose drive stops answering shows **Drive unavailable** in its
Data section; after 10 minutes the source's owners get an
`alert.drive_unavailable` notice, once per outage. A host mount no running
igloo has bound for 5 minutes is unmounted, unless an igloo that attaches the
drive is starting on that node; the next start mounts it again.

[Virtual machine igloos](vm-igloos.md#what-else-is-different) mount SMB drives
themselves, from the igloo's own address, so there the igloo's firewall opens port 445 of
the file server and the nodes play no part. They have no NFS. [Windows igloos](windows-igloos.md#data)
connect SMB drives as `Z:`, `Y:` and so on.

Files copied from a drive into the igloo leave it through the download
workflow and its checks like any other file: the download level is the control
for that path. The policy field **Download from drives**
(`data.download_from_drives`) is for Iglu's own file viewer and download panel.
Without it they refuse drives. With it they show a **Network drives** folder, and
a file taken from there goes through the same download approval and checks.
Published sites are built from the work folder only, so they never include a
drive.
