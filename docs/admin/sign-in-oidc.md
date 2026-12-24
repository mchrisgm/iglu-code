# Sign in with OpenID Connect

How to let people sign in to Iglu with the firm's own sign-in service: Okta, PingOne,
JumpCloud, OneLogin, authentik, Keycloak, or any other that publishes an OpenID Connect
discovery document. Iglu calls it **OpenID Connect** in its settings and by the name you
give it everywhere else.

At first it is one more way in. Admin roles count only in a session of the **company
sign-in**, which is Microsoft until you [make this provider the company
sign-in](#make-it-the-company-sign-in). A firm that has no Microsoft Entra starts with it:
see [A new installation without Entra](#a-new-installation-without-entra).

What to choose at the provider itself is in a guide for each:

| Provider | People and groups by [SCIM](scim.md) | How far Iglu was tried with it |
|---|---|---|
| [authentik](sign-in-authentik.md) | Yes | Iglu's own checks run against a real one |
| [Okta](sign-in-okta.md) | Yes | Built to its documentation |
| [PingOne](sign-in-pingone.md) | Yes | Built to its documentation |
| [JumpCloud](sign-in-jumpcloud.md) | Yes | Built to its documentation |
| [OneLogin](sign-in-onelogin.md) | Yes | Built to its documentation |
| [Keycloak](sign-in-keycloak.md) | No: it does not send them | Built to its documentation |

## What you need

- The address people open Iglu at, over HTTPS, for example `https://iglu.firm.example`.
- Rights to register an application at the provider.
- An Iglu admin who can change settings (`settings.manage`).
- From the Iglu servers, HTTPS to the provider's host. Iglu follows no redirect to another
  host and goes to no other address than those in the discovery document.

## 1. Register Iglu at the provider

| Choice | Value |
|---|---|
| Kind of application | A web application with a client secret (a confidential client) |
| Flow | Authorization code, with PKCE (S256) if there is a choice |
| Redirect address | `https://<your Iglu address>/auth/callback/oidc`. **Admin → Settings → Identity & sessions** shows it ready to copy |
| Scopes | `openid`, `profile`, `email` and, where the provider has it, `offline_access` |
| Refresh tokens | On, lasting **90 days or more** |
| ID token signature | RS256, ES256, PS256 or EdDSA. Iglu refuses `none` and signatures made with the client secret (HS256) |
| Who may use it | The people who should be able to sign in to Iglu, and nobody else |

Iglu uses the refresh token every 15 minutes to see that the account is still good. When
the provider refuses it, Iglu suspends the person, and their next sign-in lifts that. An
expired token looks the same as somebody who left, so a lifetime shorter than a long
holiday suspends people who are only away.

## 2. Choose the claims

| What | Setting | Default |
|---|---|---|
| Sign-in name | `identity.oidc_login_claim` | `preferred_username` |
| Groups | `identity.oidc_groups_source` and `identity.oidc_groups_claim` | From `groups` |
| Department, job title, cost centre | `identity.oidc_department_claim`, `identity.oidc_job_title_claim`, `identity.oidc_cost_centre_claim` | Taken from nowhere |

- **The sign-in name must come from a field that people cannot edit themselves.** The admin
  account rule and invitations go by it. To check: sign in to the provider as an ordinary
  person, open your own profile, and see whether you can change the field.
- Iglu knows a person by the provider's issuer and their `sub`, never by name or email. An
  email counts only if the provider sends `email_verified` as true.
- Iglu reads the ID token first and asks the provider's userinfo address for what is not in it.
- Groups are names or IDs, compared exactly. Many providers leave groups out, or fail, when
  somebody has more than about 100. **Test sign-in** warns when the list looks cut short;
  send only the groups that Iglu uses, for example those that start with `iglu-`.

## 3. Set up Iglu

1. Put the client secret in Iglu's environment as `IGLU_OIDC_CLIENT_SECRET` and restart. It
   is never stored in the database or shown.
2. In **Admin → Settings → Identity & sessions**, under **OpenID Connect**, save the
   issuer, the client ID, the name people know the sign-in by, and the claims. The issuer
   is the `issuer` value of the discovery document at
   `<issuer>/.well-known/openid-configuration`, letter for letter, with or without the
   slash at the end.
3. Choose **Test sign-in**. You sign in at the provider, and Iglu shows what it sent: who
   you are, your groups, whether a refresh token came and worked, and whether asking you to
   sign in again gave a new time. The test signs nobody in and makes no account.
4. Once a test has passed with the settings as they are, add **oidc** to **Sign-in
   providers** (`identity.login_providers`). The button appears on the sign-in page at once.

`OIDC_NAME`, `OIDC_ISSUER` and `OIDC_CLIENT_ID` in the environment set the first three on
the first start only. Changes to these settings need a second approver where change
approval is on, and none needs a restart.

### Leave a provider off the sign-in page

A provider in **Link only** (`identity.link_only_providers`) has no button on the sign-in
page. People who are signed in link their account there on their **Profile**. This is how a
firm that signs in with Okta still reaches Azure DevOps with Microsoft accounts.

An account there is no way in. Before a provider leaves the sign-in page, Iglu lists the
people who have no other way in and asks: if you go on, they are suspended and signed out until
they can sign in again. The company sign-in always stays on the page.

## Roles and groups

- [Give a role](roles.md#giving-and-removing-roles-in-iglu) to **An OpenID Connect group**,
  or [link](groups.md#making-and-changing-a-group) one to an Iglu group. Write it exactly as
  the provider sends it; capital letters count.
- **Send group IDs if the provider can.** With names, somebody could make a new group with
  the name of one that was deleted, and its members would get what the old one had.
- Or let the provider [push its groups by SCIM](scim.md#take-groups-from-scim). They then
  change at once, and a renamed group keeps what it had.
- Such a role counts only while this provider is the company sign-in. Until then it is
  marked **Not in use**, so you can prepare everything first. In the same way, roles of
  Entra groups are kept but not in use afterwards.

## Make it the company sign-in

The company sign-in says who works at the firm. Admin roles and group ownership count only
when people sign in with it, departments, cost centres and managers come from it, and
whoever loses their account there is suspended. Exactly one provider is the company sign-in,
and GitHub cannot be.

Prepare in this order, signed in as an admin with Microsoft:

1. Set the provider up as above, on the sign-in page.
2. Give the `admin` role to a group at the provider, and the other roles your admins use.
   Do this **before** you link your own account: nobody can give a role to a group that they
   are in themselves. If you have linked it already, another admin gives the role.
3. Link your account there on your **Profile**, and have at least one other admin do the
   same.
4. Run **Test sign-in** with that account.

**Admin → Settings → Identity & sessions → Company sign-in** then shows what is done and
what is missing:

- people can sign in with the provider;
- your own account there is linked, and Test sign-in passed with it;
- the provider says when people signed in, and its refresh token works. In place of the refresh token, it
  can [send its people by SCIM](scim.md), you among them;
- at least `MIN_ADMINS` people would hold the admin role, and you could still change settings.

**What the change would do** lists the people who lose roles, the role assignments and group
links that stop counting, and the people who have no account at the provider yet. Without
SCIM it also lists the download, data and review rules that name only the line manager. A sign-in
does not say who somebody's manager is, so nobody could act on them. Turn on SCIM, or name
somebody else in them too.

![What is done and what the change would do](../screenshots/company-sign-in-desktop.png)

Afterwards the same place goes on naming those rules, until SCIM is on or somebody else can act on them.

![Rules that nobody can act on without SCIM](../screenshots/company-sign-in-managers-desktop.png)

**Make … the company sign-in** needs a sign-in from the last few minutes, and a second
approver where change approval is on. Iglu checks everything again when it takes effect, tells
everyone who manages roles, and signs out every admin. Other people stay signed in, and
people without an account at the new provider keep signing in with Microsoft, without admin
rights, for as long as it is on the sign-in page.

Changing back is the same change the other way round.

## When nobody can sign in as an admin

On the Iglu host, with the server's `IGLU_DATABASE_URL` and `IGLU_ENC_KEYS`:

```sh
iglu-admin company-provider microsoft
```

This makes Microsoft the company sign-in again (`oidc` for the other direction) and puts it on the
sign-in page. It asks for none of the conditions above, so it works when nobody is left. It is
in the audit log as `identity.company_change`, everyone who manages roles is told, and every
admin is signed out. Running servers follow at once.

If only the provider is down, use the [break-glass account](break-glass.md) instead. Changing the
**issuer** of the company sign-in also needs it, because that ends every admin's account.

## A new installation without Entra

```sh
COMPANY_PROVIDER=oidc
LOGIN_PROVIDERS=oidc,github
OIDC_NAME=Okta
OIDC_ISSUER=https://firm.okta.com
OIDC_CLIENT_ID=<client ID>
IGLU_OIDC_CLIENT_SECRET=<client secret>
ROLE_MAP=admin=oidc:iglu-admins
```

Leave every `ENTRA_*` variable out. The button is on the sign-in page from the first start.
`ROLE_MAP` gives roles to groups at the provider, as `role=oidc:<group>`.

To start with one person instead, put their `sub` on the emergency admin list:

1. Start Iglu without the list. Sign in, and copy **Subject ID** from your **Profile**. Some providers
   show it in their own admin pages too, as the user's ID.
2. Set `IGLU_BOOTSTRAP_ADMIN_UPNS=oidc:<subject ID>`, letter for letter, and restart.
3. Give the admin role to a group or to two people, take the variable out, and restart.

Nothing in Iglu then calls Microsoft, and igloos no longer reach Microsoft's hosts by themselves
([Igloo network](network.md)). Three things stay away, because only Microsoft offers them:

- **Azure DevOps** repositories. GitHub works as always.
- **Data sources that take only an Entra token** ([Data sources](data-sources.md)).
- **Azure Key Vault**, unless you give Iglu an Entra service identity for it. [HashiCorp Vault or
  OpenBao](secrets.md#hashicorp-vault-or-openbao) does the same.

To have Azure DevOps or Entra tokens later, set Microsoft up as a [link-only
provider](#leave-a-provider-off-the-sign-in-page). To see Iglu this way first, run `make demo-oidc`.

**Admin → Setup** marks sign-in as done once **Test sign-in** has passed and shown a refresh token
that works, or once the provider sends its people by [SCIM](scim.md).

## What the test tells you

| It says | What to do |
|---|---|
| No refresh token | Allow refresh tokens or `offline_access` for the application, and ask for that scope. Without one, Iglu does not notice when somebody leaves, unless the provider [sends its people by SCIM](scim.md) |
| The refresh token did not work | See the reason next to it. Some providers need the refresh token grant switched on apart |
| It did not sign you in again | The provider sent no `auth_time` from now, so people who use it cannot confirm it is them before a change by an admin. Look for a setting about `max_age`, or send `auth_time` in the ID token |
| The group list may be cut short | Send fewer groups, as above |

## Changing to another provider

Two providers can use the same `sub` for different people. So while people have accounts at
the issuer that is set, a new one is refused until an admin confirms that it is another
provider. Confirming disables the accounts at the old one and ends the sessions and `iglu`
command sign-ins that rest on them. Nobody is suspended for it: whoever also has Microsoft or
GitHub keeps that, and links the new account on their profile. Test again afterwards.

## Changing the client ID

A provider gives its refresh tokens to one client ID, and refuses them to another one with the
same answer as for somebody who left. So when you set another client ID, for example of a new
application at the same provider, Iglu asks you to confirm that everybody else is signed out.
You stay signed in, so that you can put a wrong ID right. Test again afterwards.

People then have a day to sign in again, and so do you. Iglu does not notice leavers of that
day by itself, except through [SCIM](scim.md). Whoever has not signed in by then counts as gone:
they are suspended, with their jobs and sites, until they sign in. So do this at the start of
a working day, and not before a weekend.

Check first that the new application sends the same `sub` for the same person. With some
providers it depends on the application. Then every account is a new one to Iglu, as with
another provider.

## When sign-in fails

People see that the provider refused them, or cannot be reached, and a **reference**. It is the
request ID in Iglu's log (`request_id`), next to the reason:

| Log reason | Likely cause |
|---|---|
| `openid: discovery: …` | Iglu cannot read the provider's discovery document: a wrong issuer, or no way out through the firewall |
| `openid: issuer: …` | The issuer is spelt differently from what the provider calls itself |
| `openid: token: … invalid_client` | Wrong client ID or client secret |
| `openid: login_claim: …` | The provider does not send the claim that is set as the sign-in name |
| `openid: keys: …` or `openid: signature: …` | The token is signed with a key the provider does not publish, or in a way Iglu refuses |
| `openid: expired: …` | The clocks of the two servers differ |
| `provider returned an error: access_denied` | The person may not use the application at the provider |
| `the provider sent no auth_time from the last few minutes` | See "It did not sign you in again" above |
| `state does not match` | The person took more than ten minutes, or opened an old link. They should start again |

Iglu writes the provider's error codes in its log only when the standards define them, and never
its free text. While `oidc` is one of the sign-in providers, the readiness check and the status
page say when its signing keys cannot be read.

## Good to know

- With [SCIM](scim.md) from the same provider, leavers are out within seconds, a renamed group keeps
  its roles, and managers are known.
- An account here opens no repositories: people link Microsoft for Azure DevOps and GitHub for
  GitHub on their profile.
- `make demo` has a made-up provider with everybody who also has a Microsoft account. Its picker
  can leave out the refresh token or the sign-in time, or send too many groups. Its groups are
  names such as `iglu-admin` and `iglu-helpdesk`, so you can try the change of the company sign-in there.
