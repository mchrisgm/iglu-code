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
| `kinds` | `policies`, `groups`, `roles`, `role_assignments`, `egress_sets`, `package_registries`, `package_profiles`, `ca_bundles`, `secrets`, `templates`, `access_reviews`. Repeat it for several. |
| `group_members` | `true` adds each group's members added by hand |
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
groups/quant-research.yaml
roles/desk-lead.yaml
role-assignments/desk-lead.yaml
```

- One file per object, in folders by type. Objects refer to each other by
  **slug**: the name in lower case with words joined by dashes.
- People are named by their Microsoft sign-in name (UPN). Entra group IDs and
  GitHub teams are kept as they are, to be mapped when importing into another
  tenant.
- Each settings file holds every setting of its category with the value in
  force, defaults included.
- A group file has its owners, parent groups, linked Entra groups and GitHub
  teams, attached policies and, when asked for, the members added by hand.
  Members who come through a link are never listed: the link brings them.
- Egress sets, package registries and profiles, CA bundles and the secrets
  catalogue are named by their ids, which are already slugs. A registry and a
  catalogue secret carry the Key Vault secret's name, never its value.
- A template file has the template's name, flavour and each version with its
  status and minimum role; never its disk, enrolment key or scans.
- An access review file is a campaign definition: scope, reviewers, cadence,
  dates and the rule for unanswered items. A recurring review exports its next
  run; finished one-off reviews are history and stay out.
- A role file has its own permissions and the roles it inherits from. The
  role's assignments are in `role-assignments/<role>.yaml`, each to a person,
  an Iglu group or an Entra group, with its scope (groups by slug, or cost
  centres), expiry and whether it is eligible.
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
