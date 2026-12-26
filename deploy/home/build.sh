#!/bin/sh
# Builds Iglu's programs and editor integrations in a throwaway container with
# Debian 13. scripts/install-home.sh puts the source into /root/iglu and takes
# /root/iglu/bin from it.
set -eu

# Newer than Debian's, which web/ needs. Change the version and its hash together
# (https://nodejs.org/dist/v<version>/SHASUMS256.txt).
NODE_VERSION=22.24.0
NODE_SHA256=d97f6cf3dcda8aac8401ffc168b0e6b6debb387a10816752e40e4bc88de33fa2

export DEBIAN_FRONTEND=noninteractive HOME=/root PATH="/usr/local/bin:$PATH"
# Debian's Go fetches the version that go.mod names and checks it.
export GOTOOLCHAIN=auto GOFLAGS=-buildvcs=false
umask 022

apt-get update
apt-get install -y --no-install-recommends ca-certificates curl git golang-go make python3-build python3-venv r-base-core xz-utils
cd /root
curl -fsSL --retry 3 -o node.tar.xz "https://nodejs.org/dist/v$NODE_VERSION/node-v$NODE_VERSION-linux-x64.tar.xz"
echo "$NODE_SHA256  node.tar.xz" | sha256sum -c --quiet -
tar -C /usr/local --strip-components=1 --no-same-owner -xJf node.tar.xz

cd /root/iglu
make build clients
