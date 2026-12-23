#!/bin/sh
# Scans the finished template from inside, before it is sealed (spec §12.7):
# writes the vulnerability report and the SBOM that iglu-admin stores. The
# nightly rescan on the node is scripts/scan-template.sh.
set -eu

TRIVY_VERSION=0.77.0
TRIVY_SHA256=3f33e06f2c6b6b287de5b5dcfd0d901d0f58d96551bd7cb6d461ad17792e7d77

cd /root/iglu-build
curl -fsSL --retry 3 -o trivy.deb "https://get.trivy.dev/deb/pool/main/t/trivy/trivy_${TRIVY_VERSION}_amd64.deb"
echo "$TRIVY_SHA256  trivy.deb" | sha256sum -c --quiet - || { echo "scan: Trivy does not match its pinned SHA-256" >&2; exit 1; }
dpkg-deb -x trivy.deb trivy # unpacked, not installed: the template does not keep it

scan() {
	trivy/usr/bin/trivy rootfs --quiet --disable-telemetry --skip-version-check --cache-dir trivy/cache --skip-dirs /root/iglu-build "$@" /
}
scan --scanners vuln --format json --output scan.json
scan --format cyclonedx --output sbom.cdx.json
