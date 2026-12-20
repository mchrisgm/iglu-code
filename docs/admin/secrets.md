# Secrets

Iglu hands Azure Key Vault secrets to igloos as environment variables (spec §12.10).
Iglu reads the vault with its own identity; users never get vault access, and Iglu
never stores, logs or returns a secret's value. This page grows as that work lands;
today it covers the catalogue.

## The catalogue

The catalogue lists the vault secrets Iglu may hand out. Manage it with
`/api/admin/secrets` and `catalog.secrets.manage`; anyone with `policies.read` can
read it. Each change needs a recent sign-in and is audited as
`secret_catalog.create`, `.change` or `.delete`, with the names only.

| Field | What it is |
|---|---|
| `id` | 2 to 64 lower-case letters, digits and dashes, such as `market-data`, fixed once made. |
| `name` | 1 to 100 characters, unique whatever the case. Users see it in the new-igloo dialog. |
| `description` | Up to 2,000 characters. Users see it beside the name. |
| `keyvault_secret_name` | The secret's name in Key Vault: 1 to 127 letters, digits and dashes. |
| `env_var` | The variable igloos get the value under, such as `MARKET_DATA_KEY`: 2 to 64 capital letters, digits and underscores, starting with a letter. Unique across the catalogue. |
| `owner` | The user answerable for the secret, if any. |
| `classification` | `public`, `internal`, `confidential` (the default) or `restricted`, the same scale as data sources. |

The variable cannot be one the igloo sets itself: the shell's own (`HOME`, `PATH`,
`USER`, `SHELL`, `LANG`, `TZ` and the like), the proxy and certificate variables
(`HTTP_PROXY`, `SSL_CERT_FILE`, `NODE_EXTRA_CA_CERTS`...), the Go package variables
(`GOPROXY`, `GOFLAGS`...), or any name starting `LD_`, `IGLU_`, `BASH_` or `XDG_`.

Who may receive a secret is policy: `secrets.secret_names` lists catalogue names or
patterns such as `market-*` (see [Policies](policies.md)). Deleting an entry leaves
any policy that names it alone; the name then matches nothing.
