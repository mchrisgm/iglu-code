# Package registries

IT defines the package sources igloos use, and Iglu writes each package manager's
settings into every igloo (spec §9). This page covers registries, the firm's CA bundles, and
the registry profiles that policies hand out.

## Registries

A registry is one package source, such as the firm's Nexus proxy for PyPI. Manage
them in **Admin → Package registries**, or with `/api/admin/package-registries`, with
`catalog.registries.manage`; anyone with `policies.read` can read them. Each change
needs a recent sign-in and is audited as `package_registry.create`, `.change` or
`.delete`.

| Field | What it is |
|---|---|
| `id` | The name profiles use for it, such as `nexus-pypi`: 2 to 64 lower-case letters, digits and dashes, fixed once made. |
| `name` | 1 to 100 characters, unique whatever the case. |
| `ecosystem` | The package manager it serves: `pip` (also uv, poetry, pipenv), `npm` (also yarn, pnpm), `apt`, `conda`, `maven`, `gradle`, `nuget`, `go`, `cargo`, `cran` or `openvsx` (editor extensions). |
| `url` | Its full address. It must be `https://`, unless the host is marked trusted, and it carries no user name, password, query or fragment. |
| `auth` | `none`, `basic`, `bearer` or `netrc`. |
| `secret_name` | With any `auth` but `none`: the name of the secret in the secrets store holding the credentials. Iglu never stores the credentials. |
| `ca_bundle` | The id of a [CA bundle](#ca-bundles), for a registry whose certificate a private CA signed. Empty for none. |
| `trusted_host` | Allows plain `http://` and tells tools to trust the host. |
| `public_upstream` | Marks a public registry, such as pypi.org itself. |
| `notes`, `enabled` | Free text, and whether profiles may use it. |

A registry that a profile uses, as an entry or an npm scope, cannot be deleted.

### Test connection

**Test connection** on a registry's page (or
`POST /api/admin/package-registries/{id}/test`, with `catalog.registries.manage`) has
Iglu, the igloos' gateway, ask the registry's index for a known address, without
credentials and without following a redirect, within 10 seconds:

| Package manager | Address asked |
|---|---|
| pip | `<url>/pip/` |
| npm | `<url>/-/ping` |
| conda | `<url>/noarch/repodata.json` |
| cargo | `<url>/config.json` |
| cran | `<url>/src/contrib/PACKAGES` |
| openvsx | `<url>/api/-/search?size=1` |
| others | `<url>/` |

The answer gives the HTTP status, the time taken and, over https, the certificate,
the TLS version and whether Iglu trusts it (the system CAs plus the registry's CA
bundle). An untrusted certificate stops the test unless the host is marked trusted.
It needs no recent sign-in, because it changes nothing, and is audited as
`package_registry.test`.

## CA bundles

A CA bundle holds the certificates of the firm's private CAs, so igloos can trust an
internal registry. Manage bundles in **Admin → CA bundles**, or with
`/api/admin/ca-bundles`, with the same
permissions as registries; changes are audited as `ca_bundle.create`, `.change` or
`.delete`, with the certificates' SHA-256 fingerprints.

| Field | What it is |
|---|---|
| `id` | The name registries use for it, such as `firm-root`, fixed once made. |
| `name` | 1 to 100 characters, unique whatever the case. |
| `pem` | One or more certificates in PEM form, at most 64 KB. Nothing else is accepted, and never a key. Iglu keeps the certificates without any comments around them. |
| `notes` | Free text. |

The answer lists each certificate's subject, issuer, dates, fingerprint and whether it
says it is a CA. Iglu accepts an expired certificate, and one that is not a CA, so
check those: the pages mark them **Expired**, **Expires soon** (within 30 days) and
**Not a CA**. A registry's page has a **CA bundle** choice. A bundle a registry
points at cannot be deleted.

An igloo trusts the bundles of the enabled registries its profiles use: see
[the files a profile writes](#the-files-a-profile-writes).

## Registry profiles

A profile says which registries each package manager uses, in order, and with which
options. Policies give profiles through **Package profiles**
(`packages.package_profiles`). Manage them in **Admin → Registry profiles**, or with
`/api/admin/package-profiles`, with
the same permissions as registries. Changes are audited as `package_profile.create`,
`.change` or `.delete`. A profile that a policy or an igloo names cannot be deleted.

- **Entries**: registry ids for each package manager, primary first. Later ones are
  extra indexes (pip's `extra-index-url`, for example). Each registry must serve that
  package manager, and none may be listed twice.
- **Options**: only for a package manager the profile gives a registry, and only these:

| Package manager | Options |
|---|---|
| pip | `timeout`, `retries` (whole numbers up to 3600), `require_hashes`, `no_binary`, `only_binary` |
| npm | `strict_ssl`, `always_auth`, `audit`, `fund`, `ignore_scripts`, and `scopes`: `{"@firm": "<npm registry id>"}` |
| apt | `suite`, `components`, `signing_key` (the repository's ASCII-armored public key, `gpg --armor --export`) |
| conda | `channel_alias`, `default_channels` (a list), `custom_channels`: `{"name": "https://…"}` |
| maven, gradle | `mirror_of` |
| go | `gonosumdb`, `goprivate`, `goflags` |

Text values are one line, because they are written into configuration files. Go's
options take only letters, digits, spaces and `._,/*=@:+~-`, because they become
shell variables.

## The files a profile writes

A profile's page in **Admin → Registry profiles** ends with **Files this profile
writes**: the saved profile's files, as text. The same list comes from
`GET /api/admin/package-profiles/{id}/files`, which shows exactly the files an igloo with
that profile gets, with the same read permission as the profile. Each starts with
`Managed by Iglu, profile <name> v<version>. Edits will be overwritten.` Only
enabled registries are written. With several profiles, registries are taken in
profile order and an option from the first profile that sets it.

| Package manager | File | What it holds |
|---|---|---|
| pip | `/etc/pip.conf` | `index-url` (the primary), `extra-index-url`, `trusted-host` for registries marked trusted, the options |
| uv | `/etc/uv/uv.toml` | an `[[index]]` per registry, the primary as the default, `allow-insecure-host` |
| npm, yarn, pnpm | `/etc/npmrc` | `registry`, scoped registries, the options |
| apt | `/etc/apt/sources.list.d/iglu.sources`, `/etc/apt/keyrings/iglu-<profile>.asc` | a deb822 stanza per registry (suite `bookworm`, component `main` unless set); with signing keys, each stanza's `Signed-By` names every profile's key, so apt trusts only those for Iglu's registries |
| conda | `/etc/conda/.condarc` | `channels`, `channel_alias`, `default_channels`, `custom_channels` |
| maven | `/etc/maven/settings.xml` | the primary as the mirror of `mirror_of` (default `*`) |
| gradle | `/home/dev/.gradle/init.d/iglu.init.gradle` (Gradle reads init scripts only from the user's Gradle home or an installed distribution; the folders stay `dev`'s) | the primary replacing the repositories `mirror_of` names (default all) |
| nuget | `/etc/opt/NuGet/Config/NuGet.Config` (NuGet's computer-level file on Linux) | the registries as package sources, the defaults cleared |
| go | `/etc/profile.d/iglu-go.sh` | `GOPROXY` (the registries in order, never `direct`), `GONOSUMDB`, `GOPRIVATE`, `GOFLAGS` |
| cargo | `/.cargo/config.toml` (cargo walks up from the project to `/`) | crates.io replaced by the primary as a sparse index |
| cran | `/usr/lib/R/etc/Rprofile.site` | `repos`, the primary as `CRAN` |
| openvsx | `/etc/iglu/packages.env` | `EXTENSIONS_GALLERY` for code-server |
| CA bundles | `/usr/local/share/ca-certificates/iglu/<bundle>-<n>.crt` | one certificate per file, for each bundle a used registry points at |

`/etc/iglu/packages.env` also holds `NPM_CONFIG_GLOBALCONFIG` and Go's variables,
for code-server's terminals and login shells. Maven, Gradle and cargo use only the
primary registry. Credentials go in their own files; see below.

### Registry credentials

A registry with `auth` gets its secret at every start, Refresh secrets and
reconcile change, never stored in Iglu. The agent writes the credential files to
`/run/iglu/creds/` (tmpfs, a folder only `dev` can open, each file 0600), so they are
in no snapshot, backup or template, and `packages.env` points the tools at them:

| File | Read by | Variable | From `auth` |
|---|---|---|---|
| `/run/iglu/creds/netrc` | pip, uv, conda, go | `NETRC` | `basic` (the secret is `user:password`) becomes `machine <host> login … password …`; `netrc` is a whole netrc entry, written as it is |
| `/run/iglu/creds/npmrc` | npm, yarn, pnpm | `NPM_CONFIG_USERCONFIG` | `bearer` becomes `//<host>/<path>/:_authToken=…`; `basic` becomes `:_auth=` with `user:password` in base64 |
| `/run/iglu/creds/gradle` | Gradle, through the init script at each build | none | `basic` becomes `username=…` and `password=…` (a properties file); Gradle takes no token |
| `/run/iglu/creds/maven` | Maven, through `/etc/maven/settings.xml`, which becomes a link to it | none | the whole global settings: the mirror plus a `<server>` with the same id, `basic` only |
| `/run/iglu/creds/nuget` | NuGet, through `/etc/opt/NuGet/Config/NuGet.Config`, which becomes a link to it | none | the whole computer-level config: the sources plus `packageSourceCredentials` with `Username` and `ClearTextPassword`, `basic` only |
| `/run/iglu/creds/apt` | apt, through `/etc/apt/auth.conf.d/iglu.conf`, which becomes a link to it | none | `basic` becomes `machine <scheme>://<host>/<path> login … password …`; `netrc` is written as it is (name the machine with its scheme for an `http` registry); apt takes no token. The file has no header, as apt has no comments |
| `/run/iglu/creds/cargo` | cargo, through `credential-provider = "cargo:token-from-stdout cat /run/iglu/creds/cargo"` | none | `bearer` is the token as it is; `basic` becomes `Basic` and `user:password` in base64. The registry's `config.json` must say `"auth-required": true` |

A registry's secret reaches an igloo only when the owner is entitled to it: some
[secrets catalogue](secrets.md) entry must hold that secret and match the
owner's `secrets.secret_names`. Without that, the registry works without credentials
and the igloo's audit shows a failed `secret.fetch` naming the registry and the
secret. A value that does not fit its form (a basic secret with no colon or with
spaces, a bearer token for a netrc-only tool) is left out the same way. Gradle and cargo
use only the primary registry's credentials, as they use only that registry. Maven and NuGet
keep credentials inside their settings, so when a profile's Maven or NuGet registry
has `auth` the settings file in `/etc` is a link to the copy on tmpfs, readable only
by `dev`. Debian's Maven reads `/etc/maven/settings.xml` as its global settings; a
Maven installed another way (SDKMAN, `mvnw`) reads its own and gets neither the
mirror nor the credentials. apt uses every registry's credentials; it reads them as root
before dropping to its `_apt` user, so the file on tmpfs needs no other owner.

The new-igloo dialog shows a profile the person is entitled to, but whose registry
secret they may not use, greyed out with the reason ("Needs credentials for Trades
npm, which you may not use."), and creating or changing an igloo with it is refused
with the same reason. The profile's **Files this profile writes** preview includes
the credential files, every secret shown as `********` and a `netrc`-type secret as a
comment naming it, plus a comment for any registry that would get nothing.

When any bundle is written, the agent runs `update-ca-certificates --fresh`, which adds
the certificates to the system trust store, and `packages.env` points the tools that
keep their own list at that store, `/etc/ssl/certs/ca-certificates.crt`:
`SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `PIP_CERT`, `CURL_CA_BUNDLE`,
`NODE_EXTRA_CA_CERTS` and `CARGO_HTTP_CAINFO`. apt, Go, .NET and R use the store
directly, and Java (Maven, Gradle) through `ca-certificates-java`. The certificate
files carry no header, because some readers take only certificates. The agent owns
`/usr/local/share/ca-certificates/iglu/`: anything there it was not sent is removed.

The agent writes these files when the igloo is first configured. A change to a
profile or a registry reaches running igloos at the next reconcile pass, without a
restart (code-server restarts only if `/etc/iglu/packages.env` changed). Files no
profile asks for any more are removed. With public registries blocked
(`packages.allow_public_registries` off) and an apt registry in a profile, Debian's
own apt sources are turned off, so apt uses only the profile's registries. The agent
writes nothing outside these paths.

## Locked package settings

With **Lock package settings** (`packages.package_config_locked`) on in a person's
entitlements, the agent in each of their igloos also writes the user-level files the
package managers read after the system-wide ones, empty and owned by root, and makes
them immutable where the container allows it:

`~/.pip/pip.conf`, `~/.config/pip/pip.conf`, `~/.config/uv/uv.toml`, `~/.npmrc`,
`~/.condarc`, `~/.m2/settings.xml`, `~/.nuget/NuGet/NuGet.Config`,
`~/.cargo/config.toml`, `~/.config/go/env` and `~/.Rprofile`.

A file the person had there is set aside as `<file>.before-iglu-lock` and comes back
when the lock goes. Every five minutes the agent puts back any of these files that was
changed or removed, and Iglu records it in the audit log as `igloo.reconcile` with
`what: package_config` and the paths. The lock is advisory: a person can still pass
`--index-url` on a command line. The egress proxy's block on public registries is the
control that holds. Gradle has no user-level file that only names repositories, so it
is left to the proxy too.

### In Windows igloos

A [Windows igloo](windows-igloos.md) gets the settings of these tools, where Windows' versions of them look:

| Package manager | The machine's file | Kept empty while the settings are locked |
|---|---|---|
| pip | `C:\ProgramData\pip\pip.ini` | `%USERPROFILE%\pip\pip.ini`, `%APPDATA%\pip\pip.ini` |
| uv | `C:\ProgramData\uv\uv.toml` | `%APPDATA%\uv\uv.toml` |
| npm, yarn, pnpm | `C:\ProgramData\Iglu\public\npmrc`, through `NPM_CONFIG_GLOBALCONFIG` | `%USERPROFILE%\.npmrc` |
| conda | `C:\ProgramData\conda\.condarc` | `%USERPROFILE%\.condarc` |
| nuget | `C:\Program Files (x86)\NuGet\Config\NuGet.Config` | `%APPDATA%\NuGet\NuGet.Config` |
| maven | `C:\ProgramData\Iglu\public\maven.xml`, through `MAVEN_ARGS`, whichever Maven it is (3.9 or newer) | `%USERPROFILE%\.m2\settings.xml` |
| gradle | the init script `%USERPROFILE%\.gradle\init.d\iglu.init.gradle` | none, as in a Linux igloo |
| cargo | `C:\Users\.cargo\config.toml`, for every project below `C:\Users` | `%USERPROFILE%\.cargo\config.toml` |
| go | `GOPROXY` and its other variables | `%APPDATA%\go\env` |
| R | `C:\ProgramData\Iglu\public\Rprofile.site`, through `R_PROFILE` | `%USERPROFILE%\Documents\.Rprofile` |

The credential files are in `C:\ProgramData\Iglu\run\creds`, under the same names and with the same
content. There is no `apt` one. They are [encrypted as secrets are](secrets.md#personal-secrets), and only the igloo's user can open them.

Locked files are read-only there. The agent looks at them every five minutes too, and whenever somebody signs in to the desktop.

## What igloos may reach

People choose among the profiles their policies give them in the new-igloo dialog.
An igloo may reach the hosts of the enabled registries its profiles use, as entries
or npm scopes, and its profiles' conda custom channels, in every network mode, even
`none` (spec §9.4). The address's port counts: a registry at
`http://npm.firm.example:8081/` opens port 8081 only. The egress blocklist and the
public registry block still come first, so a profile cannot open a public registry
for igloos whose policies keep public registries closed. A changed profile reaches
igloos with their next connection; open connections are checked again within 30
seconds.

A mirror or AI gateway on the firm's network also needs its network listed in
**Admin → Settings → Network & egress → Internal registry and AI gateway
networks** (`network.internal_service_cidrs`, two-person approval, empty by
default). The egress proxy then lets an igloo reach an internal address only when
the name is a registry of the igloo's own profiles, or a domain of an AI provider
it chose, and the address is in the list. A wildcard AI domain (`*.example.com`)
never leads inside: list the gateway's exact name. A name that only an egress set
or an extra domain allows is still refused, and so are loopback, link-local, the
igloo subnet and Iglu's own addresses. **Test connection** says when a registry
resolves to an address igloos cannot reach. The network must also let the Iglu
host reach the mirror, since the proxy connects from there.
