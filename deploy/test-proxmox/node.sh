#!/bin/sh
# Installs a real Proxmox VE, with nobody at the keyboard, in a virtual machine
# on this computer and leaves it running, for `make test-proxmox`.
#
#   sudo deploy/test-proxmox/node.sh up FOLDER
#   sudo deploy/test-proxmox/node.sh bare FOLDER    without anything of Iglu's, for home.sh
#   sudo deploy/test-proxmox/node.sh down FOLDER
#
# It needs KVM, QEMU, socat and Docker, 10 GB of memory and 25 GB of disk, and
# what `make build clients` made. This computer is the Iglu host: it holds
# 10.77.0.2 on the igloos' network, and the node holds 10.77.0.1. FOLDER gets the
# node's disk, its SSH key (id), its API's authority (ca.pem), Iglu's API token
# (token) and certificates (hostd), and what the screen showed if the installer
# got stuck (screen.png).
set -eu

ISO=proxmox-ve_9.3-1.iso
ISO_SHA256=cc4fc97b9ac3a5712ad5b665195753571923a18e11f5c2ebb113fdc29a50bd36
ASSISTANT=proxmox-auto-install-assistant_9.2.9_amd64.deb
ASSISTANT_SHA256=ceb1a220ec03d5287f2826fffaa963543bec830fbccaa2eafd0a5d4304de5b75
IGLOO_NIC=52:54:00:77:00:02
NODE=10.0.2.15 # what QEMU's DHCP gives first, and the installer then keeps

die() { echo "node: $*" >&2; exit 1; }
[ $# -eq 2 ] || die "usage: $0 up|bare|down FOLDER"
HERE=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$2"
cd "$2"

stop() {
	[ ! -s qemu.pid ] || kill "$(cat qemu.pid)" 2>/dev/null || true
	ip link delete iglu0 2>/dev/null || true
}
# machine DHCP [QEMU options] starts the virtual machine. Its first network card
# reaches the internet through this computer, which gives out addresses from DHCP
# on and answers for the node's SSH, API and iglu-hostd. Its second is the igloos'
# network.
machine() {
	dhcp=$1
	shift
	qemu-system-x86_64 -accel kvm -cpu host -smp 4 -m 8192 -display none -daemonize -pidfile qemu.pid \
		-monitor unix:monitor,server,nowait -serial file:serial.log \
		-drive file=disk.qcow2,if=virtio,cache=unsafe,discard=unmap \
		-nic "user,model=virtio-net-pci,dhcpstart=$dhcp,hostfwd=tcp:127.0.0.1:2022-$NODE:22,hostfwd=tcp:127.0.0.1:8006-$NODE:8006,hostfwd=tcp:127.0.0.1:8790-$NODE:8790" \
		-nic "tap,ifname=iglu0,script=no,downscript=no,model=virtio-net-pci,mac=$IGLOO_NIC" "$@"
}
node() { ssh -q -i id -p 2022 -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=known_hosts -o ConnectTimeout=5 root@127.0.0.1 "$@"; }
# await COMMAND... waits for the node: until COMMAND works, for 5 minutes at most.
await() {
	i=0
	until "$@"; do
		i=$((i + 1))
		[ $i -lt 60 ] || {
			echo "screendump -f png screen.png" | socat - UNIX-CONNECT:monitor >/dev/null
			node "systemctl --failed --no-pager; journalctl -b --no-pager -n 60" >&2 || true
			die "the node is not ready; screen.png has what it shows"
		}
		sleep 5
	done
}

case $1 in
down) stop; exit ;;
up | bare) ;;
*) die "usage: $0 up|bare|down FOLDER" ;;
esac

[ -w /dev/kvm ] || die "this computer has no /dev/kvm"
stop
rm -rf id id.pub known_hosts qemu.pid hostd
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
machine "$NODE" -cdrom unattended.iso -boot d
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
machine 10.0.2.50 # the node has its address for good, and containers ask for one
await node true
if [ "$1" = bare ]; then
	chown -R "${SUDO_UID:-0}" .
	exit
fi

# From here on it is what docs/admin asks an admin to do on a node: the igloos'
# bridge, the resolver and the gateway (network.md), Iglu's token (proxmox.md),
# iglu-hostd (iglu-hostd.md) and Landlock (collaboration.md). Proxmox's paid
# repositories need a subscription.
echo "setting it up"
ROOT=$HERE/../..
sh "$ROOT/scripts/install-hostd.sh" ca hostd
sh "$ROOT/scripts/install-hostd.sh" node hostd pve 127.0.0.1
tar -C "$ROOT" -cz bin/iglu-agent bin/iglu-data bin/iglu-hostd bin/clients clients/iglu_data deploy scripts | node "mkdir -p iglu && tar -C iglu -xz"
tar -c hostd/ca.crt hostd/pve.crt hostd/pve.key | node "tar -C iglu -x"
node sh -es "$IGLOO_NIC" "$NODE" <<'SETUP'
{ # read to the end first: what runs here may read the rest otherwise
cd iglu
trap '[ $? = 0 ] || { ip -br addr; journalctl -b --no-pager -n 60; } >&2' EXIT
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

export DEBIAN_FRONTEND=noninteractive
i=0
until apt-get update -qq; do # the node looks for updates right after its start, and holds the lock for that long
	i=$((i + 1))
	[ $i -lt 30 ]
	sleep 5
done
apt-get install -y -qq unbound cifs-utils nfs-common conntrack >/dev/null
cp deploy/unbound-igloo.conf /etc/unbound/unbound.conf.d/iglu.conf
: >/etc/unbound/iglu-names.conf
unbound-checkconf
sed -i 's|^profile unbound |abi <abi/3.0>,\n&|' /etc/apparmor.d/usr.sbin.unbound
apparmor_parser -r /etc/apparmor.d/usr.sbin.unbound
systemctl reset-failed unbound # its package tried to start it too often without that line
systemctl restart unbound
systemctl is-active unbound
install -D -m 0644 deploy/igloo-gateway.nft /etc/nftables.d/iglu-gateway.nft
echo 'include "/etc/nftables.d/*.nft"' >>/etc/nftables.conf
systemctl enable --now nftables

# The test turns the firewall on. 10.0.2.2 is this machine, as the node sees it.
cat >/etc/pve/firewall/cluster.fw <<'FW'
[RULES]
IN ACCEPT -source 10.0.2.2 -p tcp -dport 22,8006,8790
IN ACCEPT -source 10.77.0.0/22 -dest 10.77.0.1 -p udp -dport 53
IN ACCEPT -source 10.77.0.0/22 -dest 10.77.0.1 -p tcp -dport 53
FW

pvesm set local --content backup,iso,vztmpl
scripts/create-proxmox-role.sh iglu local-zfs vmbr1 local >token
scripts/install-hostd.sh install hostd pve "$2" bin/iglu-hostd
pveam update >/dev/null
pveam download local "$(pveam available --section system | awk '/debian-12-standard_.*_amd64[.]/ { print $2 }')" >/dev/null
sed -i 's/^GRUB_CMDLINE_LINUX_DEFAULT="/&lsm=landlock,lockdown,yama,integrity,apparmor /' /etc/default/grub
update-grub
pveversion
pvesm status
exit
}
SETUP
node "grep -oE '[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}' iglu/token" >token
node cat /etc/pve/pve-root-ca.pem >ca.pem

echo "restarting it" # for Landlock, and because what the guides set up must outlive that
node reboot || true
ready() {
	node "grep -q landlock /sys/kernel/security/lsm && pvesh get /version && for unit in pveproxy iglu-hostd unbound nftables; do systemctl is-active \$unit || exit 1; done" >/dev/null 2>&1
}
await ready
chown -R "${SUDO_UID:-0}" .
