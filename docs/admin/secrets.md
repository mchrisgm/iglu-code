# Secrets

Iglu hands Azure Key Vault secrets to igloos as environment variables (spec §12.10).
Iglu reads the vault with its own identity; users never get vault access, and Iglu
never stores, logs or returns a secret's value. This page grows as that work lands;
today it covers the catalogue and how secrets reach igloos.

## The catalogue

The catalogue lists the vault secrets Iglu may hand out. Manage it in **Admin →
Secrets**, or with `/api/admin/secrets`, with `catalog.secrets.manage`; anyone with
`policies.read` can read it. Each change needs a recent sign-in and is audited as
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

The **Secrets** page lists each entry with its variable, classification and owner.
**New secret** suggests the id and the variable from the name; change either before
saving (the id is fixed after). The owner is picked from the people who have signed
in. An entry's page shows names only, never a value, since Iglu has none to show.

![The secrets catalogue](../screenshots/secrets-desktop.png)

Who may receive a secret is policy: `secrets.secret_names` lists catalogue ids or
patterns such as `market-*` (see [Policies](policies.md)). Deleting an entry leaves
any policy that names it alone; the name then matches nothing.

An entry's page has a **History** tab (every applied change, a comparison of any two
versions, and roll back) and **Export as YAML**, which holds the Key Vault reference and
never the value.

## The vault

Set `AZURE_KEYVAULT_URL` to the vault's address. Iglu reads it with its own identity,
picked from the standard Azure variables (see the [README](../../README.md)): a
service principal's client secret or certificate, otherwise the machine's managed
identity. Developer sign-ins such as the Azure CLI are never used, so the server never
borrows a person's access. Give that identity the **Key Vault Secrets User** role on
the vault (or a `get` access policy for secrets): Iglu only reads.

In mock mode a fake vault holds the seed catalogue's values (`market-data`,
`market-news` and `trades-uat`).

## How secrets reach igloos

When an igloo is first configured and every time it starts, Iglu reads the catalogue
entries that both the igloo's `secrets.secret_names` and its owner's entitlement
match, fetches each one's current value from the vault, and sends them to the igloo's
agent (`POST /apply-secrets`). So a secret rotated in the vault reaches igloos at
their next start without anyone acting. A choice the owner is no longer entitled to
gets nothing.

An igloo gets only the secrets chosen for it, by catalogue id: an igloo created
without a choice gets none, even when the owner's policy grants some. A choice must
match one of the policy's patterns, or the settings are refused.
The new-igloo dialog and Edit settings list, under **Secrets**, the catalogue entries
the owner's patterns match, by name and description, all unticked.

**Refresh secrets** (the button on a running igloo's card that has secrets, or
`POST /api/igloos/{id}/refresh-secrets`; owner or an admin with
`igloos.control`) fetches a running igloo's secrets again at once, for a value rotated
in the vault; it is audited as `igloo.refresh_secrets` plus one `secret.fetch` per
secret.

The reconcile loop keeps the delivered set in line. When a policy or catalogue
change means a running igloo should hold different secrets (an entitlement taken
away, an entry deleted), the next pass sends the new set, which removes what is no
longer allowed, and records a `secrets` fix with the ids before and after. It
compares ids, not values, so a rotation still waits for a start or a refresh.

Each fetch is audited as `secret.fetch` against the igloo, with the catalogue id, the
vault name and the variable, never the value. A secret the vault does not have is
audited with outcome `failure` and left out; the igloo still starts with the others.

Inside the igloo the agent writes them to `/run/iglu/secrets.env`, owned by `dev`,
mode 600, as `export NAME='value'` lines. `/run` is in memory (tmpfs), so the file is
in no snapshot, backup, duplicate or export; the agent refuses to write it anywhere
that is not tmpfs. With no secrets the file is removed. Nothing restarts: new shells
read the file, so open terminals keep running and pick the values up in the next
terminal opened.

## Personal secrets

People keep their own secrets, such as a personal API key, under Profile → My secrets
(`/api/me/secrets`), where they add, change, rotate (type a new value) and delete them. Policy decides who may: `secrets.personal` turns it on and
`secrets.max_personal` caps how many each person keeps (0, the default, means 10).

Each has a name (`MY_API_KEY` style), a value that is never shown again, a
description, a delivery and a scope:

- **Delivery** `env` adds it to the same `/run/iglu/secrets.env` as catalogue secrets;
  `file` writes it to `/run/iglu/personal/<name>`, mode 600, in a folder only `dev`
  can open. Both are tmpfs, so neither is in a snapshot, backup, duplicate, export or
  team template.
- **Scope** is all the person's igloos, or the ones they choose.
- **Expiry** is optional: the owner gets a `secret.expiring` notice 7 days and 1 day
  before, and an expired secret is no longer delivered.

Iglu seals each value with its keyring (`IGLU_ENC_KEYS`); it never appears in an API
answer, a log or the audit. Create, change, rotate, delete and every injection are
audited by name (`personal_secret.*`).

Where the igloo's policy turns on [secret scanning](secret-scanning.md), a commit or push
that contains a personal secret's value is flagged like any other secret (rule
`personal-secret-<name>`), in warn or block mode. Values of 4 to 7 characters are matched
as whole words; values under 4 characters are not matched, as they would flag ordinary
code.

Igloos get them at first configure, every start and Refresh secrets. The reconcile
loop also delivers when one is added, rotated, deleted or rescoped, when it expires,
or when the owner loses `secrets.personal`. A personal secret whose name is a
catalogue secret's variable is left out (audited as a failed injection): the
catalogue's wins.

They cannot be shared or handed to someone else. When a person's igloos are deleted
after a long suspension, their personal secrets are deleted too, unless an igloo of
theirs is on legal hold. Merging two accounts moves them, except names the kept
account already has.
