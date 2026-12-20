# Package registries

IT defines the package sources igloos use, and Iglu writes each package manager's
settings into every igloo (spec §9). This page grows as that work lands; today it
covers the registry catalogue.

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
