# Changelog

Notable changes to Iglu, written for the people who run and use it. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions will follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html) from the first release.

## [Unreleased]

Iglu has no release yet. Progress towards the first one is tracked in
[STATUS.md](STATUS.md).

### Added

- Iglu at home, for one person on their own server (§44 to §46 of the [extension](docs/spec-home.md)): no accounts, a passcode that each device enters once, everything one person can use switched
  on, and **Home settings** to switch off what is not needed and to connect Proxmox and GitHub. Read [Iglu at home](docs/admin/home.md), or try `make demo-home`.
- A setup assistant in the browser for a new installation, at home or for a company: start Iglu with the address of its database and nothing else, and open it from a computer in the same network. It tries
  Proxmox, the sign-in and GitHub before it saves anything, and makes the encryption key. An installation that its environment file configures does not change. `make demo-first-start` shows it.
- Apps and websites at home without a domain (§47): each opens on a port of its own on Iglu's address, from `IGLU_HOME_PORTS` (8800 to 8899 unless set). Links use the address that you opened Iglu at.
- HTTPS at home (§48): **Home settings → Secure connection** makes a certificate, says how each kind of device comes to trust it, and can end plain HTTP. Read [Secure connection](docs/admin/home.md#secure-connection).
- Backups of Iglu itself (§49): **Home settings → Backups** makes one encrypted file with everything Iglu knows, as a download or every day into a folder, and the first page of a new Iglu offers
  **Restore from a backup**. Igloos that Proxmox lost are listed there and come back from Proxmox's own backups. `iglu-admin backup` makes such a file for a company too. Read [Backups](docs/admin/home.md#backups).
- An installer for a server at home (§56): `scripts/install-home.sh` on a Proxmox VE server makes the network for igloos, a container with Iglu and its database, and the first template, and prints the link that opens
  the setup assistant. Run it again to update, or with `--uninstall` to take it away. Read [Install](docs/admin/home.md#install).
- AI assistants that work in Iglu as their person ([extension](docs/spec-assistants.md) §50 to §54): point Claude Code, Codex, VS Code or another assistant at
  `<your Iglu address>/mcp` and sign in. With the new value `full` of the policy field **Iglu for AI assistants** it makes igloos, writes and runs code in them (with PowerShell in Windows igloos), publishes, shares, and does
  whatever else the person may, with the same policies and approvals. Admin roles count only if the person ticks them. **Profile → AI assistants** connects and disconnects them, and shows
  what they did. It stays off until an admin allows it for a group, and nothing changes for groups at `read` or `actions`. Read [Iglu for AI assistants](docs/admin/mcp.md).
- Sign-in with any OpenID Connect provider, such as Okta, PingOne, authentik or Keycloak (§34 of the
  [extension](docs/spec-without-entra.md)): people sign in with it or link it on their profile, and Iglu checks every 15 minutes that
  their account still exists. **Admin → Settings → Identity & sessions** has a **Test sign-in** that shows what the provider sends before anybody can use it.
  Read [Sign in with OpenID Connect](docs/admin/sign-in-oidc.md).
- Iglu without Entra (§35 of the extension): that provider can be the **company sign-in**, whose sessions carry admin rights and which says who works at the firm. Roles and
  groups can come from its groups. **Company sign-in** in the settings shows what is missing and who would lose a role before anything changes, and `iglu-admin company-provider` changes it back
  from the host. A new installation needs no Microsoft at all. An installation that signs in with Microsoft works as before.
- People and groups by SCIM (§36 of the extension): the firm's identity provider can push both to Iglu, so that group changes count at once and a renamed group keeps its roles.
  **SCIM directory** in the settings shows the address, makes the tokens, and says what arrived and what was refused. It is off until an admin turns it on. Read
  [People and groups by SCIM](docs/admin/scim.md).
- Leavers and invitations by SCIM (§36 of the extension): whoever the provider says has left is signed out and suspended within seconds, and comes back when it has them as active again. Admins
  hear of it when many leave at once. **Let in only people of the SCIM directory** keeps everybody else out. Invitations find their person in the directory, and managers come from it, so that
  they can approve downloads and data access and review access.
- Secrets from HashiCorp Vault or OpenBao (§37 of the extension), in place of Azure Key Vault: set `IGLU_VAULT_ADDR` and the AppRole Iglu signs in with. Names stay the same, so nothing else changes
  when a firm moves its secrets. The screens now say "secrets store" where they said "Key Vault". Read [Secrets](docs/admin/secrets.md#hashicorp-vault-or-openbao).
- No Microsoft at all (§38 of the extension): where Microsoft sign-in is not set up, Iglu no longer offers Azure DevOps or Entra tokens, says why a data source that needs them cannot be used, and
  igloos no longer reach Microsoft's hosts by default. `make demo-oidc` shows such a firm. There is a guide each for [Okta](docs/admin/sign-in-okta.md),
  [PingOne](docs/admin/sign-in-pingone.md), [JumpCloud](docs/admin/sign-in-jumpcloud.md), [OneLogin](docs/admin/sign-in-onelogin.md), [authentik](docs/admin/sign-in-authentik.md) and
  [Keycloak](docs/admin/sign-in-keycloak.md).
- Sign-in providers to link only (`identity.link_only_providers`): people link such an account on their profile, for example Microsoft for Azure DevOps, but it has no button on the sign-in page.
- Network drives in Linux virtual machine igloos (§8.5, §12.18): they mount SMB drives themselves, while they run. One with a service account is
  not offered to people with administrator rights in the machine, or who once had them; every virtual machine made before this release counts as one. NFS stays with
  containers. **Build your virtual machine templates again**: older ones lack a program that this needs.
- A notice to the owner when their igloo is put back from a backup, and one to everybody about what a new release brought (§22). **What's new** also
  covers live collaboration, Windows, virtual machines, graphics cards and sharing.
- Live collaboration (§12.19): an owner whose policy allows it invites colleagues into a running igloo, to watch or to work in it, for a
  limited time. They open VS Code, JupyterLab, the files or a Windows desktop under their own names, and with **Guest terminals** a
  terminal of their own. Every app shows who is there. The live console lists guests and can take one out. Invitations of people outside the
  owner's groups can wait for a ticket. It is off until a policy sets **Live collaboration**. VS Code needs the new collaboration
  server (the Compose profile `collab`), `IGLU_COLLAB_KEY` and **Collaboration server**. Read
  [Live collaboration](docs/admin/collaboration.md). **Rebuild your templates**: igloos of older versions cannot share VS Code.
- Commands that support staff type in an igloo are recorded under their own name (§12.13, §20). They get an editor and a terminal of their own there.
- Windows igloos (§12.18): an igloo can be a virtual machine with Windows 11 or Windows Server, whose desktop opens in the
  browser, with no password to know. Policies decide who may have one, whether text and files may go in and out, and
  whether the screen is recorded for command auditors. Data sources appear as ODBC sources and network drives. It
  needs `guacd` beside Iglu (the Compose profile `windows`), a template that `iglu-admin template build --flavour windows` makes from
  your own installer image, and licences from Microsoft: the README's *Licensing decisions for IT* prepares that. Read
  [Windows igloos](docs/admin/windows-igloos.md).
- More in Windows igloos (§12.18): **locked package settings** are put back when somebody changes them, and Iglu's audit log says so. The agent's log opens in the live console, and is part of a
  problem report. NuGet gets the registries of a profile, which it had not found there. **Secrets arrive as files too**, encrypted by Windows, and package registries that need
  a sign-in work, now also for Maven, Gradle, cargo and R. Templates come with **VS Code extensions**, Iglu's own among them, and with ODBC drivers for **SQLite** and, with
  `--with oracle`, for **Oracle**. They can be made from an installer image **in any language**. With **Terminal** in the policy people get **PowerShell in the browser**, and where
  a Windows igloo is recorded, the commands typed in PowerShell are now recorded beside the screen. **Jobs, hosted sites and tunnels** work there too, whether or not somebody has the desktop open, and so do **an editor on the person's own computer** over SSH, **settings sync** and **dotfiles**. People pick **language versions** from the catalogue, which can now hold a build for Windows beside the one for Linux, igloos follow the versions a repository pins, and the **setup steps** of a `.iglu.yml` run. The firm's **code-quality checks** and **secret scanning** run at every commit and push there as well. A Windows igloo can have a **graphics card** of its own
  ([Graphics cards](docs/admin/gpu.md)), and be saved as a **[team template](docs/admin/team-templates.md)**: the programs stay, and the person's account goes with its files and settings. Build your Windows templates again to get these, **before you publish the first build for Windows**. If you set `runtimes.download_hosts` yourself, add `cloud.r-project.org` for R.
- Graphics cards (§12.17): igloos can use the NVIDIA cards of your nodes. Under **Admin → Cluster** you choose for each
  card whether containers share it, whether it is split into slices, or whether one virtual machine gets all of
  it. Policies say who may ask for which model, how many, and for how many hours. The New igloo dialog shows how many are free;
  if none is, the igloo waits its turn. How busy a card is shows on the igloo's page, in the live console, in usage
  and to the rule that finds idle ones. New template flavours `gpu` and `gpu-vm` bring CUDA and PyTorch. Read
  [Graphics cards](docs/admin/gpu.md). **Install the new `iglu-hostd` on the nodes with cards**: it finds
  them, so the number of GPUs is no longer typed in.
- Virtual machine igloos (§12.18, §12.7): an igloo can be a Linux virtual machine, for kernel modules, for
  Docker without limits, or to have programs still running after **Finish** and **Resume**. Policies decide
  who may have one, how large it may be and whether running programs are saved. `iglu-admin template
  build` makes their template with Packer. Read [Virtual machine igloos](docs/admin/vm-igloos.md). **Run
  `scripts/create-proxmox-role.sh` again**, also if you only use containers: draining a node needs a right
  that the script left out before. The label `no-vms` keeps virtual machines off a node.
- Team templates (§12.16): a person whose policy allows it saves an igloo they set up as a template for their groups. Iglu
  cleans a copy of keys, sign-ins, history and work, scans it, and asks an owner of each group. Colleagues find it
  under **Team templates** in the new igloo dialog. Group owners look after the versions; the disk is billed to the group.
  It is off until a policy sets **Publish team templates** and a number of **Team templates**. It needs
  `trivy` or `grype` on the nodes and this release's `iglu-hostd`. Read
  [Team templates](docs/admin/team-templates.md). **Rebuild your templates first**: an igloo with an older agent
  can't be saved as one.
- Duplicating igloos (§25.1): an owner whose policy allows it makes a second igloo from one of theirs or from
  one of its save points, after an approval. Admins and helpdesk can do it for them.
- Handing igloos over (§25.2): an owner whose policy allows it, or an admin, offers an igloo to somebody.
  Both see beforehand which repositories, settings and data the new owner will not have. The igloo changes hands
  when that person accepts. `TRANSFER_REQUIRES_REPO_ACCESS` keeps it from people without access to its
  repositories.
- Exporting and importing igloos (§25.3): a work folder as one file, through the download approval, with a list
  of its files for the approver. Admins can also copy a whole igloo to a Proxmox storage and make a new igloo from
  it for someone else, under **Admin → Exports**. All three are off until a policy turns them on; admins can
  always transfer. Whole exports need **Export storage** set, and `scripts/create-proxmox-role.sh` run again with that
  storage as the sixth argument. Read [Copying](docs/admin/copies.md), [Handing over](docs/admin/transfers.md)
  and [Exporting and importing igloos](docs/admin/exports.md). **Rebuild your templates first**: a copy or an import
  of an igloo with an older agent does not connect.
- Upgrades (§15.4): `iglu-admin upgrade` checks a new release, backs up, installs it on a server and goes
  back by itself when it does not work. Servers of the last release keep running meanwhile. New agents,
  editor extensions and `iglu-hostd` reach igloos and nodes by themselves, signed with your own key and
  in stages, from **Admin → Upgrades**. The same page turns newer features on or off for groups on the
  stable or the preview channel. Read [Upgrading](docs/admin/upgrading.md). **Make a release key, then
  rebuild your templates and install `iglu-hostd` by hand once more**: only programs that were built with the key take
  updates.
- High availability and disaster recovery (§15.3): two or more Iglu servers can share one database. One
  leads and the others take over within seconds, consoles and limits are shared, and **Admin → System
  status** lists them. Read [High availability](docs/admin/high-availability.md). Every week Iglu
  restores three backups at random, apart from everything else, to see that they work; a failed drill is an
  alert. **Run `scripts/create-proxmox-role.sh` again before you upgrade**: it makes the resource pool
  that drills need. Before you add a second server, rebuild your templates and have igloos moved to them:
  agents from before this version take calls from one server address only. `iglu-admin dr` brings igloos
  back at a second site from their backups, as the [disaster recovery runbook](docs/dr-runbook.md)
  describes.
- Read-only sharing (§12.14): an owner can let a colleague read their igloo's files and last commits for
  some days. Policies turn it on with **Share files read only**. Key and credential files stay hidden; look
  at **Files never shared** in Settings before you turn it on.
- Support access (§20): helpdesk and admins can look at the files of an igloo to help its owner, with a
  reason and for two hours at most. The owner is told. An admin can open the workspace once a second admin
  approves. Read [Sharing and support access](docs/admin/sharing.md).
- Encryption at rest (§18): **Admin → Encryption status** shows whether the storage of igloos,
  backups and archives and Iglu's own folders are encrypted. Nodes with iglu-hostd are asked every day;
  `scripts/check-storage-encryption.sh` and `iglu-admin storage import-check` cover the other hosts.
  **Require encrypted storage** keeps new igloos off storage that was not found encrypted in the last
  7 days, and Iglu from starting without it. Read
  [Encryption at rest](docs/admin/storage-encryption.md) before turning it on, and upgrade iglu-hostd
  on every node. The README has a register of every key.
- The archive (§12.8): igloos saved for two weeks move to a storage you name, and leave the
  cluster. Their owners are told first, resume them when they like, and are warned before an
  archive is deleted after 90 days. It is off until you set **Archive storage**; run
  `scripts/create-proxmox-role.sh` again with that storage as the fifth argument first. A legal
  hold keeps an igloo out of the archive, and an archive from being deleted. **Groups on legal
  hold** puts the new igloos of whole groups on hold. Read [The archive](docs/admin/archive.md).
- Alerts (§17): 17 rules look every minute for what is out of the ordinary, such as crypto mining,
  a person moving far more data than usual or a sign-in from a new country. **Admin → Alerts**
  shows each with its evidence. A rule can also tell the owner, stop or quarantine the igloo, or
  freeze the person. Security is told in Iglu, and a signed webhook can tell a SIEM or a chat
  channel. Mining pool access quarantines the igloo, so read [Alerts](docs/admin/alerts.md)
  before you upgrade.
- Command audit (§12.13): a policy can have the commands typed in igloos' terminals recorded, with
  secrets hidden. The person sees that it is on wherever they work. Only command auditors can
  read them, with a reason that goes in the audit log. The audit log also says how long each
  workspace session lasted. Read [Command audit](docs/admin/command-audit.md) before turning it on.
- Usage metering (§14): what every igloo uses, priced at your rates, for people, team owners and
  finance, with monthly budgets that warn and can stop new starts.
- `iglu mcp` (§26.4): a person's AI assistant, on their own computer, can look at their igloos,
  sites and jobs and, where policy allows it, start or finish an igloo, run a job and ask for
  access. It gets a preview before each change, and Profile lists what it did. Policies turn it
  on with **Iglu for AI assistants**, and job logs with **Job logs for AI assistants**.
- Settings sync (§26.1): new igloos start with a person's VS Code settings, keyboard shortcuts,
  snippets and extensions, which Iglu saves from their igloos. Policies turn it on with
  **Settings sync**.
- Dotfiles (§26.2): a person picks a repository, and each new igloo clones it and runs its
  script. Policies turn it on with **Dotfiles**.
- The SSH gateway (§26.3): people connect their own VS Code or terminal to an igloo with an SSH
  key. Policies turn it on with **Local editor**, and each igloo has its own switch.
- The `iglu` command (§24.7), for Windows, macOS and Linux: sign a computer in from the browser,
  open a port of your igloo or your hosted sites on it, list your igloos and start one. Policies
  turn it on with **Local forwarding**. Admins see open tunnels in the live console and can
  close them.
- Branch protection for new repositories (§10.1): admins write profiles (pull requests and
  approvals, no force pushes, checks that must pass) and choose one on each repository
  location. Iglu puts it on after the first commit, on GitHub with the GitHub App's private key
  and on Azure DevOps with a service identity. Without either, the branch stays open and the
  project says so.
- Repository setup (§11.1): a repository's own `.iglu.yml`, or part of its `devcontainer.json`,
  fills in the New igloo dialog and runs setup commands after the clone, with their output and a
  retry on the igloo's page. It also suggests sites and jobs. It works for the repositories an admin
  lists under **Trusted repositories**, where policy turns on **Repository settings files**.
- Configuration as code (§13.4): name a git repository, and Iglu commits its configuration there
  as YAML after every applied change, with the change request in the message. Files edited in
  the repository show in Admin settings, and **Propose from git** turns them into an import
  that a second admin approves.
- Jobs (§23): a command or a notebook runs in an igloo without a browser open, when asked or on
  a schedule. A saved igloo starts for its job and is saved again afterwards. Each igloo has a
  Jobs tab, **My jobs** lists all of a person's, and Finish asks what to do while jobs run.
- Projects can be edited after they are made: name, description, group and owner, and a new
  repository can be created for an existing project. Someone who manages projects can give a
  project to a new owner, for example when a person leaves.
- The API reference is at `/api/docs` for people who hold an admin permission.
- Settings and the role editor ask before unsaved changes are lost.
- The admin directory shows each admin's last admin action, and "My permissions" names the
  group a permission comes from.
- Settings → System lists every environment variable the server reads.
- A person kept apart by several information barriers can ask to cross them all at once.
- A role limited to some groups can list those groups' hosted sites.
- `iglu_external_errors_total` also counts calls to agents, `iglu-hostd`, registries, STS and
  language downloads.
- `make demo` starts with a full fictional firm to look around in, and `make demo-fresh` with
  a half-finished setup wizard. **Test connection** works on the demo's data sources.
- Tutorials (§29.3): Iglu ships a library of tutorials for every kind of user, each offered
  only when the person's entitlements allow it, with progress and quiz marks kept.
- Learn (§29.3): the learning centre lists a person's tutorials, and the tutorial player
  walks them through the real interface, moving on when they actually do each step.
- Practice igloos (§29.3): tutorials offer a small, offline igloo that counts against no
  quota, reads only the fictional demo market data and is deleted after 24 hours.
- Onboarding (§29.1): a welcome on first sign-in with the organisation's message and a
  five-step tour, a getting-started checklist on the Dashboard, a "?" help panel that
  opens at the page you are on, and "What's new" after an upgrade, filtered to what each
  person can use. Admins set the message, support links and whether the tour is required.
- Global search (§29.2): Ctrl+K opens a search box that finds igloos, projects, repositories,
  sites, data sources, people, help, settings and admin objects, showing only what each person may see, and runs
  actions from the keyboard. A search page filters by kind, and results can be pinned.
- Iglu installs as an app from Chrome or Edge (§29.4). It has a manifest and icons from the
  igloo mark, a service worker that keeps only the app shell (never API answers or user
  data), a "You're offline" page, a "New version available" toast with Reload, and it
  clears its caches on sign-out.
- The live console (§19.5) shows each igloo's apps, GPUs, browser sessions, data sources
  (PROD in red) and hosted sites as chips, with update-available, blocked-template and
  setup-failed flags and a "has a firm-wide site" filter. Its details panel adds sessions,
  data connections this hour, site traffic and access log, inspect and revoke for sites,
  and legal hold.
- Download approval (§16). When a policy says downloads need approval, owners ask for up to
  20 files from an igloo's Downloads tab with a reason. Iglu checks file types (inside
  archives too), size and secrets, plus the firm's DLP patterns, then sends the request to
  the approvers the policy names: line manager, group owners, groups, roles or people.
  Approvers see hashes, masked findings and a safe preview, and approve or reject; the
  requester gets a link that works only for them, for a set time and number of uses.
  Admins keep the DLP pattern library and see requests, approval rate and median time to
  approve per group.
- Privacy and retention (§21.1): a retention period per kind of data in Settings → Privacy
  & records and a nightly purge that skips legal holds and reports what it removed;
  subject access exports and erasure with a certificate in Admin → Privacy; a My data page
  for everyone; and a personal data inventory (`docs/privacy.md`) generated from the code.
  `AUDIT_RETENTION_DAYS` now only seeds `privacy.retention_audit_days`.
- Setting people up by email before their first sign-in: invitations with groups,
  roles, persona, start and end dates, looked up in the firm's directory (spec §4.2).
  Iglu retries lookups daily, flags invitations open 60 days, expires them after
  `identity.pending_expiry_days`, and lists them in access reviews. Groups set their
  members' first day (persona, welcome message, pinned tutorials, required tour), with a
  preview for invitations and people.
- Node failure (§15.3): igloos on an offline node show "Host unavailable". Admins recover
  them on other nodes, one or all, after confirming the node is powered off; with
  `ha.auto_recover` on, igloos on shared storage are Proxmox HA resources and Proxmox
  restarts them itself.
- N+1 headroom (§15.3): with `capacity.n_plus_one` on, admission keeps enough cores and
  memory free for the busiest node's running igloos to restart elsewhere.
- Draining a node (§15.3): admins drain a Proxmox node with a reason; its igloos move to
  other nodes one at a time, running ones after a 10-minute notice to their owners, and the
  node goes into maintenance for `scripts/patch-node.sh`, then back into service.
- Placement (§15.3): each new igloo, start and resume goes to the node with the most room that
  carries the template's labels, spreading a person's igloos; it is moved there if needed,
  and the choice shows on the igloo's timeline.
- Admin → Cluster (§15.3): every Proxmox node with its state, load, storages and when it was
  last seen; admins label nodes (such as `gpu` or `fast-disk`) and give their GPU count.
- Igloo backups (§15.3): with `backup.storage` set, Iglu keeps Proxmox backup jobs in step
  with each person's backup policy, spread over the backup window. Owners restore a backup
  in place, or as a new igloo, from the Save points dialog.
- AI assistant control (§12.11). Admin → AI providers keeps the catalogue of AI
  assistants the firm allows (domains, editor extensions, gateway or direct, data terms),
  with change approval, history and config export. Policies say who may use each; the
  new-igloo dialog shows what each opens and asks people to tick the AI usage policy once
  per provider. The egress proxy opens only the providers an igloo chose and blocks every
  other provider's domains in every network mode; gateway-only mode leaves only gateway
  providers. Admin → AI providers → Usage shows requests and bytes per igloo and day.
- Capacity and admission control (§12.9): a new or starting igloo waits in one queue when
  the cluster has committed its CPU, memory or disk limit or the global running cap, with
  priority groups first. Admin → Capacity shows the gauges, trend, a 14-day forecast, the
  queue (move to front, take out), the biggest users and idle igloos, and the new-igloo
  dialog says whether an igloo would wait.
- Kill switch and quarantine (§15.1–15.2). Admins freeze creates, starts and resumes
  for everyone or chosen groups, templates or people, with a banner and an expected end,
  now or scheduled. The emergency stop saves and stops, hard-stops or cuts the network
  of every igloo in a scope after a typed confirmation, with live progress, owner
  notices and a freeze left on; `iglu-admin emergency-stop` does the same from the host.
  Security, helpdesk or an admin quarantines an igloo or all of a person's: network cut
  to the agent, secrets removed, agent token revoked, forensic save points, legal hold.
  Owners see "under review by IT". Security reads its files in a read-only, audited
  viewer, writes a signed forensic bundle on the host (`IGLU_FORENSIC_EXPORT_PATH`), and
  releases it to saved; removing the legal hold always needs a second admin. Agent
  tokens are now rotated on every start.

- Hosted sites (§24): share an app or folder from an igloo at `https://<name>.<web zone>/`
  on the firm network, from the igloo page's Hosting tab. Owners pick who can open it, see
  its traffic, viewers, versions and process logs, preview a port first, and get a QR code.
  Iglu keeps sites in step with their igloo and policies, checks their health, and ends
  them on time. Admins see, narrow, suspend, revoke and inspect every site and reserve
  names under Admin → Hosting.
- Pooled team quotas: admins and group owners cap a group's running cores, memory, igloos,
  disk and GPUs, counted over the group and every group below it, through change approval.
- Information barriers (§5.9): compliance defines barriers between two sides of
  groups, in block or crossing-required mode, through change approval with history.
  Admins across a barrier cannot open each other's igloos or find each other, and
  access requests are never routed across one. Adding someone to both sides is refused
  unless compliance overrides it with a reason. People can ask for a time-boxed wall
  crossing, which compliance approves; the register downloads as CSV. Stopped
  attempts are listed for 30 days, a fourth in a day alerts compliance, and people
  on both sides of a barrier coming into force are reported. Compliance works from
  Admin → Barriers & crossings; people ask for a crossing on Profile, and an igloo
  reached through one shows a badge. Access reviews over everything list the
  crossings in force for compliance to keep or revoke.

- Code-quality profiles (`/api/admin/code-quality-profiles`): the firm's ruff and prettier configs and the commit checks igloos run, with a firm default, four-eyes approval and an Admin → Code quality page.
- Igloos run the firm's code-quality checks on commit through a root-owned hook dispatcher: warn or enforce by policy, then the repository's own pre-commit config.
- Igloo templates ship pre-commit, ruff, prettier and nbstripout, and VS Code and JupyterLab format with the firm's configs.
- CI templates (`ci/github-actions.yml`, `ci/azure-pipelines.yml`) run the firm's code-quality checks on pull requests.
- Secret scanning in igloos (`hygiene.secret_scanning`): gitleaks checks every commit and push in warn or block mode, with the firm's own rules (`hygiene.secret_rules`) on top of gitleaks' built-in ones, and each finding (never the secret) lands in the audit log as `igloo.secret_detected`.
- Code-quality profiles travel in configuration bundles, and Admin → Code quality → Blocked commits counts enforce-mode blocks by group and week.
- Templates ship Iglu's editor integrations: `make clients` builds them and the template build installs them.
- Iglu's RStudio addin (`clients/igluaddin`): Insert data snippet and Finish in the Addins menu.
- Iglu's JupyterLab extension (`clients/jupyterlab-iglu`): an Iglu sidebar with the igloo and
  its data sources, Insert data snippet, an idle-stop notification with Keep working, and
  the `%iglu` magic.
- Iglu's VS Code extension (`clients/vscode-iglu`): the igloo in the status bar, an idle-stop
  warning with Keep working, and an Iglu view with the igloo, data, hosting, jobs, learning
  and help panels.
- Editor deep links open Finish, Edit settings or Save points on the igloo's card, and
  the actions taken there are audited with `source: editor`.
- The igloo agent serves a local socket for Iglu's editor extensions with the igloo's
  status, idle-stop time and deep links, and a Keep working action that counts as use.
- Template images ship ttyd in every flavour, JupyterLab with real-time collaboration in
  `python-data` and `data-plus`, and RStudio Server in `data-plus`.
- JupyterLab follows the download and upload settings: downloads are refused at Iglu's
  proxy and in the igloo, and uploads are refused by a contents hook.
- Each workspace app opens at its own address, from Open or the Other apps menu on the
  igloo card. App sessions are audited when they start and end.
- Igloos run their chosen workspace apps (code-server, JupyterLab, RStudio Server, a
  browser terminal) as services, and Edit settings adds or removes them without a restart.
- Templates declare the workspace apps they ship. The new-igloo dialog offers only those
  the policy allows and the template has, and the default app goes first.
- Checks for runtime updates and runtime imports can go through the firm's Artifactory
  (`runtimes.index_mirrors`).
- R and .NET versions pinned by a repository are used inside that repository.
- Repository pins are read again at each start, and a terminal opened in a repository
  that pins a version policy does not allow says which allowed version is used.
- Newly published language patches roll out on their own to igloos with automatic
  patching: 5%, then 25%, then all, pausing above 2% failures. Admins see, pause and
  resume rollouts on Admin → Runtimes; the old patch goes at the igloo's next Finish.
- Status page (§19.6): `/status` and `/status.json` show whether each part of Iglu is
  working, worked out from the readiness checks, background workers, error rates and
  compute nodes, without names or addresses. Open to the LAN unless
  `status.public_on_lan` is off. People with `status.manage` can set a component's state
  by hand, post incidents and scheduled maintenance with updates, and the page keeps 90
  days of history with uptime per component. `/status/feed.atom` carries the posts;
  `status.static_export_path` gets a copy written every minute that outlives Iglu, and
  `iglu-admin status post` posts to it while Iglu is down. The app's header shows a
  coloured status dot, and a banner while an incident is in force.

- The live console's igloo panel charts the igloo every 5 seconds from its agent, and
  lists its busiest processes and listening ports for those who may read workspace logs.

- An igloo's page shows its owner live figures (processor, memory, network, disk, time
  running) every 2 seconds, and its status as it changes.

- The live console's igloo drawer reads the logs inside a running igloo: one service at a
  time, with a reason per session that is audited and sent to the owner, unless a
  `forensics.export` holder marks it a security investigation.
- Change approval (§13.1): changes to policies, roles, role assignments, group
  parents and links, overrides, settings marked for it and the catalogues now wait
  as change requests until another approver approves them, with a reason, and
  expire after `admins.change_request_expiry_days`. `REQUIRE_FOUR_EYES=false` turns
  this off; until two people can approve, Iglu is in bootstrap mode and changes
  apply at once. An admin can apply an emergency change at once, for another
  approver to review within a day; bootstrap changes join the same review queue, and
  the admin pages warn while approval is off, in bootstrap mode or short of approvers.
  Each request carries an impact analysis: the people, groups and igloos it reaches,
  the entitlements and permissions it moves, and the running igloos it tightens now
  or at their next restart. Admin → Change requests lists the queues and shows each
  request's diff and impact, with approve, reject, review and withdraw. Every admin
  page asks for the reason when a save needs approval, with "Emergency, apply now"
  for admins.
- Versioning (§13.2): every applied change to a policy, catalogue entry, role, group
  or override keeps an immutable version. Each one's page has a History tab that
  compares any two versions and rolls back to one through change approval. Each
  igloo records the policy versions behind its owner's entitlements, shown on its card.
  Each setting keeps its history too, with a History link and roll back.
- Configuration export (§13.4): `POST /api/admin/export` downloads a signed
  bundle, a zip of one YAML or JSON file per setting category and policy with a
  manifest of checksums signed with Iglu's Ed25519 key. Sensitive values are
  redacted. Groups (optionally with members), roles and role assignments export
  too, people named by UPN, and so do egress sets, package registries and
  profiles, CA bundles, the secrets catalogue (names only), template metadata
  and access review definitions. **Export as YAML** on object pages, settings
  categories, templates and access reviews downloads one object's file
  (`GET /api/admin/{type}/{slug}/export`); a group
  can include what its members are entitled to. An admin whose `config.export`
  covers only some groups or cost centres exports only the groups, role
  assignments and access reviews inside them. Igloo configurations and presets
  export too: an igloo page's **Export settings** gives a file that also starts
  an `.iglu.yml`, and Profile's **Export my configuration** a signed bundle of
  your own. Importing starts with a dry run (`POST /api/admin/import/validate`):
  it checks the signature, schema and references, lists people and provider
  groups this Iglu cannot find, and shows each object as created, updated,
  unchanged or deleted. The import itself (`POST /api/admin/import`) is one change
  request for a second person, with a conflict strategy (skip, overwrite, or keep
  both under a new name), an optional mirror mode that deletes what the bundle
  lacks, and a replacement for each person or group that could not be found. It
  applies settings, policies, roles, groups, role assignments, the catalogues
  (egress sets, package registries and profiles, CA bundles, the secrets
  catalogue), template version statuses and access review definitions, and keeps
  igloo configurations as saved definitions and presets for their owners: an import
  never builds or touches an igloo.
- Admin → Settings → Configuration export & import: download a bundle of everything
  or chosen types, or upload one to see its signature and what it would change, fill
  in missing references and redacted settings, and propose the import.
- Saved igloo definitions (§13.4): an igloo file someone exported can come back
  as a saved definition (`POST /api/igloos/import-settings`), which its owner
  provisions later through the ordinary new-igloo checks, or deletes. The Dashboard
  lists them under the igloos; Profile has "Import an igloo file".
- Nightly configuration backups (§13.4): with `configio.backup_path` set, Iglu writes
  a signed bundle of all its configuration there once a day, readable by Iglu alone,
  and deletes its own backups older than `configio.backup_retention_days` (90 by
  default). The configuration page lists the last ones and whether each file is
  still there.
- Access reviews (§13.3): admins and policy admins schedule one-off or recurring
  reviews of group members, overrides, temporary grants and role assignments.
  Reviewers keep, remove or delegate each item; removals take effect at the close,
  unanswered items follow the review's rule, and reminders go out before the due date.
  Reviewers work through a Reviews page with filters and bulk actions; admins follow
  each review's progress under Admin → Access reviews, with a report to download
  as CSV or print; the close keeps the report's summary in the audit log.
- Licence, contribution guide, security policy and code of conduct.
- The server connects to Postgres (`IGLU_DATABASE_URL`) and applies its schema
  migrations on startup. Set `system.auto_migrate` to `false` to apply them yourself.
- `GET /healthz` (liveness) and `GET /readyz` (readiness, 503 with the failing checks
  named), and the API description in `api/openapi.yaml`.
- Every response carries strict security headers and an `X-Request-ID`, which also
  appears on each log line for that request. Request bodies are limited to 1 MB.
- Behind a reverse proxy, set `system.trusted_proxy_cidrs` so Iglu sees each client's
  real address. Each client is limited to 300 requests per minute (HTTP 429 beyond).
- The web app has its design system: the arctic colours, type, spacing and motion, and
  the buttons, badges, cards, fields, dialogs and loading, empty and error states that
  every screen is built from.
- The server now serves the web app itself: open its address in a browser.
- `make demo` runs Iglu in mock mode (`IGLU_MOCK=1`), where every external system is
  simulated.
- Sign-in routes: `/auth/login/{provider}`, `/auth/callback/{provider}`,
  `POST /auth/logout` and `GET /api/me`, with a hardened session cookie. In mock mode
  both providers are simulated with a fixed cast of demo people. The real Microsoft
  and GitHub sign-in follow.
- `IGLU_ENC_KEYS` is now required outside mock mode: the keys that will encrypt stored
  sign-in tokens (AES-256-GCM). The server refuses to start with a missing or malformed
  value.
- Sign in with Microsoft (Entra ID, one tenant). See
  [Sign in with Microsoft](docs/admin/sign-in-microsoft.md). A sign-in refused by a
  conditional access policy gets its own message with a reference for IT.
- Sign in with GitHub, through the firm's GitHub App. Only active members of the
  organisations in `identity.github_orgs` get in, checked at every sign-in. See
  [Sign in with GitHub](docs/admin/sign-in-github.md).
- A Profile page (select your name in the top bar): your account, each browser where
  you are signed in, and **Sign out other sessions**.
- Link a second account on the Profile page, so you can sign in with Microsoft or
  GitHub as the same person, and unlink one while another remains. Accounts are
  never linked automatically.
- Iglu now keeps the refresh token Microsoft or GitHub issues at sign-in, encrypted
  with `IGLU_ENC_KEYS`. Microsoft sign-in asks for `offline_access` and `User.Read` as
  well: add those delegated permissions if your tenant needs admin consent.
- `iglu-admin rotate-keys` re-encrypts stored tokens with the newest key, so an old
  key can be retired. See [Encryption keys](docs/admin/encryption-keys.md).
- Leavers lose access by themselves: every 15 minutes Iglu asks Microsoft and GitHub
  about each account. A disabled or removed Entra account suspends the person; a lost
  GitHub organisation membership disables their GitHub account. See
  [When someone leaves](docs/admin/offboarding.md).
- Iglu reads each person's Entra security groups and GitHub teams at sign-in and every
  15 minutes. They grant nothing yet; linking Iglu groups to them comes later.
- Iglu reads each person's department, job title, cost centre and manager from
  Microsoft at sign-in and every 15 minutes. Nothing uses them yet.
- The [permissions reference](docs/roles-and-permissions.md) lists every permission and
  the built-in roles.
- `ROLE_MAP` gives built-in roles to Microsoft Entra groups at the first start
  ([Roles and admins](docs/admin/roles.md)). `GET /api/me` lists the permissions the
  session holds. In `make demo` the cast has its roles: sign in as Carol to be an admin.
- The admin account rule (`admins.admin_upn_pattern`, seeded by `ADMIN_UPN_PATTERN`):
  when set, roles count only for Microsoft accounts whose sign-in name matches it.
- Admin sessions: a session that holds a role ends 4 hours after sign-in
  (`admins.admin_session_hours`) and after 15 minutes without use, and shows an
  "Admin mode" bar.
- Sessions record when the person last entered their credentials, and
  `/auth/login/microsoft?fresh=true` makes Microsoft ask for them again. The Entra app
  registration needs the optional ID token claim `auth_time`.
- Admin changes need a recent sign-in. A request that changes something under
  `/api/admin` is refused with `step_up_required` when the sign-in is older than
  `identity.step_up_window` (10 minutes by default), until the person signs in again.
- `POST /api/admin/roles` creates a custom role from catalogue permissions and the
  roles it inherits from. Nobody can create a role that gives more than they hold.
- `PATCH` and `DELETE /api/admin/roles/{id}` change and delete custom roles. A change
  names the version it read, so two people cannot overwrite each other. A role that
  is still assigned or inherited from cannot be deleted.
- `GET` and `POST /api/admin/role-assignments` list role assignments and give a role
  to a person or an Entra group, for the whole organisation or for cost centres, with
  an optional end date. Nobody can give a role to themselves or give more than they
  hold, and an account that does not match the admin account rule is refused.
- `DELETE /api/admin/role-assignments/{id}` takes a role away. Iglu refuses when it
  would leave fewer people with the admin role than `admins.min_admins` (2 by
  default, seeded from `MIN_ADMINS`), and nobody can remove their own assignment.
- Signing in again ends the session it replaces.
- Admin API, read side: `GET /api/admin/roles`, `/api/admin/roles/{id}` and
  `/api/admin/permissions`, for holders of `roles.read`.
- `IGLU_BOOTSTRAP_ADMIN_UPNS` is an emergency admin list for first setup, with a warning
  logged at every use.
- `TRUSTED_PROXY_CIDRS` sets the trusted reverse proxies on first start, so client
  addresses are right from the first request behind a proxy.
- `IGLU_BASE_URL` is now required outside mock mode and must be HTTPS
  (`IGLU_ALLOW_INSECURE_DEV=1` allows HTTP for local development).
- The `identity.login_providers` setting chooses which sign-in providers are offered.
  `LOGIN_PROVIDERS` sets it on first start; later the stored value wins. The
  [settings reference](docs/settings-reference.md) shows which settings can be set
  this way.
- The sign-in page, and the frame of the signed-in app with your name and **Sign out**.
  In mock mode (`make demo`) a picker lets you sign in as any of the demo people.
- Requests that change something are refused unless they come from Iglu's own pages
  (Origin check), and sign-in starts are limited to 20 a minute per client.
- **Admin → Roles & admins → Assignments** lists who holds which role, and lets
  holders of `roles.assign` give and remove roles for the whole organisation or some
  cost centres, with an optional end date.
- Roles & admins shows a banner when `ROLE_MAP` no longer matches the roles stored
  in Iglu.
- **Profile → I just activated a role** checks your Microsoft Entra groups at once
  instead of at the next 15-minute round, for roles held through Entra PIM.
- Just-in-time roles through the API: give a role as eligible
  (`"eligible": true`), and its holder activates it with a reason for a few hours
  with `POST /api/me/role-activations`. It ends by itself. The longest activation
  is the new setting `admins.activation_max_hours` (4 by default).
- Just-in-time roles in the dashboard: tick **Only when activated** when giving a
  role, and its holder activates it from **Profile → Roles you can activate**. In
  mock mode Maya Moore can activate the `security` role.
- **Profile → What you can do** lists the admin permissions you hold by category,
  with the role each one comes from, who it was given to and where it applies.
  The same answer is at `GET /api/me/permissions`.
- **Admin → Roles & admins → Admins** lists everyone who holds a role, how they
  hold it and whether they have an admin session open. With `users.suspend` you
  can sign a person out everywhere from there.
- **Admin → Roles & admins → Check access** answers "can this person do this, and
  why?" in words, for example which role and group allow it, or that the role
  is limited to other cost centres. Also at `POST /api/admin/check-access`.
- Helpdesk can suspend and reinstate a person by hand and sign them out everywhere:
  `POST /api/admin/users/{id}/suspend`, `/reinstate` and `/signout`. A helpdesk role
  limited to some cost centres now works for people in those cost centres.
- `GET /api/admin/users` lists people with their status, accounts and last sign-in,
  with search by name or sign-in name. Holders of `users.read` for some cost centres
  see only the people in them.
- **Admin → Users** lists everyone who has signed in, with their accounts and whether
  they can sign in. Holders of `users.suspend` suspend, reinstate and sign people out
  from there. The admin area now has its own navigation under the Admin mode bar.
- Settings over the API for those who may see the platform's state:
  `GET /api/admin/settings/registry` (every definition and category) and
  `GET /api/admin/settings?category=` (the values in force, who changed them, and
  whether they differ from the default or from the environment's first-start value).
- Admins change settings with `PATCH /api/admin/settings`: several at once,
  stored together or not at all, with reset to default. A change that would lock
  admins out (an admin account rule that leaves you out, or sign-in without
  Microsoft) is refused.
- Admin → Settings: every setting by category, with search, filters and the value
  in force.
- Admins change settings on that screen: changes are collected, reviewed as a
  list of From and To, and saved together. A changed setting can be reset to its
  default.
- Settings → System also lists what Iglu takes from its environment, such as the
  database connection and the encryption keys: read-only, marked "Set in
  environment", and never with the value (`GET /api/admin/settings/system`).
- A role can be given to an Iglu group. It reaches the group's members and the
  members of the groups nested under it; membership through a GitHub team does not
  count. Adding people to such a group needs what giving the role needs.
- A role can be scoped to Iglu groups, with or without the groups below them. Such
  a role acts on those groups and their people, and the Users and Groups lists
  show only those.
- The Give-role screen gives a role to an Iglu group and scopes a role to some
  groups. The Assignments list and the admin directory name those groups.
- Admin → Groups lists the groups you can read, with search, and each group's
  page shows where it sits, who owns it, what it is linked to and every member
  with how they are in it: added by hand, through a link, or from a group below.
- A group's page adds people from a pasted list or a CSV file, with a preview of
  what happens to each entry and an optional end date, and removes members
  added by hand.
- People who own a group but hold no admin role get the Admin link, showing
  Groups only, so they can find and staff their groups.
- The first policy fields (igloo counts and sizes, network, workspace features,
  file transfer, sharing, requirements such as command audit) are in the settings
  registry with their merge rules, and the README lists which are hard controls
  and which are advisory.
- The rest of the plain policy fields are in the registry too: packages, source
  control, projects, workspace apps, GPUs, team templates, collaboration,
  saving, jobs, hosting, AI assistants and secrets.
- Policy fields whose values have parts are in the registry: virtual machine
  sizes, site ports and share lengths, language versions and defaults, code
  quality, igloo backups and required tutorials. Settings shows them in words,
  and for now they are edited as JSON, checked part by part.
- Data access rules and limits (§8.3) and download approval (§16.1) are policy
  fields, with their selectors, conditions and approvers checked. Settings lists
  only what has a value for everyone; data access limits are set in policies.
- Policies can pre-select values in the new-igloo dialog (the defaults block),
  one for each setting the dialog offers.
- Policies are stored: named bundles of policy-field values that grant or
  restrict, checked against the settings registry. Iglu creates the built-in
  `no-access` policy and puts it on `Everyone` the first time it starts.
- Policies can be read, created, changed, deleted and attached to groups through
  `/api/admin/policies` and `/api/admin/groups/{group}/policies`. See
  [Policies](docs/admin/policies.md).
- Settings that policies set can have a global ceiling, kept apart from the global
  value, that caps what any policy gives: `PATCH /api/admin/settings` with
  `"ceiling": true`.
- Admin → Settings shows each such setting's ceiling and lets an admin set, change
  or remove it, reviewed and saved with the other changes.
- `GET /api/entitlements` tells a signed-in person what they may do: every policy
  field's value from the policies on their groups, with the steps that led to it.
- Entitlements are cached per person and dropped on every server instance within a
  second of any change to groups, memberships, policies or settings.
- `POST /api/igloos/validate-settings` checks igloo settings against the signed-in
  person's entitlements: settings may be stricter, never wider.
- Admin → Policies lists policies and lets a policy admin create, change and delete
  them, choosing fields from the settings registry.
- A group's page lists its policies, lets a policy admin attach and take them off,
  and shows its effective settings: what a member gets through the group.
- Admin → Settings shows each setting's per-group values and the people each reaches,
  and adds a value for a group in one step.
- User overrides set policy fields for one person, with a reason and an optional end
  date, through `/api/admin/overrides` and Admin → Overrides.
- Access requests: a person asks for a locked feature for some days; the owners of
  their groups decide, then helpdesk after two business days. An approval gives a
  temporary grant that ends by itself. New setting `access_requests.max_days`.
- Profile → What you can use: every feature a person could ask for, with a lock on
  those they lack, where each value comes from, Request access, and their requests.
- Requests: group owners and helpdesk see the access requests they may decide now,
  and approve or deny each with an optional note.
- In-app notifications: deciders hear about new access requests, requesters about
  decisions, admins about role activations, and auditors and security about a broken
  audit chain. People can mute kinds that are not critical. API under
  `/api/notifications`; see [Notifications](docs/admin/notifications.md).
- A bell in the top bar counts unread notifications and opens the Notifications page,
  where people read them, mark them read and choose which kinds they hear about.
- Timed notifications: a role assignment about to end (7 days and 1 day before), a
  temporary grant ending within a day, and a request group owners left for two
  business days, which goes to helpdesk.
- Iglu connects to Proxmox VE with an API token (`cluster.pve_*` settings and
  `IGLU_PVE_TOKEN_SECRET`). It refuses to start with an igloo storage that cannot hold
  save points, and `/readyz` reports whether Proxmox answers.
  `scripts/create-proxmox-role.sh` creates the token with only the privileges Iglu needs.
  See [Proxmox](docs/admin/proxmox.md).
- Igloo records and container ids. At each start Iglu lists containers tagged `iglu`
  that no igloo owns (`GET /api/admin/igloos/orphans`, never deleted), and puts igloos
  whose container is missing, or that are stuck mid-change for over 15 minutes, in
  error.
- Igloo network settings (`network.igloo_subnet` and four more). Each igloo will get a
  fixed address and MAC, and a Proxmox firewall that drops everything except Iglu's
  listener, its proxy and the resolver. See [Igloo network](docs/admin/network.md).
- Igloo templates (`templates`) and the provision queue: igloos are built oldest first
  from their template (clone, size, network, tags, disk, firewall) and started. A
  privileged or blocked template is refused. Docker igloos get `nesting=1`; `keyctl=1`
  follows ([#128](https://github.com/mchrisgm/iglu-code/issues/128)).
- The internal listener (port 8788 on the igloo subnet, HTTPS with Iglu's own internal
  CA) and agent enrolment (`POST /internal/enrol`). New commands:
  `iglu-admin template register` and `iglu-admin internal-ca`. `iglu-admin rotate-keys`
  also reseals the CA key.
- The igloo agent, `iglu-agent`: it enrols on first boot, then serves HTTPS on port 8081
  to Iglu alone, with a pinned certificate, a token and a 60-second timestamp check.
  Enrolled igloos get their `base` snapshot and become running. In mock mode a mock
  agent enrols every igloo.
- The agent applies each igloo's settings to code-server (downloads, uploads,
  telemetry off) and to `sudo` before the `base` snapshot.
- The reconcile loop: every minute and on every entitlement change, running igloos are
  held to their owners' entitlements (owners are told), their agent configuration and
  their baseline firewall. New notification kind `igloo.settings_tightened`.
- `GET /api/igloos`, `GET /api/igloos/{id}`, and starting and stopping igloos
  (`POST /api/igloos/{id}/start` and `/stop`): owners, or admins with `igloos.control`.
  One action at a time per igloo, and `Idempotency-Key` makes retries safe.
- Save points: list an igloo's snapshots, take a named one (capped by
  `saving.save_points_max`), delete one, restore one or reset to `base`, each confirmed
  and audited.
- Deleting an igloo, with its name typed to confirm. A delete that breaks part way can
  be finished by deleting again; igloos on legal hold are kept.
- Restarting an igloo. When an owner's access shrinks, smaller processors, memory or
  docker wait for the igloo's next restart, and the owner is told once.
- Igloos whose owner is suspended, or that reach their maximum lifetime, are saved and
  stopped automatically, with a warning a day before the lifetime ends. The three
  newest autosaves are kept. Saved igloos can be started again.
- A suspended person's igloos are deleted after `identity.suspended_delete_days`
  (default 14) unless on legal hold. Igloos on a blocked template version keep running
  for `igloos.blocked_template_grace_days` (default 14), with a notice to the owner,
  then are saved and stopped.
- `GET /api/repos` lists the repositories a person may clone (GitHub, and both
  providers in mock mode), filtered by their `source.providers` and
  `source.repo_allow_patterns`; `GET /api/repos/branches` lists a repository's
  branches. The GitHub App now needs **Contents: Read-only**.
- Azure DevOps repositories: list `source.ado_orgs` (seeded from `ADO_ORGS`) and people
  who signed in with Microsoft see the repositories and branches Azure DevOps lets them
  see. The app registration needs the delegated Azure DevOps permission `vso.code`.
- `POST /api/igloos/{id}/clone` clones a repository the owner may clone into their
  running igloo, under `/home/dev/work`, with the owner's own access; the first
  configure clones the repositories an igloo was created with. A failed clone leaves
  the igloo running and notifies the owner.
- `POST /api/igloos` makes an igloo from the new-igloo dialog's answer, checking the
  settings and template against the person's entitlements again (a value beyond them
  answers 422 and records `settings.tamper`) and their igloo and running limits;
  `GET /api/igloos/choices` gives the dialog the igloo settings, templates and
  counts. Igloo names are unique per person. Starting an igloo checks the running
  limit too.
- Mock mode seeds the demo organisation of the spec (§30) at its first start:
  nested groups linked to the mock directory's Entra groups and GitHub team, with
  their grant and restrict policies, so the demo people can make igloos.
- The Dashboard shows each igloo as a card with its status, template,
  repositories, size and time left, kept current while it changes, with Start, Stop
  and Delete.
- **New igloo** on the Dashboard opens the setup dialog: start from repositories or
  a blank workspace, pick a template, and choose size, network, features and the rest
  within what your policies allow, checked as you go. A summary says what the igloo
  will and will not be able to do and which policy set each limit, locked items offer
  Request access, and after Create the dialog follows the igloo to Ready.
- Up to five personal presets in the new-igloo dialog: save the choices under a name
  and start from them later; they are checked again when used.
- **Finish work** on a running igloo's card saves it and stops it: files and installed
  tools are kept, running programs stop, and **Resume** starts it again with your
  current settings. It first lists repositories with changed files or commits not
  pushed, and asks which save point to replace when you keep as many as allowed.
  Deleting a running igloo shows the same warning.
- **Save points** on an igloo's card list its save points, newest first, to restore,
  reset to how it was first set up, or delete, each confirmed with what is lost. On a
  saved igloo, **Resume from here** resumes it from the save point you choose.
- **Open** on a running igloo's card opens its workspace in a new tab, at its own address
  (`https://<short id>.<IGLU_WORKSPACE_DOMAIN>/`) so its pages can never act as you in
  Iglu. Only the owner gets in: anyone else sees "Nothing to open here", and a stopped
  igloo's tab says so and links back. Set `IGLU_WORKSPACE_DOMAIN` (with wildcard DNS and
  TLS); Iglu now refuses to start without it, except in mock mode and with
  `IGLU_ALLOW_INSECURE_DEV`. `IGLU_ALLOW_PATH_WORKSPACES=1` serves workspaces under
  `/w/` on Iglu's own address, for development and mock mode only. See
  [Workspaces](docs/admin/workspaces.md).
- Igloos idle for `igloos.idle_stop_minutes` are saved and stopped, with a notice 10
  minutes before and another when it happens. Use counts from what people do in the
  workspace, not from code-server's keep-alives.
- Signing out also closes the editor's open connections within 5 minutes, and
  workspace requests are logged and rate-limited like the API's.
- The workspace proxy refuses port preview without hosting, and reading files through
  code-server when downloads are off.
- Running igloos are saved automatically every `saving.autosave_interval_hours`
  (off by default), keeping the newest three autosaves.
- The break-glass account, for when Microsoft sign-in is down or every admin is locked
  out: `iglu-admin breakglass setup` once, then `enable --minutes N` (at most 240) prints
  a one-time password for `/break-glass`, which also needs a TOTP code. The session holds
  the admin role, shows a red bar and ends with the window; every step is audited and
  switching it on or signing in alerts all admins. See
  [Break-glass account](docs/admin/break-glass.md).
- Admins can merge two records of one person (Admin → Users → Merge…): accounts,
  igloos, roles, groups and the rest move to the person kept, and the other record
  stays suspended as merged. See
  [When someone leaves](docs/admin/offboarding.md#merging-two-records-of-one-person).
- The admin area warns on every page while fewer than two people (or
  `admins.min_admins`, if higher) can use the admin role.
- Owners can edit a running, stopped or saved igloo's settings (Edit settings on its
  card). The dialog reopens with the current values, held to the owner's
  entitlements, and says which changes wait for a restart; the card then offers
  Restart now. A disk can grow but not shrink. Each edit is audited as
  `igloo.settings`.
- `/readyz` also checks Microsoft's signing keys and that every background worker beat
  in the last 2 minutes. Admin → System status shows each check with its cause, Iglu's
  version, the igloo agent and template code-server versions, and each worker's last
  heartbeat and last good run.
- Owners get a notice when a new igloo is ready to open, and when an igloo stops with
  an error (a failed build, a failed action, or recovery finding it broken), with the
  reason and a link to its card. Both can be muted.
- `iglu-hostd`, the helper for each Proxmox node, with `scripts/install-hostd.sh` to
  make its certificate authority and certificates and install it. It serves Iglu
  alone over mutual TLS on the management address; mounting drives comes next.
- `iglu-hostd` mounts and unmounts SMB and NFS drives on the node with the options
  §8.5 sets, under paths it works out itself.
- `iglu-hostd` ends an igloo's established flows to a target (`conntrack_flush`), for
  when Iglu takes away the firewall rule that allowed them.
- `GET /metrics` publishes Prometheus metrics (igloos by status and template, agent
  versions, the provisioning queue, background workers) to callers holding
  `METRICS_TOKEN` or inside `METRICS_ALLOW_CIDRS`. See `docs/admin/metrics.md`.
- `/metrics` also counts provisioning steps and queue waits, egress decisions and
  bytes, reconcile corrections, sign-ins, and requests to Microsoft, GitHub, Azure
  DevOps and Proxmox with their failures.
- `GET /api/igloos/{id}/graphs?timeframe=hour|day|week` gives an igloo's CPU, memory,
  disk and network from Proxmox, reused for a minute. Saved igloos show storage only.
- `GET /api/igloos/{id}/timeline` lists what happened to an igloo, newest first: actions
  and who asked, how they ended, settings edits, changes the reconcile loop applied,
  clones and failures.
- `GET /api/igloos/{id}/disk-usage` says how much of a running igloo's disk its work
  folder's ten largest folders take, measured by the agent at most every ten minutes.
- Each igloo has its own page (`/igloos/{id}`, opened from the name on its dashboard
  card) showing CPU, memory, disk and network for the last hour, day or week, the work
  folder's largest folders with a clean-up hint, and the igloo's events. Each chart
  shows the sample under the pointer or arrow keys and lists its numbers as a table.
- A Grafana dashboard (`deploy/grafana/iglu-dashboard.json`) and Prometheus alert rules
  (`deploy/prometheus/alerts.yml`: Iglu down, a readiness check failing, the queue stuck
  for 15 minutes, Proxmox errors, a stale worker, cluster storage nearly full).
  `/metrics` now includes `iglu_ready{check}`, the outcome of each readiness check.
- Every server log line is JSON with `ts`, `level`, `msg` and a stable `event` name, plus
  `request_id`, `user_id` and `igloo_id` when it belongs to a request, a person or an
  igloo ([Logs](docs/admin/logs.md)).
- `GET /api/admin/live/snapshot` (`ops.live.view`): every igloo with live CPU, memory,
  network and disk, ten-minute history, and a header of nodes, queue, workers, egress
  denies a minute and sign-ins in the last hour. One Proxmox call serves every console,
  and nothing is sampled while no console asks
  ([Live console](docs/admin/live-console.md)).
- The live console's WebSocket (`/api/admin/live`) and its Server-Sent Events fallback
  (`/api/admin/live/stream`): a snapshot, then only what changed every 2 seconds (15 in a
  hidden tab), and igloos' status changes as events. At most 10 consoles per person and
  100 in all; signing out or losing the permission closes them within a minute.
- Admin → **Live**: the live console page, with node and platform health, a sortable,
  searchable table of every igloo with live CPU, memory, network and disk, and status
  changes as they happen. It falls back from WebSocket to Server-Sent Events to polling
  on its own ([Live console](docs/admin/live-console.md)).
- The live console shows each owner's primary group, filters by group, and has saved
  views, a column chooser and CSV export of the current view.
- The live console's **Details** panel: an igloo's charts, disk usage and events, with
  start, stop, save and stop, and a message to its owner
  (`POST /api/admin/igloos/{id}/message`, audited as `igloo.message`).
- The live console follows Iglu's own log and the audit log (`logs:platform`,
  `logs:audit`), and older lines are paged from `/api/admin/logs/platform` (kept 7 days
  in `platform_logs`) and `/api/admin/logs/audit`.
- The live console's **Logs** section: combine sources, follow or pause, filter by
  level, search with highlighting, jump to a time, wrap lines, and copy or download the
  lines shown (with `audit.export`).
- The live console also follows the egress proxy's decisions and each igloo's
  provisioning steps (`logs:egress`, `logs:provisioning`, `/api/admin/logs/egress`).
- The igloo agent streams allowlisted units' logs (`GET /logs/stream`), masking the
  secrets it injected and common token patterns before they leave the igloo.
- Admins can list every template version with the igloos on it and mark a version
  current, deprecated or blocked (`/api/admin/templates`). See
  [Template versions](docs/admin/templates.md).
- `iglu-admin template import-scan` stores the summary of a Trivy scan of a template
  version. A fixable finding at `templates.vuln_block_severity` (default critical) or
  worse marks the version deprecated and tells the template admins.
- `iglu-admin template register --manifest --sbom` imports a build's package manifest
  and CycloneDX SBOM, deriving the SBOM from the manifest when there is none.
  `import-scan` reads Grype reports as well as Trivy's.
- `scripts/build-template.sh` builds the `base`, `python-data` and `data-plus` LXC
  templates with pinned, hash-checked downloads and writes their manifest and SBOM;
  `scripts/scan-template.sh` scans them with Trivy or Grype, and `--all` with
  `scripts/import-scan-ssh.sh` gives a nightly rescan into Iglu.
- **Admin → Templates** lists template versions with their status and scan findings, and
  lets catalogue admins make a version current, deprecate it or block it.
- The new-igloo dialog shows each template's vulnerability counts and tags the analyst
  flavours; blocking a template's newest version sends new igloos to the one before it.
- Igloo cards show "Update available" when a newer current template version exists, and
  warn when their version is blocked and when they will be stopped.
- Owners get an `igloo.update_available` notice, once per version, when a newer current
  version of their igloo's template exists.
- **Patch now** on a running igloo installs its Debian security updates through the
  proxy or mirror and tells the owner which packages changed.
- **Move to new version** makes a new igloo from the newer template version with the
  same settings and copies the work folder into it (at most `igloos.migrate_max_gb`,
  default 20 GB), then offers to delete the old igloo. Stopped igloos move too, even
  one whose template version is blocked past its grace period.
- The runtime catalogue: admins list language and tool versions and publish,
  deprecate or block them, and import a version into the runtime store
  (`runtimes.store_dir`) from an allowed host (`runtimes.download_hosts`), kept only
  when its SHA-256 matches upstream's published checksum and, for Node.js, Java and
  Rust, upstream's OpenPGP signature checks out against the release keys shipped with
  Iglu. Imports are scanned with the host's Trivy, and a version is published only
  with a scan that has no fixable finding at `templates.vuln_block_severity`.
  **Check for updates** lists the newer Python, Node.js, Java, Go, R, .NET and Rust
  builds upstream offers, ready to import (.NET with its SHA-512, which imports
  accept; R without a checksum, since Posit publishes none). The **Admin → Runtimes**
  page shows the catalogue with end-of-life warnings and scans, checks upstream,
  imports and publishes; its **Report** lists igloos on deprecated or blocked
  versions, versions ending within 90 days and versions in use by group. Enrolled
  igloos download published runtimes from the store on the internal listener, and
  the agent installs them side by side under `/opt/iglu/runtimes` with mise as the
  version switcher. The new-igloo dialog's **Languages** picker offers the versions a
  person's policies allow (`runtimes.allowed`), with `runtimes.defaults` picked first,
  and the igloo's first configure installs them before its base snapshot. Each
  installed Python and R version gets its own Jupyter kernel. A cloned repository's
  pinned versions (`.mise.toml`, `.tool-versions`, `.python-version`, `.nvmrc`, go.mod's
  toolchain) are installed when allowed; otherwise the repository uses the nearest
  allowed version and the owner gets a notice. A blocked version gets a grace period
  (`runtimes.block_grace_days`, default 14) with a notice to each owner; afterwards
  the igloo's next start takes a save point, then switches to the nearest allowed
  version and removes the blocked one. Edit settings lists an igloo's languages and offers
  "Upgrade Python 3.12 → 3.13" for each newer allowed release line, after the
  unpushed-work check and a save point.
- **Add people** invites email addresses that have not signed in yet, and "Override and add"
  lets compliance cross a barrier there with a reason.
- Invitations keep and set each membership's end date and each role's scope. Until the start
  date, a joiner's welcome, Learn list and practice igloo follow the groups they are invited
  to. The first-day preview shows each step, its due day and the tutorials their roles and
  data sources bring; the CSV preview looks each person up in the directory.
- A group's owner can take a pending member out and set their persona and welcome note.
  Groups show member numbers, and access reviews include roles on invitations.
- A wall crossing can open one igloo, site or project, asked for by its link. Projects
  reached through a crossing are badged. Barriers have a report of what they cut off, and
  owners and compliance are told when it grows.
- New settings: the stop form's starting mode and freeze message, whether a quarantine stops
  the igloo and leaves its owner's limit, the internal networks the egress proxy may reach
  (`network.internal_service_cidrs`), and the per-igloo egress caps.
- **Admin → Backups** shows each igloo's last backup and flags those without one in 48 hours,
  with what a Proxmox Backup Server verify job found.
- Security can read the files of a stopped, quarantined igloo (needs the new `iglu-hostd`).
- The forensic bundle's connection log is complete and survives restarts.
- Save points on ZFS count against disk quotas (needs the new `iglu-hostd`).
- Igloos can reach the internal registries and AI gateways you list, and **Test connection**
  says when they cannot.
- `iglu-admin resolver-config` prints the internal names for the igloo resolver, with an
  unbound sample in `deploy/`.
- Iglu keeps the `iglu_services` set on Proxmox gateways up to date. A data source whose name
  resolves to a new address is recorded in the audit log.
- Admins are told when the igloo subnet is full.
- Git push to Azure DevOps works from an igloo when the person's policy allows pushing.
- A clone shows its progress and can check out a branch, tag or commit. A running igloo's page
  can clone a repository, and the repository list has a refresh button.
- New repositories carry the firm's code-quality files. A project's settings can be exported
  as YAML, a project can be started from the new-igloo dialog, and its form offers the group,
  shows the default branch and pre-selects the starter's template.
- Naming rules can cover igloos and projects, and a `global` rule checks every repository
  Iglu knows.
- The code-server extension list follows the policy's allowlist. **Igloos need a template
  built with the new agent.**
- An igloo that Proxmox HA restarted on another node gets its network drives there, and
  admins are told when that node is one placement would not have chosen.
- Eleven more metrics, Key Vault timings, a Features row on the operations dashboard, and a
  status page that watches the real workers.
- The live console's header shows freezes, stops, the running limit, browser sessions and
  site health. Its events feed says what was decided and links to it. The drawer shows an
  igloo's own logs, its open data connections and the ports it listens on, and the log
  viewer has data and edge sources.
- Data sources (§8): anyone can ask a listed source's owners for access; requests can name
  folders and igloos; approvers see the person's groups, the igloos' settings and the
  conditions; access reviews list data grants for the sources' owners. The new-igloo dialog
  shows each source's type, class, owners and sign-in, which rule applies and whether
  read-only is enforced or advisory. The Data tab offers **Restart now** for a drive that
  waits for one, and attached drives also appear at `~/drives`.
- With `data.download_from_drives` on, the file viewer and the Downloads tab open network
  drives; without it they refuse them.
- A data source's own CA bundle is trusted in the igloos it is attached to.
- Template builds can bake in the default language versions (`iglu-admin runtimes export`).
  Admin → Runtimes imports a tool or any version from its address, and importing Go checks
  upstream's signature.
- The Iglu VS Code extension warns when a repository pins a version the policy does not
  allow, and **Check repository pins** installs pinned versions without a restart.
- Choosing RStudio also installs R. An igloo's card says when its template version is
  deprecated.
- Guides for platform backups, backup encryption, storage options and a network across
  several nodes.
- Admins can make a group in the web app, change its name, cost centre, owners and the
  groups above it, link it to an Entra group or a GitHub team, and delete it (§5.1). Until
  now this needed the API.
- `iglu-admin verify-audit` checks the audit log in the database from the Iglu host, and
  `iglu-admin orphans` lists containers that no igloo owns. Admin → Cluster lists them too
  (§32, §12.1).
- A container image, Docker Compose profiles for Iglu and for Prometheus with Grafana, a
  systemd unit, and a guide to installing, upgrading and going back (§3, §32).
- A generated reference of every policy field and how groups' values combine
  ([docs/policy-reference.md](docs/policy-reference.md)).
- The owner of a running igloo can test an attached data source from inside it, and copy
  Python, R and command line snippets for it. A drive shows its folder and free space.
- `iglu-admin gateway-config` prints the igloo gateway's rules, with source translation as the
  settings have it.
- An igloo's languages can be added, changed or removed in Edit settings while it runs.
- The editor extensions list the igloo's data sources with snippets and **Test connection**,
  the ports that listen, the sites, the required tutorials and Help. They can name a port,
  rename a site, ask for data and open the Downloads tab, each opening Iglu pre-filled, and
  the status bar shows the igloo's state. Mock mode serves the editor socket too.
- **My approvals** (§16.2, §28) lists everything that waits for a person in one place:
  access, data, downloads, sites, policy changes and wall crossings.
- **A site can be published from an igloo whose downloads need approval** (§24.2). The owner
  says why, the approvers see every file and who can open the site, and approving puts
  exactly those files online.
- With downloads on, files taken from JupyterLab, RStudio and VS Code are checked and recorded
  like those from the Downloads tab.
- `downloads.approve_any` works: its holders see and decide any request in their scope. How
  long a request waits is a setting.
- Settings made of parts, such as data rules, download approval and backup retention, have
  proper forms with pickers instead of a JSON box, wherever they are edited (§5.7).
- Sites (§24): a private site can include project collaborators; a static site can set its
  index file and turn off the single-page-app answer; the host dialog sets the working
  folder, environment, embedding and extra content sources; publishing warns about possible
  secrets. Admin → Hosting shows the project, address and creation date and filters by
  sensitive data. **Finish work** names the sites that will go to sleep.
- Access reviews (§13.3) list firm-wide sites older than 30 days, and say what each group
  gives and whether a removal is immediate.
- Status page states set by hand need a second approver, and policy attachments, role
  assignments, template and runtime statuses keep a history like everything else (§13.2).
- Configuration bundles (§13.4) also carry projects, global ceilings, user overrides,
  information barriers, pooled quotas, status page states, the runtime catalogue and, when
  asked, uploaded starters. The export page picks settings categories and policy versions.
  An import lists the Key Vault and storage names that nothing here uses and lets you map
  them.
- **Export as YAML** on secrets, naming rules, repository locations, repository templates,
  tutorials and invitations. A group's members can be downloaded as CSV.
- An exported igloo configuration includes its hosted sites. An admin can build a person's
  saved igloo for them from the Users page.
- Personal data exports include barrier crossings, access reviews, overrides, requests, role
  activations, secret names and saved configurations (§21.1).
- References of every audited action ([docs/audit-events.md](docs/audit-events.md)) and every
  table ([docs/data-model.md](docs/data-model.md)), a threat model, a tutorial authoring
  guide, and admin pages for editor integrations and restoring a configuration.
- Two guided samples, for analysts and for developers, with a "Run a sample" step on the
  getting-started checklist. The policy field `learning.samples` hides them per group.
- The Dashboard has quick starts, what waits for you, sections by state, and cards that show
  sites, attached data, the template's vulnerabilities and when an idle igloo stops. The
  less used buttons are under **More**, with **Reset** beside them.
- **Repos** lists what you can clone, by provider, with branches: open one in a new igloo or
  clone it into a running one. **Shared with me** lists the sites others share with you.
- Search finds the repositories you can clone, and for admins suspended people, held site
  names and other people's sites, within their scope.
- Tutorials: a step can show a video from your own hosts (`learning.video_hosts`) and has
  lists and links; the admin tutorials check that each step happened; authors can preview a
  draft as a person would take it; an emergency stop can be tried on practice igloos alone.
- `hosting.require_tutorials` keeps a person's sites from the whole firm until they have
  passed the tutorials you name.

### Changed

- Policy administrators can change the AI providers: it needs `catalog.ai.manage` now, "manage the AI assistants igloos may use", instead of
  `settings.manage`. Admins hold both. Give it to a role of your own that had only `settings.manage` for this.
- The register of barrier crossings lists the ones that wait first, and its CSV has every crossing.
- **The policy fields Save points and Reset work now, and start as on.** Nothing read them before, so an "off" that is stored is
  dropped. Set it again where you want it.
- Making a running igloo bigger is refused when the team's pool or the cluster has no room for it.
- One person can have at most 20 download requests waiting, with files of at most five times the largest request.
- A session ends after its idle timeout although a page is left open. Work in an editor, a desktop or a hosted site keeps it.
- **Rebuild your templates**: a root shell in an igloo no longer loads a file that its developer can change.
- **Install `iglu-hostd` on your nodes again** (`scripts/install-hostd.sh`): it now limits what a container's programs can make it hold in memory, and gets a memory limit itself.
- People can no longer unlink their Microsoft account themselves, nor a GitHub account that puts them on a side of an information barrier. An admin who may merge
  people does it under **Admin → Users**.
- An import of a configuration shows the second person every value it would set, before and after. A file whose name is not the slug inside it is refused.
  **Imports that wait for approval during the upgrade have to be proposed again.**
- Refusals of the egress proxy that repeat are audited once a minute. The connection log still counts each one.
- A folder that an igloo has not handed over after 15 minutes is not published.

- **`IGLU_DOWNLOAD_STAGING_PATH` is only read at the first start.** After that the folder is the
  setting **Download staging folder** (`storage.staging_path`), and changing it needs a second
  person. An install that has the variable keeps its folder.
- **Run `iglu-admin rotate-keys` once more before you remove an old encryption key.** Until now
  it left audit keys, personal secrets, data credentials, uploaded starters, the export
  signing key and published files on the old key. Removing that key would have lost them.
- **Igloos with Docker need the new `iglu-hostd` on every node.** It sets `keyctl=1`, which
  Proxmox asks for to run Docker in a container. Without it a Docker igloo keeps `nesting=1`
  only, and the log says so. An igloo made earlier gets it at its next
  start.
- Changes to groups and access reviews are refused when they would leave fewer admins than
  `admins.min_admins`. Only role assignments were checked before.
- A change to a template, data source, registry, network set or an igloo's settings reaches
  running igloos at once. It could take a minute.
- An uploaded starter that no template, template version or waiting change names is deleted
  after a day.
- Large published files: at most 1 GB is held in memory at once, and more browsers are asked
  to try again.
- Changes that always need a second person no longer offer "Emergency".
- A tutorial whose condition could never hold is refused when saved.
- **Times now show in the firm's time zone**, and dates you type are read in it. It is UTC
  until you set **Settings → System → Display time zone** (`IGLU_DISPLAY_TZ`).
- Analysts get JupyterLab as the default app when no policy sets one.
- Pages load when first opened, so the first visit downloads less than half as much. If a
  page cannot load after an upgrade, Iglu says so and offers to reload.
- Deleting an igloo now deletes its backups too. **On Proxmox, run
  `scripts/create-proxmox-role.sh` again with the same arguments**: Iglu's role gains
  `VM.Backup`, without which Iglu sees no backups and cannot restore or remove them. The
  script keeps the token it made the first time. While a new igloo is still waiting to be
  restored from one of the backups, the delete is refused.
- A data source's barrier side is now a group, chosen from a list, and it is enforced (see
  Security). A side typed as free text earlier has no effect: choose a group for each such
  source. A group that is a source's side cannot be deleted.
- An igloo's idle time counts from when it was last used. It used to start again at every
  autosave, so an unused igloo with frequent autosaves was never stopped. After upgrading,
  a running igloo nobody has used since it started may be stopped as idle on the first pass.
- A save point, autosave or language upgrade that fails no longer puts a working igloo in
  `error`. The igloo stays usable and its owner is told. An igloo that does end in `error`
  has **Retry**, which shuts down whatever still runs and leaves it stopped.
- New database table `data_flow_reads` (migration 00060) keeps the gateway's data counters
  as Iglu last read them.
- A data password kept "for this session only" now works when several Iglu servers run.
  It is kept encrypted in a database table that Postgres leaves out of its log, its base
  backups and its replicas (`data_session_credentials`, migration 00065), and it is gone
  at sign-out or when the database restarts after a crash. **If you back up with
  `pg_dump`, add `--no-unlogged-table-data`.**
- The break-glass account can no longer be suspended.
- A data source that is attached, granted or asked for cannot be deleted. Disable it.
- A download request is refused at once when its rule names fewer approvers than the
  approvals it needs. It used to wait 72 hours and expire.
- An uploaded tutorial image is drawn again before it is kept (§31). An animated GIF is
  kept as its first frame, and a photo that needs its metadata to stand upright shows as
  the camera held it.
- An access review that removes access by itself needs at least seven days before its
  due date.
- Closing an access review finishes its removals even if the server stops meanwhile. **On
  upgrade, removals of earlier closed reviews that never ran are applied at the first
  pass.**
- A configuration import always waits for the second approval; the emergency override is
  refused for it. A dry run nobody proposed is deleted after 30 days.
- Site naming rules (`hosting.naming_rule`) are now applied. A new or renamed site must
  follow one of its owner's rules; sites keep the names they have.
- `hosting.snapshot_max_mb` stops at 1000. A browser that already has a published file is
  answered without the file being read again.
- Moving or editing an igloo whose owner's limits have shrunk applies today's limits. It
  used to be refused and recorded as tampering.
- Starters made with `git archive` unpack. Igloos need the new agent for them: update the
  agent or rebuild the template.
- New database tables `data_session_credentials` (00065) and `site_health_checks` (00078),
  and the column `igloos.data_files_hash` (00082).
- An igloo still being built when a freeze or an emergency stop begins does not start. It
  ends in `error` with the freeze's message.
- A quarantine step that failed (network cut, agent token, secrets) can be tried again
  from the Quarantine list. The forensic bundle says that its connection log is partial.
- An emergency stop whose server died is finished by another server after 15 minutes.
- **Update `iglu-hostd` on every node before the server.** It gained actions (save point
  sizes, viewing a stopped igloo's files, the gateway set) and new mount fields that an older
  one refuses, so drives would not mount.
- **If igloos reach data sources directly, run `IGLU_DATA=1 scripts/create-proxmox-role.sh`
  again.** Proxmox wants `Sys.Audit` and `Sys.Modify` on `/` before Iglu may keep the
  cluster's IPSets.
- **An address added only to the gateway's nft set `iglu_services` is removed at the first
  pass.** Add it to the cluster IPSet of that name first.
- **In an import CSV, `note` is now the welcome note the person sees.** Rename the column to
  `admin_note` for comments only admins should read.
- Rebuild the templates: new ones load an igloo's secrets and language versions in every
  terminal, give RStudio, JupyterLab and the terminal the firm's registries, and carry the
  extension list.
- `EGRESS_MBPS_PER_IGLOO` and `EGRESS_MAX_CONNECTIONS_PER_IGLOO` only seed the new settings
  at the first start.
- Network mode `none` allows only the source control of the igloo's own repositories.
- Pooled team quotas count hosted sites and save points. An igloo no group's policy grants is
  billed to its owner's pooled team.
- People who create Azure DevOps repositories must link their account again, for one more
  permission.
- `{seq}` in a naming rule picks the next free number.
- Quarantine cuts an igloo that is busy with another action and then waits for it. Drains
  mount drives on the new node first, and move and recover quarantined igloos without
  releasing them. A recovery no longer starts a frozen or suspended igloo.
- `iglu-admin emergency-stop` asks for the reason when none is given.
- SMB drives are mounted with signing required, and follow DFS referrals only when the source
  says so. NFS drives use the source's version and `sec=`.
- Generic ODBC sources take only known drivers and their connection keys. One outside the
  list must be corrected at its next save.
- Disabling a data source closes its drives at once and tells its owners and everyone who has
  it attached.
- App sessions end when their igloo stops, and each end is audited with its reason.
- Personal secrets of 4 to 7 characters are flagged when committed, as whole words.
- Owners watching their own igloos no longer use live console seats.
- **Rebuild the templates and update running igloos' agents** for the editor changes: an older
  agent refuses the new editor information, which fails that step until it is updated.
- A restrict policy can no longer lower the approvals a download needs or empty the list of
  blocked types.
- 7z and RAR files, archives with a password, and archives nested more than three deep or
  unpacking to more than 1 GB can no longer be downloaded: Iglu cannot check them.
- VS Code's own **Download** menu item is off at every level. Use the igloo's Downloads tab.
- `IGLU_DOWNLOAD_REQUEST_TTL_HOURS` only seeds a setting at the first start.
- **Personal data exports need a staging folder** (`IGLU_DOWNLOAD_STAGING_PATH`). They wait
  there behind a link that works once, for 24 hours.
- Connection counts and the connection log are kept per minute for 90 days. Older counts are
  summed per hour and name only AI services. **The first nightly purge after the upgrade
  does this for everything older.**
- Importing Go needs the address of its signature. **Check for updates** fills it in.
- Setting a status page state by hand waits for a second approver when change approval is
  on. Posting an incident does not.
- An older Iglu refuses a configuration bundle made by this version.
- In the API, `Me.approvals` replaces `Me.download_approvals`.
- New migrations 00500 to 00576. They add tables and columns and fill in values; they drop
  nothing an older server reads.

### Fixed

- The igloos of a Windows template connect to Iglu. The template's last step took all rights from the key that they enrol with, so their agent could not read it. Build your Windows templates again.
- A duplicate of a Windows igloo connects to Iglu, and so does an igloo from a Windows team template. Both start with the disk of another igloo, and their agent stopped at that igloo's log instead of enrolling.
- The template of a Windows 11 igloo installs with nobody at the keyboard. Its installer waited for somebody to choose a country.
- A Windows igloo that becomes a team template has its free disk space written over at once, and again at the end. Once at the end could miss a piece of a deleted file whose place Windows had already used for something else.
- A duplicate of a Windows igloo gets a computer name of its own, from its second start on. It kept the name of the original. This needs a template built with this release.
- An Iglu in a container scans the language versions that you import. With Trivy added as [the guide says](docs/admin/installing.md), each scan ended with "could not be unpacked", because Iglu's image has no `tar`, and the version could not be published.
- A team template no longer keeps what `uv` saves of a person's sign-ins to package registries.
- With the **prettier** check on, a commit with a notebook in it was always stopped, because prettier has no parser for notebooks. It passes over such files now.
- Igloos with Rust have `cargo`, `rustc` and the rest of Rust in their terminals, which were installed but not found. A version that a repository pins is used there, as for R and .NET.
  An igloo you already have gets them the next time its languages change, or a repository that pins Rust is read at its start.
- Guests of live collaboration get their VS Code on Proxmox. **Switch Landlock on, on every node**, which takes a restart: Proxmox's kernel leaves it off, and Iglu does not start a guest's editor without it. A guest reads that an admin must act, instead of waiting for an editor that never comes.
  [Step 4 of the guide](docs/admin/collaboration.md#4-switch-landlock-on-on-every-proxmox-node) says how. For Linux virtual machine igloos, **build your templates again**: they get a newer kernel from Debian.
- Iglu works on a real Proxmox VE 9, which it had never been tried on: templates for containers are built, igloos made from them start, and backups are planned. **Run
  `scripts/create-proxmox-role.sh` again with the same arguments, then build your templates again.** The token may now see how large a node is, without which every igloo waited, and may make backup jobs, which it never could.
  For that it can also delete every backup on the backup storage, so **keep other guests' backups on another one**. `scripts/build-template.sh` puts templates in the pool `iglu`: set `POOL` if yours has another name.
  Take the network card off a template that you keep: `pct set <number> --delete net0`, or `qm set` for a virtual machine. A login in a container igloo no longer waits 25 seconds, and an igloo can be deleted right after it stopped. CI now takes an igloo through its life on a real Proxmox every night.
- **Play** starts the recording of a Windows desktop again when its slider is at the end. It used to play the last fraction of a second and stop.
- The igloo agent and `iglu-hostd` answer Iglu before they end to start their new version. Sometimes the connection broke first, and
  the update of a node that had worked was recorded as failed.
- An igloo no longer ends in error because Proxmox did not answer for a moment while it worked.
- A page keeps what it shows, and what you typed, when a refresh gets no answer. Live figures connect again however long the
  server was away.
- A configuration import that was rejected can be proposed again.
- An igloo that waits for room is made although its template was deleted meanwhile.
- A named pipe in a hosted folder no longer stops the igloo's agent from publishing.
- An admission and the capacity readings no longer block each other.
- Confirming a change with a new sign-in no longer closes the editors, desktops and sites you have open, and what you had typed no
  longer overwrites what somebody else saved meanwhile.
- Moving an igloo with a large local disk no longer ends in an error. One igloo that cannot move or be recovered no longer keeps
  the others on its node.
- A slow installation of a language patch no longer delays budget, idle and data access checks for everybody.
- A second grant for a data source adds to the first. It had replaced it.
- Restoring the network after an emergency stop leaves an igloo cut that another stop or a quarantine holds.
- Restoring a configuration no longer mixes up objects whose names give the same file name, such as C# and C++.
- A hosted site that was paused stays paused after a suspension, and one viewer who leaves no longer makes a site private for all
  others.
- An igloo's page answers again when a git filter leaves a program running.
- Merged accounts are found by their old address, and the audit log keeps their name.
- A second new repository in a project no longer makes Iglu forget to protect the first.
- Slow queries on small installations: Postgres no longer compiles them first.
- Repository lists, clones and pushes with GitHub work with several Iglu servers. Each kept a token of its own that the others had ended, and then asked people to sign in again.
- A hosted site with a start command starts. Its unit was never accepted before.
- One hosted site that the igloo's agent refuses no longer keeps the igloo from starting.
- Many changes of one hosted site at once no longer hold up a whole Iglu server, and an admin can suspend a site while a version of it is being published.
- Restoring an igloo in place no longer gives up on a large backup. After a restore that failed, the igloo offers its backups again.
- An igloo that is opened again just before its idle stop keeps running.
- A file or link named `~/.gradle` no longer keeps an igloo from starting or from getting its settings.
- The audit log's chain no longer reads as broken after an event with a very large or very small number.

- **Owners of hosted sites get their notices.** None had ever arrived: not that a site was suspended, narrowed, down or about to expire, nor that an
  administrator had opened it.
- An Iglu server that reaches the igloos through the gateway can open connections to them. The gateway's firewall had dropped
  them all, so workspaces, SSH, desktops and hosted sites could not work there. **Load the new rules on the gateway** ([Network](docs/admin/network.md)) (#386).
- Two filters changed at the same moment on Usage or Alerts both count (#397).
- A repository's setup steps run again after a reset only if an administrator still trusts the repository.
- The new owner of an igloo is warned before its archive is deleted, as the old one would have been.
- Someone whose GPU access is withdrawn a second time gets the warning and the half hour again, instead of being stopped at once.
- An igloo that went back to an older disk gets the current agent again from the running rollout.
- The first page loads less: large dialogs come when they are first opened.
- The tab of an igloo that stopped keeps saying so, with **Start it?**. After a few minutes it had said "Nothing to open here".
- A tutorial's quiz counts an answer that was slow to save, or could not be saved the first time.
- An igloo no longer waits a minute and a half for a JupyterLab that hangs while it stops.
- A dialog that is opened again right after it closed stays open.
- Hosted sites and the editors of guests no longer fail to start because an outgoing connection of the igloo holds their port. This
  comes with the next build of your templates.
- A notebook that changes on the disk while it is open no longer runs scripts in results that JupyterLab doesn't trust.
- JupyterLab works for igloo owners behind Iglu's proxy: notebooks run and are saved. Its own cross-site check refused everything
  that changes something, because Iglu keeps its cookies back.
- Extensions of VS Code that run in the browser start. Iglu had forbidden the page that code-server frames for them.
- Two sign-ins at the same moment by someone new to Iglu both succeed. One of them used to fail.
- The nightly scan of a template that starts by UEFI, such as `gpu-vm`, read its boot partition and found nothing.
  It reads the system's partition now. Copy the new `scripts/scan-template.sh` to your nodes.
- An igloo starts again after going back to a save point from before its last start. Rebuild your
  templates for this, as it needs the agent of this version.
- A command over the SSH gateway that ends at once, such as `ssh <igloo>@<gateway> true`, no longer
  fails now and then with a closed channel (#395).
- Iglu kept a connection open to every running igloo's agent, and opened another each minute.
  Unused connections now close.
- A removal from an access review that the database could not make is tried again.
- A configuration bundle signed before the Key Vault key was rotated is no longer shown as
  foreign.
- The status page and System status: one person leaving a page no longer marks a healthy
  service as failing, an odd address in a request no longer stops the log archive, and uptime
  is counted right when a check is slow.
- An emergency stop lists an igloo in `error` on an offline node as failed, not skipped, since
  it may still run.
- When your session ends under an open page, Iglu says so and links to sign-in, which brings
  you back to that page. Pages used to say "Check your connection" for as long as they
  stayed open.
- Trying again after a lost connection no longer does an action twice (move, finish, clone,
  restore, language changes), and a second click no longer sends a form twice.
- Results stay on screen after a page loads its list again: possible secrets in a site you
  published, and the igloos a quarantine could not reach.
- Escape in a question on top of a dialog closes only the question.
- An answer that arrives late no longer replaces a newer one: branches of a repository you
  have since changed, setting checks, and notifications marked read quickly.
- JupyterLab's Iglu sidebar no longer drops keyboard focus every 30 seconds.
- A limit on restricted data sources (read only, extra approvers, no downloads) now applies
  to them. A request with no folders chosen keeps the folders its rule allows.
- A restrict policy on hosting days now applies to people no grant names.
- A download link is no longer used up when the files are on another server instance.
- Audit events are kept when the caller's connection drops mid-request.
- An igloo stuck in a build or an action is put in `error` after about 20 minutes without
  progress, while the server runs. It used to stay locked until the next restart.
- Data connection files in `~/data` come back after Reset or Restore.
- Data traffic is counted once when several Iglu servers run, is no longer lost over a
  restart, and is no longer counted again when an igloo stops and starts.
- Two starts of the same igloo at once no longer leave a running igloo waiting in the queue.
- A team's new starts wait behind its earlier, bigger requests instead of taking every
  freed core first.
- Moving an igloo to a new template version no longer drops the rest of the work folder
  when one file disappears during the copy.
- Roles limited to some groups now work on an igloo's details in the live console
  (details, processes, logs, message) and on those groups' sites.
- Signing in with GitHub no longer replaces the name and email a person has from Microsoft.
- Check access counts a person's groups and cost centre, as the real request does.
- Under a locked naming rule, the next suggested name is accepted when the first is taken.
- A new repository is recorded even if the browser drops the request, so Retry finds it.
- A request to read a data source goes through the lightest rule that covers it.
- Download approvers named as a group include members who belong through a linked Entra
  group or GitHub team.
- The tutorials "Download a file" and "Team templates" are offered, and tutorial steps
  tick for the actions they wait for. A quiz retaken with a lower mark keeps its pass and
  says so.
- A long download reason no longer stops the notice to approvers.
- A configuration bundle signed with the Key Vault key is no longer shown as foreign.
- A person kept apart by several information barriers can ask to cross each of them.
- A team's reserved site name stays reserved after a site uses it.
- With several Iglu servers: removing someone from a site applies everywhere within 15
  seconds; site health checks run once per interval, where a site used to be marked down
  too soon; the daily access summary is written once; a drive stays mounted while an
  igloo starts with it; attaching a data source again always reaches the igloo.
- In a burst of new igloos, each becomes usable as it checks in, not after the whole queue
  is built.
- A lost answer while an igloo starts no longer locks Iglu out of its agent.
- "Show older events" on an igloo's timeline stops at the first event.
- A server no longer keeps the last requests and file lists of sites that have ended.
- A move stops if the work folder grows past the size cap while it is copied.
- Two starts at once can no longer pass a person's running limit.
- Each owner's backup retention is applied, where the first of a backup job's owners decided
  it for all.
- Igloos use the igloo resolver (existing ones after a restart), and directly reached data
  sources no longer go through the proxy.
- Data sources and registries given by IP address work through the proxy.
- A new igloo picks a data rule it meets, and says what is missing when there is none.
- Moving an igloo to a new template keeps the personal secrets scoped to it.
- A published runtime version names its change request.
- The drawer says whether a data source is attached read-only or read-write.
- A deleted igloo's site names, old names included, are held for the cooldown.
- Removing someone's access to a site takes effect at their next request, and a site being
  woken says so.
- An emergency stop suspends hosted sites too, published snapshots included.
- A suspended person's waiting download requests end, and their unused links stop working.
- Approvers limited to a group or cost centre are asked about its download requests.
- An import's versions and the changes applied without a second approver are recorded with
  what applied them, and every exported file with its hash.
- Linked-group members are listed for every reviewer of the group.
- The site not-found page answers 404.
- An igloo's page opened while it was stopped or starting now shows its detected servers and
  disk usage once it runs. They stayed empty until a reload.
- Iglu no longer ends when somebody makes a group in the same moment as it reads them all, which it does for every stream of logs that is open.

### Security

- **Turn on the firewall of your Proxmox cluster before you upgrade** ([how](docs/admin/network.md#turn-on-the-clusters-firewall-first)). Proxmox leaves it off, and then the
  rules that keep igloos apart have no effect. The guides did not say so. Iglu now tries it at each start of an igloo, and stops one that is not guarded.
- **Copy the igloo gateway's rules to your gateway again** (`iglu-admin gateway-config`), with the address of every Iglu server on the igloos' network in `iglu_infra`. On a Proxmox node the old ones
  cut igloos off from Iglu once the cluster's firewall was on, and an igloo could get around its own firewall by the bridge that Proxmox puts in front of it.
- Nobody can take away a role that they hold through an Iglu group, as with Entra groups.
- Nobody can approve a change that gives them more rights in any way, an import or a new permission in their role included.
- A page of one hosted site can no longer change something in another with the viewer's sign-in.
- Somebody who is suspended or loses a role stops reading an igloo's logs and statistics at once.
- Reinstating somebody whom Microsoft refuses no longer lets them in with GitHub or an SSH key.
- An attempt that an information barrier stops is recorded although the change is undone.
- An igloo whose jobs a legal hold keeps cannot be deleted or handed over.
- Turning downloads or `sudo` off reaches an igloo also when another of its settings fails.
- A quarantined or held igloo cannot be deleted, archived, restored or rolled back by an action that began before, and gets neither its network nor its secrets back. It
  also keeps every save point, and publishes no new version of a hosted site.
- Unlinking a Microsoft account also ends its link for pushing to Azure DevOps, and the tokens for data sources that Iglu still held for it.
- An igloo whose trust store could not be rebuilt after a certificate was withdrawn tries again until it is.
- The nightly deletion of leavers waits for the same legal holds and exports as an erasure by hand.
- Two policies that limit repositories or file types and share no entry allow nothing now. They had allowed everything.
- An action whose reason held a certain invisible character went ahead without an audit event.
- A clone that failed could be led to remove a folder outside the developer's home.
- Someone with root in an igloo can no longer fill the memory of an Iglu server or a node with endless output.

- What someone deletes, or has erased, no longer takes what a legal hold protects with it: the runs of a job, recordings of a desktop and commands in somebody
  else's igloo.
- A team template leaves out what a local editor keeps in the igloo, which includes copies of the files edited. One that waits for approval ends when
  its igloo is quarantined.
- Accepting an igloo that is handed over asks again whether its owner may still give it away.
- **My data** no longer counts reads of an igloo's logs in a security investigation, and an igloo's programs no longer say that support staff opened them (#398).
- MySQL and PostgreSQL sources are now reached with the encryption their settings ask for.
  Before, a MySQL connection from ODBC or Python was never encrypted, whatever `tls_mode`
  said, the `mysql` command refused to start, and PostgreSQL with `verify-full` could not
  connect at all. A source whose server has a wrong or missing certificate stops working
  until the server or the source's setting is put right. Igloos get this with the next
  template version you build.
- Information barriers (§5.9) now also stop adding a project collaborator, opening a hosted
  site and approving a download across a barrier. These three were not checked before.
- Inviting someone into a group that holds a role, and merging two people, now meet the same
  role check as adding a group member by hand. An admin can no longer merge someone into
  their own account, and an approver can no longer approve a role for a group they are in.
- A new igloo no longer lists or restores the backups of a deleted igloo that had the same
  container number.
- Publishing or blocking a runtime version waits for the second approval when four-eyes is
  on. It used to apply at once.
- A data source's barrier side is enforced (§5.9). People on the other side of an
  information barrier, or on both sides, cannot see, request, be granted, attach or get
  credentials for the source, and a running igloo loses it within a minute. Approved
  crossings and the barrier exemption do not lift this.
- `max_site_exposure` in a data rule is enforced (§8.3). A source cannot be used while its
  igloo has a site shared more widely than the rule allows, and a site is capped at what
  the attached sources allow.
- Quarantine and a network cut now close open terminals, editors and site connections
  within a minute. They used to stay open until the person closed them.
- The agent inside an igloo no longer trusts paths in the developer's home (§31). A site
  folder, work folder or clone target swapped for a link could make it read or write
  root-only files; a named pipe could hang it; one bad path could switch off the lock on
  tool settings. All are refused or stepped over now.
- Taking data access away works on an igloo whose agent does not answer. The firewall rule
  and drives used to stay until the agent answered again.
- Editing a practice igloo is held to the practice limits. One request could give it
  cores, network access and secrets outside any quota.
- Restoring a backup in place, and recovering an igloo from a backup, are checked against
  quotas like a start.
- The emergency stop and quarantine also stop the container of an igloo in `error`, which
  can still be running.
- A hosted site can no longer get past the edge's header rules with an early (103) or
  WebSocket answer, and an app in a workspace can no longer strip the framing protection
  that way.
- Quarantine, a network cut and removing a viewer now also end downloads, uploads and
  streams in progress, at hosted sites and in workspaces.
- Someone whose role is limited to some groups cannot change or revoke an invitation that
  reaches beyond those groups.
- Enabling the break-glass account alerts the admins before anything else is written.
- Read-only access to an S3 source through a role is read-only at the store too, and the
  token service for a data source is reached only inside the allowed data networks.
- A data source that stops being usable in an igloo loses the credential cached there.
- An igloo's firewall is put right before a language patch installs, not after.
- Approvers who have come to stand across an information barrier no longer see the
  download request, and a site's owner can no longer find or add people across one.
- An approver can no longer approve a change that gives them a role through a group: a
  linked Microsoft group, a nested group, or their own membership.
- Disk usage and version pins no longer follow a work folder linked outside the home.
- Information barriers cover more: admin routes on a person, admin lists, attempts at hosted
  sites, projects, data access requests, and nesting or linking groups. People a directory
  sync puts on both sides are reported. Actions that only take access away still work across a
  barrier.
- A network cut and a quarantine end connections already open and remove cached data
  credentials.
- A starter is pushed to a new repository only when the person's policy allows pushing.
- Ending a data source's access for any reason closes its drives in running igloos at once.
- Nobody can review a role they hold through a group.
- What an igloo's own apps send to the browser passes the download checks (see Added).
- Erasing a person also deletes the invitation they came in with.
- An audit event is recorded even when the encryption key of the person it is about is lost.
  It then carries the person's id and no name.
- Every page shows a red bar while Iglu runs with `IGLU_ALLOW_INSECURE_DEV=1`.
- A published file being downloaded stops when its viewer loses access to the site.
- Previewing a tutorial as someone else stops at an information barrier.
