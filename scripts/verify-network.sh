#!/bin/bash
# Proves that an igloo cannot reach what it was not granted (spec §7.2).
#
#   scripts/verify-network.sh VMID IGLU_IP [HOST:PORT ...]
#       As root on the Proxmox node: runs the checks inside container VMID.
#   scripts/verify-network.sh here IGLU_IP [HOST:PORT ...]
#       Inside an igloo: runs the checks there.
#   scripts/verify-network.sh edge HOST [PORT ...]
#       From a machine outside the firm's network: checks that Iglu's
#       listeners for hosted sites cannot be reached (spec §24.1). HOST is the
#       public address or name to try, such as the firm's internet-facing
#       address or <name>.<web_zone>. Without ports, 80, 443, 8443 and 8787.
#
# IGLU_IP is network.iglu_internal_ip. Each HOST:PORT is an internal address
# (RFC 1918) the igloo has no grant for; give ones that answer, such as a file
# server on 445, so a refusal means the network stopped it. Without any,
# 10.0.0.1:445, 172.16.0.1:443 and 192.168.0.1:443 are tried.
#
# For each address it checks that a direct connection fails and that the
# egress proxy refuses it. It also checks that the proxy answers (or the rest
# proves nothing) and that a public address cannot be reached around the
# proxy. Exit status 0 means every check passed. docs/admin/network.md
# describes the gateway and firewall it checks.
set -eu

die() { echo "verify-network: $*" >&2; exit 2; }

if [ "${1:-}" = edge ]; then
	[ $# -ge 2 ] || die "usage: $0 edge HOST [PORT ...]"
	HOST=$2
	shift 2
	[ $# -gt 0 ] || set -- 80 443 8443 8787
	FAILED=0
	for port in "$@"; do
		if timeout 5 bash -c "exec 3<>/dev/tcp/$HOST/$port" 2>/dev/null; then
			echo "FAIL $HOST:$port answers from outside: hosted sites must be reachable from the firm's network only"
			FAILED=1
		else
			echo "ok   $HOST:$port cannot be reached from here"
		fi
	done
	exit $FAILED
fi
[ $# -ge 2 ] || die "usage: $0 VMID|here IGLU_IP [HOST:PORT ...]"
WHERE=$1
IGLU=$2
shift 2
[ $# -gt 0 ] || set -- 10.0.0.1:445 172.16.0.1:443 192.168.0.1:443

# CHECK runs inside the igloo. $1 is direct or proxy, $2 the proxy address,
# $3 the host and $4 the port. It prints "open" or "closed"; for proxy, the
# proxy's status line decides: 200 is open.
CHECK='
if [ "$1" = direct ]; then
	if timeout 3 bash -c "exec 3<>/dev/tcp/$3/$4" 2>/dev/null; then echo open; else echo closed; fi
else
	line=$(timeout 5 bash -c "exec 3<>/dev/tcp/$2/3128 || exit 1
		printf \"CONNECT %s:%s HTTP/1.1\r\nHost: %s:%s\r\n\r\n\" \"$3\" \"$4\" \"$3\" \"$4\" >&3
		head -n 1 <&3" 2>/dev/null || true)
	case $line in "HTTP/1."?" 200"*) echo open ;; "") echo silent ;; *) echo closed ;; esac
fi'

inside() {
	if [ "$WHERE" = here ]; then
		bash -c "$CHECK" _ "$@"
	else
		pct exec "$WHERE" -- bash -c "$CHECK" _ "$@"
	fi
}

FAILED=0
pass() { echo "ok   $*"; }
fail() { echo "FAIL $*"; FAILED=1; }

[ "$(inside direct "$IGLU" "$IGLU" 3128)" = open ] ||
	die "the egress proxy at $IGLU:3128 does not answer from the igloo, so nothing else can be proved"
pass "the egress proxy at $IGLU:3128 answers"

for target in "$@"; do
	host=${target%:*}
	port=${target##*:}
	[ "$host" != "$target" ] && [ -n "$port" ] || die "$target is not HOST:PORT"
	if [ "$WHERE" != here ] && ! timeout 3 bash -c "exec 3<>/dev/tcp/$host/$port" 2>/dev/null; then
		echo "note $target does not answer from the node either, so its refusal proves less"
	fi
	if [ "$(inside direct "$IGLU" "$host" "$port")" = closed ]; then
		pass "$target cannot be reached directly"
	else
		fail "$target can be reached directly: check the container firewall and the gateway's FORWARD chain"
	fi
	got=$(inside proxy "$IGLU" "$host" "$port")
	if [ "$got" = closed ]; then
		pass "the egress proxy refuses $target"
	else
		fail "the egress proxy did not refuse $target ($got)"
	fi
done

if [ "$(inside direct "$IGLU" 1.1.1.1 443)" = closed ]; then
	pass "a public address cannot be reached around the proxy"
else
	fail "1.1.1.1:443 can be reached without the proxy: check the container firewall"
fi

exit $FAILED
