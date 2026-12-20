#!/bin/sh
# The forced command for the SSH key a Proxmox node uses to send template
# scans to the Iglu host (spec §12.7). It allows exactly
#   --id ID --version VERSION
# and runs iglu-admin template import-scan with the report on stdin, using
# the environment in /etc/iglu/admin.env (IGLU_DATABASE_URL, IGLU_ENC_KEYS).
# docs/admin/templates.md shows the authorized_keys line.
set -eu

die() { echo "import-scan-ssh: $*" >&2; exit 2; }
set -f # no globbing of the client's words
# shellcheck disable=SC2086 # split the client's words on purpose; each is checked below
set -- ${SSH_ORIGINAL_COMMAND:-}
{ [ $# -eq 4 ] && [ "$1" = --id ] && [ "$3" = --version ]; } || die "only '--id ID --version VERSION' is allowed"
case $2 in [a-z0-9]*) ;; *) die "bad template id" ;; esac
case $2 in *[!a-z0-9-]*) die "bad template id" ;; esac
case $4 in [0-9A-Za-z]*) ;; *) die "bad version" ;; esac
case $4 in *[!0-9A-Za-z.+-]*) die "bad version" ;; esac
set -a
# shellcheck source=/dev/null
. /etc/iglu/admin.env
set +a
exec iglu-admin template import-scan --id "$2" --version "$4"
