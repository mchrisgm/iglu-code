#!/bin/sh
# Creates the Proxmox user, role and API token Iglu uses (spec §12.1, §31).
# Run it once as root on any node of the cluster:
#   [IGLU_DATA=1] [IGLU_HA=1] [IGLU_GPU=1] [DRILL_POOL=iglu-drill] scripts/create-proxmox-role.sh [pool] [storage] [bridge] [backup storage] [archive storage] [export storage]
#   TEMPLATE_BUILDER=1 [ISO_STORAGE=local] [BUILD_BRIDGE=vmbr0] scripts/create-proxmox-role.sh [pool] [storage]
# It prints the token secret once; put it in Iglu's environment as
# IGLU_PVE_TOKEN_SECRET and set cluster.pve_token_id to iglu@pve!iglu.
# With TEMPLATE_BUILDER=1 it makes only the token that builds virtual machine
# templates (spec §12.7): templates.build_token_id is then iglu-build@pve!packer,
# and its secret is for iglu-admin alone.
set -eu

POOL=${1:-iglu}
STORAGE=${2:-local-zfs}
BRIDGE=${3:-vmbr1}
BACKUP=${4:-}
ARCHIVE=${5:-}
EXPORTS=${6:-}
DRILL_POOL=${DRILL_POOL:-iglu-drill}
ROLE=IgluProvisioner
PRIVS="VM.Allocate VM.Clone VM.Audit VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Backup VM.Migrate VM.Config.Cloudinit VM.GuestAgent.Audit Datastore.AllocateSpace Datastore.Audit SDN.Use"

# Building templates takes more than running igloos does: hardware, a CD drive,
# typing on the console and putting an installer on a storage. So Packer has a
# user of its own, and the server never holds that token.
if [ "${TEMPLATE_BUILDER:-}" = 1 ]; then
  BUILD_PRIVS="VM.Allocate VM.Audit VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.CDROM VM.Config.Network VM.Config.HWType VM.Config.Options VM.Config.Cloudinit VM.PowerMgmt VM.Console VM.GuestAgent.Audit Datastore.AllocateSpace Datastore.Audit SDN.Use"
  ISO_PRIVS="Datastore.AllocateTemplate Datastore.Audit"
  pveum role add IgluTemplateBuilder -privs "$BUILD_PRIVS" 2>/dev/null || pveum role modify IgluTemplateBuilder -privs "$BUILD_PRIVS"
  pveum role add IgluTemplateISO -privs "$ISO_PRIVS" 2>/dev/null || pveum role modify IgluTemplateISO -privs "$ISO_PRIVS"
  pveum pool add "$POOL" -comment "Iglu igloos" 2>/dev/null || true
  pveum user add iglu-build@pve -comment "Iglu template builds" 2>/dev/null || true
  pveum acl modify "/pool/$POOL" -user iglu-build@pve -role IgluTemplateBuilder
  pveum acl modify "/storage/$STORAGE" -user iglu-build@pve -role IgluTemplateBuilder
  pveum acl modify "/sdn/zones/localnetwork/${BUILD_BRIDGE:-vmbr0}" -user iglu-build@pve -role IgluTemplateBuilder
  pveum acl modify "/storage/${ISO_STORAGE:-local}" -user iglu-build@pve -role IgluTemplateISO
  pveum user token add iglu-build@pve packer -privsep 0 -comment "Iglu template builds" ||
    echo "No new token was made; pveum's reason is above. If iglu-build@pve!packer already exists, its secret is unchanged and the role and grants are up to date." >&2
  exit
fi

pveum pool add "$POOL" -comment "Iglu igloos" 2>/dev/null || true
pveum role add "$ROLE" -privs "$PRIVS" 2>/dev/null || pveum role modify "$ROLE" -privs "$PRIVS"
pveum user add iglu@pve -comment "Iglu" 2>/dev/null || true

# Privileges reach the token only through these paths: the igloo pool (its
# containers and templates), the igloo storage and the igloo bridge.
pveum acl modify "/pool/$POOL" -user iglu@pve -role "$ROLE"
pveum acl modify "/storage/$STORAGE" -user iglu@pve -role "$ROLE"
pveum acl modify "/sdn/zones/localnetwork/$BRIDGE" -user iglu@pve -role "$ROLE"
# Proxmox shows how large and how busy a node is only to who may audit it, and
# Iglu places an igloo where it knows there is room (spec §15.3).
pveum role add IgluNodes -privs "Sys.Audit" 2>/dev/null || pveum role modify IgluNodes -privs "Sys.Audit"
pveum acl modify /nodes -user iglu@pve -role IgluNodes

# Igloo backups (spec §15.3): Proxmox checks Sys.Audit on "/" to list the
# cluster's backup jobs and Sys.Modify on "/" to change them (not propagated).
# The backup storage gets its role below.
if [ -n "$BACKUP" ]; then
  pveum role add IgluBackupJobs -privs "Sys.Audit Sys.Modify" 2>/dev/null || pveum role modify IgluBackupJobs -privs "Sys.Audit Sys.Modify"
  pveum acl modify / -user iglu@pve -role IgluBackupJobs -propagate 0
  # Restore drills (spec §15.3) restore into a pool of their own: dr.drill_pool.
  pveum pool add "$DRILL_POOL" -comment "Iglu restore drills" 2>/dev/null || true
  pveum acl modify "/pool/$DRILL_POOL" -user iglu@pve -role "$ROLE"
fi

# Proxmox checks Datastore.Allocate on the storage to make a backup job for it.
# It also does for the cold archive (spec §12.8), to list, restore or delete the
# backup of an igloo whose container is gone. That covers every backup there, so
# use storages of Iglu's own. Full exports (spec §25.3) outlive their igloos too.
for KEPT in "$BACKUP" "$ARCHIVE" "$EXPORTS"; do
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

# Virtual machines with a graphics card (spec §12.17): iglu-hostd puts the card
# in, as root, through a PCI mapping. Proxmox checks Mapping.Use on it when
# Iglu copies, restores or imports such a machine. The role has no
# VM.Config.HWType, so the token cannot add a device to a machine itself.
if [ "${IGLU_GPU:-}" = 1 ]; then
  pveum role add IgluGPU -privs "Mapping.Use" 2>/dev/null || pveum role modify IgluGPU -privs "Mapping.Use"
  pveum acl modify /mapping/pci -user iglu@pve -role IgluGPU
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
