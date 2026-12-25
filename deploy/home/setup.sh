#!/bin/sh
# Sets up the container that Iglu runs in at home: Postgres, the resolver of the
# igloos, and Iglu as docs/admin/installing.md has it with systemd.
# scripts/install-home.sh puts this file into /root/iglu with what it installs,
# and runs it there. Running it again updates Iglu.
#
#   setup.sh PROXMOX     PROXMOX is the name that Proxmox's certificate is for
set -eu
cd /root/iglu
export DEBIAN_FRONTEND=noninteractive LC_ALL=C.UTF-8
umask 022

# Iglu needs Postgres 18, and Debian 13 has 17. Trivy checks the language versions
# that the owner imports (docs/admin/runtimes.md).
apt-get update
apt-get install -y --no-install-recommends ca-certificates curl dns-root-data postgresql-common unattended-upgrades unbound
/usr/share/postgresql-common/pgdg/apt.postgresql.org.sh -y
curl -fsSL --retry 3 -o /usr/share/keyrings/trivy.asc https://aquasecurity.github.io/trivy-repo/deb/public.key
echo "deb [signed-by=/usr/share/keyrings/trivy.asc] https://aquasecurity.github.io/trivy-repo/deb generic main" >/etc/apt/sources.list.d/trivy.list
apt-get update
apt-get install -y --no-install-recommends postgresql-18 trivy
# Nobody looks after this container, so Postgres updates itself as Debian does.
echo 'Unattended-Upgrade::Origins-Pattern { "origin=apt.postgresql.org"; };' >/etc/apt/apt.conf.d/52iglu

# The igloos' resolver, on the address that Iglu has on their network.
sed 's/interface: 10\.77\.0\.1$/interface: 10.77.0.2/' unbound-igloo.conf >/etc/unbound/unbound.conf.d/iglu.conf
printf '\nserver:\n    ip-freebind: yes # it may start before that address is there\n' >>/etc/unbound/unbound.conf.d/iglu.conf
[ -e /etc/unbound/iglu-names.conf ] || : >/etc/unbound/iglu-names.conf
# As on a node: docs/admin/network.md says why.
profile=/etc/apparmor.d/usr.sbin.unbound
if [ -e "$profile" ] && ! grep -q '^abi <abi/3.0>,' "$profile"; then
	sed -i 's|^profile unbound |abi <abi/3.0>,\n&|' "$profile"
	apparmor_parser -r "$profile" || true # not in a container without profiles of its own
fi
systemctl reset-failed unbound || true
systemctl restart unbound

# Proxmox answers on the igloos' network too, whatever address it has at home.
hosts=$(grep -v ' # Iglu$' /etc/hosts)
printf '%s\n' "$hosts" "10.77.0.1 $1 # Iglu" >/etc/hosts

i=0
until runuser -u postgres -- pg_isready -q; do
	i=$((i + 1))
	[ $i -lt 60 ] || { echo "setup: Postgres does not start" >&2; exit 1; }
	sleep 1
done
{
	printf "\\set password '%s'\n" "$(cat db-password)"
	cat <<'SQL'
SELECT 'CREATE ROLE iglu LOGIN' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'iglu') \gexec
ALTER ROLE iglu PASSWORD :'password';
SELECT 'CREATE DATABASE iglu OWNER iglu TEMPLATE template0 ENCODING ''UTF8'' LOCALE ''C.UTF-8''' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'iglu') \gexec
SQL
} | runuser -u postgres -- psql -v ON_ERROR_STOP=1 -q

id iglu >/dev/null 2>&1 || useradd --system --home-dir /var/lib/iglu --shell /usr/sbin/nologin iglu
install -m 0755 iglu-server iglu-admin /usr/local/bin/
install -m 0644 iglu-server.service /etc/systemd/system/
install -d /etc/systemd/system/iglu-server.service.d
printf '[Service]\nReadWritePaths=-/mnt/backups/iglu\n' >/etc/systemd/system/iglu-server.service.d/backups.conf
for folder in "" /audit /downloads /forensics /runtimes /hostd; do
	install -d -o iglu -g iglu -m 0700 "/var/lib/iglu$folder"
done
install -o iglu -g iglu -m 0600 hostd/ca.crt hostd/iglu.crt hostd/iglu.key /var/lib/iglu/hostd/
install -d -m 0700 /etc/iglu
install -m 0600 iglu.env /etc/iglu/iglu.env
rm -r hostd iglu.env db-password
systemctl daemon-reload
systemctl enable -q iglu-server
systemctl restart iglu-server
i=0
until curl -fsS -o /dev/null http://127.0.0.1:8787/healthz 2>/dev/null; do
	i=$((i + 1))
	[ $i -lt 60 ] || { journalctl -u iglu-server -n 30 --no-pager >&2; echo "setup: Iglu does not start" >&2; exit 1; }
	sleep 1
done
