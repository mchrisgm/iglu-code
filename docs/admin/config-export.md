# Configuration export

Everything an admin configures can leave Iglu as a **bundle**, a zip file you
can keep, compare or move to another Iglu (spec §13.4). Import arrives in a
later release.

## Export

`GET /api/admin/config/export` needs `config.export` for the whole
organisation (admins and auditors hold it). Choose what goes in:

| Parameter | Values |
|---|---|
| `settings` | Settings category ids, or `all`. Repeat it for several. |
| `kinds` | `policies` |
| `policy_versions` | `current` (default) or `all`, which adds every policy's history |
| `format` | `yaml` (default) or `json` |

For example `/api/admin/config/export?settings=all&kinds=policies`.

## What is in a bundle

```
manifest.yaml
manifest.sig
settings/01-general.yaml
settings/04-igloos-and-resources.yaml
policies/dev-standard.yaml
```

- One file per object, in folders by type. Objects refer to each other by
  **slug**: the name in lower case with words joined by dashes.
- Each settings file holds every setting of its category with the value in
  force, defaults included.
- `manifest.yaml` records the Iglu version, the bundle's schema version, when
  and by whom it was exported, the selection, counts per type and the SHA-256
  of every file.
- `manifest.sig` is the Ed25519 signature of `manifest.yaml`, made with Iglu's
  config-signing key. The manifest names the key, so anyone can check that the
  files are as Iglu wrote them.

## The signing key

Set **Configuration signing key** (`configio.signing_key_ref`) to the name of a
Key Vault secret holding a 32-byte Ed25519 seed in base64, for example one made
with `openssl rand -base64 32`. Give every environment that should trust the
others' bundles the same key. Left empty, Iglu makes its own key on the first
export and keeps it in its database, sealed with `IGLU_ENC_KEYS`.

Secrets are never exported. A sensitive value shows as `<redacted>`, to be
filled in when importing.

Every export is in the audit log as `config.export`, with the selection, the
counts and the bundle's SHA-256.
