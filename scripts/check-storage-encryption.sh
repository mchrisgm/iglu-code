#!/bin/sh
# Says whether the storage igloos and Iglu use is encrypted at rest, as JSON
# (spec §18). Run it as root.
#
#   scripts/check-storage-encryption.sh [--storage ID]... [--path FOLDER]...
#       --storage is a Proxmox storage, so run it on the node that has it.
#       --path is a folder of this machine, such as Iglu's download staging
#       folder on the host Iglu runs on.
#
# Without arguments it checks the storages in PVE_STORAGE and
# PVE_ARCHIVE_STORAGE, the folders in ENCRYPTED_PATHS (separated by colons),
# and /srv/iglu/drives where it exists. To give Iglu the result:
#
#   scripts/check-storage-encryption.sh | ssh iglu iglu-admin storage import-check
#
# iglu-hostd runs this same script on each node that has it, so a node with
# iglu-hostd needs no cron job. docs/admin/storage-encryption.md has the rest.
#
# What counts as encrypted: a ZFS dataset with native encryption and no
# unencrypted dataset under it; a volume group, a ZFS pool or a file system
# whose every disk is an open LUKS device; and a Proxmox Backup Server storage
# with a client-side encryption key. Anything else is reported as not
# encrypted, with the reason.
set -eu
export LC_ALL=C PATH="$PATH:/usr/sbin:/sbin"

PVE=${IGLU_CHECK_PVE:-/etc/pve}
SYS=${IGLU_CHECK_SYS:-/sys/class/block}
DRIVES=${IGLU_CHECK_DRIVES:-/srv/iglu/drives}

die() { echo "check-storage-encryption: $*" >&2; exit 2; }

# Every check below prints one line, ENCRYPTED|CIPHER|KEYS LOADED|DETAIL, and
# runs in a subshell, so its variables are its own.
yes() { printf 'true|%s|%s|%s\n' "$1" "$2" "$3"; }
no() { printf 'false||false|%s\n' "$1"; }

# device NAME: a block device by its kernel name. It is encrypted when it is
# an open LUKS device, or when everything it is made of is.
device() (
	case $(cat "$SYS/$1/dm/uuid" 2>/dev/null) in
	CRYPT-LUKS*)
		name=$(cat "$SYS/$1/dm/name")
		cipher=$(cryptsetup status "$name" | sed -n 's/^ *cipher: *//p')
		case $cipher in
		"" | *null*) no "the LUKS device $name does not encrypt" ;;
		*) yes "$cipher" true "LUKS device $name" ;;
		esac
		exit
		;;
	esac
	found=
	for part in "$SYS/$1"/slaves/*; do
		[ -e "$part" ] || continue
		found=$(device "$(basename "$part")")
		case $found in true*) ;; *) break ;; esac
	done
	if [ -n "$found" ]; then echo "$found"; else no "/dev/$1 is not encrypted"; fi
)

# devices /dev/...: all of them must be encrypted.
devices() (
	found=$(no "its disks cannot be listed")
	for dev; do
		found=$(device "$(basename "$(readlink -f "$dev")")")
		case $found in true*) ;; *) break ;; esac
	done
	echo "$found"
)

# dataset POOL[/NAME]: a ZFS dataset (zfsprops(7)).
dataset() (
	encryption=$(zfs get -H -o value encryption "$1" 2>/dev/null) || { no "the ZFS dataset $1 is not there"; exit; }
	if [ "$encryption" = off ]; then
		# shellcheck disable=SC2046 # one word per disk
		found=$(devices $(zpool status -P "${1%%/*}" | awk '$1 ~ "^/dev/" { print $1 }'))
		case $found in true*) echo "$found" ;; *) no "ZFS dataset $1 is not encrypted" ;; esac
		exit
	fi
	open=$(zfs get -rH -t filesystem,volume -o value encryption "$1" | grep -cx off || true)
	[ "$open" = 0 ] || { no "datasets under $1 that are not encrypted: $open"; exit; }
	keys=false
	[ "$(zfs get -H -o value keystatus "$1")" != available ] || keys=true
	yes "$encryption" "$keys" "ZFS dataset $1"
)

# group NAME: an LVM volume group, thin or not.
group() (
	disks=$(vgs --noheadings -o pv_name "$1" 2>/dev/null) || {
		no "the volume group $1 is not there; if it is on LUKS, it may still be locked"
		exit
	}
	# shellcheck disable=SC2086 # one word per disk
	devices $disks
)

# folder PATH: the file system that holds it.
folder() (
	[ -d "$1" ] || { no "$1 is not a folder on this machine"; exit; }
	mounted=$(findmnt -vnro FSTYPE,SOURCE -T "$1") || { no "the file system of $1 cannot be found"; exit; }
	kind=${mounted%% *} source=${mounted#* }
	case $kind:$source in
	zfs:*) dataset "$source" ;;
	btrfs:*) no "a btrfs file system cannot be checked: it may span more disks" ;;
	*:/dev/*) devices "$source" ;;
	*) no "a $kind file system cannot be checked from this machine" ;;
	esac
)

# setting STORAGE KEY: what /etc/pve/storage.cfg says; KEY type is its kind.
setting() {
	awk -v id="$1" -v key="$2" '
		/^[a-z]+:[ \t]/ { on = $2 == id; if (on && key == "type") { sub(/:$/, "", $1); print $1; exit } next }
		on && $1 == key { sub(/^[ \t]*[^ \t]+[ \t]*/, ""); print; exit }' "$PVE/storage.cfg" 2>/dev/null || true
}

# storage ID: a Proxmox storage.
storage() (
	type=$(setting "$1" type)
	case $type in
	"") no "Proxmox has no storage of this name" ;;
	zfspool) dataset "$(setting "$1" pool)" ;;
	lvmthin | lvm) group "$(setting "$1" vgname)" ;;
	dir | btrfs) folder "$(setting "$1" path)" ;;
	pbs)
		if [ -n "$(setting "$1" encryption-key)" ] && [ -s "$PVE/priv/storage/$1.enc" ]; then
			yes aes-256-gcm true "client-side encryption"
		else
			no "client-side encryption is off"
		fi
		;;
	*) no "a storage of type $type cannot be checked from the node" ;;
	esac
)

# text VALUE: a JSON string.
text() { printf '"%s"' "$(printf '%s' "$1" | tr -d '\000-\037' | sed 's/[\\"]/\\&/g')"; }

# result LINE: the JSON fields of what a check printed.
result() {
	rest=$1
	encrypted=${rest%%|*} rest=${rest#*|}
	cipher=${rest%%|*} rest=${rest#*|}
	printf '"encrypted":%s,"cipher":%s,"keys_loaded":%s,"detail":%s' "$encrypted" "$(text "$cipher")" "${rest%%|*}" "$(text "${rest#*|}")"
}

STORAGES='' PATHS=''
add_storage() {
	case $1 in "" | *[!A-Za-z0-9._-]*) die "$1 is not a Proxmox storage name" ;; esac
	nodes=$(setting "$1" nodes)
	case ",$nodes," in ",," | *",$NODE,"*) ;; *) return 0 ;; esac # only other nodes have it
	STORAGES="$STORAGES${STORAGES:+,}{\"id\":\"$1\",\"type\":$(text "$(setting "$1" type)"),$(result "$(storage "$1")")}"
}
add_path() {
	case $1 in /*) ;; *) die "$1 is not an absolute path" ;; esac
	# Iglu writes this file in its own folders. It proves that the folder
	# checked here is the one Iglu uses, whatever each of them calls it.
	marker=$(head -c 64 "$1/.iglu-volume" 2>/dev/null | tr -d '\n' || true)
	[ ${#marker} = 32 ] || marker=
	case $marker in *[!0-9a-f]*) marker= ;; esac
	PATHS="$PATHS${PATHS:+,}{\"path\":$(text "$1"),\"marker\":\"$marker\",$(result "$(folder "$1")")}"
}

NODE=$(uname -n)
NODE=${NODE%%.*}
if [ $# = 0 ]; then
	for id in ${PVE_STORAGE:-} ${PVE_ARCHIVE_STORAGE:-}; do add_storage "$id"; done
	set -f
	old=$IFS IFS=:
	for path in ${ENCRYPTED_PATHS:-}; do IFS=$old; add_path "$path"; done
	IFS=$old
	[ ! -d "$DRIVES" ] || add_path "$DRIVES"
fi
while [ $# -gt 0 ]; do
	[ $# -ge 2 ] || die "$1 needs a value"
	case $1 in
	--storage) add_storage "$2" ;;
	--path) add_path "$2" ;;
	*) die "usage: $0 [--storage ID]... [--path FOLDER]..." ;;
	esac
	shift 2
done
printf '{"version":1,"node":%s,"checked_at":"%s","storages":[%s],"paths":[%s]}\n' \
	"$(text "$NODE")" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$STORAGES" "$PATHS"
