# Iglu at home

Iglu can be for one person on their own server: no accounts and no sign-in, everything one
person can use switched on, and a setup assistant in the browser that asks for the little it
needs. Each device asks for a passcode once.

This page is for that person. What a company needs is under [Installing](installing.md).

## What you need

- **A server with Proxmox VE 9.** Igloos are Proxmox containers and virtual machines. You can
  look around without one and connect it later.
- **A Linux container or machine for Iglu**, with Docker, or with Postgres 18 and systemd. It
  needs an address in your home network and, before igloos can start, one in the
  [igloo network](network.md) (`10.77.0.2` by default).
- **An API token for Proxmox.** `scripts/create-proxmox-role.sh` makes one that can touch
  igloos and nothing else ([Proxmox](proxmox.md#create-the-api-token)).

You need no domain, no certificate and no encryption key: Iglu makes the key itself.

> **Not there yet.** To open an igloo in the browser, Iglu still needs a
> [workspace domain](workspaces.md) in `IGLU_WORKSPACE_DOMAIN`. Doing without one, backups of
> Iglu made from the browser, and an installer that does the steps below are the next rows in
> [STATUS.md](../../STATUS.md#p4-order-of-work).

## Start Iglu

With Docker Compose, from a copy of this repository:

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

## The first start

The assistant takes a few minutes, and you can go back at any time.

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
only. If you share that network with others, put `IGLU_SETUP_CODE=` and a code of your choice in
`/etc/iglu/iglu.env` before you start Iglu, and the assistant asks for it.

Iglu keeps your answers in its database, encrypted. The key is `/var/lib/iglu/enc-keys`.
**Keep a copy of that file somewhere else:** without it the tokens in the database, and in
every copy of it, cannot be read again.

## The passcode

Each browser asks for the passcode once and is then remembered. It is forgotten after 180 days
without use, or when you remove it under **Home settings → Passcode & devices**.

- After 30 wrong passcodes in an hour Iglu takes no more until the hour is over. Browsers that
  it knows still work.
- A new browser has to be in your home network, or in a VPN into it such as WireGuard or
  Tailscale. **Take the passcode from anywhere** on the same page changes that. Think twice: six
  digits are then all that stands between the internet and your server.
- If you forget the passcode, set a new one on the server:

  ```sh
  docker compose -f deploy/docker-compose.yml --env-file /etc/iglu/compose.env --profile iglu \
    run --rm --entrypoint /usr/local/bin/iglu-admin iglu home passcode
  ```

  With systemd: `set -a; . /etc/iglu/iglu.env; set +a; iglu-admin home passcode`.

Iglu speaks plain HTTP at home. That is fine in a network that you trust. From outside, use a
VPN, or a reverse proxy with a certificate ([what it has to do](installing.md#behind-the-firms-reverse-proxy)).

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

## Settings in the environment

What is set in the environment goes before what the assistant saved, so a variable from the
[README](../../README.md#environment) works at home too. `iglu-admin` reads both.

A home has one person. To let somebody else in, install Iglu for a company on an unused database:
an Iglu cannot be changed from one to the other.

## Try it

`make demo-first-start` opens the setup assistant with a simulated Proxmox, on an empty database each
time. `make demo-home` is a home that is set up already, with some igloos and the passcode 246810.
