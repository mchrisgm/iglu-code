#!/bin/sh
# Builds an igloo template container on a Proxmox node (spec §12.7). Virtual
# machine templates are built with "iglu-admin template build".
#
#   scripts/build-template.sh FLAVOUR [VERSION]
#
# FLAVOUR is base, python-data, data-plus or gpu. VERSION defaults to the date
# and a build number, such as 2026.12.1. Run it as root on the node, from a copy
# of the Iglu repository, with:
#
#   IGLU_URL    the internal listener, https://<network.iglu_internal_ip>:8788
#   AGENT       the iglu-agent binary (make build puts it in bin/)
#   DATA_HELPER the iglu-data binary (default: bin/iglu-data beside AGENT)
#   CA          the internal CA certificate (iglu-admin internal-ca > iglu-internal-ca.pem)
#   CLIENTS     the editor integrations, built by make clients (default: bin/clients)
#   RUNTIMES    optional: a folder written by "iglu-admin runtimes export", whose
#               language versions are baked into the template
#
# and optionally VMID (default: the next free id), STORAGE (local-lvm),
# BRIDGE (vmbr0; the build needs the internet through it, with DHCP),
# OSTEMPLATE (default: the newest debian-12-standard in local:vztmpl),
# POOL (iglu; Iglu's token sees only what is in it), TEMPLATE_ID (default:
# FLAVOUR) and OUT (default /root/iglu-templates). The
# flavour gpu is for nodes with one version of NVIDIA's driver: GPU_DRIVER
# (default: this node's), 580 or newer (spec §12.17).
#
# It creates the container, runs deploy/template/provision.sh inside it,
# writes the package manifest and an SBOM (syft's, if syft is installed),
# turns the container into a template and prints the vmid, version, build ID
# and enrolment key, with the iglu-admin command that registers them.
# docs/admin/templates.md walks through it.
set -eu

die() { echo "build-template: $*" >&2; exit 1; }
{ [ $# -ge 1 ] && [ $# -le 2 ]; } || die "usage: $0 base|python-data|data-plus|gpu [VERSION]"
FLAVOUR=$1
case $FLAVOUR in base | python-data | data-plus | gpu) ;; *) die "FLAVOUR must be base, python-data, data-plus or gpu" ;; esac
[ "$(id -u)" -eq 0 ] || die "run it as root on the Proxmox node"
: "${IGLU_URL:?set IGLU_URL to https://<network.iglu_internal_ip>:8788}"
: "${AGENT:?set AGENT to the iglu-agent binary}"
: "${CA:?set CA to the internal CA certificate from iglu-admin internal-ca}"
case $IGLU_URL in https://*:8788) ;; *) die "IGLU_URL must be https://<address>:8788" ;; esac
[ -x "$AGENT" ] || die "$AGENT is not an executable iglu-agent"
grep -q "BEGIN CERTIFICATE" "$CA" || die "$CA is not a PEM certificate"
HERE=$(cd "$(dirname "$0")/.." && pwd)
PROVISION=$HERE/deploy/template/provision.sh
# The data helpers (spec §8.6): the iglu-data CLI and the iglu_data module.
DATA_HELPER=${DATA_HELPER:-$(dirname "$AGENT")/iglu-data}
DATA_MODULE=$HERE/clients/iglu_data/iglu_data.py
[ -x "$DATA_HELPER" ] || die "$DATA_HELPER is not an executable iglu-data; run make build"
[ -r "$PROVISION" ] || die "cannot read $PROVISION"
# Every template ships Iglu's editor integrations (spec §12.20).
CLIENTS=${CLIENTS:-$HERE/bin/clients}
VSIX=$CLIENTS/iglu.vsix
ADDIN=$CLIENTS/igluaddin.tar.gz
HOOKS=$HERE/deploy/template/iglu-hooks/pre-commit
COLLAB=$HERE/deploy/template/collab # Iglu's changes to the shared editor (spec §12.19)
WHEEL=$(find "$CLIENTS" -maxdepth 1 -name 'jupyterlab_iglu-*-py3-none-any.whl' 2>/dev/null | sort -V | tail -n 1)
{ [ -r "$VSIX" ] && [ -r "$ADDIN" ] && [ -n "$WHEEL" ]; } || die "no editor integrations in $CLIENTS; run make clients first"
RUNTIMES=${RUNTIMES:-}
[ -z "$RUNTIMES" ] || [ -r "$RUNTIMES/runtimes.list" ] || die "$RUNTIMES has no runtimes.list; write it with iglu-admin runtimes export"
if [ "$FLAVOUR" = gpu ]; then
	GPU_DRIVER=${GPU_DRIVER:-$(nvidia-smi --query-gpu=driver_version --format=csv,noheader 2>/dev/null | head -n 1)}
	case $GPU_DRIVER in
	'') die "this node has no NVIDIA driver; set GPU_DRIVER to the version of the nodes that have one" ;;
	*[!0-9.]* | [!0-9]* | *[!0-9]) die "GPU_DRIVER is not a version, such as 580.105.08" ;;
	esac
	[ "${GPU_DRIVER%%.*}" -ge 580 ] || die "the template's PyTorch needs NVIDIA driver 580 or newer, not $GPU_DRIVER"
fi
TEMPLATE_ID=${TEMPLATE_ID:-$FLAVOUR}
case $TEMPLATE_ID in [a-z0-9]*) ;; *) die "TEMPLATE_ID must start with a lower-case letter or digit" ;; esac
case $TEMPLATE_ID in *[!a-z0-9-]*) die "TEMPLATE_ID may hold lower-case letters, digits and hyphens" ;; esac
STORAGE=${STORAGE:-local-lvm}
BRIDGE=${BRIDGE:-vmbr0}
POOL=${POOL:-iglu}
OUT=${OUT:-/root/iglu-templates}
LIST=/etc/iglu/templates.list # vmid, template id and version of each build, for scan-template.sh --all

if [ $# -eq 2 ]; then
	VERSION=$2
else
	month=$(date -u +%Y.%-m)
	n=$( (grep -s " $TEMPLATE_ID $month\." "$LIST" || true) | wc -l)
	VERSION=$month.$((n + 1))
fi
case $VERSION in [0-9A-Za-z]*) ;; *) die "VERSION must start with a letter or digit" ;; esac
case $VERSION in *[!0-9A-Za-z.+-]*) die "VERSION may hold letters, digits, dots, plus and hyphens" ;; esac
VMID=${VMID:-$(pvesh get /cluster/nextid)}
if [ -z "${OSTEMPLATE:-}" ]; then
	OSTEMPLATE=$(pveam list local | awk '$1 ~ /debian-12-standard_.*_amd64[.]/ {print $1}' | sort -V | tail -n 1)
	[ -n "$OSTEMPLATE" ] || die "no debian-12-standard template in local; run: pveam update && pveam available --section system, then pveam download local <name>"
fi

# The build ID and the enrolment key are new for every build (spec §12.3).
BUILD_ID=$TEMPLATE_ID-$VERSION-$(head -c 6 /dev/urandom | od -An -tx1 | tr -d ' \n')
KEY=$(head -c 36 /dev/urandom | base64 | tr '+/' '-_')
WORK=$(mktemp -d)
DEST=$OUT/$TEMPLATE_ID-$VERSION
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT
umask 022 # the container's own root must reach what Proxmox makes; the key stays in $WORK, which is root's alone

echo "building $TEMPLATE_ID $VERSION ($FLAVOUR) as container $VMID from $OSTEMPLATE"
pct create "$VMID" "$OSTEMPLATE" --hostname "iglu-$TEMPLATE_ID" --pool "$POOL" --unprivileged 1 --features nesting=1 \
	--cores 2 --memory 4096 --rootfs "$STORAGE:16" --net0 "name=eth0,bridge=$BRIDGE,ip=dhcp" \
	--description "Iglu template $TEMPLATE_ID $VERSION ($FLAVOUR), build $BUILD_ID"
pct start "$VMID"
i=0
until pct exec "$VMID" -- getent hosts deb.debian.org >/dev/null 2>&1; do
	i=$((i + 1))
	[ $i -lt 60 ] || die "container $VMID has no network after a minute; check BRIDGE ($BRIDGE) and DHCP"
	sleep 1
done

printf 'FLAVOUR=%s\nIGLU_URL=%s\nBUILD_ID=%s\nGPU_DRIVER=%s\n' "$FLAVOUR" "$IGLU_URL" "$BUILD_ID" "${GPU_DRIVER:-}" >"$WORK/build.env"
printf '%s\n' "$KEY" >"$WORK/enrol.key"
pct exec "$VMID" -- install -d -m 0700 /root/iglu-build
for f in "$WORK/build.env" "$WORK/enrol.key" "$PROVISION" "$AGENT" "$CA" "$VSIX" "$ADDIN" "$WHEEL" "$HOOKS" "$COLLAB/patch.mjs" "$COLLAB/guard.js" "$COLLAB/room.js" "$DATA_HELPER" "$DATA_MODULE"; do
	name=$(basename "$f")
	[ "$f" = "$CA" ] && name=iglu-internal-ca.pem
	[ "$f" = "$AGENT" ] && name=iglu-agent
	pct push "$VMID" "$f" "/root/iglu-build/$name" --perms 0600
done
if [ -n "$RUNTIMES" ]; then
	pct exec "$VMID" -- install -d -m 0700 /root/iglu-build/runtimes
	for f in runtimes.list $(awk '{print $3}' "$RUNTIMES/runtimes.list"); do
		pct push "$VMID" "$RUNTIMES/$f" "/root/iglu-build/runtimes/$f" --perms 0600
	done
fi
pct exec "$VMID" -- sh /root/iglu-build/provision.sh
mkdir -p "$DEST"
pct pull "$VMID" /root/iglu-build/manifest.json "$DEST/manifest.json"
pct exec "$VMID" -- rm -rf /root/iglu-build
# These would be the same in every igloo; the agent makes each its own host key.
pct exec "$VMID" -- sh -c 'rm -f /etc/ssh/ssh_host_* /etc/machine-id; : >/etc/machine-id'
pct shutdown "$VMID" --timeout 60

if command -v syft >/dev/null 2>&1; then
	root=$(pct mount "$VMID" | sed -n "s/.* in '\(.*\)'.*/\1/p")
	[ -n "$root" ] || root=/var/lib/lxc/$VMID/rootfs
	syft "dir:$root" -o "cyclonedx-json=$DEST/sbom.cdx.json" -q || echo "syft failed; Iglu will derive the SBOM from the manifest" >&2
	pct unmount "$VMID"
fi
pct set "$VMID" --delete net0 # Iglu gives each igloo its own, and its token may not use this bridge
pct template "$VMID"
mkdir -p "$(dirname "$LIST")"
echo "$VMID $TEMPLATE_ID $VERSION" >>"$LIST"

sbom=
[ -s "$DEST/sbom.cdx.json" ] && sbom=" --sbom sbom.cdx.json"
cat <<DONE

Template $TEMPLATE_ID $VERSION is container $VMID (build $BUILD_ID).
Its manifest is in $DEST. Copy that folder to the Iglu host and register the
build there, giving the enrolment key on stdin; it is not stored here:

  cd $TEMPLATE_ID-$VERSION
  iglu-admin template register --id $TEMPLATE_ID --version $VERSION --vmid $VMID \\
    --build-id $BUILD_ID --name "<name people see>" --flavour $FLAVOUR \\
    --manifest manifest.json$sbom <<'KEY'
$KEY
KEY

Then scan it: scripts/scan-template.sh $VMID | ssh <iglu host> iglu-admin template import-scan --id $TEMPLATE_ID --version $VERSION
DONE
