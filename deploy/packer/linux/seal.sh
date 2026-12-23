#!/bin/sh
# The last step of a VM template's build: takes out what must not be the same
# in every igloo made from it, and Packer's way in (spec §12.7).
# https://systemd.io/BUILDING_IMAGES/
set -eu

# cloud-init writes the network of each igloo; this drops the build's.
printf 'source /etc/network/interfaces.d/*\n\nauto lo\niface lo inet loopback\n' >/etc/network/interfaces
rm -f /etc/network/interfaces.d/50-cloud-init /var/lib/dhcp/*.leases

cloud-init clean --logs --seed
rm -rf /root/iglu-build
rm -f /etc/ssh/ssh_host_* /var/lib/systemd/random-seed /var/lib/systemd/credential.secret
: >/etc/machine-id
journalctl --quiet --rotate --vacuum-time=1s
rm -f /root/.ssh/authorized_keys
fstrim --all || true # a storage that cannot trim keeps the space
sync
