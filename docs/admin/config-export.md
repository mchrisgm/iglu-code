# Configuration export

Everything an admin configures can leave Iglu as a **bundle**, a zip file you
can keep, compare or [import](#import) into another Iglu (spec §13.4).

## Export

`POST /api/admin/export` needs `config.export` (admins and auditors hold it
for the whole organisation). Its JSON body chooses what goes in:

| Field | Values |
|---|---|
| `settings` | Settings category ids, or `all` |
| `kinds` | `policies`, `groups`, `roles`, `role_assignments`, `egress_sets`, `package_registries`, `package_profiles`, `ca_bundles`, `secrets`, `data_sources`, `code_quality_profiles`, `naming_rules`, `branch_protection_profiles`, `repo_locations`, `repo_templates`, `ai_providers`, `templates`, `runtimes`, `access_reviews`, `pending_users`, `igloos`, `tutorials`, `projects`, `status_components`, `barriers`, `overrides`, `usage_rates`, `ticket_integrations`, `ticket_mappings` |
| `group_members` | `true` adds each group's members added by hand |
| `policy_versions` | `current` (default) or `all`, which adds every policy's history |
| `format` | `yaml` (default) or `json` |

For example `{"settings": ["all"], "kinds": ["policies"]}`. Every bundle made
is kept in `config_exports` (selection, scope, SHA-256, who) as well as in the
audit log.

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
- People are named by the sign-in name of their company account (with Microsoft, the UPN).
  Entra group IDs, GitHub teams and OpenID Connect groups are kept as they are, to be mapped when importing into another
  tenant.
- A settings file also holds the category's global ceilings (`ceilings`). An import
  sets them and removes the ones the file does not have; a bundle made before ceilings
  travelled has no `ceilings` and leaves them alone.
- Each settings file holds every setting of its category with the value in
  force, defaults included.
- A group file has its owners, parent groups, linked groups of the sign-in
  providers, attached policies and, when asked for, the members added by hand.
  Members who come through a link are never listed: the link brings them.
- Egress sets, package registries and profiles, CA bundles, code-quality
  profiles (with their `ruff.toml` and prettier config) and the secrets
  catalogue are named by their ids, which are already slugs. A registry and a
  catalogue secret carry the secret's name in the store, never its value.
- A data source (`data-sources/<slug>.yaml`) names its owners by UPN, its
  steward by group slug and its CA bundle by id, and carries its type's
  config and the names of its service account's secrets
  (`keyvault_secret_names`), never the secrets.
- A template file has the template's name, flavour and each version with its
  status and minimum role; never its disk, enrolment key or scans.
- An access review file is a campaign definition: scope, reviewers, cadence,
  dates and the rule for unanswered items. A recurring review exports its next
  run; finished one-off reviews are history and stay out.
- An invitation file (`pending-users/<email slug>.yaml`) is an open invitation:
  email, GitHub login, persona, welcome note, admin note, start and end, groups
  by slug and roles with their scope. Claimed, expired and revoked ones stay out.
  A group file carries its first-day settings under `onboarding`.
- A role file has its own permissions and the roles it inherits from. The
  role's assignments are in `role-assignments/<role>.yaml`, each to a person,
  an Iglu group, an Entra group or an OpenID Connect group, with its scope (groups by slug, or cost
  centres), expiry and whether it is eligible.
- `manifest.yaml` records the Iglu version, the bundle's schema version, when
  and by whom it was exported, the selection, counts per type and the SHA-256
  of every file.
- `manifest.sig` is the Ed25519 signature of `manifest.yaml`, made with Iglu's
  config-signing key. The manifest names the key, so anyone can check that the
  files are as Iglu wrote them.

## The signing key

Set **Configuration signing key** (`configio.signing_key_ref`) to the name of a
secret in the secrets store holding a 32-byte Ed25519 seed in base64, for example one made
with `openssl rand -base64 32`. Give every environment that should trust the
others' bundles the same key. Left empty, Iglu makes its own key on the first
export and keeps it in its database, sealed with `IGLU_ENC_KEYS`.

Secrets are never exported. A sensitive value shows as `<redacted>`, to be
filled in when importing.

Every export is in the audit log as `config.export`, with the selection, the
counts and the bundle's SHA-256.

## Export as YAML

Policy, group, role, egress set, data source, registry, registry profile and
CA bundle, naming rule, repository location, repository template, custom tutorial and
invitation pages, every settings category, each template on Admin → Templates and each
access review carry **Export as YAML** for people with `config.export`. It
downloads that one object's file, the same file a bundle would hold, unsigned.
A group also offers **Export with entitlements**, which adds what its members
get from it; a role also offers **Assignments as YAML**, everyone the role is
given to.

The address is `GET /api/admin/{type}/{slug}/export`, with `type` one of
`settings` (the slug is a category id), `policies`, `groups`, `roles`,
`role-assignments` (the role's slug), `egress-sets`, `data-sources`, `package-registries`,
`package-profiles`, `ca-bundles`, `code-quality-profiles`, `ai-providers`, `secrets-catalog`, `templates`,
`naming-rules`, `branch-protection-profiles`, `repo-locations`, `repo-templates`, `tutorials`, `pending-users`, `ticket-integrations`, `ticket-mappings` or
`access-reviews`. A tutorial's file names its pictures; the pictures travel in a bundle only. The slug is the one a bundle uses; the object's id works
too. Optional
`format=json`, `group_members=true`, `entitlements=true` and
`policy_versions=all`. Each download is in the audit log as
`config.export_object`.

## Scoped exports

Someone who holds `config.export` for only some groups or cost centres
exports only what sits inside them: the groups their scope covers, the role
assignments whose scope lies wholly inside theirs, access reviews and
invitations whose groups are all inside it (an invitation that gives roles
stays out), and the igloos of people inside it. The bundle's manifest says `scoped: true`.
An igloo is inside when its owner is. Settings, policies, roles and the
catalogues belong to the whole organisation, so asking for them is refused, and a group outside the scope
is not found.

## Custom tutorials

The `tutorials` object type exports every tutorial written in Iglu as
`tutorials/<id>.yaml`, in the built-in tutorial format with quiz answers, and
each picture they show as `tutorial-images/<sha256>.yaml` (type and base64
bytes). An import publishes tutorials through the tutorial routes, after the
prerequisites the bundle also holds, so four-eyes publishing and versions apply;
keep both publishes `<id>-imported`, and a copy's prerequisites follow the
copies. A picture whose bytes do not match its name stops the import. Mirror
mode deletes tutorials the bundle lacks, never pictures. Required training is
part of the policies (`learning.required_tutorials`) and travels with them.

## Igloo configurations

The `igloos` object type exports every igloo's configuration
(`igloos/<owner>/<name>.yaml`) and every new-igloo preset
(`presets/<owner>/<name>.yaml`). An igloo's file starts with the keys
`.iglu.yml` uses (`version`, `template`, `size`, `network`, `packages`,
`ai_providers`, `secrets`, `data`), so it works as a starting `.iglu.yml`; then come
its name, owner and every igloo setting. Disks, agents, addresses and tokens
are never exported.

Anyone can export their own: **Export settings** on an igloo's page
(`GET /api/igloos/{id}/export-settings`) gives that igloo's file, and
**Export my configuration** on Profile (`GET /api/me/export`) a signed bundle
of their igloos, their presets and the projects they own, its manifest naming
them as `owner`.

## Starter packs

With `repo_templates`, `starter_packs: true` adds the archive of each uploaded
starter, `repo-template-archives/<sha256>.yaml`, as base64. An import stores
each one, checked as an upload is, before the templates that name them.
Without the option a template travels without its archive, and the same
archive must be uploaded in the other Iglu first. The nightly backup does not
add starter packs.

## Usage rates and budgets

A group's file holds its monthly amount and alert percentages as `budget`; what is spent and its
top-ups stay out. The `usage_rates` object type exports the rates in force as
`usage-rates/in-force.yaml`, without a date, and rates still to come as
`usage-rates/<date and hour, UTC>.yaml`. Past rates stay out: they belong to this Iglu's own
hours. An import starts the rates in force at the next full hour. Rates that were to begin at a time now past are refused, so give them a new
date in the file. Mirror mode never removes rates or budgets. A bundle made before budgets
travelled leaves them as they are.

## Quotas, barriers and overrides

A group's file holds its pooled quotas as `quotas` (empty for none).
`barriers/<name>.yaml` is an information barrier, its sides by group slug and
its owner by UPN. `overrides/<upn>.yaml` is a user override in force. An
import writes each through its admin route, so barriers need
`barriers.manage` there as anywhere. Barriers have no delete, so
mirror mode leaves them; it does remove an override the bundle lacks. A
bundle made before quotas travelled leaves them as they are.

## Ticketing

`ticket-integrations/<id>.yaml` is a connection to ServiceNow or Jira, its
secrets by their names in the secrets store, and `ticket-mappings/<kind>.yaml` what one
kind of request becomes there. A kind nobody has mapped has no file. A bundle
whose connection is for another tool than Iglu's connection of the same id is
refused. Mirror mode deletes neither: turn a connection off instead.

## Status page

The `status_components` object type is one file per component set by hand,
`status-components/<component>.yaml`: state, message and end time. The
components themselves are fixed, and posted incidents and maintenance are
history, so neither is in a bundle. An import sets the override through the
status page's own route and skips one whose end has passed. Mirror mode clears
an override the bundle does not have.

## Projects

The `projects` object type is one file per open project,
`projects/<slug>.yaml`: name, description, owner and collaborators by UPN,
group by slug, and the linked repositories. Archived projects, a project's
igloos and its sites are not in it.

An import writes the project record, its collaborators and its repository
links exactly as the file says. It makes no repository at the provider and
gives nobody access there. The owner's project limit and naming rules are not
applied, so a restore brings back every project. An information barrier
between the owner and a collaborator stops the import. Mirror mode never
deletes a project. Each project written is audited as `project.import`.

## The admin page

Admin → Settings → **Configuration export & import** has both halves. Holders
of `config.export` pick "Everything", or settings categories and object types,
current or every policy version, a format,
and whether groups carry their hand-added members, then download the bundle.
Holders of `config.import` upload a bundle and see its signature, problems,
warnings and what it would create, update or delete (unchanged objects are
hidden unless asked for). They fill in each reference Iglu cannot find (or
leave it out), any redacted settings, the conflict strategy and mirror mode,
untick objects to leave out, and propose the import; the change request page
opens, as for any change needing a second admin. With a configuration repository
set, the page also shows its state and **Propose from git** (see
[Configuration as code](#configuration-as-code)).

## Import: the dry run

`POST /api/admin/import/validate` takes a bundle (a zip of at most 64 MB, sent
as `application/zip`) and changes no configuration. It needs `config.import`,
which only a global admin holds. It reports:

- **The signature.** `trusted` when one of this Iglu's own keys signed it, in
  use or retired; `foreign` when another key did; `unsigned` when there is no
  signature or it does not match the manifest. The last two come with a
  warning, and the import asks for an extra confirmation.
- **Problems**, which stop the import: a bundle that cannot be read or whose
  files do not match their checksums, a schema version this Iglu does not
  read, a file outside the known folders or with fields Iglu does not know, a
  file of a kind the manifest does not list, a file whose name is not the slug or
  id inside it, a setting or permission this Iglu
  does not have, or an object naming another (a policy, group, role, egress
  set, profile, CA bundle, secret or template) that is neither in the bundle
  nor here.
- **Mappings**: people (by sign-in name) and providers' groups this Iglu cannot
  find, with the files that name them. The import asks for a replacement for
  each. A provider's group counts as found once someone holding it
  has signed in, or a group already links it. Names in the secrets store (in the
  secrets catalogue, registries, data sources and settings) and Proxmox
  storage names that nothing here uses yet are listed too.
- **Objects**: each file against this Iglu's configuration now, as `create`,
  `update` or `unchanged`. A policy's version number and history do not count
  as a change. Objects here but not in the bundle are listed as `delete`;
  only mirror mode applies those, and never for settings, templates, igloo
  configurations, presets or projects, nor for a scoped or personal bundle, which holds
  only part of each kind.
- **Redacted**: sensitive settings the bundle could not carry, to fill in.

A bundle that can be read is kept in `config_imports` with these findings;
its `id` names it for the import. After 30 days it is deleted, unless it was
applied or waits for approval. An import that was rejected or withdrawn can be
proposed again until then. Each dry run is audited as `config.import_validate`.

## Import

`POST /api/admin/import` names the kept bundle and says:

- **Which objects** to apply (`objects`, by path without extension); left
  out, every object to create or update.
- **The conflict strategy** for objects Iglu has already: `skip` leaves them,
  `overwrite` replaces them (with their links, policies, members and role
  assignments), and `keep_both` imports the bundle's object beside Iglu's as
  "<name> (imported)", with the bundle's references to it following the copy.
- **Mirror mode** (`mirror`, off unless asked for) also deletes the objects
  the dry run listed as `delete`.
- **A replacement for every mapping**: a person who has signed in, by UPN; a
  group's id; or empty to leave the reference out. A group left with no
  owner is owned by the person importing.
- **A replacement for a secret's or storage name**, where this Iglu's store
  or cluster names it differently. These need no choice: a name with no
  replacement is kept as the bundle has it.
- **Values for redacted settings**; one left out keeps its value here.
- **`accept_untrusted`**, the extra confirmation a `foreign` or `unsigned`
  bundle needs.

The import is always one change request for a second person, even with
`REQUIRE_FOUR_EYES=false`; only bootstrap mode applies it at once. Proposing
tries it and undoes it, so a refusal comes back straight away and names the
file. The request shows its approver each object by name, every field it sets
with the value now and the new one, and the stand-ins you chose. A sensitive
setting shows only that it gets a new value, and a long value such as a picture
shows its beginning, size and SHA-256. On approval Iglu checks the bundle again
against its configuration as it is then. If the import would now do anything
else than the request shows, because an object changed or one more would be
deleted, nothing applies and the request goes stale: check the bundle again and
propose it once more. Otherwise it applies every object in one transaction, through the same
routes an admin uses, so each step is checked, audited and versioned as if
made by hand. Built-in policies and roles are passed over; a built-in group
only takes its policies. Each import is audited as `config.import`, with the
summary of what it did and the mapping choices.

Catalogue entries (egress sets, package registries and profiles, CA bundles,
code-quality profiles, the secrets catalogue and data sources) keep their ids or slugs; a copy kept beside Iglu's gets
`-imported` on its id and " (imported)" on its name, and a registry or
profile in the same bundle points at the copy. An egress set whose owner is
left out is owned by the person importing; so is a data source all of
whose owners are left out. Data sources come in after groups, so a steward
in the same bundle exists first, and every create or change goes through the
data source routes, with their checks (`data.allowed_cidrs` included).
Mirror mode never deletes a code-quality profile, because Iglu has no way to
delete one: policies may still name it.

Templates are built images, so an import only sets the status of each
version this Iglu has built; a version built only elsewhere is passed over,
and the dry run warns about it. An access review is a record once created:
an import creates the definitions Iglu lacks and passes over those it has.
It also passes over a review that removes unanswered access and would have
less than 7 days left to answer.
Invitations come back through the invitation routes, with every check, the
directory lookup and change approval; one already open for the email is
changed. Mirror mode never deletes settings, templates, runtimes, access
reviews, invitations, igloos, presets or projects.

The **runtime catalogue** is one file per language, `runtimes/<lang>.yaml`:
version, status, checksum, signature result, end-of-life date and notes,
never the artifacts. An import adds only the versions Iglu lacks,
unpublished and without their artifacts, so no igloo can get one until an
admin imports the artifact on **Admin → Runtimes** and publishes it. No
status is applied, and a version Iglu already has is left as it is.

An igloo configuration is never built by an import, and an igloo Iglu has
is never touched. Each one becomes a **saved definition** for its owner (one
whose owner the mapping left out is passed over); `keep_both` saves it as
"<name>-imported". Presets are saved for their owners, replacing one of the
same name (`keep_both`: "<name> (imported)"); an owner's limit of five still
holds.

## Saved definitions

An igloo's file also lists the sites it hosts: name, type, port or folder and
exposure. A site's managed process and named audience stay behind, so a site
shown to named people comes back `private`. Provisioning the definition hosts
each site through the ordinary route; one it refuses (for example a name
already taken) is reported on the Dashboard and not tried again.

It lists the igloo's jobs too, with their schedules, arguments and variables (which
are never secrets), but not their runs. Provisioning makes them again **switched
off**, so nothing an import brings runs by itself: the owner switches a schedule on
in the igloo's Jobs tab. A job the owner's policies refuse is reported the same way.

A saved definition is an igloo that has not been built. Its owner sees it
in `GET /api/me/igloo-definitions` and either provisions it
(`POST /api/me/igloo-definitions/{id}/provision`) or deletes it. Provisioning
sends it through the ordinary new-igloo route as its owner, so it is checked
against their entitlements, templates and limits at that moment, and
answered as that route answers; the definition goes once the igloo is
queued. The data sources it attaches (`data` in the file) are checked then,
as for any new igloo: one the owner may not attach answers 422
`data_not_allowed` and the definition stays. A definition named like one of the owner's igloos cannot be
provisioned until that igloo is renamed or deleted.

An admin can build one for them. With `igloos.control` for the person's part
of the organisation, **Admin → Users** shows **Saved igloos** beside someone
who has any; **Build** (`POST
/api/admin/users/{id}/igloo-definitions/{id}/provision`) does what their own
Provision would, by the person's entitlements and limits, never the admin's.
The igloo is theirs, a notice tells them, and the audit log names the admin
on `igloo_definition.provision` and `igloo.create`.

The Dashboard lists a person's saved definitions under its igloos, each with
**Provision** and **Delete**; Profile → Your configuration has **Import an
igloo file**.

Anyone can turn an exported igloo file into a saved definition of their own
with `POST /api/igloos/import-settings` (the YAML or JSON file as the body,
`Content-Type: application/yaml`), whoever the file names as owner.
Redacted values are left out, and a file with fields Iglu does not know is
refused.

## Configuration as code

Iglu can keep its configuration in a git repository, so that a team can read its history,
review a change in a pull request and still approve it in Iglu.

### Set it up

1. Make a **private** repository for it alone. It can be empty; if it is not, the branch must
   exist. The files name hosts, groups and people.
2. Make an access token that may read and write that repository's contents, and nothing else. On
   GitHub that is a fine-grained personal access token with **Contents: Read and write**, or on
   Azure DevOps a token with **Code: Read & write**. Use a service account rather than a person's:
   a person's token stops when they leave.
3. Put the token in the secrets store.
4. In Admin → Settings → Configuration export & import, set **Configuration repository** to the
   repository's https address, **Configuration branch**, and **Configuration repository token** to
   the secret's name.

If the branch is protected, let the token's account push past the rule that asks for a pull
request. Everyone else can keep that rule.

Iglu signs in to git as `x-access-token` with the token as the password, over https. It follows no
redirect, so give the repository's own address.

### What Iglu commits

Within a minute of a change being applied, Iglu commits the files that changed. The message names
the change request, or each of them when several applied in that time. A change that needed no
request, such as an upgrade of Iglu adding a setting, is picked up within ten minutes.

The files are those of a [bundle](#what-is-in-a-bundle), with its signed `manifest.yaml`: every
settings category and every kind of object except invitations, igloo configurations, presets and
projects. Groups come without the members added by hand, and starters without their archives. Those are
people's own work and details, and a git history keeps what it is given. Role assignments, owners
and overrides do name people by sign-in name. If someone must be erased from Iglu, their name
stays in the repository's history until you rewrite it.

Other files in the repository, such as a README or a pipeline, are left alone.

### Edits made in the repository

Iglu never writes over a file someone edited, added or removed there. The admin page lists those
files under **Edited in the repository**. While a file is listed, later changes to it in Iglu are
not committed.

- To take the edits, choose **Propose from git**. Iglu reads the branch as it is now and shows what
  importing it would change, as for an uploaded bundle. It counts as not signed, because anyone who
  may push there could have written it, so you confirm that you trust it. Then propose the import;
  a second admin approves it as usual.
- To drop them, revert them in the repository. Iglu then commits its own later changes.

Iglu looks at the repository after every applied change and every ten minutes. **Propose from git**
always looks first, so after merging a pull request you can use it at once.

### When it goes wrong

The page says what is wrong, for example a token that was refused, a branch that does not exist or
a rule that stops the push. Iglu tries again every ten minutes and after each change, and nothing
is lost meanwhile: the next commit carries everything that changed. The repository's newest commit
can hold up to 256 MB.

`GET /api/admin/config-git` (needs `config.export`) gives the same status, and
`POST /api/admin/config-git/propose` (needs `config.import`) the dry run. Commits are in the audit
log as `config.git_commit`, and edits as `config.git_drift`.

## Nightly backups

Set **Nightly backup folder** (`configio.backup_path`) to an absolute path on
encrypted storage, and Iglu writes a signed bundle of everything (all
settings, every object type, every policy version and hand-added group
members) there once a day, named `iglu-config-YYYYMMDD-HHMMSS.zip`. The
folder is made with mode 0700 and each file with 0600; a file is written
beside its final name and renamed, so a backup is never half written. Each
backup is recorded like an export, by "Iglu (nightly backup)", and audited as
`config.backup` with its hash.

After each backup Iglu deletes its own backups in the folder older than
**Keep nightly backups for** (`configio.backup_retention_days`, 90 days by
default). It only deletes regular files with that name pattern; anything else
in the folder is left alone. The server checks every 15 minutes and backs up
when the last backup is a day old, so a restart never skips or doubles a day,
and a change of folder applies without a restart.

`GET /api/admin/config-backups` (with `config.export`) answers with the
folder, the retention and the last backups, each saying whether its file is
still there; the configuration page shows the same under **Nightly backups**.
To restore, import a backup bundle as any other (see Import above). The
encryption of the storage is the deployment's: Iglu does not encrypt the file
beyond signing it.
