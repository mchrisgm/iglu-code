# Iglu spec: sign-in and directory without Entra

## Summary

Status: version 1, approved on 24 December 2026. The build is tier P3 in [STATUS.md](../STATUS.md), which says what is done.

A firm must be able to run every part of Iglu that does not itself belong to Microsoft without an Entra tenant. Entra stays fully supported, and an installation that uses it today behaves exactly as before.

Three additions make this possible:

1. **OIDC sign-in.** Any standard identity provider can be the company sign-in and can carry admin rights.
2. **SCIM.** The same provider can push people, groups and leavers to Iglu.
3. **A second secrets store.** HashiCorp Vault or OpenBao can stand in for Azure Key Vault, which only accepts Entra credentials.

This document extends the original Iglu specification (`Iglu-build-prompt.md`) and continues its numbering at §34. The original stays in force except for the lines listed in §43.

### Today and after

| Job | Today | After |
| --- | --- | --- |
| Company sign-in | Microsoft only | Microsoft or one OIDC provider |
| Admin rights | Microsoft sessions and the emergency account | Sessions of the chosen company sign-in and the emergency account |
| Groups, department, manager | Read from Microsoft Graph | Graph, or SCIM, or claims in the OIDC token |
| Leavers | Check every 15 minutes | The same check, plus an immediate SCIM message |
| Finding a person to invite | Microsoft Graph | Graph or the SCIM directory |
| Secrets store | Azure Key Vault | Key Vault, HashiCorp Vault or OpenBao |
| Repositories | GitHub and Azure DevOps | Unchanged, but Azure DevOps still needs Entra |

### Three defaults

They were pointed out to the owner and approved with the specification.

| Point | Default | Why |
| --- | --- | --- |
| How many company sign-ins at once | One | Two sources of admin rights and leavers would make it unclear who still works at the firm |
| Is SCIM compulsory with OIDC | No, but recommended | OIDC alone still catches leavers within 15 minutes, and Iglu inside a private network may not be reachable by a cloud provider |
| Which providers are tested for real before release | authentik and OpenBao, both self-hosted | They run in the test pipeline without an account. Okta or another paid service needs a tenant from the owner |

## Which services can stand in for Entra

Okta, PingOne, JumpCloud, OneLogin and authentik each offer both OIDC sign-in and outbound SCIM. authentik is the one in this list that a firm can host inside its own network. Iglu codes against the standards, so no provider gets its own code path.

The table comes from the providers' documentation, read on 24 December 2026. None of them has been tried against Iglu.

| Service | OIDC sign-in | Sends SCIM | Limits to know | Fit |
| --- | --- | --- | --- | --- |
| Okta | Yes | [People and groups](https://developer.okta.com/docs/api/openapi/okta-scim/guides/scim-20/) | A groups claim that matches [more than 100 groups fails](https://developer.okta.com/docs/guides/customize-tokens-groups-claim/main/), so use SCIM for groups. SCIM into a private network needs [its provisioning agent](https://help.okta.com/en-us/content/topics/provisioning/opp/opp-architecture.htm) | Both |
| authentik | [Yes](https://docs.goauthentik.io/add-secure-apps/providers/oauth2/) | [People and groups](https://docs.goauthentik.io/add-secure-apps/providers/scim/), plus a full sync every hour | Department and manager need an extra mapping | Both, self-hosted |
| PingOne | [Yes, with refresh tokens](https://docs.pingidentity.com/pingone/applications/p1_edit_application_oidc.html) | [People and groups](https://docs.pingidentity.com/pingone/integrations/p1_create_scim_connection.html) | [Up to 1,000 groups per rule](https://docs.pingidentity.com/pingone/integrations/p1_provisioning_configuring_outbound_group_provisioning.html) recommended, internal groups only | Both |
| JumpCloud | [Yes](https://jumpcloud.com/support/sso-with-oidc) | [People and groups](https://jumpcloud.com/?p=76256) | Sends no `externalId`, so people are matched by user name (§36.3) | Both |
| OneLogin | [Yes, with a groups scope](https://developers.onelogin.com/openid-connect/scopes) | [People and groups](https://developers.onelogin.com/scim/create-app) | Its SCIM test app is a SAML app, so expect two apps in OneLogin, one for each job | Both |
| Auth0 | Yes | [People only](https://auth0.com/docs/customize/events/send-outbound-scim) | Groups must come from a claim | Partial |
| Keycloak | Yes | [No, it only receives SCIM](https://skycloak.io/blog/keycloak-26-8-scim-api-supported/) | Groups from a claim, leavers from the 15-minute check | OIDC only |
| Google Workspace | Yes | [Limited beta, SAML apps only](https://knowledge.workspace.google.com/admin/users/advanced/automated-user-provisioning-with-custom-scim-profiles) | Gives the sign-in time only through [a separate `claims` request](https://developers.google.com/identity/openid-connect/reference) | Later |

### The other jobs Entra does

| Job | Stand-in | Section |
| --- | --- | --- |
| Trust for admin rights | The chosen company sign-in | §35 |
| Access to the secrets store | HashiCorp Vault or OpenBao | §37 |
| Eligible roles with approval | Iglu already has its own | None needed |
| Code hosting sign-in | GitHub, linked on Profile | §38 |
| Personal tokens for Azure data | A service account per data source | §38 |

## 34. OIDC sign-in

Iglu gains one generic OpenID Connect provider next to Microsoft and GitHub, with the provider key `oidc`. It works with any provider that publishes a discovery document, and uses the `go-oidc` library that Iglu already has.

### 34.1 Sign-in

- **Discovery:** Iglu reads the endpoints and signing keys from `<issuer>/.well-known/openid-configuration`. The issuer must be https, and the `iss` value in every token must match it exactly.
- **Flow:** authorization code with PKCE (S256), `state` and `nonce`, and a client secret. The callback is `/auth/callback/oidc`.
- **Token checks:** signature, `iss`, `aud`, `exp` and `nonce`. Only asymmetric signature algorithms are accepted, never `none` or a shared-secret algorithm. An unknown key ID refreshes the keys once.
- **Subject:** the account is the pair of issuer and `sub`. Iglu never identifies a person by email or name.
- **Email:** used only when the provider sends `email_verified` as true.
- **Button:** "Sign in with" followed by the name an admin sets, for example "Sign in with Okta".
- **Errors:** the person sees which provider refused them and a reference number. Iglu logs known error codes only, never the provider's free text.

### 34.2 Claims

| Claim | Default | Use |
| --- | --- | --- |
| Login name | `preferred_username` | Shown in Iglu, used by the admin account rule and by invitations |
| Groups | `groups` | Group links and role assignments, when groups come from the token |
| Department, job title, cost centre | None | Usage reports, when SCIM is off |

- Each claim name is a setting, because providers name them differently.
- The login name must come from a field that people cannot edit themselves. The settings page says so next to the field, and the setup guide shows how to check it.
- Groups come from one source at a time: the token or SCIM. SCIM is recommended for firms with many groups.
- When the 15-minute check returns a token without a groups claim, the stored groups stay as they are. At a sign-in, a missing or empty claim means no groups.

### 34.3 The 15-minute check

- Iglu asks for a refresh token, adding the `offline_access` scope when the provider needs it, and uses it every 15 minutes as it does for Microsoft.
- `invalid_grant` suspends the person, and their next successful sign-in lifts it (original §4). A provider that is down never suspends anyone.
- A provider that gives no refresh token can be the company sign-in only while SCIM is on. Otherwise Iglu would not notice leavers.
- An expired refresh token looks the same as a leaver. The setup guides therefore ask for a token lifetime longer than a normal long absence, 90 days or more, and Test sign-in shows the lifetime when the provider states it.

### 34.4 Fresh sign-in for admin actions

- Iglu sends `prompt=login` and `max_age=0`, then reads `auth_time` from the new token. OpenID Connect [requires `auth_time` when `max_age` is sent](https://openid.net/specs/openid-connect-core-1_0.html).
- Without a recent `auth_time`, Iglu refuses the admin action and says why. There is no fallback to the time the token was issued.

### 34.5 Test sign-in

An admin tests the provider before anybody else can use it. The **Test sign-in** button runs a full sign-in and shows what the provider really sent:

- the subject, login name and verified email;
- whether a refresh token arrived and worked;
- whether a forced sign-in returned a new `auth_time`;
- the groups found, and whether the list looks cut short.

The OIDC button cannot be switched on in Admin until one test has passed with the current settings.

### 34.6 Changing the provider

Two providers can use the same `sub` for different people. Iglu therefore refuses a new issuer while OIDC accounts exist, unless an admin confirms that it is a different provider. Confirming disables the old OIDC accounts, and each person links or is invited again.

## 35. Company sign-in and admin rights

Exactly one provider is the **company sign-in**. It decides who works at the firm and whose sessions can carry admin rights. Today that is Microsoft by a fixed rule in the code; this section makes it a setting.

### 35.1 The setting

- `identity.company_provider` is `microsoft` (the default) or `oidc`. GitHub can never be the company sign-in.
- Everything Iglu now allows only for Microsoft follows this setting:

| Rule | Where it is in the original |
| --- | --- |
| Roles count only in these sessions | §4, §4.1 |
| Group owners can act as owners only in these sessions | §5.1 |
| The admin account rule reads this login name | §4.1 |
| The emergency admin list matches these accounts | §4 |
| Department, cost centre and manager come from here | §4, §14, §16 |
| Losing this account suspends the person | §4 |
| Sites open to the whole firm need this account | §24.3 |

- The emergency account (break-glass) keeps working with either choice, and `identity.login_providers` must always contain the company sign-in.

### 35.2 The other provider

- A firm can keep Microsoft next to an OIDC company sign-in. Microsoft then works exactly as GitHub does: losing it disables only that account, and a person whose only account is there can still sign in, without admin rights.
- `identity.link_only_providers` lists providers that people can link on Profile but that have no button on the sign-in page. This is how a firm on Okta still reaches Azure DevOps or Azure data. A link-only account does not count as a way in, so a person who has nothing else is suspended.

### 35.3 Groups and roles

- Role assignments get a new principal type, `oidc_group`, next to `user`, `iglu_group` and `entra_group`. Group links get the provider `oidc`.
- Groups that arrive by SCIM are chosen from a list and stored by their Iglu ID, so a rename at the provider changes nothing.
- Groups from a token claim are matched exactly, including upper and lower case, up to 256 characters. The assignment page warns that a deleted group name can be used again by someone else, and recommends SCIM or a claim that carries group IDs.
- `entra_group` assignments stay in the database when the company sign-in is OIDC, but do not count. The page marks them "Not in use".

### 35.4 Switching an existing installation

Switching moves the source of all admin rights, so it is a guarded change:

1. The admin links their own account at the new provider and passes **Test sign-in** with it.
2. Iglu shows a preview: which role assignments and group links stop counting, who loses admin rights, and who has no account at the new provider yet.
3. Iglu refuses the switch if fewer than `MIN_ADMINS` people would still hold the admin role.
4. The change goes through four-eyes approval (original §13.1) and needs a fresh sign-in.
5. When it takes effect, Iglu ends every admin session. Ordinary sessions continue until they expire.

People without an account at the new provider are not suspended at the switch. They keep signing in with Microsoft, without admin rights, until an admin takes Microsoft off the sign-in page. Iglu first lists the people who would lose their only way in and asks for confirmation.

The way back is a command on the host, `iglu-admin company-provider microsoft`. It works when nobody can sign in, alerts every admin and is audited, as the emergency account is.

### 35.5 A new installation without Entra

- `COMPANY_PROVIDER=oidc`, `LOGIN_PROVIDERS=oidc,github`, `OIDC_ISSUER` and `OIDC_CLIENT_ID` fill the settings at the first start, as other environment names do (original §5.7). The button is on from that start, because no admin exists yet who could test it.
- `IGLU_BOOTSTRAP_ADMIN_UPNS` accepts `oidc:<sub>` as well as Microsoft sign-in names. The first admin finds their `sub` on Profile after a first sign-in, or in the provider's own admin pages.
- `ROLE_MAP` accepts `role=oidc:<group>` as well as Entra group IDs.
- Iglu starts without any `ENTRA_*` value and shows no warning about it. The setup wizard does not finish until **Test sign-in** has passed and either the 15-minute check or SCIM works.

## 36. SCIM: people, groups and leavers

The identity provider pushes people and groups to Iglu over SCIM 2.0. Iglu only receives; it never writes to the provider. SCIM belongs to the OIDC provider, and Microsoft keeps using Graph. An admin can load the directory before the switch of §35.4, and until then it suspends nobody.

### 36.1 The endpoint

- The base address is `/scim/v2` on Iglu's main address. It follows [RFC 7643](https://www.rfc-editor.org/rfc/rfc7643) and [RFC 7644](https://www.rfc-editor.org/rfc/rfc7644).

| Resource | Methods |
| --- | --- |
| `/ServiceProviderConfig`, `/Schemas`, `/ResourceTypes` | GET |
| `/Users`, `/Groups` | GET with paging and `eq` filters, POST |
| `/Users/{id}`, `/Groups/{id}` | GET, PUT, PATCH, DELETE |

- Filters work on `userName`, `externalId`, `emails.value` and, for groups, `displayName`.
- Bulk, sorting, ETags and password changes are not supported, and `/ServiceProviderConfig` says so.
- Some providers send a [placeholder password with each new person](https://developer.okta.com/docs/api/openapi/okta-scim/guides/scim-20/). Iglu drops it without storing or logging it.
- A group inside a group is refused with status 400 and a clear message. The setup guides show how to send direct members only.

### 36.2 Tokens

- An admin creates a bearer token under Admin, Settings, Identity. Iglu shows it once and stores only a hash.
- Two tokens can be valid at the same time, so a firm can replace one without a gap.
- A token expires after 365 days unless the admin picks a shorter time, and admins get a notice 30 days before.
- A token can be limited to a list of network addresses. It opens `/scim/v2` and nothing else, and cookies are ignored there.

### 36.3 What a SCIM person is

A SCIM person is a directory record. They become an Iglu user at their first sign-in, as today.

- **Kept:** user name, external ID, display name, given and family name, work email, job title, user type, department, cost centre, manager and whether the person is active. Everything else is dropped.
- **Matching a record to a sign-in** uses one rule per installation, `identity.scim_match`:

| Value | Rule | Fits |
| --- | --- | --- |
| `external_id` (default) | SCIM `externalId` equals the OIDC `sub` | Okta, authentik |
| `user_name` | SCIM `userName` equals the login name claim | JumpCloud, which sends no `externalId`, and providers where the two IDs differ |

- The first match binds the record to that account for good. A later account with the same name does not inherit it.
- **Test sign-in** (§34.5) also shows whether the admin's own SCIM record was found, so a wrong rule is noticed before the switch.

### 36.4 Leavers

- `active: false` or DELETE suspends the person at once: sessions end, jobs stop, and igloos are saved and stopped (original §4). Nothing is deleted for `SUSPENDED_DELETE_DAYS`, so a mistake can be undone.
- Both signals must be good. Either SCIM or the 15-minute check can suspend a person, and one cannot undo the other. While SCIM reports a person as active, Iglu does not delete their igloos.
- `active: true` lifts only a suspension that SCIM caused. A suspension by an Iglu admin stays.
- More than `identity.scim_mass_alert` deactivations within 10 minutes (default 10) raises a critical alert. Iglu still carries them out.
- `MIN_ADMINS` does not block a leaver, just as it does not block the 15-minute check today. Iglu raises a critical alert when too few admins remain.

### 36.5 Groups

- SCIM groups appear in the pickers for group links and role assignments. A group does nothing until an admin uses it.
- SCIM never creates an Iglu group, a role or an assignment.
- A membership change takes effect at once in open sessions, with the same recalculation as a change made in Iglu.

### 36.6 Who may sign in, and invitations

- `identity.scim_required` (default off) lets only people with an active SCIM record sign in, whichever button they use. The emergency account is exempt. Iglu refuses to turn it on when the admin doing so has no record.
- Inviting a person by email (original §4.2) looks them up in the SCIM directory instead of Graph. Without SCIM, an email matches only when the token marks it as verified. Either way its domain must be in `identity.allowed_email_domains`.
- Download approval and access reviews use the SCIM manager where they use the Graph manager today.

### 36.7 When the provider cannot reach Iglu

SCIM travels from the provider to Iglu, and Iglu normally sits on a private network. A firm has three ways to connect them:

- host the provider on the same network, for example authentik;
- run the provider's own agent on the network, where it has one;
- publish `/scim/v2`, and only that path, through a reverse proxy that accepts only the provider's addresses.

Without SCIM, OIDC still works on its own. Leavers are caught within 15 minutes and groups come from the token. The manager is missing, so Iglu warns about download, data and review rules that name only the line manager.

### 36.8 Health

The Identity page shows the last SCIM request, the number of people and groups, and the last ten errors. Iglu warns admins when no request has arrived for `identity.scim_silent_hours` (default 72).

## 37. Secrets stores besides Azure Key Vault

Iglu can read secrets from HashiCorp Vault or OpenBao instead of Azure Key Vault. Key Vault [authenticates only through Entra](https://learn.microsoft.com/azure/key-vault/general/authentication), so a firm without a tenant needs another store. Secret values are still never kept in Iglu's own database.

- **One adapter for both products.** They share the key/value version 2 interface: [Vault](https://developer.hashicorp.com/vault/api-docs/secret/kv/kv-v2), [OpenBao](https://openbao.org/docs/secrets/kv/kv-v2/). Iglu only reads: one secret by name, from the field `value`.
- **Iglu's own identity.** Iglu signs in with [AppRole](https://openbao.org/docs/auth/approle/), a role ID and a secret ID, and renews its token before it expires. The setup guide gives a policy that allows reading one path prefix and nothing else.
- **One store at a time.** Setting both `AZURE_KEYVAULT_URL` and `IGLU_VAULT_ADDR` stops Iglu at start with a message that names both. `iglu-admin` uses the same store when it builds virtual machine templates.
- **Independent of sign-in.** A firm with an Azure tenant can keep Key Vault while its people sign in with OIDC.
- **Names stay the same.** The existing rule for secret names applies, so catalogue entries, data sources and registries need no change when a firm moves its secrets.
- **Failure:** a missing secret and a store that is down give two different messages, and only the action that needed the secret fails.

| Environment name | Meaning |
| --- | --- |
| `IGLU_VAULT_ADDR` | Address of the store, https only |
| `IGLU_VAULT_MOUNT` | Mount of the key/value engine, default `secret` |
| `IGLU_VAULT_PREFIX` | Path in front of every name, default `iglu/` |
| `IGLU_VAULT_ROLE_ID` | AppRole role ID |
| `IGLU_VAULT_SECRET_ID_FILE` | File that holds the AppRole secret ID |
| `IGLU_VAULT_CA_FILE` | The firm's own certificate authority, optional |
| `IGLU_VAULT_NAMESPACE` | Namespace, optional |

The screens say "secrets store" where they say "Key Vault" today.

## 38. Repositories and data without Entra

GitHub and service accounts cover everything here except Azure DevOps, which stays a Microsoft-only feature.

### 38.1 Repositories

- **GitHub** works as it does today. Each person links GitHub on Profile, whatever the company sign-in is.
- **Azure DevOps** needs a linked Microsoft account. Microsoft [advises Entra sign-in](https://learn.microsoft.com/en-us/azure/devops/integrate/get-started/authentication/authentication-guidance) for it and has announced the end of its older OAuth sign-in for 2026.
- When Microsoft is not configured, the Azure DevOps tab, its settings and its push app disappear for users. Admins see one line that says what is missing.

### 38.2 Data sources

The sign-in mode `entra_token` needs a linked Microsoft account. Every source type that offers it also offers a service account:

| Source | Without Entra | What changes |
| --- | --- | --- |
| SQL Server and Azure SQL | Service account, or the person's own user name and password | None with a personal account |
| Snowflake | Service account, or the person's own user name and password | None with a personal account |
| Databricks | Service account | The source sees one shared identity |
| Azure Blob and Data Lake | Service account (SAS token) | The source sees one shared identity |
| HTTP APIs | Service account, own user name and password, or anonymous | Depends on the mode chosen |

- With a shared identity, Iglu's own access log is the record of who read what, because the source cannot tell people apart.
- When Microsoft is not configured, `entra_token` is not offered for new sources. An existing source that uses it shows "Needs a Microsoft account" and cannot be attached.

### 38.3 Network defaults and health

- The fixed allowed hosts for Microsoft sign-in and Azure DevOps apply only when Microsoft is configured. The OIDC provider adds no host, because igloos never talk to it.
- `/readyz` checks the signing keys of the providers that are configured, and no others.
- Metrics gain the systems `oidc`, `scim` and `vault`.

## 39. Settings, data model, API and screens

Everything except secrets is a registry setting, editable in Admin and shown in the settings reference (original §5.7).

### 39.1 Settings

| Setting | Default | Filled at first start by |
| --- | --- | --- |
| `identity.company_provider` | `microsoft` | `COMPANY_PROVIDER` |
| `identity.login_providers` | `microsoft`, `github`; `oidc` becomes a valid value | `LOGIN_PROVIDERS` |
| `identity.link_only_providers` | empty |  |
| `identity.oidc_name` | "Company account" | `OIDC_NAME` |
| `identity.oidc_issuer` | empty | `OIDC_ISSUER` |
| `identity.oidc_client_id` | empty | `OIDC_CLIENT_ID` |
| `identity.oidc_scopes` | `openid profile email offline_access` |  |
| `identity.oidc_login_claim` | `preferred_username` |  |
| `identity.oidc_groups_source` | `claim`; or `scim`, `none` |  |
| `identity.oidc_groups_claim` | `groups` |  |
| `identity.oidc_department_claim`, `_job_title_claim`, `_cost_centre_claim` | empty |  |
| `identity.scim_enabled` | off |  |
| `identity.scim_match` | `external_id` |  |
| `identity.scim_required` | off |  |
| `identity.scim_mass_alert` | 10 |  |
| `identity.scim_silent_hours` | 72 |  |
| `identity.scim_deleted_record_days` | 30 |  |

The client secret is `IGLU_OIDC_CLIENT_SECRET` in the environment, next to the Microsoft and GitHub ones. The company provider, issuer, match rule and `scim_required` always need four-eyes approval.

### 39.2 Data model

Every migration is additive, and STATUS.md says which number is free.

| Table | Change |
| --- | --- |
| `identities` | Provider `oidc`; new column `issuer`, part of the unique key |
| `sessions`, `audit_events`, `external_groups`, `group_external_links` | Provider `oidc` |
| `role_assignments`, `pending_role_assignments` | Principal type `oidc_group` |
| `users` | New suspension reason `directory`, so that SCIM and the 15-minute check never undo each other |
| `scim_tokens` | New: hash, label, addresses, created, expires, last used |
| `scim_people` | New: the fields of §36.3 and the account it is bound to |
| `scim_groups`, `scim_group_members` | New |

SCIM memberships are written to `external_groups`, where Microsoft and GitHub groups already are. Group links, access reviews and configuration export then work without a second path.

### 39.3 API

- `/scim/v2/…` with a bearer token (§36.1).
- Admin calls to run a test sign-in, preview and change the company provider, create and revoke SCIM tokens, read SCIM health, and search directory people and groups.
- `GET /auth/providers` also returns the provider's display name and which providers are link-only.
- All routes are in `api/openapi.yaml`. SCIM calls are allowed by their token alone. Admin calls pass `authorize()` and need `settings.manage`; group pickers need `roles.assign` or `groups.manage`.

### 39.4 Screens

| Screen | Change |
| --- | --- |
| Sign-in | One button per provider in `login_providers`, the company sign-in first |
| Admin, Settings, Identity | Provider setup with **Test sign-in**, SCIM address, tokens and health, and the guarded switch of §35.4 |
| Setup wizard | The step "Confirm identity providers" offers Microsoft or OIDC |
| Profile | Accounts by provider name, the person's own subject ID, and link-only providers |
| Group links and role assignments | Directory groups with a search field |
| Everywhere | Text that says "Microsoft account" where it means the company sign-in uses the provider's name |

### 39.5 Configuration export

Bundles gain `oidc_group` and the provider `oidc`. Bundles made before this change import as they do now. Client secrets and SCIM tokens are never exported.

## 40. Security rules

These add to the checklist in the original §31, and all of it still applies.

**Always**

- Treat the SCIM token as an admin-class secret: whoever holds it can put a person into a group that carries a role.
- Write an audit event for every SCIM change, token change, provider change and test sign-in, with names and IDs but no secret.
- Compare issuers, subjects and group references exactly. Compare token hashes in constant time.
- Limit `/scim/v2` to 1 MB per request and its own request rate, and answer failed tokens with 401 and no detail.
- Fetch discovery documents, keys and tokens over https only, with a size limit, a time limit and no redirect to another host.
- Keep only the SCIM fields listed in §36.3, and delete a removed person's record after `identity.scim_deleted_record_days`. The privacy inventory (original §21.1) lists the new tables.
- Advise firms to assign only the people and groups that use Iglu at the provider.

**Ask first**

- A new Go library. The candidate for SCIM is [elimity-com/scim](https://pkg.go.dev/github.com/elimity-com/scim); a small handler of our own is the alternative. The build row for SCIM decides and records it.
- Any change to how roles are calculated beyond replacing the fixed Microsoft test.

**Never**

- Link accounts by email, name or login name on Iglu's own initiative.
- Let a GitHub session or a link-only account carry admin rights.
- Let SCIM create roles, assignments or Iglu groups.
- Suspend people because a provider or SCIM is silent.

## 41. Mock mode, tests and acceptance criteria

Every part runs in mock mode, and the sign-in, SCIM and secrets parts are also tested against real authentik and OpenBao servers.

### 41.1 Mock mode

- A mock OIDC provider with the same sign-in picker as the other two, and switches for "no refresh token", "no `auth_time`" and "too many groups".
- A mock directory that pushes SCIM changes: a joiner, a mover, a leaver and a renamed group.
- A second demo, `make demo-oidc`, that starts Iglu with no Microsoft values at all.

### 41.2 Tests against real servers

`make test-idp` starts authentik and OpenBao in containers, sets them up by script, and runs sign-in, the 15-minute check, a forced sign-in, SCIM people and groups, a leaver and a secret fetch. It runs every night and on pull requests that touch these packages, because it is slower than the main tests.

### 41.3 Acceptance criteria

| # | Criterion |
| --- | --- |
| 1 | With today's Microsoft settings, all existing tests pass, and only the screen texts named in §37 and §39.4 change |
| 2 | Iglu starts, and an admin can do every admin task, with no `ENTRA_*` or `AZURE_*` value set |
| 3 | A wrong `state`, `nonce`, issuer, audience or signature, or an HS256 or `none` token, is refused |
| 4 | A GitHub session and a link-only account never carry a role, in every query that checks it |
| 5 | An admin action without a recent `auth_time` is refused |
| 6 | `invalid_grant` suspends within 15 minutes; a provider outage of a day suspends nobody |
| 7 | SCIM `active: false` ends sessions and stops jobs within 10 seconds, and `active: true` does not lift a suspension by an admin |
| 8 | A SCIM group renamed at the provider keeps its role assignments; a new group with an old name gets none |
| 9 | A new person who reuses a leaver's user name does not get the leaver's account |
| 10 | The switch of §35.4 is refused when fewer than `MIN_ADMINS` admins would remain, and can be undone from the host |
| 11 | The SCIM requests in Okta's and JumpCloud's published examples get the documented answers |
| 12 | A secret is read from OpenBao, and two configured stores stop the start with a clear message |
| 13 | A person without Microsoft sees GitHub repositories, no broken Azure DevOps screen and no `entra_token` choice |
| 14 | Bundles exported before the change still import |

Criterion 11 stands in for Okta and JumpCloud until a real tenant is available. Until then, the documentation calls those two "built to their documentation, not tried".

## 42. Build order

The work is a new tier, P3, with seven rows. Each row is one branch and one pull request, and rows 1 to 3 must go in order.

| Row | What | Sections | Needs |
| --- | --- | --- | --- |
| 1 | Replace the fixed Microsoft test with the company sign-in, with no change in behaviour | §35.1 |  |
| 2 | OIDC sign-in, the 15-minute check, forced sign-in and Test sign-in | §34 | 1 |
| 3 | OIDC groups in links and roles, link-only providers, the guarded switch, a new installation | §35.2 to §35.5 | 2 |
| 4 | SCIM endpoint, tokens, people, groups and health | §36.1 to §36.3, §36.5, §36.8 | 3 |
| 5 | SCIM leavers, invitations, manager and `scim_required` | §36.4, §36.6 | 4 |
| 6 | HashiCorp Vault and OpenBao | §37 |  |
| 7 | Iglu with no Microsoft at all, setup guides per provider, `make test-idp`, tier close | §38, §41 | 5, 6 |

Row 1 is the riskiest. The test for a Microsoft account sits in 22 lines of 9 query files, in one database function and in the checks for group owners, firm-wide sites and the emergency list. It lands first and alone so that the existing tests can prove nothing moved.

A firm that only wants OIDC can use Iglu after row 3. Row 6 can be built at any time.

## 43. Changes to the original spec, and what is left out

Only the lines below change in the original. With Microsoft as the company sign-in, each keeps its present meaning.

| Original | Now reads |
| --- | --- |
| §4 "Two providers" | Three: Microsoft, OIDC and GitHub |
| §4, §4.1 admin permissions only in Microsoft sessions | Only in sessions of the company sign-in (§35) |
| §4 external groups and profile fields from Graph | From Graph, or from SCIM or the token (§34.2, §36) |
| §4 suspension when the Entra account is gone | When the company account is gone, by the 15-minute check or SCIM |
| §4.1 principal types | Adds `oidc_group` |
| §4.1 suspending an admin below MIN\_ADMINS is refused | Refused when a person does it in Iglu. A leaver reported by the provider is always suspended, with an alert |
| §4.2 lookup of an invited person in Graph | Or in the SCIM directory (§36.6) |
| §5.1 group links to an Entra group or GitHub team | Or to an OIDC or SCIM group |
| §5.7 values that stay in the environment | Adds the OIDC client secret and the `IGLU_VAULT_*` names |
| §7 fixed Microsoft hosts | Only when Microsoft is configured |
| §8.2 `entra_token` | Offered only when Microsoft is configured |
| §5.7, §8.2, §9, §10.1, §12.10, §13.4 Key Vault | The configured secrets store (§37) |
| §16.2 line manager from Graph | Or from SCIM |
| §19.1 Entra keys in `/readyz` | Keys of every configured provider |
| §24.3 firm-wide sites need an Entra member account | A company account; with OIDC also a verified email in `identity.allowed_email_domains` when that list is set |
| §30 mock sign-in for both providers | For all three, plus a mock directory |
| §32 setup guides | Adds one guide each for Okta, PingOne, JumpCloud, OneLogin, authentik and Keycloak, and one for Vault and OpenBao |

### Left out of this version

| Idea | Why it waits |
| --- | --- |
| Two OIDC providers at once | One source of admin rights keeps leavers and roles clear |
| Google Workspace | Its custom SCIM is a limited beta for SAML apps only |
| SAML or LDAP sign-in | Every provider listed here offers OIDC |
| Personal tokens for [Snowflake](https://docs.snowflake.com/en/user-guide/oauth-ext-overview) and [Databricks](https://docs.databricks.com/aws/en/dev-tools/auth/oauth-federation) from the new provider | Both products support it, but each needs its own setup. Service accounts cover the need first |
| GitLab or another code host | A separate extension; GitHub covers firms without Azure DevOps |
| SCIM from Entra | Graph already gives Iglu the same data |
| AWS and Google secrets stores | The adapter can be added later without changing anything else |
