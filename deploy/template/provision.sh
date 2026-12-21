#!/bin/sh
# The profile.d lines are written with $PATH unexpanded on purpose.
# shellcheck disable=SC2016
# Provisions an igloo template from inside the build container (spec §12.7).
# scripts/build-template.sh pushes this file, build.env and the files it
# names into /root/iglu-build and runs it as root. It ends by writing
# /root/iglu-build/manifest.json.
#
# Pinned downloads are checked against the SHA-256 below. To move to a newer
# version, change the version and its hash together.
set -eu

BUILD=/root/iglu-build
# shellcheck source=/dev/null
. "$BUILD/build.env" # FLAVOUR, IGLU_URL, BUILD_ID

CODE_SERVER_VERSION=4.151.0
CODE_SERVER_SHA256=e1b6f213383e0c5021ee5652a68769b99879fbdcc01cc0eac01a16967143be01
GITLEAKS_VERSION=8.30.1
GITLEAKS_SHA256=551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb
MISE_VERSION=2026.12.14
MISE_SHA256=84f22ab67d913ff12e98d6275c0a5aa4d11bcfa6cd2e55deda364982575c336a
UV_VERSION=0.14.0
UV_SHA256=5ef099434875a9c9178db4c6d058b829f9b0619aaf9258ee38dec848acc216b9
ORACLE_IC_VERSION=23.26.4.0.0
ORACLE_IC_DIR=2326400
ORACLE_IC_BASIC_SHA256=cab59aa3b411b3b50898e456fa9aabfe48d67e25cbc1bb23303800390ce7de26
ORACLE_IC_SQLPLUS_SHA256=3cd43219cbaad59bb75cee18e7af074ada707446f13397b6f93ec7e4ca870490
PYTHON_VERSION=3.12
TTYD_VERSION=1.7.7
TTYD_SHA256=8a217c968aba172e0dbf3f34447218dc015bc4d5e59bf51db2f2cd12b7be4f55
RSTUDIO_VERSION=2026.12.0-298
RSTUDIO_SHA256=b472d8edb2ae04f33cb2292e3201523cc5297f9db8f1e33667c8fb51061423cd

die() { echo "provision: $*" >&2; exit 1; }
case $FLAVOUR in base | python-data | data-plus) ;; *) die "unknown flavour $FLAVOUR" ;; esac
export DEBIAN_FRONTEND=noninteractive

# fetch URL SHA256 FILE downloads URL to FILE and refuses it unless it hashes to SHA256.
fetch() {
	curl -fsSL --retry 3 -o "$3" "$1"
	echo "$2  $3" | sha256sum -c --quiet - || die "$1 does not match its pinned SHA-256"
}

apt-get update
apt-get install -y --no-install-recommends \
	ca-certificates curl git build-essential jq unzip sudo locales \
	unattended-upgrades apt-listchanges \
	unixodbc odbc-postgresql odbc-mariadb postgresql-client libgssapi-krb5-2
cd /tmp

# Microsoft's ODBC driver and sqlcmd, as Microsoft's Debian instructions give them.
# The package carries Microsoft's repository and signing key; it is fetched
# over HTTPS as Microsoft's instructions do, and apt checks every package
# from that repository against the key.
curl -fsSL --retry 3 -o packages-microsoft-prod.deb https://packages.microsoft.com/config/debian/12/packages-microsoft-prod.deb
dpkg -i packages-microsoft-prod.deb
rm packages-microsoft-prod.deb
apt-get update
ACCEPT_EULA=Y apt-get install -y --no-install-recommends msodbcsql18 mssql-tools18

# code-server, gitleaks and mise, pinned.
fetch "https://github.com/coder/code-server/releases/download/v$CODE_SERVER_VERSION/code-server_${CODE_SERVER_VERSION}_amd64.deb" \
	"$CODE_SERVER_SHA256" code-server.deb
apt-get install -y ./code-server.deb
rm code-server.deb

# ttyd, the browser terminal app (spec §12.15): the release's static binary,
# since Debian 12 has no package. The agent writes its unit.
fetch "https://github.com/tsl0922/ttyd/releases/download/$TTYD_VERSION/ttyd.x86_64" "$TTYD_SHA256" ttyd
install -m 0755 ttyd /usr/local/bin/ttyd
rm ttyd
fetch "https://github.com/gitleaks/gitleaks/releases/download/v$GITLEAKS_VERSION/gitleaks_${GITLEAKS_VERSION}_linux_x64.tar.gz" \
	"$GITLEAKS_SHA256" gitleaks.tar.gz
tar -xzf gitleaks.tar.gz -C /usr/local/bin gitleaks
rm gitleaks.tar.gz
fetch "https://github.com/jdx/mise/releases/download/v$MISE_VERSION/mise-v$MISE_VERSION-linux-x64" "$MISE_SHA256" /usr/local/bin/mise
chmod 0755 /usr/local/bin/mise
# shortcut: mise is installed with no runtimes; the agent installs them from
# the runtime store (POST /runtimes/apply). Baking the current defaults into
# the monthly rebuild follows with STATUS.md P1 row 20e3. The editor integrations (row 22),
# code-quality tools (row 23) and credential helper (row 5) join this script
# with those rows.

# The non-root user, without sudo; the agent adds a sudoers entry only when
# the igloo's features.sudo is on.
id dev >/dev/null 2>&1 || useradd --create-home --shell /bin/bash dev
install -d -o dev -g dev -m 0755 /home/dev/work

# Iglu: the internal CA, the agent and the template's enrolment key.
install -m 0644 "$BUILD/iglu-internal-ca.pem" /usr/local/share/ca-certificates/iglu-internal-ca.crt
update-ca-certificates
install -m 0755 "$BUILD/iglu-agent" /usr/local/bin/iglu-agent
# The data helpers (spec §8.6): they reach Iglu only through the agent's socket.
install -m 0755 "$BUILD/iglu-data" /usr/local/bin/iglu-data
# iglu_data is stdlib-only, so one copy serves the system Python and every
# version mise installs, through PYTHONPATH.
install -d -m 0755 /usr/local/lib/iglu/python
install -m 0644 "$BUILD/iglu_data.py" /usr/local/lib/iglu/python/iglu_data.py
ln -sf /usr/local/lib/iglu/python/iglu_data.py /usr/lib/python3/dist-packages/iglu_data.py
echo 'export PYTHONPATH="/usr/local/lib/iglu/python${PYTHONPATH:+:$PYTHONPATH}"' >/etc/profile.d/iglu-python.sh
install -d -m 0755 /etc/iglu
install -m 0600 "$BUILD/enrol.key" /etc/iglu/enrol.key
install -d -m 0700 /var/lib/iglu

cat >/etc/systemd/system/iglu-agent.service <<UNIT
[Unit]
Description=Iglu agent
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/iglu-agent -iglu $IGLU_URL -build-id $BUILD_ID
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
cat >/etc/systemd/system/code-server.service <<'UNIT'
[Unit]
Description=code-server for the dev user
After=network-online.target

[Service]
User=dev
WorkingDirectory=/home/dev/work
Environment=CODE_SERVER_CONFIG=/etc/iglu/code-server.yaml
EnvironmentFile=-/etc/iglu/proxy.env
EnvironmentFile=-/etc/iglu/packages.env
ExecStart=/usr/bin/code-server /home/dev/work
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
systemctl enable iglu-agent.service code-server.service

# Iglu's editor integrations (spec §12.20), pinned to this build. The agent
# installs the RStudio addin into each R version it applies (runtimes.go).
install -d -m 0755 /opt/iglu/clients
install -m 0644 "$BUILD/iglu.vsix" "$BUILD/igluaddin.tar.gz" /opt/iglu/clients/
su - dev -c 'code-server --install-extension /opt/iglu/clients/iglu.vsix'

for f in proxy packages; do
	printf 'set -a; [ -r /etc/iglu/%s.env ] && . /etc/iglu/%s.env; set +a\n' "$f" "$f" >/etc/profile.d/iglu-$f.sh
done
printf 'PATH="$PATH:/opt/mssql-tools18/bin"\n' >/etc/profile.d/iglu-mssql-tools.sh

# Debian security updates, fetched through the egress proxy the agent sets for apt.
cat >/etc/apt/apt.conf.d/20auto-upgrades <<'APT'
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
APT

VENV=/opt/iglu/venv
if [ "$FLAVOUR" != base ]; then
	fetch "https://github.com/astral-sh/uv/releases/download/$UV_VERSION/uv-x86_64-unknown-linux-gnu.tar.gz" "$UV_SHA256" uv.tar.gz
	tar -xzf uv.tar.gz --strip-components=1 -C /usr/local/bin uv-x86_64-unknown-linux-gnu/uv uv-x86_64-unknown-linux-gnu/uvx
	rm uv.tar.gz
	export UV_PYTHON_INSTALL_DIR=/opt/iglu/python
	uv python install "$PYTHON_VERSION"
	uv venv --python "$PYTHON_VERSION" "$VENV"
	uv pip install --python "$VENV" jupyterlab jupyter-collaboration ipykernel pandas papermill "$BUILD"/jupyterlab_iglu-*.whl
	# %iglu in every IPython kernel of this Python: IPython reads sys.prefix/etc/ipython.
	install -d "$VENV/etc/ipython"
	echo 'c.InteractiveShellApp.extensions = ["jupyterlab_iglu"]' >"$VENV/etc/ipython/ipython_config.py"
	"$VENV/bin/python" -m ipykernel install --prefix /usr/local --name python3 --display-name "Python $PYTHON_VERSION"
	ln -sf "$VENV/bin/jupyter" "$VENV/bin/papermill" /usr/local/bin/
	printf 'PATH="%s/bin:$PATH"\n' "$VENV" >/etc/profile.d/iglu-python.sh
	su - dev -c 'code-server --install-extension ms-python.python --install-extension ms-toolsai.jupyter'
fi

if [ "$FLAVOUR" = data-plus ]; then
	apt-get install -y --no-install-recommends libaio1 mariadb-client sqlite3
	ic=https://download.oracle.com/otn_software/linux/instantclient/$ORACLE_IC_DIR
	fetch "$ic/instantclient-basic-linux.x64-$ORACLE_IC_VERSION.zip" "$ORACLE_IC_BASIC_SHA256" ic-basic.zip
	fetch "$ic/instantclient-sqlplus-linux.x64-$ORACLE_IC_VERSION.zip" "$ORACLE_IC_SQLPLUS_SHA256" ic-sqlplus.zip
	install -d /opt/oracle
	unzip -qo ic-basic.zip -d /opt/oracle
	unzip -qo ic-sqlplus.zip -d /opt/oracle
	rm ic-basic.zip ic-sqlplus.zip
	icdir=$(find /opt/oracle -maxdepth 1 -type d -name 'instantclient_*' | head -n 1)
	[ -n "$icdir" ] || die "the Instant Client zip did not hold an instantclient_ directory"
	echo "$icdir" >/etc/ld.so.conf.d/oracle-instantclient.conf
	ldconfig
	printf 'PATH="$PATH:%s"\n' "$icdir" >/etc/profile.d/iglu-oracle.sh
	uv pip install --python "$VENV" oracledb sqlalchemy psycopg pyodbc
	# RStudio Server (open source). The agent runs it as dev in its own unit,
	# so the packaged root service is masked. R comes from the runtime store.
	fetch "https://download2.rstudio.org/server/jammy/amd64/rstudio-server-$RSTUDIO_VERSION-amd64.deb" "$RSTUDIO_SHA256" rstudio.deb
	apt-get install -y ./rstudio.deb
	rm rstudio.deb
	systemctl disable --now rstudio-server.service || true
	systemctl mask rstudio-server.service
fi

apt-get clean
rm -rf /var/lib/apt/lists/* /tmp/*

# The workspace apps the template ships (spec §12.15): what is installed.
apps='"vscode"'
[ -x /usr/local/bin/jupyter ] && apps="$apps,\"jupyterlab\""
[ -x /usr/lib/rstudio-server/bin/rserver ] && apps="$apps,\"rstudio\""
apps="$apps,\"terminal\""

# The manifest: Debian packages, Python packages, code-server, apps and the agent.
dpkg-query -W -f '${Package}\t${Version}\t${Architecture}\n' |
	jq -R -s 'split("\n") | map(select(length > 0) | split("\t") | {name: .[0], version: .[1], arch: .[2]})' >/tmp/dpkg.json
if [ -x "$VENV/bin/python" ]; then
	uv pip list --python "$VENV" --format json | jq 'map({name, version})' >/tmp/pip.json
else
	echo '[]' >/tmp/pip.json
fi
jq -n --arg cs "$(dpkg-query -W -f '${Version}' code-server)" --arg agent "$(/usr/local/bin/iglu-agent -version)" \
	--argjson apps "[$apps]" --slurpfile dpkg /tmp/dpkg.json --slurpfile pip /tmp/pip.json \
	'{"code-server": $cs, apps: $apps, agent: $agent, dpkg: $dpkg[0], pip: $pip[0]}' >"$BUILD/manifest.json"
rm -f /tmp/dpkg.json /tmp/pip.json
echo "provisioned $FLAVOUR"
