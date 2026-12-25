# Iglu at home

Iglu can be for one person on their own server: no accounts and no sign-in, everything one
person can use switched on, and a setup assistant in the browser that asks for the little it
needs. Each device asks for a passcode once.

This page is for that person. What a company needs is under [Installing](installing.md).

## What you need

A server with **Proxmox VE 9** or newer, an Intel or AMD processor and 8 GB of memory. Igloos are
Proxmox containers and virtual machines. They need a storage that can keep save points, which is ZFS,
LVM-thin or Ceph, with 40 GB free. Proxmox's own installer makes one unless you tell it not to.

You need no domain, no certificate and no encryption key: Iglu makes the key itself.

No such server? [Start Iglu without the installer](#without-the-installer), look around, and connect
Proxmox later.

## Install

Open a shell on the Proxmox server, as `root` (**your node → Shell** in Proxmox), and run:

```sh
curl -fsSL https://github.com/mchrisgm/iglu-code/archive/refs/heads/main.tar.gz | tar -xz
iglu-code-main/scripts/install-home.sh
```

The script says what it is about to do, asks once, and prints a link after 10 to 25 minutes. Open the link
on a computer or phone in your home network: that is [the first start](#the-first-start). Leave the
script running meanwhile, because it goes on to make the template that your igloos are copied from.

If something goes wrong, the reason is at the end of what it printed and in
`/etc/iglu/home/install.log`. Run it again, and it goes on where it stopped.

What it makes, and nothing else:

| What | Where |
|---|---|
| Iglu and its database | The container `iglu`, with an address from your router and 16 GB of disk |
| A network for igloos | A bridge of their own, such as `vmbr1`, with `10.77.0.0/22`. They reach the internet, and neither your home network nor Proxmox |
| The gateway that keeps them apart | `iglu-gateway.service` on the server, and Proxmox's firewall, which it turns on. What reaches your server today still does |
| A user in Proxmox | `iglu@pve`, which can manage igloos and none of your other guests |
| Iglu's helper on the server | `iglu-hostd.service`, for network drives, databases and graphics cards |
| The template | The container `iglu-data-plus`, with VS Code, JupyterLab and RStudio |

It builds Iglu from the copy that you downloaded, in a container that it deletes afterwards.

**Have your router always give the container `iglu` the same address**, or your bookmarks and your
other devices lose it. Most routers call that a fixed or reserved address.

**If Proxmox has firewall rules already**, for the server or for other guests, those did nothing while the
firewall was off, and will from then on. The script shows them before it asks. Make sure that they let
you in.

**If you let the server forward for other networks later**, for a VPN for example, run the script once
more. Until then the gateway lets nobody in your home network through to those.

| Option | For |
|---|---|
| `--storage NAME` | Igloos' disks, instead of the storage with the most room |
| `--backup-storage NAME` | [Proxmox's nightly backups of igloos](backups.md#turning-it-on). Without it the script takes the first storage for backups other than `local`, if there is one. Iglu can then read and delete every backup on that storage, also those of your other guests, so give it a storage of its own if you mind. Later you change it under **Admin → Settings** |
| `--yes` | Not asking |

### Update

Put the copy that you have aside, and run the script of a new one:

```sh
rm -rf iglu-code-before && mv iglu-code-main iglu-code-before
curl -fsSL https://github.com/mchrisgm/iglu-code/archive/refs/heads/main.tar.gz | tar -xz
iglu-code-main/scripts/install-home.sh
```

Igloos keep running. If Iglu's agent changed,
the script makes a new template too, and igloos that you make from then on use it.

To go back, run `iglu-code-before/scripts/install-home.sh`. Iglu keeps its database as it is, which
[the release before](../compatibility.md#the-database) can use.

### Uninstall

`iglu-code-main/scripts/install-home.sh --uninstall` takes all of it away, after a yes. Three things stay:

- **your igloos**, if there are any left, with their network. Another Iglu can take them over, but only
  from a [backup](#backups) of this one. Once you deleted them, run it again;
- **Iglu's own backups**, in `/var/lib/iglu/backups`;
- **Proxmox's firewall**, turned on as it is.

## The first start

The first page asks whether to **Set up new** or to [**Restore from a backup**](#restore-from-a-backup).
Setting up takes a few minutes, and you can go back at any time.

| Page | What it asks |
|---|---|
| **Who will use Iglu?** | **Just me, at home**, or **My team or company** |
| **You** | Your name, a passcode and your time zone |
| **Your server** | The address of Proxmox, the token and where igloos keep their disks. Iglu tries them at once. You can skip this page |
| **Features** | Everything is on. Switch off what you don't need |
| **GitHub** | A token, so that igloos can clone and push your repositories. You can skip this page |
| **Ready?** | What you chose, with a way back to each page |

**The certificate of Proxmox** is one that Proxmox made itself, so Iglu shows its fingerprint
and asks whether it is your server. Proxmox shows the same fingerprint under
**your node → System → Certificates**.

**Until you finish, whoever opens that address can set Iglu up.** It answers your home network
only. The installer sets a code that has to be entered first, and its link carries the code. Without the
installer, put `IGLU_SETUP_CODE=` and a code of your choice into the environment before you start Iglu
if you share that network with others.

Iglu keeps your answers in its database, encrypted. The key is `/var/lib/iglu/enc-keys`.
Without that file nobody can read the tokens in the database, or in a copy of it. A
[backup](#backups) holds both.

## The passcode

Each browser asks for the passcode once and is then remembered. It is forgotten after 180 days
without use, or when you remove it under **Home settings → Passcode & devices**.

- After 30 wrong passcodes in an hour Iglu takes no more until the hour is over. Browsers that
  it knows still work.
- A new browser has to be in your home network, or in a VPN into it such as WireGuard or
  Tailscale. **Take the passcode from anywhere** on the same page changes that. Think twice: six
  digits are then all that stands between the internet and your server.
- If you forget the passcode, set a new one on the Proxmox server:

  ```sh
  pct exec $(cat /etc/iglu/home/iglu) -- sh -c 'set -a; . /etc/iglu/iglu.env; set +a; /usr/local/bin/iglu-admin home passcode'
  ```

  With Docker Compose:

  ```sh
  docker compose -f deploy/docker-compose.yml --env-file /etc/iglu/compose.env --profile iglu \
    run --rm --entrypoint /usr/local/bin/iglu-admin iglu home passcode
  ```

## Where apps and websites open

VS Code, JupyterLab and the other apps of an igloo, and each website that you host, open on a
port of their own on Iglu's address, such as `http://192.168.1.20:8801`. The port stays with the
app or website until you delete it, so you can bookmark it. A browser that Iglu does not know is asked for
the passcode there too.

Iglu listens on ports 8800 to 8899. If something in front of Iglu filters ports, let these
through as well as 8787. To use others, set `IGLU_HOME_PORTS`, for example to `9000-9049`. Ports
that another program has are left out.

If you own a domain and run a reverse proxy, you can have names in place of ports. Set
`IGLU_BASE_URL` and `IGLU_WORKSPACE_DOMAIN` in the environment, as [Workspaces](workspaces.md) says.

## Secure connection

Iglu speaks plain HTTP at first. That works at once, and it is fine in a network that you trust. HTTPS
is better: nobody on the network can read along, and browsers then allow the clipboard, previews
inside VS Code and installing Iglu as an app.

**Home settings → Secure connection** sets it up:

1. **Make a certificate.** Browsers know no certificate for a server at home, so Iglu makes its own.
2. **Trust it on this device.** The page has the file, and the steps for Windows, macOS, iPhone
   and iPad, Android and Linux.
3. **Continue with HTTPS.** Iglu checks that this browser trusts the certificate, and asks for the
   passcode once more.

Every other device does steps 2 and 3 once. The page shows the address to open there.

**Use HTTPS only** ends plain HTTP. Your other devices, AI assistants and the `iglu` command are
signed out, and sign in again over HTTPS. The switch works only on a device that uses HTTPS already, so you cannot lock
yourself out.

- The certificate is good for your home network and this server only. Nobody can use it to pretend
  to be your bank, not even with its key, which Iglu keeps encrypted in its database.
- If you download the certificate over a network that you do not trust, compare its fingerprint with
  that on another device before you trust it.
- If the server gets another address in your network, the certificate still works. For a name or a public address that it
  does not cover, the page offers a new one, which every device has to trust again.
- Programs on your computer that use Iglu, such as the `iglu` command and AI assistants, have to
  trust the certificate too, and need the address with `https://`. Most of them use the
  computer's own list. Node programs may need `NODE_EXTRA_CA_CERTS=<path to iglu.crt>`.

From outside your home, use a VPN, or a reverse proxy with a certificate of its own
([what it has to do](installing.md#behind-the-firms-reverse-proxy)). Then you don't need this page.

## Features

**Home settings → Features** has the switches of the assistant. A change reaches running igloos
within a minute, and nothing you made is deleted.

| Group | Features |
|---|---|
| Apps | JupyterLab, RStudio, Your own editor, Any extension |
| Igloos | Administrator rights, Docker, Virtual machines, Graphics cards, Stop idle igloos |
| Work | GitHub, Websites, Jobs, AI assistants, Network drives and databases |
| Safety | Internet access, Autosave and save points, Igloo backups, Secret check |
| Help | Tutorials and tips |

VS Code and the terminal are always on. Behind the switches is one
[policy](policies.md), "Home", which Iglu keeps up to date by itself: a template, a package
registry or an AI assistant that you add can be used at once. Changes you make to that policy by
hand are undone.

## AI assistants on your laptop

Claude Code, Codex, VS Code and others can use Iglu as you do: make igloos, write and run code in
them, publish sites, and change how Iglu is set up. **Profile → AI assistants** has the line that
connects each. Your browser then opens Iglu, and you choose what the assistant may do.

An assistant never learns the passcode. It cannot change it, nor the connection to Proxmox or GitHub.
A new passcode does not disconnect your assistants: do that on your profile. What they can do, and
what they leave to you, is in [Iglu for AI assistants](mcp.md).

## Proxmox and GitHub later

**Home settings → Proxmox** connects a server or changes it. Iglu tries it, saves it and starts
again, which takes a few seconds; igloos keep running. They stay on the server they are on, so
on another one Iglu does not find them.

**Home settings → GitHub** takes a fine-grained personal access token. The link there opens
GitHub's form with everything filled in:

| Permission | For |
|---|---|
| Contents, read and write | Cloning and pushing |
| Pull requests, read and write | Igloos for pull requests, and opening one |
| Administration, read and write | Making new repositories |
| Workflows, write | Pushing changes to GitHub Actions |
| Commit statuses and metadata, read | The list of repositories and pull requests |

Choose **All repositories**, or only those that igloos may touch. The token ends on the day
you choose, a year at most. Then make a new one and choose **Use another token**.

## Backups

One encrypted file holds everything that Iglu knows: your igloos, settings and history, the
tokens for Proxmox and GitHub, and the key that opens them. **Home settings → Backups** makes it.

1. **Choose a passphrase**, of at least 12 characters. Nobody can open a backup without it, so keep
   it where you keep your other passwords, and not only on this server.
2. **Download a backup**, or name a folder of the server that gets one **every day**. Iglu keeps
   the last 14 there. Use another disk or a network share: a folder on the server's own disk goes
   when the disk does.

If a daily backup fails, you get a notice, and the page says why. Iglu tries again every 15 minutes.
It never makes a daily folder that has gone missing, because a disk that is not mounted looks the
same, and the backups would then fill the wrong one.

**The files in your igloos are not in it.** They are on Proxmox, which makes backups of its own once it
has a storage for them ([Igloo backups](backups.md#turning-it-on)).

### Let Iglu into the folder

**With the installer** Iglu has a folder already: name `/mnt/backups/iglu` on the page. It is
`/var/lib/iglu/backups` on the Proxmox server, so on the disk that you want to be safe from. Put another disk
or a network share in its place, here mounted at `/mnt/usb`:

```sh
install -d -m 0700 /mnt/usb/iglu
chown --reference=/var/lib/iglu/backups /mnt/usb/iglu
pct set $(cat /etc/iglu/home/iglu) -mp0 /mnt/usb/iglu,mp=/mnt/backups/iglu
pct reboot $(cat /etc/iglu/home/iglu)
```

Without it, Iglu runs as a user of its own and may write to `/var/lib/iglu` only. Give it one more
folder, here `/mnt/backups/iglu`, and then name that folder on the page.

With systemd:

```sh
install -d -o iglu -g iglu -m 0700 /mnt/backups/iglu
install -d /etc/systemd/system/iglu-server.service.d
printf '[Service]\nReadWritePaths=-/mnt/backups/iglu\n' > /etc/systemd/system/iglu-server.service.d/backups.conf
systemctl daemon-reload && systemctl restart iglu-server
```

With Docker Compose, make the folder for the user 65532, and mount it in a file of your own that you
name with a second `-f` whenever you start Iglu:

```sh
install -d -o 65532 -g 65532 -m 0700 /mnt/backups/iglu
cat > /etc/iglu/backups.yml <<'EOF'
services:
  iglu:
    volumes: [/mnt/backups/iglu:/mnt/backups/iglu]
EOF
docker compose -f deploy/docker-compose.yml -f /etc/iglu/backups.yml --env-file /etc/iglu/compose.env --profile iglu up -d iglu
```

### From the command line

`iglu-admin backup FILE` makes the same file on the server, and reads the passphrase from stdin.
It works for a company too, whose app has no such download, because the file holds every secret.

```sh
set -a; . /etc/iglu/iglu.env; set +a
iglu-admin backup /root/iglu-$(date +%F).tar.gz.age
```

The format is public: `age -d FILE | tar -xz` opens a backup without Iglu, with
[age](https://age-encryption.org) and the passphrase.

## Restore from a backup

A backup goes into a new Iglu, whose database nobody has used:

1. **Switch the old Iglu off**, if it still runs. Two of them get in each other's way on the same
   Proxmox server.
2. [Install Iglu](#install) on the new server and open it. Its version has to be that of the backup
   or a newer one.
3. Choose **Restore from a backup**, then the file and its passphrase. Iglu shows whose backup it is,
   and from when, before it changes anything.
4. Open Iglu, and enter the passcode that you had when the backup was made. Your other devices enter
   it once more too, and AI assistants and the `iglu` command have to be connected again.
5. Run the install script once more. The templates that the old Iglu knew are on the old server, and
   one that was made before the restore does not trust the Iglu that came back.

Either all of the backup is put back or nothing is. If the new server cannot use the Proxmox server of the
backup, Iglu says so and starts without one: connect it under **Home settings → Proxmox**.

**Igloos that Proxmox has lost**, because it is new as well, are listed under **Home settings →
Backups → Missing igloos**. Those that Proxmox has a backup of come back from there, as they were then.
If the list says that there is none, although Proxmox has one on another storage, set that storage
first: the page has a link to the setting.

Some more, if it applies to you:

- **What the environment of the new server sets goes before what is in the backup**, except for
  `IGLU_ENC_KEYS`: remove it, unless it has the keys of the backup. Iglu puts them into
  `/var/lib/iglu/enc-keys`.
- **A company's backup** is restored in the same way, without `IGLU_BASE_URL` in the environment while
  you do it, because Iglu shows the first page only then. The backup brings that address along, and the
  company's DNS and HTTPS proxy have to point to the new server. What goes with a file on the server is
  not in the backup: set the variables of `iglu-hostd` and of a secrets store there again.
- **Iglu puts a new schema in the place of the old one**, so its database user has to own the database,
  and rights that you gave other database users are gone. Give them again, such as those of
  [`audit-grants.sql`](../ops/audit-grants.sql).

## Without the installer

For a look around without Proxmox, or if you would rather do the steps yourself, start Iglu with
Docker Compose from a copy of this repository:

```sh
install -d -m 0700 /etc/iglu
install -d -o 65532 -g 65532 -m 0700 /var/lib/iglu
echo "IGLU_DB_PASSWORD=$(openssl rand -hex 24)" > /etc/iglu/compose.env
chmod 600 /etc/iglu/compose.env
docker compose -f deploy/docker-compose.yml --env-file /etc/iglu/compose.env --profile iglu up -d --build iglu
```

Don't make the `/etc/iglu/iglu.env` that a company needs. Iglu shows the setup assistant only
while its database is unused and nothing sets `IGLU_BASE_URL`.

With systemd, follow [Installing](installing.md#with-systemd) and put only
`IGLU_DATABASE_URL` in the environment file.

Then open `http://<the server's address>:8787` on a computer in your home network.

**Before igloos can start**, Iglu needs `10.77.0.2` on [their network](network.md), a
[token](proxmox.md#create-the-api-token) for Proxmox and a [template](templates.md). The installer
does the same things with the same scripts. It works on a single server; for a cluster, follow those guides.

If you did some of this by hand already and want the installer after all, take away what you made
first: it stops when it finds a pool `iglu` or an `iglu-hostd` that it did not make.

## Settings in the environment

What is set in the environment goes before what the assistant saved, so a variable from the
[README](../../README.md#environment) works at home too. `iglu-admin` reads both.

A home has one person. To let somebody else in, install Iglu for a company on an unused database:
an Iglu cannot be changed from one to the other.

## Try it

`make demo-first-start` opens the setup assistant with a simulated Proxmox, on an empty database each
time. `make demo-home` is a home that is set up already, with some igloos and the passcode 246810.
