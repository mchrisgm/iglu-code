#!/bin/sh
# The forced command for the SSH key a Proxmox node uses to send reports to
# the Iglu host. It allows exactly
#   --id ID --version VERSION   a template scan (spec §12.7)
#   storage-check               a storage encryption check (spec §18) of the
#                               node named after this script in authorized_keys
# and runs iglu-admin with the report on stdin, using the environment in
# /etc/iglu/admin.env (IGLU_DATABASE_URL, IGLU_ENC_KEYS).
# docs/admin/templates.md shows the authorized_keys line.
set -eu

die() { echo "import-scan-ssh: $*" >&2; exit 2; }
node=${1:-} # from authorized_keys, not from the client
set -f # no globbing of the client's words
# shellcheck disable=SC2086 # split the client's words on purpose; each is checked below
set -- ${SSH_ORIGINAL_COMMAND:-}
if [ "$*" = storage-check ]; then
  case $node in
    '') die "name the node after this script in authorized_keys" ;;
    [!0-9A-Za-z]*|*[!0-9A-Za-z-]*) die "bad node name in authorized_keys" ;;
  esac
  set -- storage import-check --node "$node"
elif [ $# -eq 4 ] && [ "$1" = --id ] && [ "$3" = --version ]; then
  case $2 in [a-z0-9]*) ;; *) die "bad template id" ;; esac
  case $2 in *[!a-z0-9-]*) die "bad template id" ;; esac
  case $4 in [0-9A-Za-z]*) ;; *) die "bad version" ;; esac
  case $4 in *[!0-9A-Za-z.+-]*) die "bad version" ;; esac
  set -- template import-scan "$@"
else
  die "only '--id ID --version VERSION' and 'storage-check' are allowed"
fi
set -a
# shellcheck source=/dev/null
. /etc/iglu/admin.env
set +a
exec iglu-admin "$@"
