# Sign in with Microsoft

How to connect Iglu to your Microsoft Entra tenant so people sign in with their work
accounts. Iglu uses OpenID Connect (authorisation code flow with PKCE) and accepts
accounts from one tenant only.

## What you need

- The address people will open Iglu at, over HTTPS, for example
  `https://iglu.firm.example`.
- Permission to register an application in your Entra tenant.

## 1. Register the application in Entra

Follow Microsoft's guide to
[register an application](https://learn.microsoft.com/en-us/entra/identity-platform/quickstart-register-app)
with these choices:

| Choice | Value |
|---|---|
| Supported account types | Accounts in this organisational directory only (single tenant) |
| Redirect URI, platform **Web** | `https://<your Iglu address>/auth/callback/microsoft` |
| Client credential | A client secret. Note its expiry date; sign-in stops when it expires. |

Iglu asks for these delegated permissions: `openid`, `profile`, `email`,
`offline_access` and Microsoft Graph `User.Read`. `offline_access` gives Iglu a refresh
token, which it stores encrypted ([Encryption keys](encryption-keys.md)) so it can
later check that the account still exists. If your tenant does not let people consent
for themselves, grant admin consent for them on the app registration. Note the
**Directory (tenant) ID** and the **Application (client) ID** from the overview page.

If people will clone from Azure DevOps (the `source.ado_orgs` setting lists your
organisations), also add the delegated **Azure DevOps** permission **`vso.code`** (Code,
read) under **API permissions**: choose **Add a permission**, then **Azure DevOps**.
Iglu asks for it at sign-in as `499b84ac-1321-427f-aa17-267ca6975798/vso.code` and uses
the person's own token, so they see only the repositories Azure DevOps lets them see.
People who signed in before you listed an organisation are asked to consent the next
time they sign in. Until then their repository list says to sign in again.

To let igloos **push** to Azure DevOps, register a second app, the push app. Do not add
`vso.code_write` to the sign-in app: Microsoft puts every Azure DevOps scope a person
has consented to into each of their Azure DevOps tokens, so readers' tokens would be
able to write too.

1. Register another app in the same tenant (single tenant). Add the redirect URI
   `<IGLU_BASE_URL>/auth/ado-push/callback` (platform **Web**) and a client secret.
2. Under **API permissions**, add the delegated **Azure DevOps** permission
   **`vso.code_write`** (Code, read and write). If people will create Azure DevOps
   repositories from Iglu, also add **`vso.code_manage`** (Code, read, write and
   manage). Do not grant tenant-wide admin consent: each person consents on the Profile
   page. Iglu offers that only to people whose policies allow `source.git_push`, or
   allow `projects.create_repos` with an Azure DevOps repository location, and asks
   only the second group for `vso.code_manage`. Microsoft puts it into every token from
   this app, so the push credential in such a person's igloo can also manage (including
   delete) the repositories Azure DevOps lets them manage. Someone who linked the app
   before they could create repositories is asked to link it again.
3. Put its Application (client) ID in the setting `identity.entra_push_client_id` and its
   secret in `IGLU_ENTRA_PUSH_CLIENT_SECRET`, then restart Iglu.

Iglu checks that the account consenting is the person's own Microsoft account. Igloos of
people who have not linked it still clone and fetch; their pushes fail at Azure DevOps.

Then add one optional claim. Under **Token configuration**, choose **Add optional
claim**, token type **ID**, and tick **`auth_time`**. It tells Iglu when the person
last entered their credentials. Iglu asks admins to sign in again before they change
anything, and without this claim it cannot tell that they did, so those changes will
be refused.

### Limit who may sign in

Without this, anyone in your tenant can sign in to Iglu, and gets what the group *Everyone*
gives: nothing, unless you changed it. To let in only the people you choose, have Microsoft
check first
([Microsoft's guide](https://learn.microsoft.com/en-us/entra/identity-platform/howto-restrict-your-app-to-a-set-of-users)):

1. In the Entra admin centre, open **Enterprise apps**, then the sign-in app, then
   **Properties**. Set **Assignment required?** to **Yes** and save.
2. Under **Users and groups**, choose **Add user/group** and assign the groups that may use
   Iglu. Only a group's direct members count: people in a group nested inside it are not
   assigned.
3. Grant tenant-wide admin consent to the sign-in app. People cannot consent for themselves
   once assignment is required.

Someone who is not assigned sees Microsoft's own error, `AADSTS50105`, and never reaches Iglu.
Leave assignment off for the push app: each person consents to that one themselves.

## 2. Configure Iglu

Set these where Iglu's environment is defined, then start (or restart) Iglu:

| Variable | Value |
|---|---|
| `IGLU_BASE_URL` | The address people open Iglu at. It must match the redirect URI above. |
| `IGLU_ENTRA_CLIENT_SECRET` | The client secret. It stays in the environment and is never stored in the database or shown. |
| `ENTRA_TENANT_ID` | The directory (tenant) ID. |
| `ENTRA_CLIENT_ID` | The application (client) ID. |

`ENTRA_TENANT_ID` and `ENTRA_CLIENT_ID` set the `identity.entra_tenant_id` and
`identity.entra_client_id` settings on first start only. After that the stored
settings win; changing them needs a restart.

On start, the log says one of:

- `Microsoft sign-in is on`, with the tenant and the redirect URI Iglu will use;
- `Microsoft sign-in is off: its configuration is incomplete`, naming what is missing;
- `Microsoft sign-in is off: it is not configured`.

The sign-in page shows **Sign in with Microsoft** only when it is on and
`identity.login_providers` includes `microsoft`.

## What Iglu checks

Each sign-in is accepted only if the ID token is signed by your tenant's keys, was
issued for this application, has not expired, carries the nonce of this browser's
sign-in, and names your tenant. People are identified by their immutable object ID
(`oid`), never by e-mail address or name, so a renamed account stays the same person
and a reused address does not become them.

At every sign-in, and every 15 minutes after, Iglu asks Microsoft Graph for the
person's **security groups**, nested ones included (`POST /me/getMemberObjects`, which
`User.Read` allows), and keeps their object IDs with the account. Asking Graph avoids
the limit on how many groups a token can carry. If Graph cannot be asked, the sign-in
fails with "Sign-in didn't complete. Try again."

At the same moments Iglu reads what your directory says about the person:
**department**, **job title**, **cost centre** (`employeeOrgData.costCenter`) and
**manager**. Usage reports fall back to the cost centre, and approvals that need a line
manager go to the manager. A manager is recorded once they have signed in to Iglu
themselves.

Microsoft documents `User.Read.All` as the permission for reading a person's manager.
Iglu asks only for `User.Read`. If your tenant refuses, people still sign in, and
nobody has a manager in Iglu; the log then has one `entra.manager_refused` warning after
each start. To fix that, add the delegated Microsoft Graph permission `User.Read.All` to
the app registration and grant admin consent. Iglu needs no change: Microsoft's tokens
carry [every permission already granted](https://learn.microsoft.com/en-us/entra/msal/javascript/browser/resources-and-scopes).
This has not yet been tried against a real tenant.

Every 15 minutes Iglu asks Microsoft whether each account is still good, and suspends
a person whose account was disabled or removed; see
[When someone leaves](offboarding.md).

## Signing in again before admin changes

Single sign-on can let a person into Iglu hours after they last typed a password.
Before an admin changes anything, Iglu wants a sign-in from the last 10 minutes. It
sends the browser to Microsoft with `prompt=login`, which makes Microsoft ask for
credentials again, and then reads the `auth_time` claim of the new ID token to see
that it happened. The new session replaces the old one. Without the claim Iglu says that
the sign-in was not confirmed, and nothing changes.

## Changing the client ID

Another application in Entra cannot use the refresh tokens of the one before. So after you set
another `identity.entra_client_id` and restart Iglu, everybody's sessions and `iglu` command
sign-ins end within minutes, and people have a day to sign in again. Whoever has not done that
by then counts as gone: they are suspended, with their jobs and sites, until they sign in. So do
this at the start of a working day. Iglu does not notice leavers of that day by itself.

With another tenant (`identity.entra_tenant_id`) every account is a new one to Iglu.

## Conditional access

Iglu does not weaken your conditional access policies: Microsoft applies them before
Iglu sees anything. When a policy refuses a sign-in (device not compliant, location,
multi-factor authentication), the person sees "Your device or sign-in doesn't meet the
firm's access policy. Contact IT." with a **reference for IT**. That reference is
Microsoft's correlation ID: look it up in the Entra sign-in logs. Iglu logs it too, as
a `sign-in refused` warning.

## When sign-in fails

The sign-in page says only that sign-in did not complete. The reason is in Iglu's log
as a `sign-in refused` warning with the request ID. Common causes:

| Log reason | Likely cause |
|---|---|
| `entra: discovery: …` | Iglu cannot reach `login.microsoftonline.com`. Check outbound access and proxies. |
| `entra: groups: status …` | Microsoft Graph refused to list the person's groups. Check that the `User.Read` permission is granted. |
| `entra: profile: status …` or `entra: manager: status …` | Microsoft Graph did not answer when asked for the person's department or manager. A 403 for the manager alone does not stop a sign-in. |
| `entra: no Azure DevOps token` (warning, not a refused sign-in) | The `vso.code` permission is missing or not consented, so Azure DevOps repositories are not listed. AADSTS65001 means consent is missing. |
| `entra: redeem code: …` | Wrong or expired client secret, or the redirect URI does not match the registration. |
| `the id token is from another tenant` | The tenant ID setting is not your tenant. |
| `the provider sent no auth_time …` | The optional claim `auth_time` is not turned on for ID tokens, see [step 1](#1-register-the-application-in-entra). |
| `state does not match` | The person took more than ten minutes, or opened an old link. They should start again. |
| `AADSTS50105` on Microsoft's own page | [Assignment is required](#limit-who-may-sign-in) and the person is not assigned. |
