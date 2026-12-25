#!/bin/sh
# The profile.d lines are written with $PATH unexpanded on purpose.
# shellcheck disable=SC2016
# Provisions an igloo template from inside the build container or, for the
# flavours linux-vm and gpu-vm, the build VM (spec §12.7). scripts/build-template.sh or
# Packer (deploy/packer/linux) puts this file, build.env and the files it names
# into /root/iglu-build and runs it as root. It ends by writing
# /root/iglu-build/manifest.json.
#
# Pinned downloads are checked against the SHA-256 below. To move to a newer
# version, change the version and its hash together.
set -eu

BUILD=/root/iglu-build
# shellcheck source=/dev/null
. "$BUILD/build.env" # FLAVOUR, IGLU_URL, BUILD_ID and, for gpu, GPU_DRIVER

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
# The code-quality tools (spec §12.21). PyPI packages are pinned by version;
# prettier's npm tarball by SHA-256 (it matches the registry's sha512 integrity).
PRE_COMMIT_VERSION=4.7.0
PRE_COMMIT_HOOKS_VERSION=6.0.0
RUFF_VERSION=0.17.8
NBSTRIPOUT_VERSION=0.9.2
PRETTIER_VERSION=3.10.3
PRETTIER_SHA256=ffa3b7561988ecf005bf73684c2a04364470f11c8c12834224bc8915d797467c
JUPYTERLAB_CODE_FORMATTER_VERSION=3.1.0
# internal/workspace/jupyter.go knows the messages of its shared documents, and
# internal/agent/jupyter/iglu_jupyter.py guards them (`make test-web` tries it with these).
JUPYTER_COLLABORATION_VERSION=5.0.4
JUPYTER_SERVER_YDOC_VERSION=3.0.4
JUPYTER_YDOC_VERSION=4.2.1
PYCRDT_VERSION=0.14.13
# Open Collaboration Tools (spec §12.19). collab/patch.mjs knows this version only.
OCT_VERSION=0.4.1
OCT_SHA256=5e635982a9512e0d10f8f1cb73fab0ce8292fcbd269a987d70df2eeacfa02c82
VSCODE_RUFF_VERSION=2026.102.0
VSCODE_PRETTIER_VERSION=12.4.0
# NVIDIA's packages (spec §12.17). The keyring package brings the key that apt
# checks their repository with. A container needs the libraries of its node's
# driver, so build-template.sh names that one; a virtual machine has a driver of
# its own, from the branch NVIDIA supports longest. PyTorch's wheels bring the
# CUDA runtime and cuDNN; CUDA 13 needs driver 580 or newer.
CUDA_KEYRING_VERSION=1.1-1
CUDA_KEYRING_SHA256=e7f219eab6fe4819cdb5c15b98233dc3420302d9c00883219cd3d896857cf48d
VM_GPU_DRIVER=580.196.11
TORCH_VERSION=2.16.0

die() { echo "provision: $*" >&2; exit 1; }
# linux-vm has what python-data has; gpu and gpu-vm have PyTorch beside that.
case $FLAVOUR in
base | python-data | data-plus | linux-vm) GPU_DRIVER= ;;
gpu) [ -n "${GPU_DRIVER:-}" ] || die "GPU_DRIVER, the version of the node's NVIDIA driver, is missing" ;;
gpu-vm) GPU_DRIVER=$VM_GPU_DRIVER ;;
*) die "unknown flavour $FLAVOUR" ;;
esac
export DEBIAN_FRONTEND=noninteractive
# `pct exec` starts this without /usr/local/bin, where the tools below go, and
# with the umask of whoever builds, while everybody in an igloo reads its files.
umask 022
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

# fetch URL SHA256 FILE downloads URL to FILE and refuses it unless it hashes to SHA256.
fetch() {
	curl -fsSL --retry 3 -o "$3" "$1"
	echo "$2  $3" | sha256sum -c --quiet - || die "$1 does not match its pinned SHA-256"
}

apt-get update
# OpenSSH's server, for local editors (spec §26.3). The agent runs it in a unit
# of its own while an igloo allows them, so Debian's service never starts, not
# even after a package upgrade.
systemctl mask ssh.service ssh.socket
# Proxmox lets a container's units mount nothing unless docker is on, so logind
# never starts there, and each login would wait 25 seconds for it. The service of
# unattended-upgrades would ask for it every second: here it runs only when the
# igloo stops, and lets an upgrade that is under way finish its step.
if systemd-detect-virt -cq; then
	systemctl mask systemd-logind.service
	mkdir -p /etc/systemd/system/unattended-upgrades.service.d
	cat >/etc/systemd/system/unattended-upgrades.service.d/iglu.conf <<'UNIT'
[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=
ExecStop=/usr/share/unattended-upgrades/unattended-upgrade-shutdown --stop-only
UNIT
fi
apt-get install -y --no-install-recommends \
	openssh-server \
	ca-certificates curl git build-essential jq unzip sudo locales nodejs \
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

# uv, in every flavour: it installs the code-quality tools and, in the Python
# flavours, the notebook environment.
fetch "https://github.com/astral-sh/uv/releases/download/$UV_VERSION/uv-x86_64-unknown-linux-gnu.tar.gz" "$UV_SHA256" uv.tar.gz
tar -xzf uv.tar.gz --strip-components=1 -C /usr/local/bin uv-x86_64-unknown-linux-gnu/uv uv-x86_64-unknown-linux-gnu/uvx
rm uv.tar.gz
export UV_PYTHON_INSTALL_DIR=/opt/iglu/python
uv python install "$PYTHON_VERSION"

# The code-quality tools (spec §12.21), each in its own environment under
# /opt/iglu/tools with its commands in /usr/local/bin. The firm's hooks are
# local system hooks, so pre-commit runs these and never downloads hook code.
for t in "pre-commit==$PRE_COMMIT_VERSION" "pre-commit-hooks==$PRE_COMMIT_HOOKS_VERSION" "ruff==$RUFF_VERSION" "nbstripout==$NBSTRIPOUT_VERSION"; do
	UV_TOOL_DIR=/opt/iglu/tools UV_TOOL_BIN_DIR=/usr/local/bin uv tool install --python "$PYTHON_VERSION" "$t"
done
fetch "https://registry.npmjs.org/prettier/-/prettier-$PRETTIER_VERSION.tgz" "$PRETTIER_SHA256" prettier.tgz
install -d /opt/iglu/tools/prettier
tar -xzf prettier.tgz --strip-components=1 -C /opt/iglu/tools/prettier
rm prettier.tgz
printf '#!/bin/sh\nexec node /opt/iglu/tools/prettier/bin/prettier.cjs "$@"\n' >/usr/local/bin/prettier
chmod 0755 /usr/local/bin/prettier

# The git hook dispatcher (spec §12.21, §12.12): root-owned and set for
# every repository, it scans commits and pushes for secrets, then runs the
# firm's code-quality checks and the repository's own.
# The agent writes the firm's files to /etc/iglu/code-quality.
install -d -m 0755 /usr/local/lib/iglu/hooks /etc/iglu/code-quality
install -m 0755 "$BUILD/pre-commit" /usr/local/lib/iglu/hooks/pre-commit
# The same dispatcher scans pushes for secrets (spec §12.12).
ln -sf pre-commit /usr/local/lib/iglu/hooks/pre-push
git config --system core.hooksPath /usr/local/lib/iglu/hooks

# The non-root user, without sudo; the agent adds a sudoers entry only when
# the igloo's features.sudo is on.
id dev >/dev/null 2>&1 || useradd --create-home --shell /bin/bash dev
install -d -o dev -g dev -m 0755 /home/dev/work
# Enforce-mode blocks are counted here; the agent reads the count.
install -d -o root -g dev -m 0770 /var/spool/iglu-hooks

# Iglu: the internal CA, the agent and the template's enrolment key.
install -m 0644 "$BUILD/iglu-internal-ca.pem" /usr/local/share/ca-certificates/iglu-internal-ca.crt
update-ca-certificates
install -m 0755 "$BUILD/iglu-agent" /usr/local/bin/iglu-agent
# The default language versions (spec §12.7, §12.22), when the build was given
# them: the agent finds them in place and does not download them again.
[ ! -d "$BUILD/runtimes" ] || /usr/local/bin/iglu-agent bake-runtimes "$BUILD/runtimes"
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
# The agent listens on these ports (internal/agentapi: sites and guests' editors),
# so Linux must not give one to an outgoing connection.
echo 'net.ipv4.ip_local_reserved_ports = 40000-41999' >/etc/sysctl.d/60-iglu.conf

# git-credential-iglu (spec §10): git asks the agent, which asks Iglu's
# credential broker with the igloo's token, for a short-lived credential for
# the one repository; useHttpPath sends git's repository path along. The
# helper is set system-wide for the two providers only.
cat >/usr/local/bin/git-credential-iglu <<'HELPER'
#!/bin/sh
exec /usr/local/bin/iglu-agent git-credential "$@"
HELPER
chmod 0755 /usr/local/bin/git-credential-iglu
for host in https://github.com https://dev.azure.com; do
	git config --system "credential.$host.helper" iglu
	git config --system "credential.$host.useHttpPath" true
done
# Iglu's editor integrations (spec §12.20), pinned to this build. The agent
# installs the RStudio addin into each R version it applies (runtimes.go).
install -d -m 0755 /opt/iglu/clients
install -m 0644 "$BUILD/iglu.vsix" "$BUILD/igluaddin.tar.gz" /opt/iglu/clients/
su - dev -c 'code-server --install-extension /opt/iglu/clients/iglu.vsix'
# The shared editor (spec §12.19), with Iglu's changes: for the owner, and in a
# folder of its own for the editors that guests get, which have nothing else.
fetch "https://open-vsx.org/api/typefox/open-collaboration-tools/$OCT_VERSION/file/typefox.open-collaboration-tools-$OCT_VERSION.vsix" "$OCT_SHA256" oct.vsix
unzip -q oct.vsix -d oct
node "$BUILD/patch.mjs" oct
(cd oct && python3 -m zipfile -c /opt/iglu/clients/open-collaboration.vsix '[Content_Types].xml' extension.vsixmanifest extension)
chmod 0644 /opt/iglu/clients/open-collaboration.vsix
su - dev -c 'code-server --install-extension /opt/iglu/clients/open-collaboration.vsix'
code-server --user-data-dir /tmp/oct/user --extensions-dir /opt/iglu/collab/extensions --install-extension /opt/iglu/clients/open-collaboration.vsix
chmod -R a+rX /opt/iglu/collab
rm -r oct oct.vsix
# The formatters the Iglu extension sets, reading the firm configs (spec §12.21).
su - dev -c "code-server --install-extension charliermarsh.ruff@$VSCODE_RUFF_VERSION --install-extension esbenp.prettier-vscode@$VSCODE_PRETTIER_VERSION"

for f in proxy packages; do
	printf 'set -a; [ -r /etc/iglu/%s.env ] && . /etc/iglu/%s.env; set +a\n' "$f" "$f" >/etc/profile.d/iglu-$f.sh
done
printf 'PATH="$PATH:/opt/mssql-tools18/bin"\n' >/etc/profile.d/iglu-mssql-tools.sh
# The igloo's secrets (spec §12.10), for login shells; code-server's terminals
# are interactive shells that are not, so bash.bashrc loads them too, and the
# language versions the agent writes (§12.22). Only for their owner (-O): dev can
# write the file, and root's shell would run what it says.
echo '[ -O /run/iglu/secrets.env ] && . /run/iglu/secrets.env' >/etc/profile.d/iglu-secrets.sh
cat /etc/profile.d/iglu-secrets.sh >>/etc/bash.bashrc
echo '[ -r /etc/profile.d/iglu-runtimes.sh ] && . /etc/profile.d/iglu-runtimes.sh' >>/etc/bash.bashrc

# Debian security updates, fetched through the egress proxy the agent sets for apt.
cat >/etc/apt/apt.conf.d/20auto-upgrades <<'APT'
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
APT

VENV=/opt/iglu/venv
if [ "$FLAVOUR" != base ]; then
	uv venv --python "$PYTHON_VERSION" "$VENV"
	uv pip install --python "$VENV" jupyterlab "jupyter-collaboration==$JUPYTER_COLLABORATION_VERSION" ipykernel pandas papermill \
		"jupyter-server-ydoc==$JUPYTER_SERVER_YDOC_VERSION" "jupyter-ydoc==$JUPYTER_YDOC_VERSION" "pycrdt==$PYCRDT_VERSION" \
		"jupyterlab-code-formatter==$JUPYTERLAB_CODE_FORMATTER_VERSION" "$BUILD"/jupyterlab_iglu-*.whl
	# Notebook cells format with ruff and the firm's ruff.toml (spec §12.21).
	install -d "$VENV/share/jupyter/lab/settings"
	cat >"$VENV/share/jupyter/lab/settings/overrides.json" <<'JSON'
{
  "jupyterlab_code_formatter:settings": {
    "preferences": { "default_formatter": { "python": ["ruff", "ruffformat"] } },
    "ruff": { "args": ["--config", "/etc/iglu/code-quality/ruff.toml"] },
    "ruffformat": { "args": ["--config", "/etc/iglu/code-quality/ruff.toml"] }
  }
}
JSON
	# %iglu in every IPython kernel of this Python: IPython reads sys.prefix/etc/ipython.
	install -d "$VENV/etc/ipython"
	echo 'c.InteractiveShellApp.extensions = ["jupyterlab_iglu"]' >"$VENV/etc/ipython/ipython_config.py"
	"$VENV/bin/python" -m ipykernel install --prefix /usr/local --name python3 --display-name "Python $PYTHON_VERSION"
	ln -sf "$VENV/bin/jupyter" "$VENV/bin/papermill" /usr/local/bin/
	printf 'PATH="%s/bin:$PATH"\n' "$VENV" >/etc/profile.d/iglu-venv.sh
	su - dev -c 'code-server --install-extension ms-python.python --install-extension ms-toolsai.jupyter'
fi

if [ -n "$GPU_DRIVER" ]; then
	# All of NVIDIA's packages from one version of the driver: apt would mix them.
	cat >/etc/apt/preferences.d/iglu-nvidia <<PIN
Package: libcuda* libnv* nvidia-* firmware-nvidia-*
Pin: version $GPU_DRIVER-*
Pin-Priority: 1001
PIN
	fetch "https://developer.download.nvidia.com/compute/cuda/repos/debian12/x86_64/cuda-keyring_${CUDA_KEYRING_VERSION}_all.deb" \
		"$CUDA_KEYRING_SHA256" cuda-keyring.deb
	dpkg -i cuda-keyring.deb
	apt-get update
	if [ "$FLAVOUR" = gpu ]; then
		# The node has the kernel module; here is only what programs load, and
		# nvidia-smi. Keeping the card awake is the node's work too.
		apt-get install -y --no-install-recommends nvidia-driver-cuda
		systemctl mask nvidia-persistenced.service
	else
		# NVIDIA's open modules, for cards from 2018 (Turing) on. DKMS builds them
		# again for each new kernel, so the headers follow the package of the kernel
		# that deploy/packer/linux/setup.sh chose.
		apt-get install -y --no-install-recommends linux-headers-6.12-amd64 nvidia-driver-cuda nvidia-kernel-open-dkms
		dkms status nvidia | grep -q ': installed' || die "the NVIDIA kernel module was not built"
		rm -f /var/lib/dkms/mok.* # a key made for this build; DKMS makes another
	fi
	# An igloo keeps this version: another one would not fit the node's driver,
	# and igloos seldom reach NVIDIA's repository.
	apt-get purge -y cuda-keyring
	[ "$(dpkg-query -W -f '${Version}' nvidia-driver-cuda | sed 's/-[^-]*$//')" = "$GPU_DRIVER" ] || die "the NVIDIA driver is not $GPU_DRIVER"
	uv pip install --python "$VENV" "torch==$TORCH_VERSION"
	"$VENV/bin/python" -c 'import torch; assert torch.version.cuda and torch.backends.cudnn.version()'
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

# What the template came with stays allowed whatever an igloo's extension
# policy says (spec §12.11): the agent reads this list.
su - dev -c 'code-server --list-extensions' | grep -E '^[A-Za-z0-9-]+\.[A-Za-z0-9._-]+$' >/opt/iglu/extensions

# The manifest: Debian packages, Python packages, code-server, apps and the agent.
dpkg-query -W -f '${Package}\t${Version}\t${Architecture}\n' |
	jq -R -s 'split("\n") | map(select(length > 0) | split("\t") | {name: .[0], version: .[1], arch: .[2]})' >/tmp/dpkg.json
if [ -x "$VENV/bin/python" ]; then
	uv pip list --python "$VENV" --format json | jq 'map({name, version})' >/tmp/pip.json
else
	echo '[]' >/tmp/pip.json
fi
tools=$(jq -n --arg pc "$PRE_COMMIT_VERSION" --arg pch "$PRE_COMMIT_HOOKS_VERSION" --arg ruff "$RUFF_VERSION" \
	--arg nb "$NBSTRIPOUT_VERSION" --arg pr "$PRETTIER_VERSION" --arg gl "$GITLEAKS_VERSION" \
	'{"pre-commit": $pc, "pre-commit-hooks": $pch, ruff: $ruff, nbstripout: $nb, prettier: $pr, gitleaks: $gl}')
jq -n --arg cs "$(dpkg-query -W -f '${Version}' code-server)" --arg agent "$(/usr/local/bin/iglu-agent -version)" \
	--arg gpu "$GPU_DRIVER" --argjson apps "[$apps]" --argjson tools "$tools" --slurpfile dpkg /tmp/dpkg.json --slurpfile pip /tmp/pip.json \
	'{"code-server": $cs, apps: $apps, tools: $tools, agent: $agent, "gpu-driver": $gpu, dpkg: $dpkg[0], pip: $pip[0]}' >"$BUILD/manifest.json"
rm -f /tmp/dpkg.json /tmp/pip.json
echo "provisioned $FLAVOUR"
