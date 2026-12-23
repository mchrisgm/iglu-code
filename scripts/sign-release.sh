#!/bin/sh
# Signs the programs that Iglu updates by itself, the agent in every igloo and
# iglu-hostd on every node (spec §15.4), and writes FILE.json next to each. `make build
# RELEASE_KEY=...` runs it. docs/admin/upgrading.md says how to make the key.
#
#   scripts/sign-release.sh KEY VERSION PLATFORM FILE...
set -eu

[ $# -ge 4 ] || { echo "usage: $0 KEY VERSION PLATFORM FILE..." >&2; exit 1; }
KEY=$1
VERSION=$2
PLATFORM=$3
shift 3
case $VERSION in
*+dirty) echo "sign-release: commit your changes first; this build does not match a commit" >&2; exit 1 ;;
v[0-9]*.[0-9]*.[0-9]*) ;;
*) echo "sign-release: '$VERSION' is not a version such as v1.2.3" >&2; exit 1 ;;
esac

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
for FILE in "$@"; do
	NAME=$(basename "$FILE" .exe)
	SUM=$(sha256sum "$FILE" | cut -d' ' -f1)
	# The same bytes as File.message in internal/release.
	printf 'iglu release\n%s\n%s\n%s\n%s\n' "$NAME" "$VERSION" "$PLATFORM" "$SUM" >"$TMP/message"
	openssl pkeyutl -sign -rawin -inkey "$KEY" -in "$TMP/message" -out "$TMP/signature"
	printf '{"program":"%s","version":"%s","platform":"%s","sha256":"%s","signature":"%s"}\n' \
		"$NAME" "$VERSION" "$PLATFORM" "$SUM" "$(base64 -w0 "$TMP/signature")" >"$FILE.json"
done
