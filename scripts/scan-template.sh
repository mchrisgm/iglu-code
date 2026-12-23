#!/bin/sh
# Scans an igloo template's files for known vulnerabilities (spec §12.7).
#
#   scripts/scan-template.sh VMID
#       Prints the JSON report for template VMID, a container or a virtual
#       machine. Give it to iglu-admin template import-scan on the Iglu host.
#   scripts/scan-template.sh --all COMMAND...
#       Scans every template in /etc/iglu/templates.list (build-template.sh
#       adds each build) and every virtual machine template on this node
#       ("iglu-admin template build" names them in their notes), and pipes each
#       report to COMMAND followed by "--id ID --version VERSION". For the
#       nightly rescan, COMMAND is usually: ssh iglu-scans@<iglu host> (see
#       docs/admin/templates.md).
#
# Runs as root on the Proxmox node that holds the template. Uses trivy if it
# is installed, otherwise grype; SCANNER=trivy or SCANNER=grype chooses.
set -eu

die() { echo "scan-template: $*" >&2; exit 1; }
LIST=/etc/iglu/templates.list
[ $# -ge 1 ] || die "usage: $0 VMID | --all COMMAND..."
[ "$(id -u)" -eq 0 ] || die "run it as root on the Proxmox node"

scanner=${SCANNER:-}
if [ -z "$scanner" ]; then
	if command -v trivy >/dev/null 2>&1; then scanner=trivy; elif command -v grype >/dev/null 2>&1; then scanner=grype; fi
fi
case $scanner in trivy | grype) command -v "$scanner" >/dev/null 2>&1 || die "$scanner is not installed" ;; *) die "install trivy or grype on this node" ;; esac

# report ROOT prints the report for the files under ROOT.
report() {
	if [ "$scanner" = trivy ]; then
		trivy rootfs --quiet --scanners vuln --skip-version-check --format json "$1"
	else
		grype "dir:$1" -o json -q
	fi
}

# scan VMID prints the report for one template, mounting its disk read-only
# for the scan and unmounting it whatever happens.
scan() {
	case $1 in '' | *[!0-9]*) die "VMID must be a number" ;; esac
	if qm config "$1" >/dev/null 2>&1; then
		scan_vm "$1"
		return
	fi
	out=$(pct mount "$1") || die "cannot mount container $1"
	root=$(printf '%s\n' "$out" | sed -n "s/.* in '\(.*\)'.*/\1/p")
	[ -n "$root" ] || root=/var/lib/lxc/$1/rootfs
	status=0
	report "$root" || status=$?
	pct unmount "$1"
	return $status
}

# scan_vm VMID does the same for a virtual machine's largest partition, which is
# the system's: with UEFI another one comes first. Only a template's: an igloo's
# owner could have made a file system that attacks the node's kernel. qemu-nbd
# reads every kind of storage Proxmox has.
scan_vm() {
	qm config "$1" | grep -q '^template: 1$' || die "$1 is not a template"
	disk=$(qm config "$1" | sed -n 's/^scsi0: \([^,]*\).*/\1/p')
	path=$(pvesm path "$disk") || die "cannot find the disk of $1"
	case $path in
		*.qcow2) format=qcow2 ;;
		/dev/*) [ -e "$path" ] || lvchange -ay -K "${path#/dev/}" # LVM keeps a template's disk switched off
			format=raw ;;
		*) format=raw ;;
	esac
	modprobe nbd max_part=8
	nbd=
	for d in /sys/block/nbd*; do
		[ ! -d "$d" ] || [ -e "$d/pid" ] || { nbd=/dev/${d##*/}; break; }
	done
	[ -n "$nbd" ] || die "no /dev/nbd device is free"
	qemu-nbd --read-only --format="$format" --connect="$nbd" "$path"
	root=$(mktemp -d)
	i=0
	until [ -b "${nbd}p1" ] || [ $i -eq 20 ]; do
		i=$((i + 1))
		sleep 0.5
	done
	status=0
	part=$(lsblk -bnrpo SIZE,TYPE,NAME "$nbd" | sort -n | awk '$2 == "part" { p = $3 } END { print p }')
	system=$(blkid -o value -s TYPE "$part") || true
	options=noload folder=$root
	[ "$system" != ntfs ] || system=ntfs3 options=nodev folder="$root/Program Files" # Windows; its own patches are not files a scanner knows
	if mount -t "$system" -o "ro,$options,nodev,nosuid,noexec" "$part" "$root"; then
		report "$folder" || status=$?
		umount "$root"
	else
		status=1
	fi
	qemu-nbd --disconnect "$nbd" >/dev/null
	rmdir "$root"
	return $status
}

# templates prints the vmid, template id and version of each template.
templates() {
	[ ! -r "$LIST" ] || cat "$LIST"
	qm list 2>/dev/null | awk 'NR > 1 { print $1 }' | while read -r vmid; do
		qm config "$vmid" | grep -q '^template: 1$' || continue # a clone keeps the notes until Iglu writes its own
		qm config "$vmid" | sed -n "s/^description: Iglu template \([a-z0-9-]*\) \([0-9A-Za-z.+-]*\) (.*/$vmid \1 \2/p"
	done
}

if [ "$1" != --all ]; then
	[ $# -eq 1 ] || die "usage: $0 VMID | --all COMMAND..."
	scan "$1"
	exit
fi
shift
[ $# -ge 1 ] || die "--all needs the command that imports each report"
todo=$(templates)
[ -n "$todo" ] || die "no templates: $LIST, which build-template.sh writes, is missing, and no virtual machine here is one"
failed=0
# Read the list on its own descriptor, so the import command cannot eat it.
while read -r vmid id version <&3; do
	[ -n "$vmid" ] || continue
	if ! pct config "$vmid" >/dev/null 2>&1 && ! qm config "$vmid" >/dev/null 2>&1; then
		echo "scan-template: $vmid ($id $version) is gone; skipping" >&2
		continue
	fi
	if scan "$vmid" | "$@" --id "$id" --version "$version"; then
		echo "scan-template: scanned $id $version ($vmid)" >&2
	else
		echo "scan-template: $id $version ($vmid) failed" >&2
		failed=1
	fi
done 3<<TODO
$todo
TODO
exit $failed
