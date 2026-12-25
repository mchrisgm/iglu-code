# Iglu spec: Iglu at home

## Summary

Status: version 1, 25 December 2026. The build is tier P4 in [STATUS.md](../STATUS.md), which says what is done.

One person installs Iglu on their own home server, opens it in a browser, answers a few friendly questions and starts working. There are no accounts. Everything one person can use is on, and each feature can be switched off. A backup of an earlier Iglu can be put back instead.

This document extends the original Iglu specification (`Iglu-build-prompt.md`) and [the one for Iglu without Entra](spec-without-entra.md), and continues their numbering at §44. (§50 to §55 are [the one for AI assistants](spec-assistants.md).) Both stay in force, except for the lines listed in §58. A firm's installation behaves exactly as before.

### What the owner decided

| Point | Decision | When |
| --- | --- | --- |
| Who may open Iglu at home | Each device enters a passcode once, and is then remembered | 25 December 2026 |

### What was assumed

| Point | Assumption | Why |
| --- | --- | --- |
| What a home server is | A machine that runs Proxmox VE 9 | Igloos are Proxmox containers and virtual machines, and nothing in this extension changes that |
| How many people | One | Several people at home need accounts, which is what the company mode is for |
| Whether a home has its own domain and certificates | It has neither | Most do not, so nothing may depend on it. Someone who has both can use them |

## 44. Home mode

### 44.1 The owner

An installation is for a **company** or for a **home**. `identity.company_provider` says which: the value `home` stands beside `microsoft` and `oidc`. It is set by the first start and is not offered in Admin → Settings, and an import of a configuration does not change it.

At home there is one person, the **owner**. They are an ordinary person in the database with one identity, of the provider `home`, so that everything that asks for a user, a group or a permission works as it does at a company. Nobody else can be invited, given a role or signed in.

The owner holds every permission in the catalogue. Three rules that need a second person are switched off: `admins.require_four_eyes` is off, `admins.min_admins` is 1, and a step-up check passes, because there is nothing to sign in again with.

### 44.2 The passcode

- The owner chooses a passcode of at least 6 characters in the first start. Passcodes that are one repeated character or a simple run, such as 123456, are refused.
- A browser without a session shows one page: "Enter your passcode". The right one starts a session, and that device is remembered.
- A device's session ends 180 days after it was last used, when the owner signs it out, or when the passcode is changed and the owner asks for the other devices to be signed out.
- Iglu stores a bcrypt hash of the passcode and never the passcode.
- Wrong passcodes are limited per address, as sign-ins are, and to 30 an hour over all addresses together. After that only devices that are already known get in until the hour is over. Six digits then take about two years of guessing on average.
- A passcode is taken only from a device on a private network (RFC 1918, RFC 4193, link-local, loopback and the shared range that VPNs such as Tailscale use), unless the owner allows other addresses in Settings. A device in the same IPv6 network as the server counts as near too, because homes give out public IPv6 addresses. A request that a proxy forwards has to be near all the way: every address that a proxy names is checked.
- Every attempt is in the audit log. A device that enters the passcode for the first time makes a notice to the owner.
- Whoever forgot the passcode sets a new one on the server with `iglu-admin home passcode`.

### 44.3 What the owner sees

The app is the same, without the parts that need other people: approvals, reviews and access requests, sharing and live collaboration, people, roles, groups, policies, barriers, invitations, budgets, the warning about too few admins, the bar that says "Admin mode", and accounts on the profile page. Their addresses still work for whoever types them, because hiding is not a rule. "Sign out" is not in the top bar: its place is "Forget this device", beside the list of devices.

"Home settings" stands in the navigation: features (§46), passcode and devices, Proxmox, GitHub, and backups (§49), each a page a person can read without knowing Iglu's terms. The last page, "Advanced", leads to the pages of the admin area that one person can use, such as templates, data sources and all settings.

Texts, tutorials and help say nothing about colleagues, approvals or a firm at home. A tutorial can test `home` in its conditions, and a section of the help can be for a home or for a company alone.

## 45. The first start

### 45.1 When it appears

Iglu starts with nothing but the address of its database, `IGLU_DATABASE_URL`. If the database holds no installation and the environment does not configure one (`IGLU_BASE_URL` is not set), Iglu serves the first start and nothing else. An installation that is configured by its environment never sees it, now or after an upgrade.

`IGLU_ENC_KEYS` is made on that first start if it is missing, and kept in `enc-keys` in the data folder (`IGLU_DATA_DIR`, `/var/lib/iglu` unless set), readable by Iglu only. Iglu never makes a new key for a database that already holds an installation.

What the first start collects goes into the database, sealed with those keys, under the names of the environment variables that a company would set. At each start Iglu reads them as if they were in the environment. A variable that is really set wins. So both ways to configure Iglu meet the same checks, and there is one list of what can be wrong.

### 45.2 Who may use it

Until it is finished, whoever reaches the address can set Iglu up. So:

- it answers private networks only, by the same test as §44.2;
- it answers only when it was opened by an IP address, a name without a dot, or a name in `.local`, `.lan`, `.home`, `.internal`, `.home.arpa` or `localhost`. A page on the internet that makes its own name point at the home network (DNS rebinding) then reaches nothing;
- with `IGLU_SETUP_CODE` set, it asks for that code. The installer (§56) sets one and prints a link that carries it;
- secrets that are already configured, such as a Proxmox token from the installer, are never shown, only that they are there;
- it can be finished once. After that its addresses answer 404.

### 45.3 The pages

One window in the middle of the screen, in the manner of the setup assistant on a Mac: a large symbol, one question, one main button, Back, and a quiet way to skip what can wait. Nothing is asked that Iglu can find out. Each page works with the keyboard, with a screen reader and at 360 px.

| # | Page | Asks | Can be skipped |
| --- | --- | --- | --- |
| 1 | Welcome | **Set up new** or **Restore from backup** | |
| 2 | Who will use Iglu? | **Just me, at home** or **My team or company** | |
| 3 | You | A name, a passcode (twice), and the time zone, filled in from the browser | |
| 4 | Your server | The Proxmox address, token and storage. It is tested at once, and the server's certificate is shown to be trusted. Already filled in if the installer did it | Yes: Iglu opens, and Home settings has the page |
| 5 | Features | Everything is on. Switches in groups (§46) | |
| 6 | GitHub | A personal access token, for repositories | Yes |
| 7 | Ready? | What was chosen, with a way back to each | |
| 8 | Done | Progress, then "Start using Iglu" | |

**My team or company** leads to: the address of Iglu and the domain of the workspaces; Microsoft or OpenID Connect, with its values; the first admin; Proxmox; the summary. After that the first admin signs in and finds the eight steps of §29.3, which stay as they are.

**Restore from backup** is §49.4.

What was typed survives a reload of the page, except for secrets.

### 45.4 Finishing

Iglu tries the whole configuration before it saves anything: it reads it with the same code that starts the server, connects to Proxmox and looks for the network that igloos need. What is wrong is shown on its page, in words that say what to do. Then the installation, the owner, their session and their features are saved in one transaction. The server goes on into its normal start in the same process, the browser waits for it, and no restart is needed.

## 46. Features

### 46.1 The switches

A feature is a named set of policy fields. In home mode Iglu keeps one grant policy, "Home", which holds the fields of every feature that is on, and gives it to Everyone. The switches in the wizard and those under Home settings are the same, and a change applies to running igloos within a minute, as any change of a policy does.

| Group | Feature | What it switches |
| --- | --- | --- |
| Apps | JupyterLab | notebooks in the browser |
| | RStudio | R in the browser |
| | Your own editor | VS Code on a laptop, over SSH, and ports forwarded to it |
| | Any extension | extensions from the marketplace |
| Igloos | Administrator rights | `sudo` |
| | Docker | containers inside igloos |
| | Virtual machines | Linux and Windows virtual machines, with desktops |
| | Graphics cards | a card for an igloo |
| | Stop idle igloos | after two hours without use |
| Work | GitHub | repositories, pushing, pull request igloos, new repositories |
| | Websites | sites served from igloos |
| | Jobs | runs on demand and on a schedule |
| | AI assistants | assistants inside igloos, and Iglu for assistants outside them, with all that the owner may do ([§52](spec-assistants.md)) |
| | Network drives and databases | data sources |
| Safety | Internet access | igloos may reach the internet |
| | Autosave and save points | |
| | Igloo backups | nightly, on the Proxmox backup storage |
| | Secret check | a warning when a commit holds a secret |
| Help | Tutorials and tips | |

VS Code and the terminal are always on: without them an igloo has no use. A feature that cannot work yet is on all the same and says what it waits for, such as a graphics card.

### 46.2 Everything in the catalogues

A company names what each group may use: templates, package profiles, AI providers and so on. At home the owner may use all of it. Iglu keeps those lists in the "Home" policy equal to the catalogues, so that a new template can be used without anyone allowing it. Sizes follow the server: one igloo may be as large as the largest node.

## 47. Workspaces and sites without a domain

A company serves every workspace and site under a name of its own, which needs wildcard DNS and a wildcard certificate. A home has neither. Serving them on Iglu's own origin is not an option: a page made in an igloo could then act as the owner (§31).

- Each app of an igloo and each site gets a **port** of its own on Iglu's address, from `IGLU_HOME_PORTS` (`8800-8899` unless set). A port is an origin of its own. It is given at the first use and stays, so that bookmarks and an editor's own storage last, and it is free again when the igloo or site is deleted.
- Browsers send a cookie to every port of a host. So Iglu takes its own cookies out of every request that it passes to an igloo, as it does today, and each port's cookie has a name of its own. A change always needs an `Origin` that is Iglu's own, with the port.
- Links use the address that the browser used, so that Iglu works by IP address, by name and after the router gave it another address.
- Whoever has a domain and a reverse proxy sets `IGLU_BASE_URL` and `IGLU_WORKSPACE_DOMAIN`, and gets names in place of ports.

## 48. HTTPS at home

Browsers keep some abilities for pages with HTTPS: the clipboard, previews inside VS Code, installing Iglu as an app. A home server has no certificate that browsers know.

- Iglu works over plain HTTP on the home network from the first minute. Its cookies then lack the `Secure` flag and the `__Host-` prefix, which browsers refuse without HTTPS.
- "Secure connection" in Home settings switches HTTPS on. Iglu makes a certificate authority of its own, which is limited to names of home networks, private addresses and the addresses it was opened at, and a certificate from it. The page has the file to install and says how for Windows, macOS, iOS, Android and Linux.
- The same ports then answer both. **Use HTTPS only** ends plain HTTP: a device that still comes that way is taken to HTTPS, or to the page with the certificate if it does not trust it yet.
- That switch works only for a request that itself came over HTTPS, so that nobody locks themselves out.

## 49. Backup and restore

### 49.1 What a backup is

One file that holds everything Iglu itself knows: the database, and the keys that open the secrets in it. It is encrypted with a passphrase. The igloos are not in it: their disks are on Proxmox, and Proxmox backs them up (§15.3). A manifest in the file says which Iglu made it, when, and what is in it.

### 49.2 Making one

- **Download a backup** in Home settings makes one and gives it to the browser.
- A daily backup goes to a folder that the owner chooses, such as a network drive on the server. Iglu keeps 14 of them. The passphrase of both is the one the owner gave, kept sealed.
- A daily backup that fails makes a notice, and the page says why. A folder that is gone is not made again, because a disk that is not mounted looks like that.
- `iglu-admin backup` does the same on the server, for a company too. A company's app has no such download, because the file holds every secret (§3).

### 49.3 The format

- Iglu's version and schema, and a list of tables with their row counts; each table's rows as PostgreSQL's own `COPY` text; the keys; and what a company keeps in its environment and that means the same on another server, which leaves out files, ports, `iglu-hostd` and the secrets store. All tables are from one snapshot of the database.
- Encrypted and checked with [age](https://age-encryption.org/v1) and a passphrase, whose format and tools are public: the owner can open the file without Iglu.

### 49.4 Putting one back

- Only in the first start, on an empty database: "Restore from backup", then the file and its passphrase. Iglu shows whose it is, from when, and how many igloos it knows, and asks for a yes.
- A backup of an older Iglu is brought up to date on the way. One of a newer Iglu is refused, with the version to install.
- It is all or nothing: if a row does not fit, the database is empty as before.
- Sessions are not put back. The device that restored is signed in once it entered the passcode of the backup, and every other device enters it again. AI assistants and the `iglu` command are signed out too.
- The Backups page of a home compares the igloos that Iglu knows with what Proxmox has. It lists those that are missing, says which of them Proxmox has a backup of, and brings those back. A company has `iglu-admin dr restore` for that (§15.3).
- A backup of a company can be put back too, with the values of its environment. What the new server's environment sets goes before them.

## 56. The installer

`scripts/install-home.sh`, run on the Proxmox server, takes a new home server to the link that opens the first start:

- it checks the version of Proxmox VE, the free space and that nothing of Iglu is there yet, says what it will do, and asks;
- it builds Iglu from the copy that it came with, in a container that it deletes afterwards;
- it makes the network for igloos, the gateway with its firewall and its resolver, Iglu's role and token, a container for Iglu with its database, and `iglu-hostd`;
- it prints the link, with the setup code;
- it builds the first template, while the owner answers the assistant.

Every step is one that the admin guide describes, done by the same scripts. It can be run again after a failure, and from a newer copy to update Iglu. `--uninstall` takes away what it made, after a yes, except for igloos and their network.

## 57. Data model, API and tests

### 57.1 Data model

`installation` has at most one row: the sealed values, the passcode's hash, the features that are off, whether passcodes are taken from outside, the certificate for HTTPS with its sealed key, the nightly backup, and when it was set up.

`home_ports` has a row for each port that is given: the port, and the igloo and app or the site that has it.

### 57.2 API

All of it in `api/openapi.yaml`.

| Path | For |
| --- | --- |
| `GET /api/first-start` | what is already configured, and whether a code is needed |
| `POST /api/first-start/proxmox` | tests a connection and lists the storages |
| `POST /api/first-start/finish` | checks and saves |
| `POST /api/first-start/restore` | puts a backup back |
| `POST /auth/passcode` | starts a device's session |
| `GET /api/home` | what Home settings shows |
| `GET`, `PUT /api/home/features` | the switches |
| `PUT /api/home/passcode` | changes it |
| `POST /api/home/proxmox/look`, `PUT /api/home/proxmox` | tests and changes the connection |
| `PUT`, `DELETE /api/home/github` | connects and disconnects GitHub |
| `GET`, `POST`, `PUT /api/home/https` | shows HTTPS, makes the certificate for the address in use, and ends plain HTTP |
| `GET /iglu.crt` | the certificate, for a device that has to trust it |
| `GET`, `PUT /api/home/backup`, `GET /api/home/backup/file` | shows and sets the backups, and makes one to download (§49.2) |
| `GET`, `POST /api/home/backup/igloos` | the igloos that Proxmox lost, and bringing them back (§49.4) |

### 57.3 Security rules

1. Nothing but the first start, the health checks and the app's own files is served until an installation is saved, and the first start is never served after that.
2. The first start and the passcode answer private networks only (§44.2, §45.2).
3. A passcode, a token, a passphrase and a key are never logged, never in an error, never in the audit log and never sent back.
4. A page made in an igloo is never on Iglu's own origin (§47).
5. Iglu's own cookies never reach an igloo.
6. A restore reads its file as data: only tables that this Iglu knows, only by `COPY`, never a statement from the file.
7. Nothing in home mode loosens a check for a company.

### 57.4 Mock mode

`IGLU_DEMO=home` (`make demo-home`) is a home with the demo's igloos and the passcode 246810. `IGLU_DEMO=first-start` (`make demo-first-start`) opens the first start on an empty database, with a mock Proxmox.

### 57.5 Acceptance criteria

1. With `IGLU_DATABASE_URL` alone, Iglu serves the first start. After "Just me, at home" the browser is in Iglu with no restart and no sign-in.
2. A second browser is asked for the passcode once, and not again after it was closed and opened.
3. A wrong passcode is refused, and the 31st within an hour is refused from any address, even when it is right.
4. The first start and the passcode page refuse a public address, and the first start a foreign `Host`.
5. The owner may do everything in the permission catalogue.
6. Every feature that is switched off is refused by the API as well as hidden.
7. A new template, package profile or AI provider can be used without a change of a policy.
8. An igloo's app opens on a port of its own on a server with no DNS name, and its page can neither read Iglu's API nor change anything through it.
9. A backup made on one server and put back on an empty one gives the same igloos, settings, secrets and audit log, and the audit chain verifies.
10. A backup from an older schema is brought up to date, one from a newer schema is refused, and a damaged one leaves the database empty.
11. An installation that is configured by its environment starts as before and never serves the first start.
12. On a real Proxmox VE, the installer leads to an igloo that opens in the browser.

### 57.6 Build order

| # | Row | Sections |
| --- | --- | --- |
| 1 | Home mode, the first start, features | §44, §45, §46 |
| 2 | Ports for workspaces and sites, HTTPS | §47, §48 |
| 3 | Backup and restore | §49 |
| 4 | The installer, its test on a real Proxmox VE, the guide, the close of the tier | §56 |

## 58. Changes to the earlier specs, and what is left out

- §3 said that Iglu refuses to start without its configuration. It still does, except for a database with no installation and an environment without `IGLU_BASE_URL`, where it serves the first start.
- §4 and §35.1 knew two company sign-ins. `home` is a third, for one person.
- §20 and §24.1 gave every workspace and site a name. At home it may be a port (§47).
- §29.3 keeps its eight steps for companies, after the first start.

Left out of this version: more than one person at home; turning a home into a company; a home server without Proxmox VE; opening Iglu to the internet without a VPN or a proxy of one's own.
