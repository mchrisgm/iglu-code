#!/bin/sh
# Sets up iglu-hostd, the helper on each Proxmox node (spec §8.5), with its
# own certificate authority for mutual TLS.
#
#   scripts/install-hostd.sh ca DIR
#       Once, on a trusted machine: makes the CA (DIR/ca.key, DIR/ca.crt) and
#       Iglu's client certificate (DIR/iglu.key, DIR/iglu.crt). Keep ca.key
#       off the nodes and off the Iglu server.
#   scripts/install-hostd.sh node DIR NAME IP
#       Per node, on the same machine: makes DIR/NAME.key and DIR/NAME.crt for
#       the node's management address IP.
#   scripts/install-hostd.sh install DIR NAME IP BINARY
#       As root on the node, with DIR holding ca.crt, NAME.crt and NAME.key:
#       installs BINARY and the systemd unit and starts iglu-hostd on IP:8790.
#
# DAYS is how long the certificates of ca and node last (825).
# docs/admin/iglu-hostd.md walks through it.
set -eu

die() { echo "install-hostd: $*" >&2; exit 1; }
[ $# -ge 2 ] || die "usage: $0 ca DIR | node DIR NAME IP | install DIR NAME IP BINARY"
CMD=$1
DIR=$2
DAYS=${DAYS:-825}
umask 077

case $CMD in
ca)
	mkdir -p "$DIR"
	[ -e "$DIR/ca.key" ] && die "$DIR/ca.key exists; refusing to replace the CA"
	openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 3650 \
		-subj "/CN=iglu-hostd CA" -keyout "$DIR/ca.key" -out "$DIR/ca.crt" \
		-addext "basicConstraints=critical,CA:TRUE,pathlen:0" \
		-addext "keyUsage=critical,keyCertSign,cRLSign" 2>/dev/null
	openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
		-subj "/CN=iglu-server" -keyout "$DIR/iglu.key" -out "$DIR/iglu.csr" 2>/dev/null
	printf 'basicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=clientAuth\n' >"$DIR/iglu.ext"
	openssl x509 -req -in "$DIR/iglu.csr" -CA "$DIR/ca.crt" -CAkey "$DIR/ca.key" -CAcreateserial \
		-days "$DAYS" -extfile "$DIR/iglu.ext" -out "$DIR/iglu.crt" 2>/dev/null
	rm -f "$DIR/iglu.csr" "$DIR/iglu.ext"
	echo "CA and Iglu's client certificate are in $DIR"
	;;
node)
	[ $# -eq 4 ] || die "usage: $0 node DIR NAME IP"
	NAME=$3
	IP=$4
	case $NAME in *[!a-z0-9-]* | '') die "NAME must be lower-case letters, digits and hyphens" ;; esac
	[ -e "$DIR/ca.key" ] || die "no CA in $DIR; run '$0 ca $DIR' first"
	openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
		-subj "/CN=$NAME" -keyout "$DIR/$NAME.key" -out "$DIR/$NAME.csr" 2>/dev/null
	printf 'basicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\nsubjectAltName=IP:%s\n' "$IP" >"$DIR/$NAME.ext"
	openssl x509 -req -in "$DIR/$NAME.csr" -CA "$DIR/ca.crt" -CAkey "$DIR/ca.key" -CAcreateserial \
		-days "$DAYS" -extfile "$DIR/$NAME.ext" -out "$DIR/$NAME.crt" 2>/dev/null
	rm -f "$DIR/$NAME.csr" "$DIR/$NAME.ext"
	echo "certificate for $NAME ($IP) is in $DIR"
	;;
install)
	[ $# -eq 5 ] || die "usage: $0 install DIR NAME IP BINARY"
	NAME=$3
	IP=$4
	BIN=$5
	[ "$(id -u)" -eq 0 ] || die "install runs as root on the node"
	for f in ca.crt "$NAME.crt" "$NAME.key"; do [ -r "$DIR/$f" ] || die "$DIR/$f is missing"; done
	install -d -m 0700 /etc/iglu-hostd
	install -m 0644 "$DIR/ca.crt" /etc/iglu-hostd/ca.crt
	install -m 0644 "$DIR/$NAME.crt" /etc/iglu-hostd/hostd.crt
	install -m 0600 "$DIR/$NAME.key" /etc/iglu-hostd/hostd.key
	install -m 0755 "$BIN" /usr/local/sbin/iglu-hostd
	install -d -m 0755 /srv/iglu/drives
	# No ProtectSystem, PrivateTmp or other mount namespacing: the mounts
	# iglu-hostd makes must be seen by the host, where Proxmox bind-mounts
	# them into igloos.
	cat >/etc/systemd/system/iglu-hostd.service <<UNIT
[Unit]
Description=Iglu host helper (network drive mounts)
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/sbin/iglu-hostd -listen $IP:8790
RuntimeDirectory=iglu-hostd
RuntimeDirectoryMode=0700
NoNewPrivileges=yes
MemoryMax=4G
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
	systemctl daemon-reload
	systemctl enable --now iglu-hostd
	echo "iglu-hostd is running on $IP:8790"
	grep -q landlock /sys/kernel/security/lsm 2>/dev/null ||
		echo "Landlock is off on this node, so guests of live collaboration get no VS Code here: docs/admin/collaboration.md, step 4"
	;;
*)
	die "unknown command $CMD"
	;;
esac
