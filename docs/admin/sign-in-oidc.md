# Sign in with OpenID Connect

How to let people sign in to Iglu with the firm's own sign-in service: Okta, PingOne,
JumpCloud, OneLogin, authentik, Keycloak, or any other that publishes an OpenID Connect
discovery document. Iglu calls it **OpenID Connect** in its settings and by the name you
give it everywhere else.

Admin roles still count only in a session of the company sign-in
(`identity.company_provider`), which is Microsoft for now.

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
| Redirect address | `https://<your Iglu address>/auth/callback/oidc`. **Admin → Settings → Identity and sessions** shows it ready to copy |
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
2. In **Admin → Settings → Identity and sessions**, under **OpenID Connect**, save the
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

## What the test tells you

| It says | What to do |
|---|---|
| No refresh token | Allow refresh tokens or `offline_access` for the application, and ask for that scope. Without one, Iglu does not notice when somebody leaves |
| The refresh token did not work | See the reason next to it. Some providers need the refresh token grant switched on apart |
| It did not sign you in again | The provider sent no `auth_time` from now, so people who use it cannot confirm it is them before a change by an admin. Look for a setting about `max_age`, or send `auth_time` in the ID token |
| The group list may be cut short | Send fewer groups, as above |

## Changing to another provider

Two providers can use the same `sub` for different people. So while people have accounts at
the issuer that is set, a new one is refused until an admin confirms that it is another
provider. Confirming disables the accounts at the old one and ends the sessions and `iglu`
command sign-ins that rest on them. Nobody is suspended for it: whoever also has Microsoft or
GitHub keeps that, and links the new account on their profile. Test again afterwards.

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

- An account here opens no repositories: people link Microsoft for Azure DevOps and GitHub for
  GitHub on their profile.
- `make demo` has a made-up provider with everybody who also has a Microsoft account. Its picker
  can leave out the refresh token or the sign-in time, or send too many groups.
