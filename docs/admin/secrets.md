# Secrets

Iglu hands secrets from the firm's secrets store to igloos as environment variables (spec
§12.10). The store is Azure Key Vault, HashiCorp Vault or OpenBao: see [The secrets
store](#the-secrets-store). Iglu reads it with its own identity; users never get access to
it, and Iglu never keeps, logs or returns a secret's value.

## The catalogue

The catalogue lists the secrets in the store that Iglu may hand out. Manage it in **Admin →
Secrets**, or with `/api/admin/secrets`, with `catalog.secrets.manage`; anyone with
`policies.read` can read it. Each change needs a recent sign-in and is audited as
`secret_catalog.create`, `.change` or `.delete`, with the names only.

| Field | What it is |
|---|---|
| `id` | 2 to 64 lower-case letters, digits and dashes, such as `market-data`, fixed once made. |
| `name` | 1 to 100 characters, unique whatever the case. Users see it in the new-igloo dialog. |
| `description` | Up to 2,000 characters. Users see it beside the name. |
| `keyvault_secret_name` | The secret's name in the secrets store, whichever it is: 1 to 127 letters, digits and dashes. |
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
versions, and roll back) and **Export as YAML**, which holds the name in the store and
never the value.

## The secrets store

Iglu reads one store, which its environment names. It only reads, and needs a restart when
the environment changes. With both `AZURE_KEYVAULT_URL` and `IGLU_VAULT_ADDR` set, Iglu
does not start. Which store it is does not depend on how people sign in: a firm with an
Azure tenant can keep Key Vault while its people sign in with OpenID Connect. `iglu-admin
template build` reads the Proxmox token's secret from the same store, so give it the same
environment.

A secret that is missing and a store that does not answer give different messages, in the
audit log and to the person. Only what needed the secret fails: an igloo still starts, without
the secrets Iglu could not read.

### Azure Key Vault

Set `AZURE_KEYVAULT_URL` to the vault's address. Iglu reads it with its own identity,
picked from the standard Azure variables (see the [README](../../README.md)): a
service principal's client secret or certificate, otherwise the machine's managed
identity. Developer sign-ins such as the Azure CLI are never used, so the server never
borrows a person's access. Give that identity the **Key Vault Secrets User** role on
the vault (or a `get` access policy for secrets): Iglu only reads.

### HashiCorp Vault or OpenBao

Both have the same interface, and Iglu treats them alike. It reads the key/value engine,
version 2, and signs in with [AppRole](https://openbao.org/docs/auth/approle/). Each
secret is one entry below a path of Iglu's own, and Iglu takes its field `value`:

| In Iglu | In the store |
|---|---|
| `market-data-api-key` | `secret/iglu/market-data-api-key`, field `value` |

The commands below are OpenBao's; with HashiCorp Vault write `vault` for `bao`.

1. Let Iglu read that path and nothing else. The policy names `secret/data/`, because
   version 2 of the engine keeps the values there:

   ```sh
   bao policy write iglu - <<'POLICY'
   path "secret/data/iglu/*" {
     capabilities = ["read"]
   }
   POLICY
   ```

2. Make the AppRole. Replace the range by the addresses of the Iglu servers:

   ```sh
   bao auth enable approle   # unless it is on already
   bao write auth/approle/role/iglu token_policies=iglu \
     token_ttl=1h token_max_ttl=24h \
     secret_id_bound_cidrs=10.0.10.0/28 token_bound_cidrs=10.0.10.0/28
   bao read -field=role_id auth/approle/role/iglu/role-id
   ```

   Leave the AppRole at its usual path, `auth/approle`, and set no limit on how often a
   secret ID or a token may be used (`secret_id_num_uses`, `token_num_uses`).

3. On each Iglu server, put a secret ID in a file only Iglu can read:

   ```sh
   umask 077
   bao write -f -field=secret_id auth/approle/role/iglu/secret-id > /etc/iglu/vault-secret-id
   chown iglu: /etc/iglu/vault-secret-id
   ```

4. Give Iglu the address, the role ID and the file, and restart it:

   ```sh
   IGLU_VAULT_ADDR=https://vault.firm.example:8200
   IGLU_VAULT_ROLE_ID=d577d350-5754-2b7d-8b61-a0e17c77c5b6
   IGLU_VAULT_SECRET_ID_FILE=/etc/iglu/vault-secret-id
   # Only when they differ from these, or are needed:
   IGLU_VAULT_MOUNT=secret                # where the key/value engine is mounted
   IGLU_VAULT_PREFIX=iglu/                # the path in front of every name
   IGLU_VAULT_CA_FILE=/etc/iglu/firm-ca.pem   # the authority that signed the store's certificate
   IGLU_VAULT_NAMESPACE=admin/iglu        # for a store with namespaces
   ```

5. Keep the secrets there. A value with several parts, such as a data source's user name and
   password, is one JSON text:

   ```sh
   bao kv put -mount=secret iglu/market-data-api-key value=-        # asks on standard input
   bao kv put -mount=secret iglu/trades-reader value=@trades.json   # {"username": "…", "password": "…"}
   ```

Iglu renews its token before it expires, and signs in again near the end of
`token_max_ttl`, or when the store took the token back. It reads the file at every sign-in,
so a new secret ID works at once and needs no restart. To change it, make a second one, put it
in the file, and then destroy the first with
`bao write auth/approle/role/iglu/secret-id/destroy secret_id=…`.

| What the log or the message says | What to do |
|---|---|
| `invalid role or secret ID` | Check `IGLU_VAULT_ROLE_ID` and the file. Iglu tries a refused secret ID again only after 5 minutes, or when the file changes, as the store locks the role for 15 minutes after 5 refusals. |
| `answered 403: … permission denied` | The policy leaves the path out, or `IGLU_VAULT_MOUNT` or `IGLU_VAULT_PREFIX` is wrong. The message names the path Iglu read. |
| The secret is missing, though it is there | Check the prefix, that the engine is version 2, and that the entry has a field `value` with text in it. |
| `answered 307` | The address leads to a server that sends Iglu elsewhere. Iglu does not follow, as its token would go along. Give the address of the active server or the load balancer. |

### Moving to another store

Nothing in the catalogue, the data sources, the registries or the settings changes, because the names
stay the same. Copy each secret to the new store under its name, change the environment and restart
Iglu. Then use **Refresh secrets** on one igloo and look for `secret.fetch` in the audit log.

### Mock mode

In mock mode a fake store holds the seed catalogue's values (`market-data`,
`market-news` and `trades-uat`).

## How secrets reach igloos

When an igloo is first configured and every time it starts, Iglu reads the catalogue
entries that both the igloo's `secrets.secret_names` and its owner's entitlement
match, fetches each one's current value from the store, and sends them to the igloo's
agent (`POST /apply-secrets`). So a secret rotated in the store reaches igloos at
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
in the store; it is audited as `igloo.refresh_secrets` plus one `secret.fetch` per
secret.

The reconcile loop keeps the delivered set in line. When a policy or catalogue
change means a running igloo should hold different secrets (an entitlement taken
away, an entry deleted), the next pass sends the new set, which removes what is no
longer allowed, and records a `secrets` fix with the ids before and after. It
compares ids, not values, so a rotation still waits for a start or a refresh.

Each fetch is audited as `secret.fetch` against the igloo, with the catalogue id, the
name in the store and the variable, never the value. A secret the store does not have is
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
  team template. In a [Windows igloo](windows-igloos.md) the variable belongs to the
  desktop's session, and the file is `C:\ProgramData\Iglu\run\personal\<name>`. Windows
  has no folder in memory, so the file is on the disk, encrypted by Windows' own Encrypting
  File System. Its key is locked with the desktop's password, which Iglu changes at each
  start, so a copy of the disk does not give it away.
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
