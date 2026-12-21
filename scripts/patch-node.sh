#!/bin/sh
# Installs host updates on a drained Proxmox node and reboots it (spec §15.3).
#
#   scripts/patch-node.sh [--no-reboot]
#       As root on the node, after Admin → Cluster shows it in Maintenance.
#       Refuses while any container or VM on the node is running, so it never
#       restarts an igloo that a drain has not moved. Then runs
#       apt-get update and apt-get dist-upgrade, as Proxmox's upgrade
#       documentation asks, and reboots unless --no-reboot is given.
#
# When the node is back, press Return to service in Admin → Cluster.
# docs/admin/cluster.md has the whole kernel-patching runbook.
set -eu

die() { echo "patch-node: $*" >&2; exit 1; }
REBOOT=1
case ${1-} in
"") ;;
--no-reboot) REBOOT=0 ;;
*) die "usage: $0 [--no-reboot]" ;;
esac
[ "$(id -u)" = 0 ] || die "run it as root on the node"
command -v pct >/dev/null || die "pct not found: run it on a Proxmox node"

# pct list and qm list print a header, then one guest a line with its status.
running=$( { pct list; qm list 2>/dev/null || true; } | awk 'NR > 1 && / running /' )
[ -z "$running" ] || die "guests are still running here; drain the node in Admin → Cluster first:
$running"

export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get -y -o Dpkg::Options::=--force-confold dist-upgrade

if [ "$REBOOT" = 1 ]; then
	echo "patch-node: updates installed; rebooting"
	systemctl reboot
else
	echo "patch-node: updates installed; reboot when ready"
fi
