#!/bin/sh
# Creates the Proxmox user, role and API token Iglu uses (spec §12.1, §31).
# Run it once as root on any node of the cluster:
#   [IGLU_DATA=1] [IGLU_HA=1] [DRILL_POOL=iglu-drill] scripts/create-proxmox-role.sh [pool] [storage] [bridge] [backup storage] [archive storage] [export storage]
# It prints the token secret once; put it in Iglu's environment as
# IGLU_PVE_TOKEN_SECRET and set cluster.pve_token_id to iglu@pve!iglu.
set -eu

POOL=${1:-iglu}
STORAGE=${2:-local-zfs}
BRIDGE=${3:-vmbr1}
BACKUP=${4:-}
ARCHIVE=${5:-}
EXPORTS=${6:-}
DRILL_POOL=${DRILL_POOL:-iglu-drill}
ROLE=IgluProvisioner
PRIVS="VM.Allocate VM.Clone VM.Audit VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Backup Datastore.AllocateSpace Datastore.Audit SDN.Use"

pveum pool add "$POOL" -comment "Iglu igloos" 2>/dev/null || true
pveum role add "$ROLE" -privs "$PRIVS" 2>/dev/null || pveum role modify "$ROLE" -privs "$PRIVS"
pveum user add iglu@pve -comment "Iglu" 2>/dev/null || true

# Privileges reach the token only through these paths: the igloo pool (its
# containers and templates), the igloo storage and the igloo bridge.
pveum acl modify "/pool/$POOL" -user iglu@pve -role "$ROLE"
pveum acl modify "/storage/$STORAGE" -user iglu@pve -role "$ROLE"
pveum acl modify "/sdn/zones/localnetwork/$BRIDGE" -user iglu@pve -role "$ROLE"

# Igloo backups (spec §15.3): reading and restoring backups needs the backup
# storage, and Proxmox checks Sys.Modify on "/" alone (not propagated) to manage
# the cluster's backup jobs.
if [ -n "$BACKUP" ]; then
  pveum acl modify "/storage/$BACKUP" -user iglu@pve -role "$ROLE"
  pveum role add IgluBackupJobs -privs "Sys.Modify" 2>/dev/null || pveum role modify IgluBackupJobs -privs "Sys.Modify"
  pveum acl modify / -user iglu@pve -role IgluBackupJobs -propagate 0
  # Restore drills (spec §15.3) restore into a pool of their own: dr.drill_pool.
  pveum pool add "$DRILL_POOL" -comment "Iglu restore drills" 2>/dev/null || true
  pveum acl modify "/pool/$DRILL_POOL" -user iglu@pve -role "$ROLE"
fi

# The cold archive (spec §12.8): once an igloo's container is gone, Proxmox
# checks Datastore.Allocate on the storage to list, restore or delete its
# backup. That covers every backup there, so use a storage for archives only.
# Full exports (spec §25.3) outlive their igloos too, on a storage of their own.
for KEPT in "$ARCHIVE" "$EXPORTS"; do
  [ -n "$KEPT" ] || continue
  ARCHIVE_PRIVS="Datastore.Allocate Datastore.AllocateSpace Datastore.Audit"
  pveum role add IgluArchive -privs "$ARCHIVE_PRIVS" 2>/dev/null || pveum role modify IgluArchive -privs "$ARCHIVE_PRIVS"
  pveum acl modify "/storage/$KEPT" -user iglu@pve -role IgluArchive
done

# Automatic recovery (spec §15.3, ha.auto_recover): Proxmox checks Sys.Audit
# on "/" to list HA resources and Sys.Console on "/" to add or remove them.
# Not propagated, it opens no node's shell, but it lets the token put any
# guest of the cluster under HA or take it off, so it is granted only when
# asked for; manual Recover does not need it.
if [ "${IGLU_HA:-}" = 1 ]; then
  pveum role add IgluHA -privs "Sys.Audit Sys.Console" 2>/dev/null || pveum role modify IgluHA -privs "Sys.Audit Sys.Console"
  pveum acl modify / -user iglu@pve -role IgluHA -propagate 0
fi

# Data sources reached directly (spec §7.2, §8.6): Proxmox checks Sys.Audit on
# "/" to read the cluster's IPSets and Sys.Modify on "/" to change them. Not
# propagated, it reaches no node, but it covers the whole cluster firewall, so
# it is granted only when asked for.
if [ "${IGLU_DATA:-}" = 1 ]; then
  pveum role add IgluDataSources -privs "Sys.Audit Sys.Modify" 2>/dev/null || pveum role modify IgluDataSources -privs "Sys.Audit Sys.Modify"
  pveum acl modify / -user iglu@pve -role IgluDataSources -propagate 0
fi

# privsep 0: the token has exactly the user's privileges above. Run again (to
# add a privilege a later release needs), the role and grants above are
# updated and the token and its secret stay as they are.
pveum user token add iglu@pve iglu -privsep 0 -comment "Iglu server" ||
  echo "No new token was made; pveum's reason is above. If iglu@pve!iglu already exists, its secret is unchanged and the role and grants are up to date." >&2
