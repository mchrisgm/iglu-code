#!/bin/sh
# Installs a real Proxmox VE, with nobody at the keyboard, in a virtual machine
# on this computer and leaves it running, for `make test-proxmox`.
#
#   sudo deploy/test-proxmox/node.sh up FOLDER
#   sudo deploy/test-proxmox/node.sh down FOLDER
#
# It needs KVM, QEMU, socat and Docker, 10 GB of memory and 25 GB of disk. This
# computer is the Iglu host: it holds 10.77.0.2 on the igloos' network, and the
# node holds 10.77.0.1. FOLDER gets the node's disk, the SSH key (id) and what
# the screen showed if the installer got stuck (screen.png).
set -eu

ISO=proxmox-ve_9.3-1.iso
ISO_SHA256=cc4fc97b9ac3a5712ad5b665195753571923a18e11f5c2ebb113fdc29a50bd36
ASSISTANT=proxmox-auto-install-assistant_9.2.9_amd64.deb
ASSISTANT_SHA256=ceb1a220ec03d5287f2826fffaa963543bec830fbccaa2eafd0a5d4304de5b75
IGLOO_NIC=52:54:00:77:00:02

die() { echo "node: $*" >&2; exit 1; }
[ $# -eq 2 ] || die "usage: $0 up|down FOLDER"
HERE=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$2"
cd "$2"

stop() {
	[ ! -s qemu.pid ] || kill "$(cat qemu.pid)" 2>/dev/null || true
	ip link delete iglu0 2>/dev/null || true
}
# machine starts the virtual machine: its first network card reaches the internet
# through this computer, with DHCP, and its second is the igloos' network.
machine() {
	qemu-system-x86_64 -accel kvm -cpu host -smp 4 -m 8192 -display none -daemonize -pidfile qemu.pid \
		-monitor unix:monitor,server,nowait -serial file:serial.log \
		-drive file=disk.qcow2,if=virtio,cache=unsafe,discard=unmap \
		-nic user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:2222-:22 \
		-nic "tap,ifname=iglu0,script=no,downscript=no,model=virtio-net-pci,mac=$IGLOO_NIC" "$@"
}
node() { ssh -q -i id -p 2222 -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=known_hosts -o ConnectTimeout=5 root@127.0.0.1 "$@"; }

case $1 in
down) stop; exit ;;
up) ;;
*) die "usage: $0 up|down FOLDER" ;;
esac

[ -w /dev/kvm ] || die "this computer has no /dev/kvm"
stop
rm -f id id.pub known_hosts qemu.pid
ip tuntap add iglu0 mode tap
ip address add 10.77.0.2/22 dev iglu0
ip link set iglu0 up

# fetch URL SHA256 FILE downloads URL to FILE, unless it is there, and checks it.
fetch() {
	[ -f "$3" ] || curl -fsSL --retry 3 -o "$3" "$1"
	echo "$2  $3" | sha256sum -c --quiet - || die "$1 does not match its pinned SHA-256"
}
fetch "https://enterprise.proxmox.com/iso/$ISO" "$ISO_SHA256" "$ISO"
fetch "http://download.proxmox.com/debian/pve/dists/trixie/pve-no-subscription/binary-amd64/$ASSISTANT" "$ASSISTANT_SHA256" "$ASSISTANT"

ssh-keygen -q -t ed25519 -N '' -C iglu-test -f id
sed "s|@KEY@|$(cat id.pub)|" "$HERE/answer.toml" >answer.toml
docker run --rm -v "$PWD:/work" -w /work docker.io/library/debian:trixie-slim sh -ec "
	apt-get update -qq && apt-get install -y -qq ./$ASSISTANT >/dev/null
	proxmox-auto-install-assistant prepare-iso $ISO --fetch-from iso --answer-file answer.toml --output unattended.iso"

echo "installing Proxmox VE"
qemu-img create -q -f qcow2 disk.qcow2 60G
machine -cdrom unattended.iso -boot d
i=0
while kill -0 "$(cat qemu.pid 2>/dev/null)" 2>/dev/null; do
	i=$((i + 1))
	[ $i -lt 180 ] || {
		echo "screendump -f png screen.png" | socat - UNIX-CONNECT:monitor >/dev/null
		die "the installer did not finish in 15 minutes; screen.png has what it shows"
	}
	sleep 5
done
rm -f unattended.iso

echo "starting it"
machine
i=0
until node true; do
	i=$((i + 1))
	[ $i -lt 60 ] || {
		echo "screendump -f png screen.png" | socat - UNIX-CONNECT:monitor >/dev/null
		die "the node does not answer on SSH; screen.png has what it shows"
	}
	sleep 5
done

# The igloos' bridge. Proxmox's paid repositories need a subscription.
node sh -es "$IGLOO_NIC" <<'NODE'
rm -f /etc/apt/sources.list.d/pve-enterprise.sources /etc/apt/sources.list.d/ceph.sources
nic=$(ip -br link | awk -v mac="$1" '$3 == mac { print $1 }')
cat >>/etc/network/interfaces <<IF

auto vmbr1
iface vmbr1 inet static
	address 10.77.0.1/22
	bridge-ports $nic
	bridge-stp off
	bridge-fd 0
IF
ifreload -a
pveversion
pvesm status
NODE
ping -c 1 -W 5 10.77.0.1 >/dev/null || die "the node does not answer on the igloos' network"
