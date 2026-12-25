#!/bin/sh
# What an igloo that is a virtual machine needs beside what
# deploy/template/provision.sh installs (spec §12.18): cloud-init, which gives
# a clone its name, address and disk size, a clock that follows the host's, and
# what mounts a network drive, which a container's node does.
# Packer runs it in the build VM before provision.sh.
set -eu
export DEBIAN_FRONTEND=noninteractive

apt-get update
# linux-image-6.12-amd64: Debian 12 starts with Linux 6.1, whose Landlock is too
# old to lock a guest's editor in (spec §12.19). Debian looks after both.
# resolvconf: cloud-init writes the DNS server into the interface's
# configuration, and Debian's ifupdown needs it to pass that on.
apt-get install -y --no-install-recommends linux-image-6.12-amd64 cloud-init cloud-guest-utils resolvconf chrony cifs-utils

# cloud-init reads only the drive Proxmox makes, and does only this. It makes
# no user, writes no SSH key and installs nothing: the agent does the rest.
cat >/etc/cloud/cloud.cfg.d/99-iglu.cfg <<'CFG'
datasource_list: [NoCloud, None]
cloud_init_modules: [seed_random, growpart, resizefs, set_hostname, update_hostname, update_etc_hosts]
cloud_config_modules: []
cloud_final_modules: []
CFG

# The clock comes from the host (KVM's PTP clock): an igloo reaches no time
# server, and the agent refuses requests from a time too far from its own. A
# resumed or restored VM wakes with an old clock, so any step is allowed.
# https://chrony-project.org/doc/4.3/chrony.conf.html
echo ptp_kvm >/etc/modules-load.d/iglu-ptp.conf
cat >/etc/chrony/chrony.conf <<'CONF'
refclock PHC /dev/ptp_kvm poll 2
makestep 1 -1
driftfile /var/lib/chrony/chrony.drift
CONF

# Thin storage gets back what the igloo deletes.
systemctl enable fstrim.timer
