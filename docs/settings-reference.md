# Settings reference

<!-- Generated from internal/registry by `make generate`. Do not edit. -->

Every setting in Iglu's registry, by category in the order of Admin → Settings.
Values set in the environment before Iglu can read its database (bootstrap values)
are listed in the README instead.

Some settings name an environment variable under "First-start value from". It
sets the value only when nothing is stored yet; after that the stored value wins.

## General

### `onboarding.welcome_message`

Welcome message. What new people read first on the welcome screen, up to 1,000 characters. Plain text; a blank line starts a new paragraph. Empty shows Iglu's own welcome.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Onboarding |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `onboarding.tour_mandatory`

Tour required for new people. Whether new people must take the welcome tour before they can skip it. They can still pause it.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Onboarding |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `onboarding.support_url`

Firm support. Where the help panel sends people for the firm's own support, such as the service desk portal. Empty hides the link.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Onboarding |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `onboarding.help_links`

Extra help links. More links the help panel shows, such as the firm's data handling policy, each with its label.

| | |
|---|---|
| Type | list of object: label (string); url (string) |
| Default | `[]` |
| Subcategory | Onboarding |
| Scopes | global |
| Policy merge | rules |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `learning.video_hosts`

Video hosts for tutorials. The firm's own hosts a tutorial step may play a video from, such as video.firm.example. Empty means no videos.

| | |
|---|---|
| Type | list of domain |
| Default | `[]` |
| Subcategory | Learning |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `learning.practice_template`

Practice igloo template. The template practice igloos are made from, by template ID. Keep it small: practice igloos are for tutorials.

| | |
|---|---|
| Type | string |
| Default | `"base"` |
| Subcategory | Learning |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `learning.practice_cores`

Practice pool cores. How many CPU cores all running practice igloos may use together. Each practice igloo has 1 core; 0 turns practice igloos off.

| | |
|---|---|
| Type | int, min 0, max 1024, in cores |
| Default | `8` |
| Subcategory | Learning |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `learning.publish_needs_approval`

Tutorials need a second approver. Whether publishing a custom tutorial waits for a second approver. Recommended when a tutorial gates data access.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Learning |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `learning.practice_before_start`

Practice before access starts. Whether people invited with a later start date may use practice igloos for tutorials before their access starts.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Learning |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `learning.practice_memory_gb`

Practice pool memory. How much memory all running practice igloos may use together. Each practice igloo has 2 GB.

| | |
|---|---|
| Type | int, min 0, max 4096, in GB |
| Default | `16` |
| Subcategory | Learning |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `learning.required_tutorials`

Required tutorials. Tutorials a person must finish, each due a number of days after their first sign-in. Every group's list adds up; for a tutorial named twice, the earliest due date applies.

| | |
|---|---|
| Type | list of object: id (string, required, merge union); due_days (int, min 0, in days, merge min) |
| Default | `[]` |
| Subcategory | Learning |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `learning.recert_days`

Retake tutorials every. How often required tutorials must be taken again. 0 means never; otherwise the shortest period applies.

| | |
|---|---|
| Type | int, min 0, in days, 0 means no limit |
| Default | `0` |
| Subcategory | Learning |
| Scopes | global, policy, user_override |
| Policy merge | min |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `learning.practice_igloos`

Practice igloos. Whether tutorials may start a short-lived practice igloo that does not count against the person's quota.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Learning |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `learning.nudges`

Learning nudges. Whether Iglu suggests a short tutorial when a person first meets a feature.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Learning |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `learning.samples`

Guided samples. Whether the guided analyst and developer samples are offered as repository templates and on the getting-started checklist.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Learning |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Identity & sessions

### `identity.company_provider`

Company sign-in. The one provider that says who works at the firm. Admin roles and group ownership count only in its sessions, and losing the account there suspends the person. GitHub cannot be the company sign-in. The value home, for one person on a home server, is set by the first start only.

| | |
|---|---|
| Type | enum (microsoft, oidc, home) |
| Default | `"microsoft"` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `COMPANY_PROVIDER` environment variable |

### `identity.login_providers`

Sign-in providers. Which providers people may sign in with. A provider is offered only if it is listed here and has been configured. OpenID Connect (oidc) can be added once Test sign-in has passed with its settings below. In home mode the one value is home, the owner's passcode.

| | |
|---|---|
| Type | list of enum (microsoft, github, oidc, home) |
| Default | `["microsoft","github"]` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `LOGIN_PROVIDERS` environment variable |

### `identity.link_only_providers`

Providers to link only. Providers with no button on the sign-in page, whose accounts people can still link on their Profile. A firm that signs in with OpenID Connect lists microsoft here to keep Azure DevOps and Azure data. An account there is no way in: someone who has nothing else is suspended.

| | |
|---|---|
| Type | list of enum (microsoft, github, oidc) |
| Default | `[]` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.entra_tenant_id`

Microsoft tenant ID. The directory (tenant) ID of the firm's Microsoft Entra tenant. Only accounts from this tenant can sign in with Microsoft. Leave empty to keep Microsoft sign-in off.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `ENTRA_TENANT_ID` environment variable |

### `identity.entra_client_id`

Microsoft application (client) ID. The application (client) ID of Iglu's app registration in Microsoft Entra. Its client secret is set in the environment as IGLU_ENTRA_CLIENT_SECRET. After a change everyone who uses Microsoft signs in again, and who has not done so within a day is suspended until they do.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `ENTRA_CLIENT_ID` environment variable |

### `identity.entra_push_client_id`

Azure DevOps push app (client) ID. A second Microsoft Entra app registration, used only to push to Azure DevOps from igloos. It asks for vso.code_write, or vso.code_manage from people who may also create Azure DevOps repositories, and only those people link it, so everyone else's Azure DevOps tokens stay read-only. Its redirect URI is <IGLU_BASE_URL>/auth/ado-push/callback and its client secret is set in the environment as IGLU_ENTRA_PUSH_CLIENT_SECRET. Leave empty and igloos cannot push to Azure DevOps.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.github_client_id`

GitHub App client ID. The client ID of the firm's GitHub App (not its app ID). Its client secret is set in the environment as IGLU_GITHUB_CLIENT_SECRET. After a change everyone who uses GitHub signs in with it again within a day, or loses it until they do. Leave empty to keep GitHub sign-in off.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `GITHUB_CLIENT_ID` environment variable |

### `identity.github_orgs`

GitHub organisations. The firm's GitHub organisations. Only an active member of at least one of them can sign in with GitHub, checked at every sign-in. With none listed, GitHub sign-in is off.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `GITHUB_ORGS` environment variable |

### `identity.oidc_name`

OpenID Connect name. What people call the firm's own sign-in, such as Okta. The sign-in page then says Sign in with Okta.

| | |
|---|---|
| Type | string |
| Default | `"Company account"` |
| Subcategory | OpenID Connect |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `OIDC_NAME` environment variable |

### `identity.oidc_issuer`

OpenID Connect issuer. The issuer address of the firm's OpenID Connect provider, exactly as its discovery document writes it, such as https://firm.okta.com. Two providers can use the same ID for different people, so while people have accounts at one issuer, changing it to another needs a confirmation and disables those accounts. Leave empty to keep it off.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | OpenID Connect |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `OIDC_ISSUER` environment variable |

### `identity.oidc_client_id`

OpenID Connect client ID. The client ID of Iglu's application at that provider. Its client secret is set in the environment as IGLU_OIDC_CLIENT_SECRET.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | OpenID Connect |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `OIDC_CLIENT_ID` environment variable |

### `identity.oidc_scopes`

OpenID Connect scopes. What Iglu asks the provider for. openid is always asked for. offline_access brings the refresh token with which Iglu checks every 15 minutes that the account still exists; some providers give one without it and refuse the name. Add a scope such as groups if the provider sends its groups only then.

| | |
|---|---|
| Type | list of string |
| Default | `["openid","profile","email","offline_access"]` |
| Subcategory | OpenID Connect |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.oidc_login_claim`

Sign-in name claim. The claim with the person's sign-in name. It must come from a field that people cannot edit themselves: the admin account rule and invitations go by it.

| | |
|---|---|
| Type | string |
| Default | `"preferred_username"` |
| Subcategory | OpenID Connect |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.oidc_groups_source`

Groups come from. claim takes people's groups from the token at every sign-in and check. scim takes them from the directory that the provider pushes to Iglu, where a group keeps its roles and links when it is renamed. none takes no groups from this provider.

| | |
|---|---|
| Type | enum (none, claim, scim) |
| Default | `"claim"` |
| Subcategory | OpenID Connect |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.oidc_groups_claim`

Groups claim. The claim with the groups, as a list of names or IDs. Iglu compares them exactly, so a group renamed at the provider is a new group.

| | |
|---|---|
| Type | string |
| Default | `"groups"` |
| Subcategory | OpenID Connect |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.oidc_department_claim`

Department claim. The claim with the person's department, for usage reports. Empty takes none.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | OpenID Connect |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.oidc_job_title_claim`

Job title claim. The claim with the person's job title. Empty takes none.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | OpenID Connect |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.oidc_cost_centre_claim`

Cost centre claim. The claim with the person's cost centre, which usage is charged to. Empty takes none.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | OpenID Connect |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.scim_enabled`

Take people and groups by SCIM. Opens /scim/v2, where the firm's identity provider pushes the people and groups that use Iglu, with a token made below. Off, the address answers nothing, and Iglu uses nothing of what it was sent before.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | SCIM directory |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.scim_match`

Match people by. How Iglu knows whose account a SCIM record is. external_id: the record's externalId is the sub of the OpenID Connect sign-in, as Okta and authentik send it. user_name: the record's userName is the sign-in name, for providers that send no such ID. People must not be able to edit that name themselves, or they could take somebody else's groups. The person is then matched when they next sign in. The first match holds for good.

| | |
|---|---|
| Type | enum (external_id, user_name) |
| Default | `"external_id"` |
| Subcategory | SCIM directory |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.scim_required`

Let in only people of the SCIM directory. Only people whom the identity provider has sent by SCIM, and has as active, can sign in, whichever button they use. Everybody else is signed out within a minute, on their computers too. The break-glass account still gets in. You can turn it on once the directory has you.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | SCIM directory |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.scim_mass_alert`

Warn when more people leave than. When SCIM suspends more people than this within 10 minutes, the people who manage Iglu's settings get a critical notice. The people are suspended all the same. If it was a mistake, make them active again at the provider, and Iglu lets them back in.

| | |
|---|---|
| Type | int, min 1, max 10000, in people |
| Default | `10` |
| Subcategory | SCIM directory |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.scim_silent_hours`

Warn when SCIM is silent for. Hours without a request from the provider after which Iglu warns the people who manage its settings. Nobody is suspended for silence.

| | |
|---|---|
| Type | int, min 1, max 8760, in hours |
| Default | `72` |
| Subcategory | SCIM directory |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.scim_deleted_record_days`

Keep deleted SCIM records for. Days that Iglu keeps the record of a person whom the provider deleted, so that a mistake can be undone. While Iglu still has the suspended person, it keeps their record too, or signing in again would undo the suspension.

| | |
|---|---|
| Type | int, min 1, max 365, in days |
| Default | `30` |
| Subcategory | SCIM directory |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.allowed_email_domains`

Firm email domains. The firm's verified email domains, such as firm.example. A person set up by email before their first sign-in is matched to an account of the company sign-in by its email only in these domains. With none listed, only a match in Entra counts.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Pre-provisioning |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.match_github_by_email`

Match GitHub accounts by email. When on, a person set up before their first sign-in can also be matched to a GitHub account by one of its verified emails in the firm's domains. Off by default: GitHub emails are weaker proof than a directory account or an entered login.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Pre-provisioning |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.pending_expiry_days`

Invitations expire after. Days after which a person set up in advance who never signed in is expired. They are flagged after 60 days.

| | |
|---|---|
| Type | int, min 1, max 3650, in days |
| Default | `90` |
| Subcategory | Pre-provisioning |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.directory_app_lookup`

Look people up as Iglu. When on, Iglu looks invited people up in the directory with its own application permission (User.Read.All, granted by a tenant admin) instead of the inviting admin's sign-in. Turn on once the permission is granted.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Pre-provisioning |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.session_lifetime`

Session lifetime. How long after signing in a session ends, however active it is. The person then signs in again. A lower value also shortens sessions that already exist.

| | |
|---|---|
| Type | duration, min 300, max 604800 |
| Default | `"8h"` |
| Subcategory | Sessions |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.suspended_delete_days`

Delete a suspended person's igloos after. How many days after a person is suspended their igloos are deleted. Igloos on legal hold are kept. Reinstating the person before then keeps them.

| | |
|---|---|
| Type | int, min 1, max 3650, in days |
| Default | `14` |
| Subcategory | Suspension |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `SUSPENDED_DELETE_DAYS` environment variable |

### `identity.session_idle_timeout`

Session idle timeout. How long a session may go unused before it ends. Applies to sessions that already exist as soon as it is changed.

| | |
|---|---|
| Type | duration, min 60, max 86400 |
| Default | `"30m"` |
| Subcategory | Sessions |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.step_up_window`

Step-up window. How long after signing in an admin can change things. After that, Iglu asks them to sign in again before the change goes through. Reading is not affected.

| | |
|---|---|
| Type | duration, min 60, max 3600 |
| Default | `"10m"` |
| Subcategory | Sessions |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

## Admins & roles

### `admins.admin_upn_pattern`

Admin account rule. A regular expression, such as ^adm-.*@firm\.com$. When set, roles count only for a company account whose sign-in name (the UPN at Microsoft) matches it, whatever its letter case, so admins use a separate privileged account for administration. Roles assigned to other accounts stay in place but are inactive. Leave empty to let roles count for every account.

| | |
|---|---|
| Type | regex |
| Default | `""` |
| Subcategory | Admin accounts |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `ADMIN_UPN_PATTERN` environment variable |

### `admins.admin_session_hours`

Admin session length. How many hours after signing in a session that holds a role ends, however active it is. Such a session also ends after 15 minutes without use. The general session lifetime and idle timeout still apply where they are shorter. A change applies to sessions that already exist.

| | |
|---|---|
| Type | int, min 1, max 24 |
| Default | `4` |
| Subcategory | Admin sessions |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `ADMIN_SESSION_HOURS` environment variable |

### `admins.min_admins`

Minimum number of admins. How many people must hold the admin role at all times. Iglu refuses to take the role away from someone when fewer would be left. People who cannot use the role do not count: suspended people, accounts outside the admin account rule, and roles that are scoped, expired or eligible (switched on only for a few hours at a time).

| | |
|---|---|
| Type | int, min 1, max 20 |
| Default | `2` |
| Subcategory | Admin accounts |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `MIN_ADMINS` environment variable |

### `admins.require_four_eyes`

Changes need a second approver. When on, a change to policies, roles, settings marked for it and the catalogues waits as a change request until someone else with the approver role approves it. Turn it off only in a small deployment that cannot spare a second person: every change then applies at once, and the admin pages say so. Until two people can approve, Iglu is in bootstrap mode and changes apply at once whatever this says.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Change approval |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `REQUIRE_FOUR_EYES` environment variable |

### `admins.change_request_expiry_days`

Days until a change request expires. How long a change request waits for approval. After that it expires without being applied, and its author is told. Changing this affects requests made from then on.

| | |
|---|---|
| Type | int, min 1, max 90 |
| Default | `7` |
| Subcategory | Change approval |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `admins.membership_changes_need_approval`

Group membership changes need a second approver. When on, adding people to a group and removing them waits for a second approver, like a policy change. It is off by default because group owners manage their members and access reviews check them.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Change approval |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `change_requests.require_ticket_ref`

Emergency changes need a ServiceNow change number. When on, an emergency change applies only with the number of an open change in ServiceNow, which Iglu looks up there. It needs a ServiceNow connection under Integrations. While ServiceNow cannot be asked, a change waits for a second approver instead. Changes to the ticketing connections themselves need no number.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Change approval |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `admins.review_remove_immediately`

Access review removals take effect at once. When on, an access a reviewer removes is taken away as soon as they decide. When off, removals wait until the review closes on its due date, so a reviewer can still change their mind.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Access reviews |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `admins.activation_max_hours`

Longest activation of an eligible role. How many hours an eligible role can stay switched on after its holder activates it. An admin who gives an eligible role can choose fewer hours for it, never more. Lowering this also shortens what existing eligible roles allow; an activation that is already running keeps its end time.

| | |
|---|---|
| Type | int, min 1, max 24 |
| Default | `4` |
| Subcategory | Eligible roles |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `access_requests.max_days`

Longest temporary grant. How many days a person can ask for when they request access to a locked feature. An approved request gives them the feature for that long, then it ends by itself. Lowering this does not shorten grants already given.

| | |
|---|---|
| Type | int, min 1, max 365 |
| Default | `30` |
| Subcategory | Access requests |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

## Igloos & resources

### `quotas.group_owner_can_stop_idle`

Group owners may stop idle team igloos. Lets a group's owners save and stop the team's running igloos that have been idle longer than the time below, from the group's page. Owners can always ask a person to finish.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Team quotas |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `quotas.group_owner_stop_after_minutes`

Idle time before group owners may stop an igloo. How long a team igloo must go unused before its group's owners may save and stop it.

| | |
|---|---|
| Type | int, min 15, max 1440, in minutes |
| Default | `120` |
| Subcategory | Team quotas |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.blocked_template_grace_days`

Grace period for blocked templates. How many days igloos built from a blocked template version may keep running. Their owners are warned when the version is blocked; at the end the igloos are saved and stopped, and cannot start until they move to a newer version.

| | |
|---|---|
| Type | int, min 0, max 365, in days |
| Default | `14` |
| Subcategory | Templates |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.migrate_max_gb`

Largest work folder a move carries. "Move to new template" copies the igloo's work folder to the new igloo. A folder larger than this is refused before anything is made; its owner can make it smaller first.

| | |
|---|---|
| Type | int, min 1, max 1000, in GB |
| Default | `20` |
| Subcategory | Templates |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `MIGRATE_MAX_GB` environment variable |

### `templates.vuln_block_severity`

Severity that deprecates a template version. When a vulnerability scan finds something of this severity or worse that has a fix available, the template version is marked deprecated and admins are told. People can still make igloos from a deprecated version; blocking it stays an admin's decision. Choose none to switch this off.

| | |
|---|---|
| Type | enum (none, low, medium, high, critical) |
| Default | `"critical"` |
| Subcategory | Templates |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `VULN_BLOCK_SEVERITY` environment variable |

### `templates.build_node`

Node that builds templates. The Proxmox node on which iglu-admin template build makes the virtual machine a template comes from. Leave empty to name it each time with --node.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Templates |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `templates.build_bridge`

Bridge for template builds. The Proxmox bridge the build's virtual machine is attached to. It needs DHCP and the internet, and the machine that runs iglu-admin must reach it, and be reached from it. Never use the igloos' bridge, which has no way out.

| | |
|---|---|
| Type | string |
| Default | `"vmbr0"` |
| Subcategory | Templates |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `templates.iso_storage`

Storage for installer images. The Proxmox storage that template builds put operating system installers on. It must hold ISO images.

| | |
|---|---|
| Type | string |
| Default | `"local"` |
| Subcategory | Templates |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `templates.iso_mirror`

Debian installer mirror. Where template builds download Debian's installer from: the folder that holds one folder for each release. A mirror inside the firm works as well, because every build checks the image against a SHA-256 kept with Iglu's code.

| | |
|---|---|
| Type | string |
| Default | `"https://cdimage.debian.org/cdimage/archive"` |
| Subcategory | Templates |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `gpu.shared_per_card`

Igloos per shared GPU. How many running igloos may share one GPU. Each may use this share of the card's memory; one that uses more for 10 minutes is saved and stopped. A lower number leaves igloos that already run alone.

| | |
|---|---|
| Type | int, min 1, max 16 |
| Default | `4` |
| Subcategory | GPUs |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `templates.build_token_id`

API token for template builds. The Proxmox API token template builds sign in with, written user@realm!token-name. It may do more than Iglu's own token, so keep the two apart; scripts/create-proxmox-role.sh makes it when TEMPLATE_BUILDER=1 is set.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Templates |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `templates.build_token_ref`

Secret of the template build token. The name of the secret in the secrets store holding the secret of the API token above. Leave empty to give it to iglu-admin in the environment as IGLU_PVE_BUILD_TOKEN_SECRET.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Templates |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `windows.licensing_model`

Windows licensing. How the firm licenses the Windows igloos, for its own records: per person with a Windows subscription that includes virtual desktop access, per device with virtual desktop access, or Windows Server with Remote Desktop Services access licences. Iglu does not check a licence with Microsoft. The README's Licensing decisions for IT explains the choice.

| | |
|---|---|
| Type | enum (not_recorded, subscription_per_person, vda_per_device, server_rds, other) |
| Default | `"not_recorded"` |
| Subcategory | Windows licences |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `windows.licences`

Windows licences. How many Windows igloos the firm's licences cover. The admin area warns when there are more. 0 means no number was entered; it then warns as soon as there is one Windows igloo.

| | |
|---|---|
| Type | int, min 0, max 1e+06, in igloos |
| Default | `0` |
| Subcategory | Windows licences |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `windows.activation_server`

Windows activation server. The IPv4 address of the firm's Key Management Service (KMS), where Windows igloos activate Windows. They may then reach TCP port 1688 there, past the egress proxy, and nothing else on it. Igloos that exist use a new address when they next start. Empty leaves Windows as its template has it.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Windows licences |
| Scopes | global |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `sharing.share_starts_igloo`

Opening a share starts the igloo. Whether opening someone's shared files starts their saved igloo. The start counts against the owner's limits. When off, the viewer is told that the owner must start it.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Sharing |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `SHARE_STARTS_IGLOO` environment variable |

### `igloos.max_igloos`

Igloos per person. How many igloos a person may have, running and saved together.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Counts |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.max_running_igloos`

Running igloos per person. How many of a person's igloos may run at the same time.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Counts |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.max_pr_igloos`

Pull request igloos per person. How many igloos a person may have for reviewing pull requests, on top of their other igloos.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Counts |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.cores`

Cores per igloo. The most CPU cores one igloo may have.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Size |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.memory_mb`

Memory per igloo. The most memory one igloo may have.

| | |
|---|---|
| Type | int, min 0, in MB |
| Default | `0` |
| Subcategory | Size |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.disk_gb`

Disk per igloo. The largest disk one igloo may have.

| | |
|---|---|
| Type | int, min 0, in GB |
| Default | `0` |
| Subcategory | Size |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.max_lifetime_days`

Igloo lifetime. How long an igloo may run after it is made. A day before the end its owner is warned; at the end Iglu saves it and stops it, and it cannot start again. 0 means no limit.

| | |
|---|---|
| Type | int, min 0, in days, 0 means no limit |
| Default | `30` |
| Subcategory | Lifetime |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.idle_stop_minutes`

Stop when idle after. How long an igloo may sit unused before Iglu stops it. 0 means it is never stopped for being idle.

| | |
|---|---|
| Type | int, min 0, in minutes, 0 means no limit |
| Default | `60` |
| Subcategory | Lifetime |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.naming_rule`

Igloo naming rules. The naming rules new igloo names follow, by rule ID. A name must follow one of them; the first names new igloos. None means any valid name.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Templates |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.allowed_templates`

Templates. The templates igloos may be made from, by template ID.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Templates |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.terminal`

Terminal. Whether the terminal is shown in the editor.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | advisory |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.extensions`

Editor extensions. Which editor extensions may be installed: none, those on the allowlist, or any from the marketplace.

| | |
|---|---|
| Type | enum (none, allowlist, marketplace) |
| Default | `"none"` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | advisory |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.extension_allowlist`

Extension allowlist. The extensions that may be installed in allowlist mode, by extension ID such as ms-python.python.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | advisory |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.sudo`

Administrator rights in the igloo. Whether the person may run commands as root (sudo) inside their igloo. In a Windows igloo it rules out data sources that sign in with a shared account, for good.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.docker`

Docker. Whether containers may run inside the igloo (nesting on the hypervisor).

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.snapshots`

Save points. Whether the person may take save points of their igloo and go back to them. How many they may keep is a setting of its own.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.reset`

Reset. Whether the person may reset their igloo to its template.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sharing.share_view`

Share files read only. Whether a person may let others see the files in their igloo's work folder, without changing or downloading them.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Sharing |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sharing.share_scope`

Share with. Who an igloo's files may be shared with: people in a group the person is in (Everyone does not count), or anyone who uses Iglu.

| | |
|---|---|
| Type | enum (same_group, any_user) |
| Default | `"same_group"` |
| Subcategory | Sharing |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sharing.share_max_days`

Longest share. The most days a share of an igloo's files may last. 0 leaves it at the usual 7 days.

| | |
|---|---|
| Type | int, min 0, in days |
| Default | `0` |
| Subcategory | Sharing |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sync.settings_sync`

Settings sync. Whether editor settings follow the person from igloo to igloo.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Sync and local IDE |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sync.dotfiles`

Dotfiles. Whether the person's dotfiles repository is applied to new igloos.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Sync and local IDE |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sync.local_ide`

Local editor. Whether a desktop editor may connect to the igloo through Iglu's SSH gateway. It needs file upload and download on, since it would bypass them.

| | |
|---|---|
| Type | enum (off, ssh_gateway) |
| Default | `"off"` |
| Subcategory | Sync and local IDE |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `workspace.apps`

Workspace apps. The apps an igloo may run.

| | |
|---|---|
| Type | list of enum (vscode, jupyterlab, rstudio, terminal, desktop) |
| Default | `[]` |
| Subcategory | Workspace apps |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `workspace.kinds`

Igloo kinds. What an igloo may be: a Linux container, a Linux virtual machine or a Windows virtual machine.

| | |
|---|---|
| Type | list of enum (lxc, vm_linux, vm_windows) |
| Default | `["lxc"]` |
| Subcategory | Workspace apps |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `workspace.windows_templates`

Windows templates. The Windows templates igloos may be made from, by template ID.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Workspace apps |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `gpu.mode`

GPU. How an igloo may use a GPU: not at all, a shared GPU, a MIG slice of one, or a whole GPU.

| | |
|---|---|
| Type | enum (none, shared, mig, dedicated) |
| Default | `"none"` |
| Subcategory | GPUs |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `gpu.models`

GPU models. The GPU models an igloo may have, as Admin → Cluster names them; * stands for any text. A slice has its card's name and its size, such as A100-PCIE-40GB 3g.20gb, so A100* allows both.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | GPUs |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `gpu.max_per_igloo`

GPUs per igloo. How many GPUs, or slices of one, an igloo may have.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | GPUs |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `gpu.max_running_hours`

GPU hours per run. How long an igloo with a GPU may run before Iglu saves and stops it, so GPUs are not held idle.

| | |
|---|---|
| Type | int, min 0, in hours |
| Default | `0` |
| Subcategory | GPUs |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `collab.collaboration`

Live collaboration. Whether others may join an igloo live: not at all, to watch, or to edit alongside the owner.

| | |
|---|---|
| Type | enum (off, watch, pair) |
| Default | `"off"` |
| Subcategory | Collaboration |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `collab.audience`

Collaborate with. Who may be invited: people in a group the owner is in, or anyone who uses Iglu.

| | |
|---|---|
| Type | enum (same_group, any_user) |
| Default | `"same_group"` |
| Subcategory | Collaboration |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `collab.pair_terminal`

Guest terminals. Whether people pairing in an igloo may open terminals there. Their commands are recorded under their own names.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Collaboration |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `collab.max_minutes`

Longest session. How long one collaboration session may last.

| | |
|---|---|
| Type | int, min 0, in minutes |
| Default | `240` |
| Subcategory | Collaboration |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `collab.require_tutorials`

Tutorials before collaborating. Tutorial IDs a person must have passed before they may invite others into an igloo. Every group's list adds up.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Collaboration |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `workspace.default_app`

Default app. The app an igloo opens first, when it is one of the allowed apps. A suggestion: the person's own choice wins.

| | |
|---|---|
| Type | enum (vscode, jupyterlab, rstudio, terminal, desktop) |
| Default | `"vscode"` |
| Subcategory | Workspace apps |
| Scopes | global, policy, user_override, igloo |
| Policy merge | preference |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `workspace.vm_sizes`

Virtual machine sizes. The largest virtual machine an igloo may be, apart from the container limits, since virtual machines need more memory. A part left out keeps the container's limit.

| | |
|---|---|
| Type | object: cores (int, min 0, merge max); memory_mb (int, min 0, in MB, merge max); disk_gb (int, min 0, in GB, merge max) |
| Default | `{}` |
| Subcategory | Size |
| Scopes | global, policy, user_override, igloo |
| Policy merge | fieldwise |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `defaults.dialog`

Pre-selected dialog values. Values the new-igloo dialog starts with, such as the size or the apps. A suggestion: the person can change them, and a value beyond what they are allowed is not offered.

| | |
|---|---|
| Type | object: igloos.cores (int, min 0, merge preference); igloos.memory_mb (int, min 0, in MB, merge preference); igloos.disk_gb (int, min 0, in GB, merge preference); igloos.max_lifetime_days (int, min 0, in days, 0 means no limit, merge preference); igloos.idle_stop_minutes (int, min 0, in minutes, 0 means no limit, merge preference); igloos.allowed_templates (list of string, merge preference); network.network_mode (enum (none, allowlist, open), merge preference); network.egress_sets (list of string, merge preference); network.extra_domains (list of domain, merge preference); features.terminal (bool, merge preference); features.extensions (enum (none, allowlist, marketplace), merge preference); features.extension_allowlist (list of string, merge preference); features.sudo (bool, merge preference); features.docker (bool, merge preference); features.snapshots (bool, merge preference); features.reset (bool, merge preference); features.file_upload (enum (off, on), merge preference); features.file_download (enum (off, approval, on), merge preference); audit.command_audit (enum (off, commands), merge preference); audit.session_recording (enum (off, on), merge preference); hygiene.secret_scanning (enum (off, warn, block), merge preference); sync.local_ide (enum (off, ssh_gateway), merge preference); packages.package_profiles (list of string, merge preference); workspace.apps (list of enum (vscode, jupyterlab, rstudio, terminal, desktop), merge preference); workspace.kinds (list of enum (lxc, vm_linux, vm_windows), merge preference); workspace.windows_templates (list of string, merge preference); gpu.mode (enum (none, shared, mig, dedicated), merge preference); gpu.models (list of string, merge preference); gpu.max_per_igloo (int, min 0, merge preference); collab.collaboration (enum (off, watch, pair), merge preference); saving.autosave_interval_hours (int, min 0, in hours, merge preference); saving.vm_ram_snapshots (bool, merge preference); jobs.jobs (enum (off, run_now, scheduled), merge preference); hosting.max_exposure (enum (private, iglu_users, firm), merge preference); hosting.audience (enum (same_group, groups, any_user), merge preference); hosting.keep_awake (enum (off, while_shared, always_on), merge preference); hosting.wake_on_request (bool, merge preference); ai.ai_providers (list of string, merge preference); secrets.secret_names (list of string, merge preference); workspace.default_app (enum (vscode, jupyterlab, rstudio, terminal, desktop), merge preference); workspace.vm_sizes (object: cores (int, min 0, merge max); memory_mb (int, min 0, in MB, merge max); disk_gb (int, min 0, in GB, merge max), merge preference); runtimes.allowed (object of language name → list of string (merge union), merge preference) |
| Default | `{}` |
| Subcategory | Dialog defaults |
| Scopes | global, policy, user_override |
| Policy merge | fieldwise |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `defaults.pr_size`

Size of pull request igloos. The size the dialog starts with for an igloo that reviews a pull request, where it is smaller than the person's usual size. A part left out is as usual. A suggestion: the person can change it within what they are allowed.

| | |
|---|---|
| Type | object: igloos.cores (int, min 0, merge preference); igloos.memory_mb (int, min 0, in MB, merge preference); igloos.disk_gb (int, min 0, in GB, merge preference) |
| Default | `{"igloos.cores":2,"igloos.memory_mb":4096}` |
| Subcategory | Dialog defaults |
| Scopes | global, policy, user_override |
| Policy merge | fieldwise |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Templates

### `templates.publish_team`

Publish team templates. Whether a person may publish an igloo as a template for their team: never, with an owner's approval, or straight away.

| | |
|---|---|
| Type | enum (off, owner_approval, auto) |
| Default | `"off"` |
| Subcategory | Team templates |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `templates.max_team_templates`

Team templates. How many team templates a person may publish.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Team templates |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `templates.naming_rule`

Team template naming rules. The naming rules team template names follow, by rule ID. A name must follow one of them. None means any valid name.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Team templates |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `templates.require_tutorials`

Tutorials before publishing. Tutorial IDs a person must have passed before they may publish a team template. Every group's list adds up.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Team templates |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Capacity & queue

### `capacity.queue_timeout_minutes`

Queue timeout. How long a create, start or resume may wait for capacity, including a team's pooled quota, before it fails with a message to its owner.

| | |
|---|---|
| Type | int, min 1, max 1440, in minutes |
| Default | `30` |
| Subcategory | Queue |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `capacity.cpu_overcommit`

CPU overcommit. How many igloo cores Iglu admits for each physical core on the cluster. Above this, a create, start or resume waits for capacity.

| | |
|---|---|
| Type | number, min 1, max 20 |
| Default | `3` |
| Subcategory | Limits |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `CPU_OVERCOMMIT` environment variable |

### `capacity.mem_overcommit`

Memory overcommit. How much igloo memory Iglu admits for each byte of memory on the cluster. 1 admits no more than the cluster has.

| | |
|---|---|
| Type | number, min 0.5, max 4 |
| Default | `1` |
| Subcategory | Limits |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `MEM_OVERCOMMIT` environment variable |

### `capacity.disk_ceiling_pct`

Disk ceiling. The share of the igloo storage that igloos' disks may take up. A new igloo that would go past it waits for capacity.

| | |
|---|---|
| Type | int, min 10, max 100, in % |
| Default | `85` |
| Subcategory | Limits |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `DISK_CEILING_PCT` environment variable |

### `capacity.n_plus_one`

Keep room for a node failure. Admission keeps uncommitted the cores and memory that the busiest node's running igloos have, so they could restart on the other nodes if it failed (N+1).

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Limits |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `capacity.max_running_igloos_global`

Most running igloos. How many igloos may run at once across the whole cluster. 0 sets no cap beyond CPU, memory and disk.

| | |
|---|---|
| Type | int, min 0, max 100000, in igloos |
| Default | `0` |
| Subcategory | Limits |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `MAX_RUNNING_IGLOOS_GLOBAL` environment variable |

### `capacity.priority_groups`

Priority groups. Groups, by name, whose members' requests go to the front of the capacity queue, for example production support. Members of groups below them count too.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Queue |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Saving & archive

### `igloos.transfer_requires_repo_access`

Transfer needs repository access. Whether an igloo can only be transferred to someone who can use all the repositories Iglu cloned into it, checked with their own GitHub or Azure DevOps account. When off, they get the files either way and are told what they can't fetch or push.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Duplicate, transfer and export |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `TRANSFER_REQUIRES_REPO_ACCESS` environment variable |

### `saving.archive_storage`

Archive storage. The Proxmox storage saved igloos are moved to after a policy's Archive after. Use a Proxmox Backup Server storage with client-side encryption, for archives only, that every node can reach: on a single node's storage an igloo can resume on that node alone. Leave empty to archive nothing. Archives made before a change stay where they are.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Autosave and archive |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `PVE_ARCHIVE_STORAGE` environment variable |

### `saving.legal_hold_groups`

Groups on legal hold. Groups, by name, whose members' new igloos start on legal hold, so they, their save points and their archives are kept until an admin removes the hold. Members of groups below them count too. Igloos they already have do not change. Only admins see the badge, but a member who tries to delete such an igloo is told why they can't.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Legal hold |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.duplicate`

Duplicate igloos. Whether an igloo may be copied: never, by admins only, or by its owner after approval.

| | |
|---|---|
| Type | enum (off, admin_only, approval) |
| Default | `"off"` |
| Subcategory | Duplicate, transfer and export |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.transfer`

Transfer igloos. Whether an igloo's owner may hand it to another person: never, by asking an admin, or by themselves. The other person always has to accept, and admins can always transfer.

| | |
|---|---|
| Type | enum (off, admin_only, approval) |
| Default | `"off"` |
| Subcategory | Duplicate, transfer and export |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.export`

Export igloos. Whether an igloo may be exported as an archive: never, by admins only, or by its owner after approval.

| | |
|---|---|
| Type | enum (off, admin_only, approval) |
| Default | `"off"` |
| Subcategory | Duplicate, transfer and export |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `saving.autosave_interval_hours`

Autosave every. How often a running igloo is saved automatically. 0 turns it off.

| | |
|---|---|
| Type | int, min 0, in hours |
| Default | `0` |
| Subcategory | Autosave and archive |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `saving.save_points_max`

Named save points. How many named save points an igloo may keep, besides the rolling autosaves.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Autosave and archive |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `saving.archive_after_days`

Archive after. How long a saved igloo waits before it is moved to cold storage. 0 means it never is.

| | |
|---|---|
| Type | int, min 0, in days, 0 means no limit |
| Default | `14` |
| Subcategory | Autosave and archive |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `saving.archive_retention_days`

Keep archives for. How long an archived igloo is kept before it is deleted. 0 means it is kept for ever.

| | |
|---|---|
| Type | int, min 0, in days, 0 means no limit |
| Default | `90` |
| Subcategory | Autosave and archive |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `saving.vm_ram_snapshots`

Save running programs. Whether saving a virtual machine igloo keeps its memory, so programs are still running when it resumes.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Autosave and archive |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Network & egress

### `network.igloo_subnet`

Igloo subnet. The IPv4 network igloos get their fixed addresses from, such as 10.77.0.0/22. The gateway, Iglu's internal address and the resolver are never given to an igloo. Changing it does not move igloos that already have an address.

| | |
|---|---|
| Type | string |
| Default | `"10.77.0.0/22"` |
| Subcategory | Igloo network |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `IGLU_SUBNET` environment variable |

### `network.igloo_bridge`

Igloo bridge. The Proxmox bridge (or SDN VNet) igloos are attached to. It must carry only igloo traffic.

| | |
|---|---|
| Type | string |
| Default | `"vmbr1"` |
| Subcategory | Igloo network |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `PVE_BRIDGE` environment variable |

### `network.igloo_gateway`

Igloo gateway. The igloo gateway's address on the igloo subnet: the only route out, which forwards only to Iglu's services.

| | |
|---|---|
| Type | string |
| Default | `"10.77.0.1"` |
| Subcategory | Igloo network |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `IGLU_GATEWAY_IP` environment variable |

### `network.snat_per_igloo`

Gateway gives igloos one address. On, the igloo gateway translates all igloos to one address towards your services. Off, you route the igloo subnet in your network and services see each igloo's address. Apply it with iglu-admin gateway-config.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Igloo network |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `SNAT_PER_IGLOO` environment variable |

### `network.egress_snat_ip`

Gateway's address towards your services. The one address the gateway gives igloo traffic when it translates, for service owners to allowlist. Apply it with iglu-admin gateway-config.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Igloo network |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `IGLU_EGRESS_SNAT_IP` environment variable |

### `network.iglu_internal_ip`

Iglu address for igloos. The address on the igloo subnet where Iglu's internal listener and egress proxy answer igloos. Igloos may reach only this address, the resolver and their attached data sources; only this address may reach an igloo's agent and apps.

| | |
|---|---|
| Type | string |
| Default | `"10.77.0.2"` |
| Subcategory | Igloo network |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `INTERNAL_LISTENER_IP` environment variable |

### `network.iglu_server_ips`

Addresses of the Iglu servers. With two or more Iglu servers, each server's own address on the igloo subnet. The address for igloos is then the one they share through keepalived. Igloos accept connections from every address in this list. Leave empty with one server.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Igloo network |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `network.igloo_dns`

Igloo resolver. The DNS resolver igloos use. It should answer public names and only the internal names in the data source catalogue.

| | |
|---|---|
| Type | string |
| Default | `"10.77.0.1"` |
| Subcategory | Igloo network |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `IGLU_DNS` environment variable |

### `network.egress_blocklist`

Egress blocklist. Domains no igloo may reach through the egress proxy, in any network mode and on any port. It wins over every allow.

| | |
|---|---|
| Type | list of domain |
| Default | `[]` |
| Subcategory | Egress |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `network.egress_mbps_per_igloo`

Egress bandwidth per igloo. The bandwidth each igloo gets through the egress proxy, shared by all its connections in both directions.

| | |
|---|---|
| Type | int, min 1, max 100000, in Mbit/s |
| Default | `50` |
| Subcategory | Egress |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `EGRESS_MBPS_PER_IGLOO` environment variable |

### `network.egress_max_connections_per_igloo`

Egress connections per igloo. How many connections an igloo may hold open through the egress proxy. More are refused as too_many_connections.

| | |
|---|---|
| Type | int, min 1, max 100000, in connections |
| Default | `200` |
| Subcategory | Egress |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `EGRESS_MAX_CONNECTIONS_PER_IGLOO` environment variable |

### `network.public_registry_domains`

Public registry domains. The public package registries. While a person's policies do not allow public registries, igloos cannot reach these, even with open internet, and use the firm's registry profiles instead.

| | |
|---|---|
| Type | list of domain |
| Default | `["pypi.org","files.pythonhosted.org","registry.npmjs.org","registry.yarnpkg.com","repo.anaconda.com","conda.anaconda.org","repo1.maven.org","repo.maven.apache.org","plugins.gradle.org","api.nuget.org","www.nuget.org","proxy.golang.org","sum.golang.org","crates.io","static.crates.io","index.crates.io","cloud.r-project.org","cran.r-project.org","rubygems.org","open-vsx.org","marketplace.visualstudio.com","*.vsassets.io"]` |
| Subcategory | Egress |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `network.internal_service_cidrs`

Internal registry and AI gateway networks. The internal networks package registries and AI gateways may be in. An igloo reaches an internal address through the egress proxy only when the name is a registry of its own package profiles or a domain of an AI provider it chose (a wildcard domain never does), and the address is in one of these. Empty allows none.

| | |
|---|---|
| Type | list of cidr |
| Default | `[]` |
| Subcategory | Egress |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `network.network_mode`

Network access. What an igloo may reach outside Iglu: nothing, only the allowed egress sets and domains, or the open internet.

| | |
|---|---|
| Type | enum (none, allowlist, open) |
| Default | `"none"` |
| Subcategory | Egress |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `network.egress_sets`

Egress sets. The named sets of destinations an igloo may reach in allowlist mode, by egress set ID.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Egress |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `network.extra_domains`

Extra domains. Further domains an igloo may reach in allowlist mode.

| | |
|---|---|
| Type | list of domain |
| Default | `[]` |
| Subcategory | Egress |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

## Data access

### `data.allowed_cidrs`

Networks data sources may be in. Every data source's servers must lie inside these networks, so nobody can grant a whole private range. Sources reached over HTTPS through the egress proxy are checked by host name instead. Empty allows none.

| | |
|---|---|
| Type | list of cidr |
| Default | `[]` |
| Subcategory | Guardrails |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `DATA_ALLOWED_CIDRS` environment variable |

### `data.prod_requires_approval`

Production data needs approval. Every rule for a production source needs at least the owner's approval, whatever the policy says.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Guardrails |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `DATA_PROD_REQUIRES_APPROVAL` environment variable |

### `data.prod_deny_open_network`

No production data with open internet. Igloos with open internet cannot attach production sources.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Guardrails |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `DATA_PROD_DENY_OPEN_NETWORK` environment variable |

### `data.rw_on_prod_allowed`

Read-write on production. Whether any rule may give read-write access to a production source. Off caps every production rule at read.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Guardrails |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `DATA_RW_ON_PROD_ALLOWED` environment variable |

### `data.data_access`

Data access rules. Which data sources a person may attach, how, and under what conditions. Each rule names its sources with a selector such as slug:trades-uat or env:uat&class:internal; a restricted source is matched only by its slug. Rules are kept apart: any rule whose conditions an igloo meets may be used. Read access is enforced for drives, storage and service accounts; for a person's own or Entra sign-in to a database it is advisory, since the database's permissions decide.

| | |
|---|---|
| Type | list of object: source (string, required); mode (enum (read, read_write)); auth_mode (enum (service, user_password, entra_token, anonymous)); requires_approval (enum (none, owner, owner_and_manager)); max_grant_days (int, min 1, in days); auto_attach (bool); subpaths (list of string); conditions (object: templates (list of string); network_modes (list of enum (none, allowlist, open)); max_file_download (enum (off, approval, on)); require_command_audit (bool); hours (string); max_attached_igloos (int, min 1); max_site_exposure (enum (private, iglu_users, firm)); require_tutorials (list of string)) |
| Default | `[]` |
| Subcategory | Rules |
| Scopes | global, policy, user_override, igloo |
| Policy merge | rules |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `data.data_access_restrict`

Data access limits. Ceilings for every grant rule whose sources match, set only in restrict policies: the widest mode, a stricter approval, and conditions added to each rule.

| | |
|---|---|
| Type | list of object: source (string, required); max_mode (enum (read, read_write)); force_approval (enum (none, owner, owner_and_manager)); conditions (object: templates (list of string); network_modes (list of enum (none, allowlist, open)); max_file_download (enum (off, approval, on)); require_command_audit (bool); hours (string); max_attached_igloos (int, min 1); max_site_exposure (enum (private, iglu_users, firm)); require_tutorials (list of string)) |
| Default | `[]` |
| Subcategory | Rules |
| Scopes | policy |
| Policy merge | rules |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `data.download_from_drives`

Download from drives. Whether files on attached network drives may be downloaded, under the same download rules as the igloo.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Drives |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

## Packages

### `packages.package_profiles`

Package profiles. The registry profiles an igloo may use for its package managers, by profile ID.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Profiles |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `packages.package_config_locked`

Lock package settings. Whether the package manager settings Iglu writes are locked against change by the person.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Profiles |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | advisory |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `packages.allow_public_registries`

Public registries. Whether public package registries such as PyPI and npm may be reached directly, in open network mode too.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Profiles |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Projects & repositories

### `projects.enabled`

Projects. Whether a person may make projects.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Projects |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `projects.max_projects`

Projects per person. How many projects a person may own.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Projects |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `projects.create_repos`

Create repositories. Whether a person may create repositories from a project.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Projects |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `projects.repo_locations`

Repository locations. Where new repositories may be created, by location ID.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Projects |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `projects.repo_templates`

Repository templates. The templates new repositories may start from, by template ID.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Projects |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `projects.naming_rules`

Naming rules. The naming rules new repositories follow, by rule ID. The first is the default, and the person may choose among the rest.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Projects |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `projects.allowed_visibility`

Repository visibility. The widest visibility a new repository may have: private, or internal to the organisation.

| | |
|---|---|
| Type | enum (private, internal) |
| Default | `"private"` |
| Subcategory | Projects |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `projects.collaborators`

Project collaborators. Whether a person may add collaborators to their projects.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Projects |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Source control

### `source.ado_orgs`

Azure DevOps organisations. The firm's Azure DevOps organisations. People who signed in with Microsoft see the repositories Azure DevOps lets them see in these organisations, so Iglu asks them to consent to reading Azure DevOps code. With none listed, Azure DevOps is off.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Azure DevOps |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `ADO_ORGS` environment variable |

### `source.trusted_repo_patterns`

Trusted repositories. The repositories whose .iglu.yml or devcontainer.json may shape the igloos made from them, as globs over org/repo or org/project/repo, such as firm/*. Whoever can change such a repository chooses what its setup runs in those igloos, so list only repositories the firm controls. People also need the Repository settings files policy. With none listed, no file is honoured.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Repository settings files |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `TRUSTED_REPO_PATTERNS` environment variable |

### `source.allow_fork_prs`

Open pull requests from forks. Whether a pull request igloo may be made for a pull request that comes from another repository. Its code may be from somebody who may not write to the repository, and it runs in the igloo of whoever opens it.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Pull request igloos |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `ALLOW_FORK_PRS` environment variable |

### `source.pr_igloo_grace_hours`

Delete a closed pull request's igloos after. How many hours after a pull request is merged or closed its igloos are deleted. They are saved and stopped at once, and kept when their owner keeps them, when they hold work that is not pushed, and while they are on legal hold.

| | |
|---|---|
| Type | int, min 1, max 8760, in hours |
| Default | `24` |
| Subcategory | Pull request igloos |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `PR_IGLOO_GRACE_HOURS` environment variable |

### `source.github_webhook_secret_ref`

GitHub webhook secret. The name of the secret in the secrets store that GitHub signs its webhooks to /webhooks/github with. Iglu then hears at once that a pull request was merged or closed. Leave empty to turn the webhook off: Iglu still looks every 10 minutes.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Pull request igloos |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `source.ado_webhook_secret_ref`

Azure DevOps webhook password. The name of the secret in the secrets store holding the password that Azure DevOps service hooks send to /webhooks/ado, with the user name iglu. Leave empty to turn the webhook off: Iglu still looks every 10 minutes.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Pull request igloos |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `source.ado_identity_client_id`

Azure DevOps service identity. The application (client) ID of a Microsoft Entra app registration that Iglu protects the branches of new Azure DevOps repositories with. Add its service principal to each organisation with a Basic licence, and give it the Edit policies permission on the repositories. Leave empty to leave new branches there unprotected, with a warning on the project.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Azure DevOps |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `source.ado_identity_secret_ref`

Azure DevOps service identity's secret. The name of the secret in the secrets store holding the service identity's client secret.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Azure DevOps |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `source.github_app_key_ref`

GitHub App private key. The name of the secret in the secrets store holding a private key of the firm's GitHub App, in the PEM form GitHub downloads. Iglu protects the branches of new repositories with it, so the app needs the Administration (write) permission. Leave empty to use the file in IGLU_GITHUB_APP_KEY_FILE; with neither, new branches stay unprotected, with a warning on the project.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | GitHub |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `source.providers`

Source providers. The source control providers a person may connect igloos to.

| | |
|---|---|
| Type | list of enum (azure_devops, github) |
| Default | `[]` |
| Subcategory | Repositories |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `source.git_push`

Push to repositories. Whether igloos get credentials that can push, rather than only read.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Repositories |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `source.repo_allow_patterns`

Repositories. Which repositories may be cloned, as globs over org/project/repo. Empty means every repository the person can already see at the provider.

| | |
|---|---|
| Type | list of string, empty means all |
| Default | `[]` |
| Subcategory | Repositories |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `source.pr_environments`

Pull request igloos. Whether igloos may be made for reviewing pull requests.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Pull request igloos |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `source.repo_config`

Repository settings files. Whether a repository's .iglu.yml may shape its igloos: never, or only for trusted repositories.

| | |
|---|---|
| Type | enum (off, trusted_only) |
| Default | `"off"` |
| Subcategory | Repository settings files |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## AI assistants

### `ai.gateway_url`

Firm AI gateway address. The address of the firm's AI gateway, such as https://ai.firm.example. With it set and gateway-only mode on, igloos reach AI providers only through the gateway.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Gateway |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `AI_GATEWAY_URL` environment variable |

### `ai.gateway_only`

Only through the AI gateway. When on and the gateway address is set, every AI provider that does not go through the gateway is blocked at the egress proxy, whatever policies allow, and only gateway providers can be chosen.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Gateway |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `ai.mcp_calls_per_minute`

Assistant calls a minute. How many calls a person's AI assistants may make to Iglu each minute, all of them together. Further calls are refused until the minute is over.

| | |
|---|---|
| Type | int, min 1, max 1000, in calls |
| Default | `60` |
| Subcategory | Iglu for assistants |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `ai.usage_ack_text`

AI usage acknowledgement. What people tick, once for each AI provider, before they first choose it for an igloo.

| | |
|---|---|
| Type | string |
| Default | `"I've read the firm's AI usage policy"` |
| Subcategory | Usage policy |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `ai.ai_providers`

AI providers. The AI assistants an igloo may reach, by provider ID from the catalogue. Empty means none.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Providers |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `ai.mcp`

Iglu for AI assistants. What a person's own AI assistant may do in Iglu when they connect it: nothing (off), read names and statuses (read), also start and finish igloos and run saved jobs (actions), or all that the person may do (full), which includes making igloos, reading and changing their files and running commands in them. What it reads goes to the AI service the person uses.

| | |
|---|---|
| Type | enum (off, read, actions, full) |
| Default | `"off"` |
| Subcategory | Iglu for assistants |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `ai.mcp_logs`

Job logs for AI assistants. Whether a person's AI assistant may read the last 200 lines of their jobs' logs, with secrets masked. With ai.mcp at full it always may. What it reads goes to the AI service the person uses.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Iglu for assistants |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Files & downloads

### `sharing.deny_globs`

Files never shared. Name patterns of files and folders that a read-only share and support access never show, whatever the letter case. * stands for any characters and ? for one. A pattern with a / is matched from the work folder down, one without on every name. .git and .env files are always hidden.

| | |
|---|---|
| Type | list of string |
| Default | `["*.pem","*.key","*.p12","*.pfx","*.jks","*.kdbx","*.ovpn","id_rsa*","id_dsa*","id_ecdsa*","id_ed25519*",".netrc","_netrc",".npmrc",".pypirc",".git-credentials",".pgpass",".aws",".azure",".gcloud",".ssh",".gnupg",".kube",".docker","*.env","credentials.json","secrets.*"]` |
| Subcategory | Sharing |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `SHARE_DENY_GLOBS` environment variable |

### `downloads.request_ttl_hours`

Download requests wait. How many hours a download request waits for a decision before it expires and its files are deleted. A change counts for requests made after it.

| | |
|---|---|
| Type | int, min 1, max 720, in hours |
| Default | `72` |
| Subcategory | Download approval |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `IGLU_DOWNLOAD_REQUEST_TTL_HOURS` environment variable |

### `downloads.export_max_gb`

Largest export of work files. How many GB of files an export of an igloo's work folder holds at most, before compression. The download staging folder needs room for it until it is downloaded.

| | |
|---|---|
| Type | int, min 1, max 1000, in GB |
| Default | `10` |
| Subcategory | Exports |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.export_storage`

Export storage. The Proxmox storage that full igloo exports are written to and imported from: a directory storage on an encrypted path of the hosts, that holds nothing else. Leave empty to have no full exports or imports. Exports made before a change stay where they are.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Exports |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `PVE_EXPORT_STORAGE` environment variable |

### `features.file_upload`

File upload. Whether files may be uploaded into an igloo from the browser.

| | |
|---|---|
| Type | enum (off, on) |
| Default | `"off"` |
| Subcategory | Transfers |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.file_download`

File download. Whether files may be downloaded from an igloo: never, after approval, or freely.

| | |
|---|---|
| Type | enum (off, approval, on) |
| Default | `"off"` |
| Subcategory | Transfers |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.download_approval`

Download approval. How downloads are approved when file download needs approval: who approves, how many, which files, and the scanning applied.

| | |
|---|---|
| Type | object: approvers (list of string, merge union); min_approvals (int, min 1, max 2, merge strictest); self_approve_below_kb (int, min 0, in KB, merge min); max_file_mb (int, min 1, in MB, merge max); allowed_extensions (list of string, empty means all, merge union); blocked_extensions (list of string, merge strictest); dlp_scan (enum (off, secrets, secrets_and_patterns), merge strictest); dlp_patterns (list of string, merge strictest); justification_required (bool, merge strictest); link_expiry_hours (int, min 1, in hours, merge max); link_max_uses (int, min 1, merge max); notify_owner_on_download (bool, merge strictest) |
| Default | `{"allowed_extensions":[".csv",".xlsx",".png",".pdf",".txt",".md",".py",".ipynb"],"approvers":["group_owners"],"blocked_extensions":[".pem",".key",".pfx",".env",".kdbx",".sqlite",".db"],"dlp_patterns":[],"dlp_scan":"secrets","justification_required":true,"link_expiry_hours":24,"link_max_uses":1,"max_file_mb":50,"min_approvals":1,"notify_owner_on_download":false,"self_approve_below_kb":0}` |
| Subcategory | Download approval |
| Scopes | global, policy, user_override |
| Policy merge | fieldwise |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Hosting & web names

### `hosting.web_zone`

Web zone. The DNS zone sites are named in: https://<name>.<zone>. It needs a wildcard record in the firm's internal DNS pointing at Iglu's edge, and a wildcard certificate from the firm's internal CA. Use a subdomain of the firm's internal domain or one under .internal. Never .local: it is reserved for multicast DNS, and many computers never ask the firm's DNS servers for it. Leave empty to host nothing.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Web names |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.short_names`

Short names. Accept a bare name such as http://myriskapp/ and redirect it to its full https address. It works only on managed devices that get the web zone as a DNS search domain.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Web names |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.reserved_names`

Reserved names. Words no site may be named, added to the built-in list (www, api, admin, iglu, ws, login, auth, mail, static, status, docs), which cannot be removed. To keep a name for one team, reserve it in Admin → Hosting.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Web names |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.name_cooldown_days`

Name cooldown. How long a deleted site's name is held before someone else may take it, so nobody can catch the old site's bookmarks.

| | |
|---|---|
| Type | int, min 0, max 365, in days |
| Default | `7` |
| Subcategory | Web names |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.default_exposure`

Audience of a new site. Who a new site is shown to until its owner widens it, within what the igloo allows.

| | |
|---|---|
| Type | enum (private, iglu_users, firm) |
| Default | `"private"` |
| Subcategory | Sites |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.snapshot_max_mb`

Largest snapshot. The most a published snapshot may hold, in megabytes. A snapshot also holds at most 5,000 files.

| | |
|---|---|
| Type | int, min 1, max 1000, in MB |
| Default | `100` |
| Subcategory | Sites |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.health_check_interval`

Health check interval. How often Iglu asks each live site's health path. Three failures in a row mark the site down.

| | |
|---|---|
| Type | duration, min 10, max 3600 |
| Default | `"30s"` |
| Subcategory | Sites |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.static_csp_sources`

Sources a static site may add. Hosts an owner may add to a static site's strict Content-Security-Policy, such as the firm's own script or font server. Anything not listed stays blocked.

| | |
|---|---|
| Type | list of domain |
| Default | `[]` |
| Subcategory | Sites |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.cli_local_port`

Command-line local port. The port the iglu command-line tool's local name router listens on, as in http://myriskapp.localhost:7700.

| | |
|---|---|
| Type | int, min 1, max 65535 |
| Default | `7700` |
| Subcategory | Sites |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.enabled`

Hosting. Whether a person may host sites from their igloos.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Sites |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.site_types`

Site types. What may be hosted: a live port, a live folder, or a snapshot of a folder.

| | |
|---|---|
| Type | list of enum (live_port, static_live, static_snapshot) |
| Default | `[]` |
| Subcategory | Sites |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.managed_processes`

Managed site processes. Whether Iglu may keep a site's server process running for the person.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Sites |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.max_exposure`

Widest audience. Who a site may be shown to at most: only its owner, people who use Iglu, or the whole firm.

| | |
|---|---|
| Type | enum (private, iglu_users, firm) |
| Default | `"private"` |
| Subcategory | Sites |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.audience`

Audience picker. Who the owner may pick as a site's audience: people in their groups, named groups, or anyone who uses Iglu.

| | |
|---|---|
| Type | enum (same_group, groups, any_user) |
| Default | `"same_group"` |
| Subcategory | Sites |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.audience_groups`

Audience groups. The groups that may be picked as an audience when the picker allows named groups, by group ID.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Sites |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.max_sites`

Sites per person. How many sites a person may have.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Sites |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.keep_awake`

Keep awake. Whether an igloo with a site may skip its idle stop: never, while the site is shared, or always (which needs a budget).

| | |
|---|---|
| Type | enum (off, while_shared, always_on) |
| Default | `"off"` |
| Subcategory | Sites |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.wake_on_request`

Wake on request. Whether a visit to a sleeping live site starts its igloo, if capacity and budget allow.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Sites |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.naming_rule`

Site naming rules. The naming rules site names follow, by rule ID. A name must follow one of them. None means any free name.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Sites |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.local_forward`

Local forwarding. Whether the iglu command-line tool may forward an igloo's ports to the person's computer. It needs file download on, since it would bypass it.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Sites |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.ports`

Site ports. The ports a live site may use, as single ports or ranges such as 1024-65535. Iglu's own ports are always excluded.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Sites |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.max_days`

Longest share. How long a site may stay shared with each audience before it must be renewed. 0, or an audience left out, means no end.

| | |
|---|---|
| Type | object: private (int, min 0, in days, 0 means no limit, merge max); iglu_users (int, min 0, in days, 0 means no limit, merge max); firm (int, min 0, in days, 0 means no limit, merge max) |
| Default | `{}` |
| Subcategory | Sites |
| Scopes | global, policy, user_override |
| Policy merge | fieldwise |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `hosting.require_tutorials`

Tutorials before firm-wide sharing. Tutorial IDs a person must have passed before their sites may be shown to the whole firm. Every group's list adds up.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Sites |
| Scopes | global, policy, user_override |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Jobs

### `jobs.missed_run_grace_minutes`

Make up for a missed run within. When Iglu was not running at a job's scheduled time, the job runs once if that was less than this long ago. Later than that, the run is recorded as skipped.

| | |
|---|---|
| Type | int, min 0, max 1440, in minutes |
| Default | `60` |
| Subcategory | Runs |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `jobs.log_retention_days`

Keep job runs and logs for. How long a job's run history is kept, and its logs in the igloo.

| | |
|---|---|
| Type | int, min 1, max 365, in days |
| Default | `30` |
| Subcategory | Runs |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `jobs.jobs`

Jobs. Whether a person may run jobs from their igloos: never, on demand, or on demand and on a schedule.

| | |
|---|---|
| Type | enum (off, run_now, scheduled) |
| Default | `"off"` |
| Subcategory | Limits |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `jobs.max_concurrent_jobs`

Jobs at once. How many jobs a person may have running at the same time. More wait their turn. 0 means none.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Limits |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `jobs.max_job_runtime_hours`

Longest job. How long one job may run, at most. 0 means none may.

| | |
|---|---|
| Type | int, min 0, in hours |
| Default | `0` |
| Subcategory | Limits |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `jobs.max_schedules`

Schedules. How many job schedules a person may keep switched on.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Limits |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Security & monitoring

### `ops.stop_default_mode`

Emergency stop: starting mode. The mode the emergency stop form starts on. The admin can still choose another.

| | |
|---|---|
| Type | enum (save_and_stop, hard_stop, network_cut) |
| Default | `"save_and_stop"` |
| Subcategory | Kill switch and quarantine |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `ops.stop_freeze_message`

Emergency stop: freeze message. The one-line message everyone sees while the freeze left by an emergency stop is on.

| | |
|---|---|
| Type | string |
| Default | `"Iglu is paused after an emergency stop. IT will lift it once it is safe."` |
| Subcategory | Kill switch and quarantine |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `quarantine.stop_by_default`

Quarantine: stop the igloo by default. Whether "also stop it" starts ticked when someone quarantines an igloo.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Kill switch and quarantine |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `quarantine.exclude_from_quota`

Quarantine: leave quarantined igloos out of the owner's limit. When on, a newly quarantined igloo does not count toward its owner's igloo limit. It can be changed per igloo.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Kill switch and quarantine |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `hygiene.secret_rules`

Firm secret-scanning rules. Rules igloos check commits and pushes with, beside gitleaks' built-in ones: each has an id, what it finds, a regular expression (Go syntax, as gitleaks uses), and optional keywords, lower-case words that must appear on the line before the expression is tried. Policies set whether a match warns or blocks (hygiene.secret_scanning).

| | |
|---|---|
| Type | list of object: id (string, required); description (string, required); regex (regex, required); keywords (list of string) |
| Default | `[]` |
| Subcategory | Secret scanning |
| Scopes | global |
| Policy merge | rules |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `audit.command_redaction`

Hide in recorded commands. Regular expressions (Go syntax) for what is hidden in a command line before it leaves the igloo, with command audit on and in the console's process list. An expression hides what its group named value matches, as in acct-(?P<value>\d+), or everything it matches. The igloo's own secrets and well-known token formats are always hidden.

| | |
|---|---|
| Type | list of regex |
| Default | `["(?i)--?(?:password|passwd|pwd|token|secret|api[-_]?key|access[-_]?key)(?:=|\\s+)(?P\u003cvalue\u003e\"[^\"]*\"|'[^']*'|[^\\s;\u0026|]+)","(?i)(?:password|passwd|pwd|token|secret|api[-_]?key|access[-_]?key)=(?P\u003cvalue\u003e\"[^\"]*\"|'[^']*'|[^\\s;\u0026|]+)","(?i)[a-z][a-z0-9+.-]*://[^\\s/:@]*:(?P\u003cvalue\u003e[^\\s/@]+)@","(?i)\\bauthorization:\\s*(?:\\w+\\s+)?(?P\u003cvalue\u003e[^\\s\"']+)"]` |
| Subcategory | Command audit |
| Scopes | global |
| Policy merge | rules |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `alerts.webhook_url`

Alert webhook. The HTTPS address Iglu also sends each new alert to, as signed JSON: the firm's SIEM or a chat channel. The address may hold a token, so it is never shown again. The server must have IGLU_ALERT_WEBHOOK_SECRET, which signs what is sent. Empty sends nothing.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Anomaly rules and alerts |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | yes |
| Since | 0.1.0 |
| First-start value from | the `ALERT_WEBHOOK_URL` environment variable |

### `alerts.webhook_from`

Send to the webhook from. The lowest severity the alert webhook gets.

| | |
|---|---|
| Type | enum (low, medium, high, critical) |
| Default | `"low"` |
| Subcategory | Anomaly rules and alerts |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `audit.command_audit`

Command audit. Whether the commands typed in an igloo's terminals are recorded, and what a Windows igloo's desktop shows. A requirement: the strictest value among a person's policies applies.

| | |
|---|---|
| Type | enum (off, commands) |
| Default | `"off"` |
| Subcategory | Command audit |
| Scopes | global, policy, user_override, igloo |
| Policy merge | strictest |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `audit.session_recording`

Desktop session recording. Whether Windows desktop sessions, and the commands typed in Windows igloos, are recorded. A requirement: the strictest value among a person's policies applies.

| | |
|---|---|
| Type | enum (off, on) |
| Default | `"off"` |
| Subcategory | Windows desktops |
| Scopes | global, policy, user_override, igloo |
| Policy merge | strictest |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `hygiene.secret_scanning`

Secret scanning. Whether commits are checked for secrets before they leave the igloo: not at all, with a warning, or blocked. A requirement: the strictest value applies.

| | |
|---|---|
| Type | enum (off, warn, block) |
| Default | `"off"` |
| Subcategory | Secret scanning |
| Scopes | global, policy, user_override, igloo |
| Policy merge | strictest |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `secrets.secret_names`

Secrets. The secrets from the firm's secrets store that an igloo may receive, by name or glob.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Secrets |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `secrets.personal`

Personal secrets. Whether a person may keep secrets of their own for their igloos.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Secrets |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `secrets.max_personal`

Personal secrets per person. How many personal secrets a person may keep. 0 with personal secrets on means the usual 10.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Secrets |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

## Usage & billing

### `usage.default_cost_centre`

Cost centre when none is set. Who pays for an igloo whose billing group has no cost centre and whose owner has none in the directory. A change counts from the next hour.

| | |
|---|---|
| Type | string |
| Default | `"UNALLOCATED"` |
| Subcategory | Cost centres |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `DEFAULT_COST_CENTRE` environment variable |

### `usage.estimate_hours_per_day`

Estimate: hours a day. How many hours a day the cost estimate in the new-igloo dialog assumes an igloo runs. It changes estimates, never what is charged.

| | |
|---|---|
| Type | int, min 1, max 24, in hours |
| Default | `8` |
| Subcategory | Estimates |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `usage.estimate_days`

Estimate: days a month. How many days a month the cost estimate in the new-igloo dialog assumes an igloo runs. Its disk is counted for 30 days.

| | |
|---|---|
| Type | int, min 1, max 31, in days |
| Default | `21` |
| Subcategory | Estimates |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `usage.allow_billing_group_choice`

Let people choose the billing group. On: when they set up an igloo, people can bill it to any team they are in. Off: it is billed to the team whose policy gives them the most cores.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Attribution |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `usage.budget_stop_running`

Stop running igloos when a budget is used up. On: igloos billed to a group whose budget is used up are saved and stopped, where the owner's policy has a budget hard stop. Off: they keep running, and only new starts are blocked.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Budgets |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `budget.hard_budget_stop`

Stop at the budget. Whether going over a group's budget blocks new igloo starts for its members.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Budgets |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Notifications

### `notifications.alert_roles`

Who hears of alerts. The roles whose holders are notified of each new alert, but for those rules send elsewhere: barrier attempts go to whoever manages barriers, backup gaps to the roles for urgent alerts. Someone whose role covers a group or cost centre hears of its people only.

| | |
|---|---|
| Type | list of string |
| Default | `["security"]` |
| Subcategory | Alerts |
| Scopes | global |
| Policy merge | rules |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `notifications.urgent_alert_roles`

Who also hears of urgent alerts. The roles whose holders are notified of high and critical alerts too, and of backup gaps.

| | |
|---|---|
| Type | list of string |
| Default | `["admin"]` |
| Subcategory | Alerts |
| Scopes | global |
| Policy merge | rules |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

## Encryption & storage

### `storage.require_encrypted`

Require encrypted storage. Iglu makes igloos only on nodes whose igloo storage was found encrypted in the last 7 days, and does not start when that storage, the backup or archive storage or a folder of its own was not. Iglu refuses to turn this on until every one of them is.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Encryption at rest |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `REQUIRE_ENCRYPTED_STORAGE` environment variable |

### `storage.check_every_hours`

Check storage encryption every. How often Iglu asks the iglu-hostd on each node whether its storage is encrypted. A check counts for 7 days. Hosts without iglu-hostd, such as the one Iglu runs on, need the check script and iglu-admin storage import-check instead.

| | |
|---|---|
| Type | int, min 1, max 168, in hours |
| Default | `24` |
| Subcategory | Encryption at rest |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `storage.staging_path`

Download staging folder. The absolute path of the folder on the Iglu host where files wait while a download is approved. Put it on an encrypted volume, and with several Iglu servers on one they share. Empty means nobody can ask for a download, and direct ones pass through the system's temporary folder. Files waiting in the old folder do not move along.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Locations |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `IGLU_DOWNLOAD_STAGING_PATH` environment variable |

## Configuration export & import

### `configio.signing_key_ref`

Configuration signing key. The name of the secret in the secrets store holding Iglu's Ed25519 key for signing configuration bundles: the 32-byte seed in base64. Leave empty to let Iglu make a key and keep it sealed in its database, for a deployment without a secrets store.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Signing |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `configio.backup_path`

Nightly backup folder. The absolute path of the folder, on encrypted storage, where Iglu writes a signed bundle of all its configuration once a day. Leave empty for no scheduled backups.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Scheduled backups |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `configio.backup_retention_days`

Keep nightly backups for. How many days Iglu keeps its nightly configuration backups before deleting them from the backup folder.

| | |
|---|---|
| Type | int, min 1, max 3650, in days |
| Default | `90` |
| Subcategory | Scheduled backups |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `configio.git_repo`

Configuration repository. The https address of a private git repository, as git would clone it. Iglu commits its configuration there as YAML after every applied change, and shows here what was edited there since. Leave empty for no repository.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Configuration as code |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `configio.git_branch`

Configuration branch. The branch Iglu commits to. The token's account must be able to push to it, past any rule that asks for a pull request.

| | |
|---|---|
| Type | string |
| Default | `"main"` |
| Subcategory | Configuration as code |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `configio.git_token_ref`

Configuration repository token. The name of the secret in the secrets store holding an access token that may read and write the repository's contents, and nothing else.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Configuration as code |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Cluster, backup & DR

### `cluster.pve_url`

Proxmox API address. The address of the Proxmox VE API, such as https://pve1.firm.example:8006. Iglu creates and runs igloos through it. The API token's secret is set in the environment as IGLU_PVE_TOKEN_SECRET. Leave empty until Proxmox is connected; no igloo can be created before.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Proxmox |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `PVE_URL` environment variable |

### `cluster.pve_token_id`

Proxmox API token. The API token Iglu signs in to Proxmox with, written user@realm!token-name. Give it only the privileges in the admin guide, on the igloo pool.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Proxmox |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `PVE_TOKEN_ID` environment variable |

### `cluster.pve_verify_tls`

Check the Proxmox certificate. When on, Iglu checks the Proxmox API's certificate against the system's trusted roots, or against the CA bundle below if one is set. Turn it off only on a test cluster: anyone between Iglu and Proxmox could then read the API token.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Proxmox |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `PVE_VERIFY_TLS` environment variable |

### `cluster.pve_ca_file`

Proxmox CA bundle. Path, on the Iglu server, of a PEM file with the certificate authority that signed the Proxmox API's certificate. Leave empty to use the system's trusted roots.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Proxmox |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `PVE_CA_BUNDLE` environment variable |

### `cluster.pve_storage`

Igloo storage. The Proxmox storage igloo disks are created on. It must hold snapshots and clones, as save points need: ZFS, LVM-thin or Ceph RBD. Iglu refuses to start with any other kind.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Proxmox |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `PVE_STORAGE` environment variable |

### `cluster.pve_pool`

Igloo resource pool. The Proxmox resource pool igloos are created in. Iglu's API token should have rights on this pool only.

| | |
|---|---|
| Type | string |
| Default | `"iglu"` |
| Subcategory | Proxmox |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `PVE_POOL` environment variable |

### `cluster.pve_vmid_range`

Igloo container ids. The Proxmox VM ids Iglu may give igloos, written first-last. Keep the range clear of other guests on the cluster.

| | |
|---|---|
| Type | string |
| Default | `"20000-29999"` |
| Subcategory | Proxmox |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `PVE_VMID_RANGE` environment variable |

### `backup.storage`

Backup storage. The Proxmox storage igloo backups go to: a Proxmox Backup Server storage with client-side encryption, or vzdump onto an encrypted target. Leave empty for no igloo backups.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Igloo backups |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `BACKUP_STORAGE` environment variable |

### `backup.window`

Backup window. When igloo backups run, written HH:MM-HH:MM in the server's time zone. Iglu spreads igloos over one backup job per hour of the window.

| | |
|---|---|
| Type | string |
| Default | `"01:00-05:00"` |
| Subcategory | Igloo backups |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `dr.restore_drill`

Restore drills. How often Iglu restores the newest backups of three igloos picked at random, apart from everything else, to see that they start and can be read. It deletes them again afterwards. A drill that fails is a high-severity alert.

| | |
|---|---|
| Type | enum (off, weekly, monthly) |
| Default | `"weekly"` |
| Subcategory | Disaster recovery |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `dr.drill_pool`

Resource pool for restore drills. The Proxmox resource pool that restore drills restore into, apart from the igloos' own. scripts/create-proxmox-role.sh makes it.

| | |
|---|---|
| Type | string |
| Default | `"iglu-drill"` |
| Subcategory | Disaster recovery |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `dr.rpo_hours`

Recovery point target. The most work, in hours, that losing the cluster may cost. Admin → Backups compares it with the igloo that has gone longest without a new backup.

| | |
|---|---|
| Type | int, min 1, max 8760, in hours |
| Default | `24` |
| Subcategory | Disaster recovery |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `dr.rto_hours`

Recovery time target. How soon, in hours, an igloo must work again after losing the cluster. Admin → Backups compares it with the slowest restore of the last drill.

| | |
|---|---|
| Type | int, min 1, max 8760, in hours |
| Default | `8` |
| Subcategory | Disaster recovery |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `ha.auto_recover`

Recover igloos automatically. Igloos on shared storage become Proxmox HA resources, so when a node fails Proxmox fences it and restarts its igloos on other nodes. Needs Proxmox HA set up and the API token's Sys.Console privilege. Igloos on a node's own storage still need an admin's Recover.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Node failure |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `upgrades.rollout_stage_hours`

Hours between agent rollout stages. A new agent goes to 5% of the running igloos, then 25%, then all of them. Each stage waits this long, and a rollout pauses if more than 2% of the igloos it reached have no working new agent.

| | |
|---|---|
| Type | int, min 1, max 720, in hours |
| Default | `24` |
| Subcategory | Upgrades |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `upgrades.release_channel`

Release channel. Whether a person gets new features first (preview) or once they have proved themselves (stable). Admin → Upgrades says which features are on for each channel.

| | |
|---|---|
| Type | enum (stable, preview) |
| Default | `"stable"` |
| Subcategory | Upgrades |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `backup.schedule`

Igloo backups. How often a person's igloos are backed up: never, weekly or daily.

| | |
|---|---|
| Type | enum (off, weekly, daily) |
| Default | `"off"` |
| Subcategory | Igloo backups |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `backup.retention`

Backups kept. How many daily, weekly and monthly backups of an igloo are kept.

| | |
|---|---|
| Type | object: keep_daily (int, min 0, merge max); keep_weekly (int, min 0, merge max); keep_monthly (int, min 0, merge max) |
| Default | `{}` |
| Subcategory | Igloo backups |
| Scopes | global, policy, user_override |
| Policy merge | fieldwise |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Integrations

### `collab.server_url`

Collaboration server. The address of the Open Collaboration server that joins the editors of people who work in one igloo together, such as http://127.0.0.1:8100 on Iglu's own host. An igloo reaches this one address, wherever it leads, only while someone is invited into it, and never with no network access. The server must have IGLU_COLLAB_KEY. Empty shares everything in an igloo but VS Code.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Live collaboration |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `IGLU_COLLAB_URL` environment variable |

### `desktop.guacd_address`

Remote desktop gateway. The host name and port of guacd, Apache Guacamole's gateway, which shows a Windows igloo's desktop in the browser. The connection between Iglu and guacd is not encrypted, so run guacd on Iglu's own host, or on a network that only the two use.

| | |
|---|---|
| Type | string |
| Default | `"127.0.0.1:4822"` |
| Subcategory | Guacamole |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `IGLU_GUACD` environment variable |

### `desktop.shared_path`

Folder shared with guacd. The absolute path of a folder where guacd writes recorded desktop sessions, and where files wait on their way between a browser and a Windows igloo. Iglu and guacd must both reach it by this path and run as the same user. Put it on an encrypted volume of its own, and with several Iglu servers on one they share. While it is empty, a desktop that must be recorded does not open, and no files move. Earlier recordings stay in their old folder.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Guacamole |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `IGLU_DESKTOP_PATH` environment variable |

## Privacy & records

### `privacy.retention_audit_days`

Keep audit events for. How many days audit events are kept. Older events are copied to an archive file, behind a signed checkpoint, and then deleted from the database.

| | |
|---|---|
| Type | int, min 30, max 3650, in days |
| Default | `2555` |
| Subcategory | Retention |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `AUDIT_RETENTION_DAYS` environment variable |

### `privacy.retention_command_events_days`

Keep command events for. How many days the commands recorded in igloos' terminals are kept, where command audit applies.

| | |
|---|---|
| Type | int, min 1, max 3650, in days |
| Default | `180` |
| Subcategory | Retention |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `COMMAND_AUDIT_RETENTION_DAYS` environment variable |

### `privacy.retention_alerts_days`

Keep closed alerts for. How many days a resolved or false alert is kept after it last fired. An alert stays while it is open.

| | |
|---|---|
| Type | int, min 1, max 3650, in days |
| Default | `365` |
| Subcategory | Retention |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `privacy.retention_recordings_days`

Keep session recordings for. How many days desktop session recordings are kept, where session recording applies.

| | |
|---|---|
| Type | int, min 1, max 3650, in days |
| Default | `180` |
| Subcategory | Retention |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `privacy.retention_edge_logs_days`

Keep egress and edge logs for. How many days the connection log, the per-minute record of the hosts each igloo connected to, the hosting edge's request counts and each site's viewer list are kept. After that only hourly totals stay, by host for AI services alone.

| | |
|---|---|
| Type | int, min 1, max 3650, in days |
| Default | `90` |
| Subcategory | Retention |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `privacy.retention_platform_logs_days`

Keep platform logs for. How many days Iglu's own server log lines are kept for the live console.

| | |
|---|---|
| Type | int, min 1, max 3650, in days |
| Default | `7` |
| Subcategory | Retention |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `privacy.retention_notifications_days`

Keep notifications for. How many days a notification is kept, read or not.

| | |
|---|---|
| Type | int, min 1, max 3650, in days |
| Default | `365` |
| Subcategory | Retention |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `privacy.retention_usage_months`

Keep usage for. How many months hourly usage is kept: what each igloo had and used, its egress totals and data source usage, which usage, chargeback and AI usage reports read.

| | |
|---|---|
| Type | int, min 1, max 120, in months |
| Default | `25` |
| Subcategory | Retention |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `privacy.retention_downloads_days`

Keep download and ticket metadata for. How many days the records of download requests and decisions, and ticket links, are kept. File contents are never kept this long.

| | |
|---|---|
| Type | int, min 1, max 3650, in days |
| Default | `2555` |
| Subcategory | Retention |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `privacy.retention_inactive_viewers_days`

Delete inactive viewer accounts after. How many days after their last sign-in or site visit a person with no igloos, groups or roles is deleted. Their audit entries stay, showing a former user.

| | |
|---|---|
| Type | int, min 30, max 3650, in days |
| Default | `365` |
| Subcategory | Retention |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `privacy.pseudonymise_delay_days`

Pseudonymise a suspended person after. How many days after a suspended person's igloos are deleted (identity.suspended_delete_days) their account is deleted and their data key destroyed, so their audit entries show a former user. A person with an igloo on legal hold is kept.

| | |
|---|---|
| Type | int, min 0, max 3650, in days |
| Default | `30` |
| Subcategory | Retention |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `privacy.purge_hour`

Run the purge job at. The hour of the day, in UTC, when the nightly purge job deletes or pseudonymises expired data and writes its report to the audit log.

| | |
|---|---|
| Type | int, min 0, max 23, in hour (UTC) |
| Default | `2` |
| Subcategory | Purge job |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `privacy.data_locations`

Where data is stored. Where each store of personal data lives, for the firm's records of processing: the database, backups, site storage, download staging and logs. Iglu shows this list on the privacy pages and in the privacy inventory; it changes nothing.

| | |
|---|---|
| Type | list of object: store (string, required); location (string, required) |
| Default | `[]` |
| Subcategory | Records of processing |
| Scopes | global |
| Policy merge | rules |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `privacy.notice_url`

Privacy notice address. The HTTPS address of the firm's privacy notice, linked from each person's My data page.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Records of processing |
| Scopes | global |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Languages, tools & code quality

### `runtimes.store_dir`

Runtime store folder. The folder on the Iglu host where imported language and tool versions are kept, by checksum, and served to igloos. Put it on encrypted storage. Empty means nothing can be imported.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Runtimes |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `RUNTIME_STORE_DIR` environment variable |

### `runtimes.block_grace_days`

Grace period for blocked language versions. How many days igloos may keep a blocked language or tool version. Their owners are told when it is blocked; afterwards each igloo switches to the nearest allowed version at its next start, after a save point.

| | |
|---|---|
| Type | int, min 0, max 365, in days |
| Default | `14` |
| Subcategory | Runtimes |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `runtimes.rollout_stage_hours`

Hours between patch rollout stages. A newly published patch goes to 5% of the igloos on its release line, then 25%, then all of them. Each stage waits this long, and a rollout pauses if more than 2% of the igloos it updated failed.

| | |
|---|---|
| Type | int, min 1, max 720, in hours |
| Default | `24` |
| Subcategory | Runtimes |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `runtimes.download_hosts`

Where runtimes are downloaded from. The only hosts an import, or a check for updates, may download from, redirects included, over HTTPS. Add the firm's Artifactory here to import from it instead.

| | |
|---|---|
| Type | list of domain |
| Default | `["github.com","objects.githubusercontent.com","release-assets.githubusercontent.com","nodejs.org","go.dev","dl.google.com","api.adoptium.net","cdn.posit.co","builds.dotnet.microsoft.com","dotnetcli.azureedge.net","static.rust-lang.org","registry.npmjs.org","files.pythonhosted.org","raw.githubusercontent.com","peps.python.org","cloud.r-project.org"]` |
| Subcategory | Runtimes |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `runtimes.index_mirrors`

Artifactory mirrors of runtime sources. Send update checks and imports for an upstream host through the firm's Artifactory instead: each entry names the upstream host and the HTTPS address of the remote repository that mirrors it, such as https://artifactory.example.com/artifactory/nodejs-dist. The upstream path is added to that address. The Artifactory host must also be in runtimes.download_hosts.

| | |
|---|---|
| Type | list of object: upstream (domain); url (string) |
| Default | `[]` |
| Subcategory | Runtimes |
| Scopes | global |
| Policy merge | rules |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `runtimes.allowed`

Language versions. The versions of each language an igloo may use, as versions or patterns such as 3.12.*.

| | |
|---|---|
| Type | object of language name → list of string (merge union) |
| Default | `{}` |
| Subcategory | Runtimes |
| Scopes | global, policy, user_override, igloo |
| Policy merge | fieldwise |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `runtimes.defaults`

Default language versions. The version of each language picked first in the new-igloo dialog. A suggestion, within the allowed versions.

| | |
|---|---|
| Type | object of language name → string (merge preference) |
| Default | `{}` |
| Subcategory | Runtimes |
| Scopes | global, policy, user_override |
| Policy merge | preference |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `runtimes.auto_patch`

Patch versions automatically. Whether igloos move to a language's newest patch release on their own.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Runtimes |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `code_quality.profile`

Code-quality profile. The firm's lint and format profile that igloos use, by profile ID. Empty means the firm default.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Code quality |
| Scopes | global, policy, user_override |
| Policy merge | preference |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `code_quality.mode`

Code-quality checks. What the firm's checks do on commit: nothing, warn, or block. A requirement: the strictest value applies.

| | |
|---|---|
| Type | enum (off, warn, enforce) |
| Default | `"off"` |
| Subcategory | Code quality |
| Scopes | global, policy, user_override |
| Policy merge | strictest |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## System

### `system.auto_migrate`

Apply database migrations on startup. When on, Iglu brings its database schema up to date each time it starts. Turn it off to apply migrations yourself; Iglu then refuses to start while the schema is behind.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Database |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `system.display_tz`

Display time zone. The IANA time zone, such as Europe/London, that Iglu shows times in and reads data access hours windows in. An unknown name counts as UTC.

| | |
|---|---|
| Type | string |
| Default | `"UTC"` |
| Subcategory | Time |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `IGLU_DISPLAY_TZ` environment variable |

### `system.trusted_proxy_cidrs`

Trusted reverse proxies. Networks of the reverse proxies in front of Iglu. Only from these does Iglu believe the X-Forwarded-For header when it works out a client's address, which feeds rate limits, audit and login checks. Leave empty when clients connect directly.

| | |
|---|---|
| Type | list of cidr |
| Default | `[]` |
| Subcategory | Reverse proxy |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `TRUSTED_PROXY_CIDRS` environment variable |

### `status.public_on_lan`

Status page open to everyone on the LAN. When on, anyone who can reach Iglu sees /status, /status.json and the status feed without signing in. The page names only components and numbered compute nodes, never people, igloos or addresses. When off, only signed-in people see it.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Status page |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `status.static_export_path`

Static copy of the status page. A folder on the Iglu server, such as a share another web server publishes. Every minute Iglu writes status.html, status.json and feed.atom there, so the last known status and posts made with `iglu-admin status post` stay reachable while Iglu is down. Leave empty to write no copy. Iglu writes only those three files, replacing each whole.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Status page |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
