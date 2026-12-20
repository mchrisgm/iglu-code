#!/bin/sh
# Scans an igloo template's files for known vulnerabilities (spec §12.7).
#
#   scripts/scan-template.sh VMID
#       Prints the JSON report for container VMID. Give it to
#       iglu-admin template import-scan on the Iglu host.
#   scripts/scan-template.sh --all COMMAND...
#       Scans every template in /etc/iglu/templates.list (build-template.sh
#       adds each build) and pipes each report to COMMAND followed by
#       "--id ID --version VERSION". For the nightly rescan, COMMAND is
#       usually: ssh iglu-scans@<iglu host> (see docs/admin/templates.md).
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

# scan VMID prints the report for one container, mounting its disk read-only
# for the scan and unmounting it whatever happens.
scan() {
	case $1 in '' | *[!0-9]*) die "VMID must be a number" ;; esac
	out=$(pct mount "$1") || die "cannot mount container $1"
	root=$(printf '%s\n' "$out" | sed -n "s/.* in '\(.*\)'.*/\1/p")
	[ -n "$root" ] || root=/var/lib/lxc/$1/rootfs
	status=0
	if [ "$scanner" = trivy ]; then
		trivy rootfs --quiet --scanners vuln --skip-version-check --format json "$root" || status=$?
	else
		grype "dir:$root" -o json -q || status=$?
	fi
	pct unmount "$1"
	return $status
}

if [ "$1" != --all ]; then
	[ $# -eq 1 ] || die "usage: $0 VMID | --all COMMAND..."
	scan "$1"
	exit
fi
shift
[ $# -ge 1 ] || die "--all needs the command that imports each report"
[ -r "$LIST" ] || die "no $LIST; build-template.sh writes it"
failed=0
# Read the list on its own descriptor, so the import command cannot eat it.
while read -r vmid id version <&3; do
	[ -n "$vmid" ] || continue
	if ! pct config "$vmid" >/dev/null 2>&1; then
		echo "scan-template: container $vmid ($id $version) is gone; skipping" >&2
		continue
	fi
	if scan "$vmid" | "$@" --id "$id" --version "$version"; then
		echo "scan-template: scanned $id $version ($vmid)" >&2
	else
		echo "scan-template: $id $version ($vmid) failed" >&2
		failed=1
	fi
done 3<"$LIST"
exit $failed
