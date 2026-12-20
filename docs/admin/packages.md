# Package registries

IT defines the package sources igloos use, and Iglu writes each package manager's
settings into every igloo (spec §9). This page grows as that work lands; today it
covers registries and registry profiles.

## Registries

A registry is one package source, such as the firm's Nexus proxy for PyPI. Manage
them with `/api/admin/package-registries` (an admin page follows) with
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
| `secret_name` | With any `auth` but `none`: the name of the Key Vault secret holding the credentials. Iglu never stores the credentials. |
| `trusted_host` | Allows plain `http://` and tells tools to trust the host. |
| `public_upstream` | Marks a public registry, such as pypi.org itself. |
| `notes`, `enabled` | Free text, and whether profiles may use it. |

A registry that a profile uses, as an entry or an npm scope, cannot be deleted.

## Registry profiles

A profile says which registries each package manager uses, in order, and with which
options. Policies give profiles through **Package profiles**
(`packages.package_profiles`). Manage them with `/api/admin/package-profiles`, with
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
| apt | `suite`, `components` |
| conda | `channel_alias`, `default_channels` (a list), `custom_channels`: `{"name": "https://…"}` |
| maven, gradle | `mirror_of` |
| go | `gonosumdb`, `goprivate`, `goflags` |

Text values are one line, because they are written into configuration files.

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
