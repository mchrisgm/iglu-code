# Languages and runtimes

Igloos install language and tool versions from Iglu's own **runtime store**, side by
side, and switch between them with mise (spec §12.22). Which versions exist is the
**runtime catalogue**, in Admin → Settings → Languages, tools & code quality →
Runtimes; which ones a person's igloos may use is the policy field `runtimes.allowed`,
with `runtimes.defaults` picked first and `runtimes.auto_patch` for patch releases.

## The admin page

**Admin → Runtimes** shows the catalogue to anyone with `policies.read`, one section per
language or tool, newest version first. Each version shows its status (or **Not
published** after an import), how many igloos have it, upstream's end-of-life date
(in bold with the days left once it is 90 days away or less, and "Ended" after it),
whether upstream's signature checked out, its scan and its notes.

With `settings.manage` the page also has:

- **Check for updates**, which lists what upstream offers that the catalogue lacks,
  with the end-of-life date, release notes and whether upstream signs and publishes a
  checksum. Indexes that could not be read are named above the list.
- **Import** on each offer: the dialog shows the download address and upstream's
  checksum, which can be replaced with one from a source you trust more. R has none
  upstream, so paste its SHA-256 (from the firm's Artifactory, say). A SHA-256 is 64
  hexadecimal characters and a SHA-512 128; the page tells them apart.
- **Import from address**, for what the check does not offer (the tools, and versions
  that are not the newest of their line): choose the language or tool, give the version,
  the artifact's address on a host in `runtimes.download_hosts` and its published
  checksum, and the signature address where upstream signs. **Build for** says whether it
  is for Linux or [Windows igloos](#in-windows-igloos).
- **Publish as current / supported**, **Make current / supported**, **Deprecate** and
  **Block** on each version, each confirmed in a dialog that says what changes.
  Publishing refuses a version whose scan has a fixable finding at or above
  `templates.vuln_block_severity`, with the server's reason in the dialog.
- **Publish for Windows**, on a published version whose build for Windows igloos came later.

Each change asks for a recent sign-in first, like other admin changes.

### The report

**Report** on the page (Admin → Runtimes → Report) is for anyone with
`igloos.read_all`, and covers the igloos of the people that permission reaches
(everyone, or some cost centres or groups). `GET /api/admin/runtimes/report` serves it.
It shows:

- igloos with a **deprecated or blocked** version installed, blocked first, with the
  owner and when the block started (its grace period counts from then);
- published versions whose **end of life** is 90 days away or less, or already past,
  soonest first, with how many igloos have them;
- the versions **in use by group**. An igloo counts in every group its owner belongs to,
  directly or through a linked Entra or GitHub group.

Until igloos install runtimes (STATUS row 20e) the usage sections are empty.

## The catalogue

Each row is one version of a language (Python, Node.js, Java, Go, R, .NET, Rust) or a
tool (ruff, prettier, pre-commit, uv, Quarto, and the database CLIs `psql`, `sqlcmd`
and `mariadb`): its artifact in the store, the artifact's SHA-256 as checked against
upstream's published checksum, whether upstream's signature checked out, the
end-of-life date, notes, and how many igloos have it installed.

`GET /api/admin/runtimes` lists it for anyone with `policies.read`, so policy editors
can see what `runtimes.allowed` chooses from.

## Statuses

| Status | Meaning |
|---|---|
| `current` | Offered to igloos; the version to prefer. |
| `supported` | Offered to igloos. |
| `deprecated` | Still installed where it is, with a warning and its end-of-life date. |
| `blocked` | Not offered; igloos that have it get `runtimes.block_grace_days` (default 14), counted from when it was first blocked, before they switch to the nearest allowed version. |

A version arrives in the catalogue unpublished and is offered to no igloo. Marking it
`current` or `supported` **publishes** it. Publishing needs the import's scan, with no
fixable finding at or above `templates.vuln_block_severity` (`VULN_BLOCK_SEVERITY`,
default critical), the threshold that also deprecates template versions; otherwise
the change is refused with `not_scanned` or `vulnerable`. Admins with `settings.manage` change a
status with `PUT /api/admin/runtimes/{lang}/{version}/status`, with a recent sign-in;
publishing is audited as `runtime.publish`, blocking as `runtime.block` and anything
else as `runtime.status`.

Every status change (publishing and blocking included) goes through change approval
(spec §13.1): it is saved as a change request of kind `runtime_version` and applies once
a second admin approves it. Importing and checking for updates do not: an imported
version reaches no igloo until it is published.

## Importing a version

An import brings one artifact into the runtime store. Admins with `settings.manage`
send `POST /api/admin/runtimes/import` with the language or tool, the version, the
artifact's HTTPS address and upstream's published SHA-256 (`sha256`; for .NET, which
publishes only SHA-512, `sha512` instead) and, if known, the end-of-life date and notes, with a recent sign-in. Iglu then:

1. refuses an address that is not HTTPS on port 443, carries a user name or password,
   or names a host outside `runtimes.download_hosts`. Each redirect is checked the same
   way, and there may be at most five;
2. downloads the artifact, up to 2 GB and 30 minutes, into a temporary file in the
   store folder, hashing it as it arrives;
3. throws the file away if its checksum is not the published one, or if upstream signs
   its releases and the signature does not check out (both audited as a failed
   `runtime.import`), and otherwise names it by its SHA-256 in the store folder,
   readable by Iglu only;
4. unpacks it into a scratch folder beside it in the store and scans it with the Iglu
   host's Trivy (`trivy rootfs --format json --scanners vuln`), keeping the same
   summary a template scan keeps: findings by severity, how many have a fix, and the
   worst twenty. A failed scan adds nothing; the artifact stays in the store, so
   importing again only scans it again. R's installer for Windows is not unpacked, since
   Trivy has no list of holes in R, so its scan is always empty;
5. adds the version to the catalogue **unpublished**, with its scan, audited as
   `runtime.import`.

Trivy must be installed on the Iglu host and on `PATH`, with its vulnerability
database reachable (or mirrored with Trivy's own `--db-repository` settings). The scan
has 15 minutes.

### Signatures

Four upstreams sign their releases with OpenPGP, and an import of their versions
needs `signature_url` as well:

| Language | What to give as `signature_url` | What Iglu checks |
|---|---|---|
| Node.js | the release's `SHASUMS256.txt.asc` | the list's signature, and that it lists the artifact's file name with the given SHA-256 |
| Java (Temurin) | the artifact's `.sig` (the `signature_link` in Adoptium's API) | a detached signature over the artifact |
| Rust | the artifact's `.asc` | a detached signature over the artifact |
| Go | the download address with `.asc` added | a detached signature over the artifact |

The signature is checked against upstream's release keys, which ship with Iglu in
`internal/runtimes/keys`: Node.js's `keys.list` from
[nodejs/release-keys](https://github.com/nodejs/release-keys), Rust's
`rust-key.gpg.ascii` and Adoptium's key from its "verify binaries" guide, and for Go Google's Linux package signing key
(<https://dl.google.com/linux/linux_signing_key.pub>, fingerprint as on
<https://www.google.com/linuxrepositories/>). A test pins
their fingerprints. A release signed by a key that has since expired, or by a releaser
added after this Iglu version, fails the check; update Iglu to pick up new keys. The
other languages and the tools publish checksums only, so their rows show
`signature_ok: false`.

Importing a version again replaces its artifact while it is unpublished. A published
version keeps the artifact it was published with: import a new version instead.

The download runs inside the request, so a reverse proxy in front of Iglu needs a
timeout long enough for large artifacts.

### Settings

| Setting | Default | Meaning |
|---|---|---|
| `runtimes.store_dir` (`RUNTIME_STORE_DIR`) | empty | The folder that holds the runtime store. Put it on encrypted storage. Nothing can be imported while it is empty. |
| `runtimes.block_grace_days` | 14 | How long igloos may keep a blocked version, counted from when it was first blocked. See [Blocked versions](#blocked-versions). |
| `runtimes.download_hosts` | the upstream hosts of the seven languages and the tools | The only hosts imports download from, redirects included. Add the firm's Artifactory to import through it. Changing the list is a four-eyes change. |
| `runtimes.index_mirrors` | none | Artifactory remote repositories standing in for upstream hosts, for update checks and imports. See [Through the firm's Artifactory](#through-the-firms-artifactory). Four-eyes. |

## Serving igloos

Igloos download runtimes from the store over the internal listener (`:8788` on the
igloo subnet, HTTPS with Iglu's internal CA), never from the internet:
`GET /internal/runtimes/<sha256>`. The igloo's agent sends the token it got at
enrolment, from its igloo's own address; any other caller gets a bare 403. Only the
artifacts of **published** versions that are not **blocked** are served, so an imported
version reaches no igloo until someone publishes it, and blocking stops new installs at
once. The agent checks the SHA-256 again after downloading. Downloads are logged
(`runtime.download`) with the igloo.

## In Windows igloos

A version can have two builds in the catalogue: one for Linux igloos and one for
[Windows igloos](windows-igloos.md). They have the same number, status, end-of-life date and notes. Each has its own artifact,
signature check and scan, and people are offered a version only for the kind of igloo that has a published build of it.

**[Build the Windows template again](windows-igloos.md#3-build-a-template) first.** Templates from before this feature cannot
install versions, and a new igloo of one stops at **Installing languages** when somebody picks a version for it.

1. Once a Windows template is registered, **Check for updates** also offers the builds for Windows, marked "for Windows". For the others,
   use **Import from address** with **Build for** set to Windows. `POST /api/admin/runtimes/import` takes `"platform": "windows"`.
2. **Publish** covers the builds a version has at that moment. One that you import afterwards waits for
   **Publish for Windows**, which goes through the same change approval. Deprecating or blocking counts for both builds.

| Language | The build for Windows igloos |
|---|---|
| Python | python-build-standalone's `x86_64-pc-windows-msvc` `install_only` build |
| Node.js, Go, Java | upstream's `.zip` for Windows (x64) |
| R | CRAN's installer (`R-<version>-win.exe`) from `cloud.r-project.org`, which has no checksum in the index, like the build for Linux |
| .NET | the SDK's `win-x64` `.zip` |
| Rust | the `x86_64-pc-windows-gnu` `.tar.xz`, which brings its own linker. The `msvc` one needs Visual Studio's, which has a licence of its own. If your firm has it, import that build by address |

If you set `runtimes.download_hosts` yourself, add `cloud.r-project.org` to it for R.

In the igloo, versions are in `C:\ProgramData\Iglu\runtimes\<lang>\<version>`, where people can read and run them and only the agent
writes. Everything on this page holds there too: several versions side by side, repository pins, patch rollouts, blocked versions, upgrades and Jupyter
kernels. What differs:

- The versions come before the Python and R of a template made `--with python,r`. Those stay for igloos in which nobody picks a version.
- `Rscript`, `R`, `dotnet`, `cargo` and `rustc` are links to the agent's program, which starts the version that the current folder's repository uses.
- PowerShell gives the warning about a pin that is not allowed. `cmd.exe` does not.
- A version that goes while a program still uses it stays on the disk until the igloo starts again.

## Installing in an igloo

The agent installs versions with `POST /runtimes/apply`: Iglu names each version by
language, version and SHA-256, and the default version of each language. For each
version not already there, the agent downloads the artifact from the store (above),
checks its SHA-256, unpacks it beside its folder and moves it to
`/opt/iglu/runtimes/<lang>/<version>`, so a failed install leaves nothing behind.
Rust's tarball is an installer, so the agent runs its `install.sh` into that folder.
Versions sit side by side; installing one never removes another.

Switching is mise's job, with mise's own download turned off (`MISE_AUTO_INSTALL=0`,
`MISE_OFFLINE=1`) so versions only ever come from the store:

- Python, Node.js, Java, Go, Rust, uv, ruff, prettier and pre-commit are linked into
  mise (`mise link --force <lang>@<version> <folder>`, shared under `/opt/iglu/mise`),
  and their defaults are written to `/etc/mise/config.toml`. A project's own mise
  file picks another installed version; `mise reshim` keeps the shims current.
- mise 2026.12 cannot switch R, .NET, Quarto or the database CLIs from a local folder
  (they are missing from its registry or need a download to find their programs), so
  their default version goes straight on `PATH` (and `DOTNET_ROOT` for .NET).

`/etc/profile.d/iglu-runtimes.sh` sets mise's environment and puts the shims and those
defaults on `PATH` for every login shell.

Each Python and R version also gets a Jupyter kernel, named after it ("Python 3.12.8",
"R 4.6.2"), in `/usr/local/share/jupyter/kernels/<lang>-<version>`. The store's builds
come without the kernel package, so the agent adds `ipykernel` (with the version's own
pip) or `IRkernel` (into the version's library) first, through the firm's registries
from the igloo's package profiles and the egress proxy. R reads the firm's CRAN mirror
from `/usr/lib/R/etc/Rprofile.site` through `R_PROFILE`, in shells and in its kernel.
If the package cannot be added, for example because no package profile names a
registry, the version works but has no kernel; the agent reports it and Iglu logs
`runtime.no_kernel`.

### Choosing versions in the new-igloo dialog

The dialog's **Languages** section offers, for each language and tool, the published
versions that are not blocked and that the person's `runtimes.allowed` matches. A
pattern matches the version itself, a glob (`3.12.*`) or whole leading parts (`3.12`
matches 3.12.8, `22` matches 22.12.0). The newest version that `runtimes.defaults`
matches is picked first; a language with no default starts at **None**. Deprecated
versions say so with their end-of-life date.

Create checks the choice again: a version the person may not have answers 422 with a
`runtimes` violation. The igloo's first configure installs the chosen versions, each
the default of its language, before the base snapshot (so **Reset** keeps them), and
records them in `igloo_runtimes` with source `policy` (the default) or `user`. A version
blocked between Create and configure is left out and logged (`runtime.skipped`).
**Move to new template** keeps the old igloo's versions, checked again.

### Repository pins

When a repository is cloned, and again for every repository in the work folder at each
start of the igloo (so a pin changed since the clone is honoured), the agent reads the
versions it pins in its top folder:
`mise.toml` or `.mise.toml` (`[tools]`), `.tool-versions`, `.python-version`, `.nvmrc`
or `.node-version`, go.mod's `toolchain` line and `global.json`. mise's own files win
over the others, as in mise. Links are never followed.

For Python, Node.js, Java and Go (and R, .NET and Rust, below), Iglu resolves each pin against the igloo's
`runtimes.allowed` and the catalogue:

- **Allowed**: the newest matching version is installed beside the others (source
  `repo`), and mise picks it in that folder from the repository's own file. mise reads
  `.python-version`, `.nvmrc` and the like because the agent turns on
  `idiomatic_version_file_enable_tools` in `/etc/mise/config.toml`.
- **Not allowed**: the nearest allowed version (most leading parts shared, newest on a
  tie) is installed, and the agent writes `.mise.local.toml` in the repository pointing
  mise at it, kept out of git through `.git/info/exclude`. A `.mise.local.toml` the
  person wrote is left alone. The owner gets an `igloo.runtime_fallback` notice saying
  what was pinned and what is used, and where to request access to Language versions,
  once for each set of fallbacks however often the pins are read. An interactive bash
  terminal opened in the repository, or a `cd` into it, prints the same warning once per
  shell (`__iglu_pins` in `/etc/profile.d/iglu-runtimes.sh`, which reads the comments of
  the `.mise.local.toml` Iglu wrote).
- **No version of the language allowed**: nothing is installed; the notice says so.

Pins are read after a clone Iglu makes and at every start. After changing a pin, or
cloning by hand, **Check repository pins** (Edit settings → Languages) does the same for a
running igloo.

**R, .NET and Rust** pins are honoured too, though mise cannot switch them: the pin is resolved
the same way, and the agent records the version for the repository in
`/etc/iglu/pins/<repository>/<lang>`. Its wrappers for `R`, `Rscript`, `dotnet`, `cargo`, `rustc` and Rust's other programs
(`/opt/iglu/runtimes/.wrappers`, first on PATH) run that version whenever the current
folder is inside the repository, and the default elsewhere; a fallback prints the
warning each time. A .NET fallback only works within what the repository's
`global.json` `rollForward` accepts; otherwise `dotnet` refuses with its own message
after Iglu's warning. Tool pins are read but not honoured: tool versions are the
policy's.

The Iglu extension
shows one warning for each such repository, with a button to the igloo's settings (the
agent reports what it wrote on its socket, so the igloo needs the newer agent and
extension). An override Iglu wrote stays after the
pinned version becomes allowed, until the person deletes `.mise.local.toml`.

### Changing an igloo's languages

**Edit settings → Languages** also adds, removes or changes the languages of a running
igloo (`PUT /api/igloos/{id}/runtimes`), within its `runtimes.allowed`. A language left
out is removed unless a repository pinned it; a changed version keeps the old one
installed. An igloo that runs RStudio cannot leave out R.

### Upgrading a language in an igloo

Minor and major upgrades (3.12 to 3.13) are opt-in per igloo. **Edit settings** lists
the languages the igloo uses by default (`GET /api/igloos/{id}/languages`), with a
warning on a deprecated version naming its end of life, and one **Upgrade Python 3.12 →
3.13** button per newer release line its `runtimes.allowed` offers (the newest published
version of each line). Patches on the same line are not offered here; they roll out on
their own.

Upgrading (`POST /api/igloos/{id}/languages/{lang}/upgrade`) works on a running igloo:

1. The dirty-work check (spec §12.8): repositories holding work on no remote are listed
   and the person upgrades anyway or pushes first (409 `unsaved_work` without
   `upgrade_anyway`).
2. An autosave of the live disk (`auto-<time>`, "Saved by Iglu before upgrading python
   3.12.8 to 3.13.1"), kept with the other autosaves, to restore if the upgrade breaks
   something.
3. The agent installs the new version beside the old one, which stays installed, and
   makes it the default for new shells and kernels. The igloo records it with source
   `user`.

It is audited as `igloo.runtime.upgrade` and shows on the igloo's timeline.

### Patch rollouts

Publishing a newer patch of a release line (Python 3.12.8 when 3.12.7 is published)
starts a staged rollout, listed under **Patch rollouts** on Admin → Runtimes. It
reaches the running igloos whose default version of the language is an older patch of
that line, whose owner's policy has `runtimes.auto_patch` (on by default) and whose
`runtimes.allowed` matches the new patch:

- **5%, then 25%, then all of them.** An igloo's place is a stable hash of its id and
  the patch, so the first 5% are also in the 25%. Each stage lasts
  `runtimes.rollout_stage_hours` (default 24) before the next starts.
- **The reconcile loop installs it** beside the old patch and makes it the default, so
  the next new shell or kernel uses it; running programs keep the old one. Each igloo
  is audited as `igloo.runtime.patch`, as a failure when the agent could not install
  it, which leaves the igloo's default as it was. An igloo that stops meanwhile tries
  again when it next runs, and that is no failure.
- **It pauses on its own** once more than 2% of the igloos it reached failed
  (`runtime.rollout.pause`, with the count). An admin can also pause it, and resume
  it: the failed igloos are tried again and the stage's wait starts over.
- **The old patch goes at the igloo's next Finish.** Unless a repository's pin still
  needs it or it is the default again.
- A version a repository pinned (source `repo`) is left to the repository. A newer
  patch of the same line completes the older rollout and covers its igloos too. A
  stopped igloo is picked up when it next runs, while its line's rollout is active.

### Blocked versions

Blocking a version stops new installs at once. Igloos that already have it keep it for
`runtimes.block_grace_days` (default 14), counted from when it was first blocked:

- **During the grace period** the reconcile loop sends each owner one
  `igloo.runtime_blocked` notice per blocked version per igloo, naming the day the
  switch is due.
- **At the first start after it**, before the container starts, Iglu takes an autosave
  of the stopped disk (`auto-<time>`, described "Saved by Iglu before switching from
  python 3.12.7"). Once the agent answers, each blocked version is replaced by the
  nearest version the igloo's `runtimes.allowed` still offers (most leading parts
  shared, newest on a tie), which becomes the default where the blocked one was. The
  agent takes the blocked version out: its mise link (`mise uninstall`, which on a
  linked version removes the link only), its folder under `/opt/iglu/runtimes` and its
  Jupyter kernel. A language with no allowed version left loses the blocked one only.
- The switch is audited as `igloo.runtime.forced_switch` with the versions swapped, and
  the owner gets a second `igloo.runtime_blocked` notice saying what changed and that
  the save point from before it is kept.

A running igloo is never switched under the person's feet; it waits for its next start.
A repository's `.mise.local.toml` written for a pin fallback that names the blocked
version keeps naming it (mise then warns and uses the default) until pins are re-read
(STATUS 20f2).

## Checking for updates

`POST /api/admin/runtimes/updates` (`settings.manage`) reads the upstream release
indexes through the hosts in `runtimes.download_hosts` and lists, for each supported
line, the newest x86_64 build the catalogue does not have yet, with its address,
published checksum, signature address, end-of-life date where upstream gives one, and
release notes. It lists builds for Linux, and those for Windows once a Windows template is registered. Each entry can be passed to the import as it is. Nothing changes until
someone imports.

| Language | Index | Lines offered | End of life from |
|---|---|---|---|
| Python | python-build-standalone's `latest-release.json` and the release's `SHA256SUMS` (`install_only` builds) | each minor version in bugfix or security support | `peps.python.org/api/release-cycle.json` (the month) |
| Node.js | `nodejs.org/dist/index.json`, the release's `SHASUMS256.txt` | each major still in Node's release schedule; no pre-releases | `nodejs/Release` `schedule.json` |
| Java | Adoptium API: every LTS release and the newest feature release | Temurin JDK | not published |
| Go | `go.dev/dl/?mode=json` | the stable releases (the two supported) | not published |
| R | Posit's `cdn.posit.co/r/versions.json`; the `manylinux_2_34` portable build | the newest release of the two newest minor versions | not published |
| .NET | `builds.dotnet.microsoft.com` `releases-index.json` and each channel's `releases.json` (SDK, `linux-x64` `.tar.gz`) | each channel in active or maintenance support, before its end of life | the index's `eol-date` |
| Rust | `static.rust-lang.org/dist/channel-rust-stable.toml` | the current stable | not published |

.NET entries carry `sha512` instead of `sha256`: Microsoft publishes nothing else. R
entries carry **no checksum**, because Posit publishes none for its builds (no
`.sha256`, `.sha512` or signature files exist). Get the SHA-256 from a source you
trust, such as the firm's Artifactory, and add it before importing.

An index that cannot be read (down, or its host not allowed) is reported under
`problems` and the others still count.

### Through the firm's Artifactory

Set `runtimes.index_mirrors` to read an upstream host through an Artifactory remote
repository instead. Each entry names the upstream host and the repository's HTTPS
address; the upstream path and query are added to that address, so with

```json
[{"upstream": "nodejs.org", "url": "https://artifactory.example.com/artifactory/nodejs-dist"}]
```

`https://nodejs.org/dist/index.json` is read from
`https://artifactory.example.com/artifactory/nodejs-dist/dist/index.json`. The same
mapping applies to imports: the download and signature addresses an update offers stay
upstream's, and the import fetches them through the mirror. Put the Artifactory host
in `runtimes.download_hosts`; the upstream host can then come off it.

Create each remote repository as a **Generic** remote whose URL is the upstream host's
root (for example `https://nodejs.org`), and turn on **Propagate Query Params**: the Go
and Adoptium indexes need their query strings. Checksums still come from the upstream
index (through the mirror), and Node.js, Java, Rust and Go signatures are still checked
against the keys pinned in Iglu, so a mirror cannot swap an artifact unnoticed except
for R, whose checksum the admin supplies.

## Mock mode

`make demo` fills the catalogue with Python 3.13.1, 3.12.8 (current), 3.12.7
(blocked), 3.11.11 (deprecated), Node 22.12.0 and 20.18.1, ruff 0.8.4, and an
unpublished Python 3.14.0. Python 3.13.1 and 3.12.8 and Node 22.12.0 also have builds for Windows. The checksums are made up.

Imports work with nothing external: every download answers with the text
`iglu mock runtime <the address>`, so the checksum to give is that text's SHA-256
(`printf 'iglu mock runtime %s' "$URL" | sha256sum`). For Java and Rust give the
address with `.asc` added as `signature_url`, and for Node.js the release folder's
`SHASUMS256.txt.asc`: the mock signs them with a key it makes at start, which stands
in for every upstream's keys. **Check for updates** offers Node.js 24.24.0 and
22.24.0, Python 3.13.18, Go 1.27.5, Temurin 21.0.13.1+2, R 4.6.2, .NET SDK 10.0.405
(with the SHA-512 of its mock answer) and Rust 1.100.1, each for Linux and for Windows and ready to import; give R
the mock checksum yourself. Mock scans find nothing; the
seeded versions carry made-up scans, with the blocked Python 3.12.7's critical
OpenSSL finding. The store is
`iglu-mock-runtimes` in the system's temporary folder unless `runtimes.store_dir`
names another.
