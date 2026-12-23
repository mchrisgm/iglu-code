# Upgrading Iglu

`iglu-admin upgrade` moves one Iglu server to a new release, and back when that release does not
work. The agents in the igloos and `iglu-hostd` on the nodes follow from **Admin → Upgrades**
(spec §15.4). [Which versions work together](../compatibility.md) has the rules.

You need root on the Iglu server, and a copy of the repository at the new release.

## Once: a release key

Igloos and nodes take a new program only when it is signed with the key that the program they run
was built with. Make that key once and keep it in the firm's vault, not on the Iglu server:

```sh
openssl genpkey -algorithm ed25519 -out release.pem
```

Whoever has this file can run a program as root in every igloo and on every node. If it is lost or
leaked, make a new one. Programs built with the old key do not accept the new one: build the
[templates](proxmox.md#templates-and-enrolment) again and [install iglu-hostd by
hand](iglu-hostd.md#installing-on-a-node).

Without a key Iglu works, but updates no agent and no `iglu-hostd` by itself.

## Build the release

Read [CHANGELOG.md](../../CHANGELOG.md) from your release to the new one first. Then, from a clean
checkout of the release:

```sh
git checkout v1.5.0
make clients                     # the editor extensions; needs Python 3 and R, leave it out without them
make build RELEASE_KEY=/path/to/release.pem
```

The programs are then in `bin/`, and the signed ones for igloos and nodes in `bin/release/`.

For containers, build the image and take `iglu-admin` out of it. The image's Dockerfile does not
build the editor extensions, so igloos keep the ones they have:

```sh
docker build -t iglu:v1.5.0 --build-arg IGLU_VERSION=v1.5.0 \
  --secret id=release-key,src=/path/to/release.pem .
id=$(docker create iglu:v1.5.0) && docker cp "$id:/usr/local/bin/iglu-admin" . && docker rm "$id"
```

A build needs a version, which comes from the Git tag or `IGLU_VERSION`. `iglu-admin upgrade`
refuses one without.

## Backups

Before the first server is upgraded, `iglu-admin upgrade run` takes two backups and stops if one
fails:

- **A configuration bundle.** The running server writes it to `configio.backup_path`
  ([Nightly backups](config-export.md#nightly-backups)), so set that first.
- **The database.** By default with `pg_basebackup`, from the address in `PGBACKUP_URL`, whose role
  needs `REPLICATION`, to `/var/backups/iglu` (`--backup-dir`). Write it as
  `postgres://role:password@host:5432/`; the password does not show in the process list.

Another way to back the database up goes into `IGLU_BACKUP_COMMAND`. It runs in a shell, gets a
name for the backup in `IGLU_BACKUP_NAME`, and must end with 0 only when the backup is complete.
With the database of `deploy/docker-compose.yml`:

```sh
IGLU_BACKUP_COMMAND='umask 077; mkdir -p /var/backups/iglu
docker compose --file deploy/docker-compose.yml --env-file /etc/iglu/compose.env --profile iglu \
  exec -T iglu-db pg_basebackup -U iglu -D - --format tar --wal-method fetch --checkpoint fast --gzip \
  > /var/backups/iglu/$IGLU_BACKUP_NAME.tar.gz'
```

With a managed Postgres, use its own snapshot command, such as `aws rds create-db-snapshot`
followed by `aws rds wait db-snapshot-completed`.

`--no-backup` skips both. Use it only with fresh backups at hand.

## Look first

Load the server's environment, then run the **new** release's `iglu-admin`. It changes nothing:

```sh
set -a; . /etc/iglu/iglu.env; set +a
bin/iglu-admin upgrade check
```

With Compose, the database address is not in that file:

```sh
set -a; . /etc/iglu/iglu.env; . /etc/iglu/compose.env
IGLU_DATABASE_URL="postgres://iglu:$IGLU_DB_PASSWORD@127.0.0.1:5433/iglu?sslmode=disable"
set +a
./iglu-admin upgrade check
```

It lists the release notes, the database migrations, whether the agents, templates and nodes in use
work with the release, what you must do by hand, and what is in the way. **Admin → Upgrades** shows
the same to admins who have no shell on the server. Do the steps by hand before you go on.

## Upgrade a server

With systemd, from the folder the release was built in:

```sh
bin/iglu-admin upgrade run
```

With Compose:

```sh
./iglu-admin upgrade run --compose deploy/docker-compose.yml --env-file /etc/iglu/compose.env
```

It asks before it changes anything (`--yes` skips the question). Then it

1. posts maintenance on the [status page](status-page.md), 15 minutes ahead when this is the only
   server (`--notice` changes that), which also shows in a banner in the app;
2. takes the backups;
3. installs the release, keeps the one before next to it, and starts it. The database is brought up
   to date as Iglu starts;
4. waits until `/readyz` has passed for 2 minutes in a row. Checks that failed before the upgrade do
   not count.

If that does not happen within 5 minutes, it starts the release from before again and exits with 1.
The history in **Admin → Upgrades** and the audit log (`server.upgrade`) say why. A broken SSH
connection does not stop it. After a power cut or a kill in the middle, run `rollback` as below
before you try again: it finishes going back wherever the upgrade stopped, and `run` refuses until
then.

With systemd it replaces `iglu-server` and `iglu-admin` in `/usr/local/bin` and the signed programs
in `/usr/local/share/iglu/release`, and keeps each old one with `.previous` behind its name. It does
not touch `/etc/systemd/system/iglu-server.service`: if the new release changes that file, the
changelog says so. With Compose it tags the image as `iglu`, the old one as `iglu:previous`, and
starts the service `iglu` again.

### Several servers

Run it on one server after the other. Nobody has to be told, because the others keep serving. Each
server that stops first answers `/readyz` with 503 for 20 seconds, so that the load balancer
([High availability](high-availability.md)) sends new requests elsewhere, and then finishes the
requests it has. Editors, terminals and the live console connect again by themselves.

The first server of a release takes the backups and changes the database. The others still run the
release before on it, which is what [the rules](../compatibility.md#the-database) are for.

## Go back

```sh
/usr/local/bin/iglu-admin upgrade rollback
```

With Compose, use the `iglu-admin` from the upgrade with `--compose` and `--env-file` as above. It
starts the release this server ran before its last upgrade. The database stays as it is, so nothing
done since is lost. Going back works once: afterwards there is no older release next to it. If it
fails halfway, run it again.

It is refused after a later release has taken away what the old one needs. Then the way back is
[restoring the database](platform-backups.md#restore) to the backup from before the upgrade, and
everything done since is lost from Iglu's records.

## Agents

Once every server runs the release, press **Roll out** in **Admin → Upgrades**. The agent that came
with it reaches 5% of the running igloos, at least one, then 25%, then all of them. Each stage lasts
at least `upgrades.rollout_stage_hours` (24 at first). An igloo that is stopped gets it after its
next start.

In each igloo the agent fetches the new program from Iglu, checks the signature and starts it. After
90 seconds the old one looks whether the new one answers, and puts itself back if not. In an igloo
that stops before that, it looks after the next start. An igloo counts as updated 2 minutes after it
got the new agent. Terminals, editors and jobs keep running. If
more than 2% of the igloos it reached end up without a working new agent, the rollout pauses and
[the alert](alerts.md) `agent-rollout-paused` opens. **Admin → Upgrades** lists those igloos with
the reason. **Resume** tries them again.

A rollout never goes back to an older agent: to undo a bad one, pause it and roll out the next
release. Nothing is updated while the servers run different releases.

The [editor extensions](editor-integrations.md) travel with the agent. New templates get the new
agent when they are built.

## iglu-hostd

A node gets the new `iglu-hostd` by itself while it is in maintenance, after its igloos have moved
away: [drain it](cluster.md) once after the upgrade. The old one looks after the new one as in an
igloo. **Admin → Cluster** shows each node's version, and why it does not have the new one. Iglu
tries once in each maintenance. Do it by hand, as in [Installing on a
node](iglu-hostd.md#installing-on-a-node), on

- a cluster with one node, which cannot be drained;
- a node whose `iglu-hostd` was built without a release key, or with another one. This includes
  every `iglu-hostd` from before Iglu had this page.

## Release channels

A policy puts its groups on the **stable** or the **preview** channel (`upgrades.release_channel`).
**Admin → Upgrades → Features by release channel** lists each newer feature, on or off per channel.
Off means that nobody on that channel has it, whatever their policies say. To try a feature first,
switch it off for stable and leave it on for preview.

## For developers: migrations

A migration may add tables, and columns that are nullable or have a default. To remove or rename
something, stop using it in one release and take it away in a later one, in a migration with the line

```sql
-- contract: v1.6.0
```

which names the first release that no longer used it. A test fails when a migration drops, renames
or tightens something without that line. Work that people must do by hand goes into
`releasenotes/steps.yaml`, with the release it belongs to.
