#!/bin/sh
# Sets Iglu up on a Proxmox VE server at home, up to the link that opens its
# setup assistant (home spec §56).
#
#   scripts/install-home.sh [--yes] [--storage NAME] [--backup-storage NAME]
#   scripts/install-home.sh --uninstall [--yes]
#
# Run it as root on the Proxmox server, from a copy of this repository. It says
# what it will do and asks first; --yes answers that. Run it again to go on after
# a failure, and from a newer copy to update Iglu.
#
# Igloos' disks go to the storage with the most room that can hold save points,
# or to --storage. Their nightly backups go to the first storage for backups that
# is not Proxmox's own "local", or to --backup-storage.
#
# docs/admin/home.md walks through it. What it made is noted in /etc/iglu/home,
# in one file for each thing.
set -eu
umask 022

HERE=$(cd "$(dirname "$0")/.." && pwd)
STATE=/etc/iglu/home
LOG=$STATE/install.log
BACKUPS=/var/lib/iglu/backups # Iglu's own, which outlive its container
HOME_NET=10.77.0.0/22         # the igloos'; Iglu is 10.77.0.2 there and this server 10.77.0.1
POOL=iglu

die() { echo "install-home: $*" >&2; exit 1; }
say() { echo; echo "==> $*"; }
kept() { cat "$STATE/$1" 2>/dev/null || true; }
keep() { printf '%s\n' "$2" >"$STATE/$1"; }
# quietly COMMAND... keeps what a long step prints for when it fails.
quietly() {
	"$@" >>"$LOG" 2>&1 || {
		tail -n 25 "$LOG" >&2
		die "that did not work: $LOG has all of it. Run this script again to go on from here."
	}
}
# is ID NAME says whether ID is the container NAME that this script made.
is() { [ -n "$1" ] && pct config "$1" 2>/dev/null | grep -qx "hostname: $2"; }
agree() {
	[ "$YES" = 0 ] || return 0
	[ -t 0 ] || die "nobody is there to answer; --yes agrees to all of this"
	printf '%s [y/N] ' "$1"
	read -r answer
	case $answer in y | Y | yes | Yes) ;; *) die "nothing was changed" ;; esac
}
# Changes to the network that wait for the owner would take effect with this script's.
nothing_waits() { [ ! -e /etc/network/interfaces.new ] || die "this server has changes to its network that wait for you: apply or revert them first, under $NODE, System, Network"; }
# igloos lists the containers and virtual machines that Iglu made for its owner.
igloos() { grep -lE '^tags:.*\biglu\b' /etc/pve/lxc/*.conf /etc/pve/qemu-server/*.conf 2>/dev/null || true; }

YES=0 UNINSTALL=0 STORAGE="" BACKUP_STORAGE=""
while [ $# -gt 0 ]; do
	case $1 in
	--yes) YES=1 ;;
	--uninstall) UNINSTALL=1 ;;
	--storage | --backup-storage)
		[ $# -ge 2 ] || die "$1 needs the name of a storage"
		if [ "$1" = --storage ]; then STORAGE=$2; else BACKUP_STORAGE=$2; fi
		shift
		;;
	*) die "usage: $0 [--yes] [--storage NAME] [--backup-storage NAME] | --uninstall [--yes]" ;;
	esac
	shift
done

[ "$(id -u)" -eq 0 ] || die "run it as root"
command -v pveversion >/dev/null 2>&1 || die "this is not a Proxmox VE server. Without one, docs/admin/home.md says how to start Iglu and look around"
PVE=$(pveversion | sed -n 's|^pve-manager/\([0-9.]*\).*|\1|p')
[ "${PVE%%.*}" -ge 9 ] || die "Iglu needs Proxmox VE 9 or newer, and this is $PVE"
NODE=$(basename "$(readlink -f /etc/pve/local)")

uninstall() {
	[ -d "$STATE" ] || die "this script did not install Iglu here"
	left=$(igloos) bridge=$(kept bridge)
	[ -n "$left" ] || [ -z "$bridge" ] || nothing_waits
	echo "This takes Iglu away from this server: its container with all that Iglu knows,"
	echo "its token, iglu-hostd, the templates and the network for igloos."
	if [ -n "$left" ]; then
		echo
		echo "Your igloos stay, with their network, but without Iglu they reach nothing on it:"
		# shellcheck disable=SC2086 # one path for each word
		sed -s -n '/^\[/,$!s/^\(hostname\|name\): /  /p' $left
		echo "Another Iglu can take them over from a backup of this one, and only from that. Run this"
		echo "again once they are deleted, and their network goes too."
	fi
	echo
	echo "The backups in $BACKUPS stay, and so does Proxmox's firewall as it is now."
	agree "Take Iglu away?"

	for name in iglu iglu-build; do
		id=$(kept "$name")
		if is "$id" "$name"; then
			pct stop "$id" 2>/dev/null || true
			pct destroy "$id" --purge
		fi
	done
	# The last template may be half made, and is in no list then.
	{ echo "$(kept template) data-plus"; awk '{ print $1, $2 }' /etc/iglu/templates.list 2>/dev/null || true; } | while read -r id name; do
		if is "$id" "iglu-$name"; then
			pct stop "$id" >/dev/null 2>&1 </dev/null || true
			pct destroy "$id" --purge </dev/null
		fi
	done
	rm -f /etc/iglu/templates.list

	systemctl disable --now iglu-hostd 2>/dev/null || true
	rm -rf /etc/systemd/system/iglu-hostd.service /etc/iglu-hostd /usr/local/sbin/iglu-hostd

	pvesh get /cluster/firewall/rules --output-format json |
		perl -MJSON -0777 -ne 'print "$_\n" for sort { $b <=> $a } map { $_->{pos} } grep { ($_->{comment} // "") eq "Iglu at home" } @{decode_json($_)}' |
		while read -r pos; do pvesh delete "/cluster/firewall/rules/$pos" </dev/null; done
	pveum user delete iglu@pve 2>/dev/null || true
	for role in IgluProvisioner IgluNodes IgluBackupJobs IgluArchive IgluGPU IgluDataSources; do
		pveum role delete "$role" 2>/dev/null || true
	done
	pveum pool delete iglu-drill 2>/dev/null || true

	if [ -n "$left" ]; then
		# The gateway goes on keeping them away from the home network and this server.
		find "$STATE" -mindepth 1 -maxdepth 1 ! -name bridge -exec rm -rf {} +
	else
		systemctl disable --now iglu-gateway 2>/dev/null || true
		rm -f /etc/systemd/system/iglu-gateway.service /etc/iglu/gateway.nft
		pveum pool delete "$POOL" 2>/dev/null || true
		for set in iglu_infra iglu_services; do pvesh delete "/cluster/firewall/ipset/$set" --force 1 2>/dev/null || true; done
		if [ -n "$bridge" ] && grep -qsw "iface $bridge" /etc/network/interfaces; then
			pvesh delete "/nodes/$NODE/network/$bridge"
			pvesh set "/nodes/$NODE/network"
		fi
		rm -rf "$STATE"
	fi
	systemctl daemon-reload
	echo
	echo "Iglu is gone from this server."
}
if [ "$UNINSTALL" = 1 ]; then
	uninstall
	exit
fi

# What this server has.

[ "$(dpkg --print-architecture)" = amd64 ] || die "Iglu needs a server with an Intel or AMD processor"
[ "$(find /etc/pve/nodes -mindepth 1 -maxdepth 1 | wc -l)" -eq 1 ] || die "this server is in a cluster. This script is for a single one; docs/admin/installing.md has the way for a cluster"
[ -e "$HERE/deploy/home/setup.sh" ] || die "run it from a copy of Iglu's repository"
[ "$(awk '/^MemTotal/ { print int($2 / 1024 / 1024 + 0.5) }' /proc/meminfo)" -ge 8 ] || die "Iglu and one igloo need 8 GB of memory"

LAN=$(ip -4 route show default | sed -n 's/.* dev \([^ ]*\).*/\1/p' | head -n 1)
[ -d "/sys/class/net/$LAN/bridge" ] || die "the way to the internet is not a bridge such as vmbr0, so containers cannot use it (docs/admin/home.md)"
HOME_LAN=$(ip -4 route show dev "$LAN" proto kernel scope link | awk '{ print $1; exit }')

fits() { pvesm status --content rootdir | awk 'NR > 1 && $3 == "active" && $2 ~ /^(zfspool|lvmthin|rbd)$/ { print $6, $1 }' | sort -rn; }
STORAGE=${STORAGE:-$(kept storage)}
STORAGE=${STORAGE:-$(fits | awk 'NR == 1 { print $2 }')}
[ -n "$STORAGE" ] || die "igloos need a storage that can hold save points, and this server has none: ZFS, LVM-thin or Ceph RBD"
FREE=$(fits | awk -v name="$STORAGE" '$2 == name { print int($1 / 1024 / 1024) }')
[ -n "$FREE" ] || die "$STORAGE cannot hold save points. These can: $(fits | awk '{ printf "%s ", $2 }')"
pvesm status --content vztmpl | awk '$1 == "local" && $3 == "active" { found = 1 } END { exit !found }' || die "let the storage local hold container templates first: Datacenter, Storage, local, Content"

BACKUP_STORAGE=${BACKUP_STORAGE:-$(kept backup-storage)}
BACKUP_STORAGE=${BACKUP_STORAGE:-$(pvesm status --content backup | awk 'NR > 1 && $3 == "active" && $1 != "local" { print $1; exit }')}
[ -z "$BACKUP_STORAGE" ] || pvesm status --content backup | grep -q "^$BACKUP_STORAGE " || die "$BACKUP_STORAGE is not a storage for backups"

source_tar() {
	tar -C "$HERE" --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner --exclude=./.git --exclude=./bin --exclude=node_modules \
		--exclude=./internal/webui/dist --exclude=./docs/screenshots -c .
}
# Programs that were made from another state of this copy are made again. Those
# that came with the copy, or that somebody built in it, are used as they are.
SOURCE=$(source_tar | sha256sum | cut -d ' ' -f 1)
BUILD=1
if [ -x "$HERE/bin/iglu-server" ] && [ -r "$HERE/bin/clients/iglu.vsix" ] && [ "$(cat "$HERE/bin/.source" 2>/dev/null || echo "$SOURCE")" = "$SOURCE" ]; then BUILD=0; fi

firewall_on() { grep -qsE '^enable: *[1-9]' /etc/pve/firewall/cluster.fw; }
# asleep lists what the owner's own rules would begin to do to this server.
asleep() {
	cat /etc/pve/firewall/cluster.fw "/etc/pve/nodes/$NODE/host.fw" 2>/dev/null |
		awk '/^\[/ { on = tolower($1) ~ /^\[(rules|options)\]/ } on && /^(IN|OUT|FORWARD|GROUP)[ \t]|^policy_(out|forward): *(DROP|REJECT)/ { print "      " $0 }'
}

# What will happen.

if [ -d "$STATE" ] && is "$(kept iglu)" iglu; then
	echo "Iglu is on this server already, in the container $(kept iglu). This goes on where an earlier run"
	echo "stopped, and brings Iglu to the state of this copy. Igloos keep running."
	agree "Go on?"
else
	BRIDGE=$(kept bridge)
	if [ ! -d "$STATE" ]; then
		if pvesh get "/pools/$POOL" >/dev/null 2>&1 || [ -e /etc/iglu-hostd ]; then
			die "this server has parts of an Iglu that somebody set up by hand. docs/admin/home.md says how to go on with it"
		fi
	fi
	if [ -z "$BRIDGE" ]; then
		[ -z "$(ip -4 route show to match "$HOME_NET" | grep -v '^default')$(ip -4 route show to root "$HOME_NET")" ] || die "this server uses addresses in $HOME_NET already, which igloos need for themselves"
		nothing_waits
		n=1
		while [ -e "/sys/class/net/vmbr$n" ] || grep -qsw "vmbr$n" /etc/network/interfaces; do n=$((n + 1)); done
		BRIDGE=vmbr$n
	fi
	[ "$FREE" -ge 40 ] || die "$STORAGE has $FREE GB left, and this needs 40"

	echo "This sets Iglu up on $NODE (Proxmox VE $PVE), for you and your home network. It will:"
	echo
	[ $BUILD = 0 ] || echo "  - build Iglu from this copy, in a container that is deleted afterwards"
	echo "  - make a network for igloos: the bridge $BRIDGE with $HOME_NET, apart from yours"
	if ! firewall_on; then
		echo "  - turn on Proxmox's firewall, which keeps igloos apart"
		rules=$(asleep)
		if [ -z "$rules" ]; then
			echo "    All that reaches this server today still does"
		else
			echo "    NOTE: these rules for the server itself did nothing until now, and will. Make sure"
			echo "    that they let you in:"
			echo "$rules"
		fi
		guests=$(grep -lsE '^enable: *[1-9]' /etc/pve/firewall/[0-9]*.fw | sed 's|.*/\(.*\)\.fw|\1|' | tr '\n' ' ')
		[ -z "$guests" ] || echo "    NOTE: these have firewall rules that did nothing until now, and will: $guests"
	fi
	echo "  - make a user in Proxmox, iglu@pve, that can manage igloos and not your other guests"
	echo "  - install iglu-hostd, Iglu's helper on this server, and the package conntrack"
	echo "  - make a container for Iglu and its database, with an address from your router"
	echo "  - make a template that your igloos are copied from"
	echo
	echo "Disks go to $STORAGE, which has $FREE GB left."
	if [ -n "$BACKUP_STORAGE" ]; then
		echo "Nightly backups of igloos go to $BACKUP_STORAGE. Iglu can then read and delete every backup"
		echo "there, your other guests' too. If you don't want that, name another with --backup-storage."
	else
		echo "There is no storage for nightly backups of igloos but this server's own disk. Add one to"
		echo "Proxmox and run this again, or choose it with --backup-storage."
	fi
	echo
	echo "It takes 15 to 40 minutes. '$0 --uninstall' takes it all away again."
	agree "Go on?"
	install -d -m 0700 /etc/iglu "$STATE"
	keep bridge "$BRIDGE"
fi
BRIDGE=$(kept bridge)
keep storage "$STORAGE"
keep backup-storage "$BACKUP_STORAGE"
date >>"$LOG"

WORK=$(mktemp -d /var/tmp/iglu-install.XXXXXX)
trap 'rm -rf "$WORK"' EXIT
cd "$HERE"

# image NAME gives the newest container image of that name, and fetches it first.
image() {
	pveam update >>"$LOG" 2>&1 || true
	name=$(pveam available --section system | awk -v name="$1" '$2 ~ "^" name "_.*_amd64[.]" { print $2 }' | sort -V | tail -n 1)
	[ -n "$name" ] || die "Proxmox offers no image $1"
	pveam list local | grep -q "/$name " || quietly pveam download local "$name"
	echo "local:vztmpl/$name"
}
# online ID waits until a container reaches the internet.
online() {
	i=0
	until pct exec "$1" -- getent hosts deb.debian.org >/dev/null 2>&1; do
		i=$((i + 1))
		[ $i -lt 60 ] || die "the container $1 does not reach the internet through $LAN. Does your router give it an address (DHCP)?"
		sleep 2
	done
}

if ! firewall_on || [ ! -e /etc/iglu/gateway.nft ]; then say "Making the network for igloos"; fi
if [ ! -e "/sys/class/net/$BRIDGE" ]; then
	# An earlier run may have stopped between the two.
	if ! grep -qsw "$BRIDGE" /etc/network/interfaces /etc/network/interfaces.new; then
		nothing_waits
		quietly pvesh create "/nodes/$NODE/network" --iface "$BRIDGE" --type bridge --cidr 10.77.0.1/22 --autostart 1 --comments "igloos (Iglu)"
	fi
	quietly pvesh set "/nodes/$NODE/network"
fi
# This server forwards for igloos what Iglu allows them, and for nobody else unless
# its owner has turned that on, which is what ip_forward says.
{
	sed -e "s/vmbr1/$BRIDGE/g" -e '/elements = { 10\.20\.0\.15 }/d' -e 's/snat ip to 10\.0\.5\.30/masquerade/' deploy/igloo-gateway.nft
	cat <<NFT

table inet iglu_gateway {
	# Of all that is on the igloos' bridge, only Iglu needs this server itself.
	chain igloos_input {
		type filter hook input priority filter; policy accept;
		ct state established,related accept
		iifname "$BRIDGE" ip saddr 10.77.0.2 accept
		iifname "$BRIDGE" counter drop
	}
NFT
	[ "$(cat /proc/sys/net/ipv4/ip_forward)" = 1 ] || cat <<NFT
	chain lan_forward {
		type filter hook forward priority filter; policy accept;
		iifname "$LAN" oifname != "$LAN" ct state new counter drop
	}
NFT
	echo "}"
} >/etc/iglu/gateway.nft
# A unit of its own, because /etc/nftables.conf begins by dropping the rules of everybody.
cat >/etc/systemd/system/iglu-gateway.service <<UNIT
[Unit]
Description=Iglu's gateway for igloos
Wants=network-online.target
After=network-online.target
Before=pve-guests.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f /etc/iglu/gateway.nft
ExecStart=/usr/sbin/sysctl -qw net.ipv4.conf.$BRIDGE.forwarding=1 net.ipv4.conf.$LAN.forwarding=1
ExecStop=/usr/sbin/nft delete table inet iglu_gateway
ExecStop=/usr/sbin/nft delete table arp iglu_gateway

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
quietly systemctl enable iglu-gateway
quietly systemctl restart iglu-gateway
grep -qs 'Iglu at home' /etc/pve/firewall/cluster.fw ||
	quietly pvesh create /cluster/firewall/rules --type in --action ACCEPT --source 10.77.0.2 --dest 10.77.0.1 --proto tcp --dport 8006,8790 --enable 1 --comment "Iglu at home"
firewall_on || quietly pvesh set /cluster/firewall/options --policy_in ACCEPT --enable 1

say "Making Iglu's user in Proxmox"
[ -n "$(kept token)" ] || pveum user token remove iglu@pve iglu >/dev/null 2>&1 || true
IGLU_DATA=1 IGLU_GPU=1 scripts/create-proxmox-role.sh "$POOL" "$STORAGE" "$BRIDGE" "$BACKUP_STORAGE" >"$WORK/role" 2>>"$LOG" || die "Iglu's user could not be made: see $LOG"
secret=$(grep -oE '[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}' "$WORK/role" || true)
[ -z "$secret" ] || (umask 077 && keep token "$secret")
[ -n "$(kept token)" ] || die "Proxmox gave no token: see $LOG"

if [ $BUILD = 1 ]; then
	say "Building Iglu (10 to 20 minutes)"
	old=$(kept iglu-build)
	if is "$old" iglu-build; then
		pct stop "$old" 2>/dev/null || true
		quietly pct destroy "$old" --purge
	fi
	from=$(image debian-13-standard)
	id=$(pvesh get /cluster/nextid)
	keep iglu-build "$id"
	quietly pct create "$id" "$from" --hostname iglu-build --unprivileged 1 --features nesting=1 --cores "$(nproc)" --memory 6144 --swap 2048 \
		--rootfs "$STORAGE:20" --net0 "name=eth0,bridge=$LAN,ip=dhcp" --description "Builds Iglu, and is deleted then (scripts/install-home.sh)"
	quietly pct start "$id"
	online "$id"
	source_tar | pct exec "$id" -- sh -c 'mkdir -p /root/iglu && tar -C /root/iglu -x'
	quietly pct exec "$id" -- sh /root/iglu/deploy/home/build.sh
	rm -rf bin
	mkdir bin
	echo unfinished >bin/.source # for a run that stops in the next line
	pct exec "$id" -- tar -C /root/iglu -c bin | tar -x --no-same-owner
	echo "$SOURCE" >bin/.source
	quietly pct stop "$id"
	quietly pct destroy "$id" --purge
	rm "$STATE/iglu-build"
fi

say "Starting iglu-hostd"
if ! openssl x509 -checkend 31536000 -noout -in "$STATE/hostd/server.crt" >/dev/null 2>&1; then
	rm -rf "$STATE/hostd"
	export DAYS=3600 # both ends are on this server, and nobody would think of new ones
	quietly scripts/install-hostd.sh ca "$STATE/hostd"
	quietly scripts/install-hostd.sh node "$STATE/hostd" server 10.77.0.1
fi
i=0
until command -v conntrack >/dev/null 2>&1; do
	i=$((i + 1))
	[ $i -lt 20 ] || die "the package conntrack cannot be installed: see $LOG"
	if [ $i -gt 1 ]; then
		# Proxmox's paid repository refuses who does not pay, and Proxmox may be
		# looking for updates itself.
		apt-get update >>"$LOG" 2>&1 || true
		sleep 3
	fi
	DEBIAN_FRONTEND=noninteractive apt-get install -y conntrack >>"$LOG" 2>&1 || true
done
quietly scripts/install-hostd.sh install "$STATE/hostd" server 10.77.0.1 bin/iglu-hostd
quietly systemctl restart iglu-hostd

# The name that Proxmox's certificate is for, and who vouches for it: Proxmox
# itself, or whoever signed the owner's own.
CA=/etc/pve/pve-root-ca.pem CERT=/etc/pve/nodes/$NODE/pve-ssl.pem
if [ -e "/etc/pve/nodes/$NODE/pveproxy-ssl.pem" ]; then CERT=/etc/pve/nodes/$NODE/pveproxy-ssl.pem CA=$CERT; fi
NAME=$(openssl x509 -in "$CERT" -noout -ext subjectAltName | grep -oE 'DNS:[^, ]+' | sed "s/^DNS://; s/^\*/$NODE/" | grep -vx localhost | head -n 1 || true)
[ -n "$NAME" ] || die "the certificate $CERT names no server, so Iglu cannot check it"
answers() { curl -fsS -o /dev/null --max-time 10 --resolve "$NAME:8006:10.77.0.1" "$@" "https://$NAME:8006/" 2>>"$LOG"; }
if answers; then CA=/dev/null; elif ! answers --cacert "$CA"; then die "Proxmox does not answer as https://$NAME:8006: see $LOG"; fi

if is "$(kept iglu)" iglu; then
	say "Updating Iglu"
else
	say "Making the container for Iglu (a few minutes)"
	from=$(image debian-13-standard)
	id=$(pvesh get /cluster/nextid)
	keep iglu "$id"
	install -d -m 0700 "$BACKUPS"
	quietly pct create "$id" "$from" --hostname iglu --unprivileged 1 --features nesting=1 --cores 2 --memory 2048 --swap 512 --rootfs "$STORAGE:16" \
		--net0 "name=eth0,bridge=$LAN,ip=dhcp" --net1 "name=eth1,bridge=$BRIDGE,ip=10.77.0.2/22" --mp0 "$BACKUPS,mp=/mnt/backups/iglu" \
		--onboot 1 --startup order=1 --description "Iglu and its database (scripts/install-home.sh)"
fi
IGLU=$(kept iglu)
pct status "$IGLU" | grep -q running || quietly pct start "$IGLU"
online "$IGLU"
random() { head -c 64 /dev/urandom | base64 | tr -dc "$1" | head -c "$2"; }
[ -n "$(kept db-password)" ] || (umask 077 && keep db-password "$(random 'a-zA-Z0-9' 40)")
[ -n "$(kept code)" ] || (umask 077 && keep code "$(random 'A-HJ-NP-Z2-9' 4)-$(random 'A-HJ-NP-Z2-9' 4)")
(
	umask 077
	mkdir -p "$WORK/iglu/hostd"
	cat >"$WORK/iglu/iglu.env" <<ENV
# Written by scripts/install-home.sh, which writes it again when it runs again.
IGLU_DATABASE_URL=postgres://iglu:$(kept db-password)@127.0.0.1:5432/iglu?sslmode=disable
IGLU_SETUP_CODE=$(kept code)

PVE_URL=https://$NAME:8006
PVE_TOKEN_ID=iglu@pve!iglu
IGLU_PVE_TOKEN_SECRET=$(kept token)
IGLU_PVE_CA="$(cat "$CA")"
PVE_STORAGE=$STORAGE
PVE_BRIDGE=$BRIDGE
IGLU_DNS=10.77.0.2
BACKUP_STORAGE=$BACKUP_STORAGE
DATA_ALLOWED_CIDRS=$HOME_LAN

IGLU_HOSTD_NODES=$NODE=10.77.0.1
IGLU_HOSTD_CA=/var/lib/iglu/hostd/ca.crt
IGLU_HOSTD_CERT=/var/lib/iglu/hostd/iglu.crt
IGLU_HOSTD_KEY=/var/lib/iglu/hostd/iglu.key

AUDIT_ARCHIVE_DIR=/var/lib/iglu/audit
IGLU_DOWNLOAD_STAGING_PATH=/var/lib/iglu/downloads
IGLU_FORENSIC_EXPORT_PATH=/var/lib/iglu/forensics
RUNTIME_STORE_DIR=/var/lib/iglu/runtimes
ENV
	cp "$STATE/db-password" bin/iglu-server bin/iglu-admin deploy/iglu-server.service deploy/unbound-igloo.conf deploy/home/setup.sh "$WORK/iglu/"
	cp "$STATE/hostd/ca.crt" "$STATE/hostd/iglu.crt" "$STATE/hostd/iglu.key" "$WORK/iglu/hostd/"
)
tar -C "$WORK/iglu" --owner=0 --group=0 -c . | pct exec "$IGLU" -- sh -c 'install -d -m 0700 /root/iglu && tar -C /root/iglu -x --no-overwrite-dir'
quietly pct exec "$IGLU" -- sh /root/iglu/setup.sh "$NAME"
# Root of the container is 100000 on this server.
chown "$((100000 + $(pct exec "$IGLU" -- id -u iglu))):$((100000 + $(pct exec "$IGLU" -- id -g iglu)))" "$BACKUPS"

ADDRESS=$(pct exec "$IGLU" -- ip -4 -o address show dev eth0 scope global | sed -n 's/.* inet \([0-9.]*\).*/\1/p' | head -n 1)
opens() {
	if curl -fsS -o /dev/null --max-time 10 "http://$ADDRESS:8787/api/first-start" 2>/dev/null; then
		echo "http://$ADDRESS:8787/set-up#code=$(kept code)"
	else
		echo "http://$ADDRESS:8787"
	fi
}
cat <<DONE

Iglu runs. Open this on a computer or phone in your home network:

    $(opens)

Keep this window open meanwhile: the template that igloos are copied from is next.
DONE

admin() { pct exec "$IGLU" -- sh -c 'set -a; . /etc/iglu/iglu.env; set +a; exec /usr/local/bin/iglu-admin "$@"' iglu-admin "$@"; }
# A template trusts one Iglu. A backup that is put back brings the identity of the
# old one, so the template is made again then.
while :; do
	admin internal-ca >"$WORK/internal-ca.pem"
	trusts=$(sha256sum <"$WORK/internal-ca.pem" | cut -d ' ' -f 1)
	agent=$(sha256sum <bin/iglu-agent | cut -d ' ' -f 1)
	id=$(kept template)
	if is "$id" iglu-data-plus && [ "$(kept template-for)" = "$trusts $agent" ]; then break; fi
	if is "$id" iglu-data-plus && [ "$(kept template-for | cut -d ' ' -f 1)" != "$trusts" ]; then
		pct stop "$id" 2>/dev/null || true
		quietly pct destroy "$id" --purge # nothing can use it
	fi

	say "Making the template (5 to 15 minutes)"
	from=$(image debian-12-standard)
	id=$(pvesh get /cluster/nextid)
	version=$(date -u +%Y.%-m.%-d-%H%M%S)
	keep template "$id"
	keep template-for ""
	VMID=$id OSTEMPLATE=$from STORAGE=$STORAGE BRIDGE=$LAN POOL=$POOL OUT=$WORK/templates IGLU_URL=https://10.77.0.2:8788 AGENT=bin/iglu-agent CA=$WORK/internal-ca.pem \
		scripts/build-template.sh data-plus "$version" >"$WORK/template.log" 2>&1 || {
		tail -n 25 "$WORK/template.log" >&2
		die "the template could not be made. Run this script again to go on from here"
	}
	pct push "$IGLU" "$WORK/templates/data-plus-$version/manifest.json" /root/iglu/manifest.json
	sed -n "/<<'KEY'\$/ { n; p; }" "$WORK/template.log" |
		quietly admin template register --id data-plus --version "$version" --vmid "$id" --name "Everything" \
			--build-id "$(sed -n 's/^Template .* is container [0-9]* (build \(.*\))\.$/\1/p' "$WORK/template.log")" --manifest /root/iglu/manifest.json \
			--description "VS Code, JupyterLab and RStudio, with Python, build tools and database clients"
	keep template-for "$trusts $agent"
done

cat <<DONE

Everything is ready. Iglu is at

    $(opens)

  - Its container is $IGLU, iglu. Have your router give it the same address for good.
  - For Iglu's own backups, enter the folder /mnt/backups/iglu under Home settings, Backups. On
    this server that is $BACKUPS.
  - If you put a backup back in the setup assistant, run this script once more afterwards: the
    template has to fit the Iglu that came back.
DONE
