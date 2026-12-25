#!/bin/sh
# Sets Iglu up on a real Proxmox VE as one person at home does, from the install
# script to an igloo that opens in the browser, and takes it away again, for
# `make test-proxmox-home` (home spec §57.5, criterion 12).
#
#   deploy/test-proxmox/home.sh FOLDER
#
# It needs what node.sh needs, and Chromium for Playwright.
set -eu

[ $# -eq 1 ] || { echo "usage: $0 FOLDER" >&2; exit 1; }
HERE=$(cd "$(dirname "$0")" && pwd)
FOLDER=$1
INSTALL="iglu-code-main/scripts/install-home.sh --yes"

die() { echo "home: $*" >&2; exit 1; }
step() { echo; echo "=== $(date +%T) $*"; }
pve() { ssh -q -i "$FOLDER/id" -p 2022 -o UserKnownHostsFile="$FOLDER/known_hosts" root@127.0.0.1 "$@"; }
trouble() {
	status=$?
	[ -z "$neighbour" ] || kill "$neighbour" 2>/dev/null || true
	[ $status != 0 ] || return 0
	# shellcheck disable=SC2016 # for the node's shell
	pve 'tail -n 60 /etc/iglu/home/install.log; pct list; qm list; systemctl --failed --no-pager
		id=$(cat /etc/iglu/home/iglu) && pct exec $id -- sh -c "systemctl --failed --no-pager; journalctl -b -u iglu-server -u unbound -n 60 --no-pager"' >&2 || true
}

neighbour=""
sudo "$HERE/node.sh" bare "$FOLDER"
trap trouble EXIT

step "installing Iglu from what GitHub would give out"
git -C "$HERE/../.." archive --format=tar.gz --prefix=iglu-code-main/ HEAD | pve "tar -xz"
pve "$INSTALL --backup-storage local" | tee "$FOLDER/install.txt"
grep -q '^Everything is ready' "$FOLDER/install.txt" || die "the install script did not finish"
link=$(sed -n 's/^ *\(http:.*#code=.*\)$/\1/p' "$FOLDER/install.txt" | head -n 1)

step "setting it up in the browser, up to an igloo in VS Code"
ssh -q -f -N -D 127.0.0.1:1080 -i "$FOLDER/id" -p 2022 -o UserKnownHostsFile="$FOLDER/known_hosts" -o ExitOnForwardFailure=yes root@127.0.0.1
node "$HERE/home.mjs" "$link" "$FOLDER/screen.png"

step "what the igloo reaches"
igloo=$(pve "basename -s .conf \$(grep -lE '^tags:.*\biglu\b' /etc/pve/lxc/*.conf)")
inside() { pve "pct exec $igloo -- su - dev -c '$1'"; }
inside "curl -fsS -o /dev/null --max-time 20 https://pypi.org/simple/pip/" || die "the igloo does not reach the internet"
# 10.0.2.2 is this computer, as the node sees it: another one in the home network.
python3 -m http.server 8099 --bind 127.0.0.1 --directory "$HERE" >/dev/null 2>&1 &
neighbour=$!
pve "curl -fsS -o /dev/null --retry 5 --retry-connrefused http://10.0.2.2:8099/" || die "the node does not reach its neighbour, so nothing shows whether the igloo does"
apart() {
	inside true || die "the igloo does not answer"
	for place in https://10.77.0.1:8006 https://10.0.2.15:8006 http://10.0.2.2:8099; do
		if inside "curl -ksS -o /dev/null --max-time 5 --noproxy \"*\" $place"; then die "the igloo reaches $place"; fi
		if inside "curl -kfsS -o /dev/null --max-time 5 $place"; then die "the igloo reaches $place through Iglu"; fi
	done
}
apart

step "installing it again, which changes nothing"
state() { pve "pct list; pct config $igloo; cat /etc/iglu/home/template /etc/iglu/gateway.nft /etc/pve/firewall/cluster.fw; md5sum /etc/iglu/home/token"; }
before=$(state)
pve "$INSTALL" | tee "$FOLDER/install.txt"
grep -q '^Everything is ready' "$FOLDER/install.txt" || die "the second run did not finish"
[ "$(state)" = "$before" ] || die "the second run changed something: $(state)"

step "taking it away, first with an igloo and then without"
pve "$INSTALL --uninstall"
pve "pct status $igloo" | grep -q running || die "the igloo went too"
apart
pve "pct stop $igloo && pct destroy $igloo --purge && $INSTALL --uninstall"
left=$(pve "pct list | tail -n +2; pveum user list | grep iglu@pve; pveum pool list | grep iglu; pveum role list | grep Iglu; ip -br link | grep vmbr1; ls -d /etc/iglu/home /etc/iglu-hostd /usr/local/sbin/iglu-hostd; grep -i iglu /etc/pve/firewall/cluster.fw; systemctl list-unit-files | grep iglu; nft list tables | grep iglu" 2>/dev/null || true)
[ -z "$left" ] || die "this is left of Iglu: $left"
echo "Nothing is left."
