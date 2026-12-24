# Sign in with Keycloak

How to set up [sign-in with OpenID Connect](sign-in-oidc.md) with Keycloak. That guide
explains what each part does; this one says what to choose in Keycloak.

Written from the documentation of Keycloak 26.8 in December 2026. Nobody has tried Iglu with a
real Keycloak yet, so let **Test sign-in** decide before you put the button on the sign-in
page.

Keycloak can receive people by SCIM but does not send them, so there is no
[SCIM](scim.md) part here. Groups come from the sign-in, a leaver is out within 15 minutes, and Iglu does
not know who somebody's manager is.

## 1. Make the client

In the realm of your people, choose **Clients → Create client**.

| In Keycloak | Choose |
|---|---|
| Client type | **OpenID Connect** |
| Client authentication | **On** |
| Authentication flow | **Standard flow** only |
| Valid redirect URIs | `https://<your Iglu address>/auth/callback/oidc` |

The client secret is on the **Credentials** tab. Leave the client scopes that Keycloak adds as they
are. `offline_access` is among the optional ones, and everybody has the role for it from the start.

**Who may use it.** Keycloak lets everybody in the realm sign in to every client. To let in only
some people, give this client a sign-in flow of its own that [refuses whoever lacks a
role](https://www.keycloak.org/docs/latest/server_admin/#explicitly-denyallow-access-in-conditional-flows).

## 2. Groups

Keycloak sends no groups by itself. On the client's **Client scopes** tab, open its dedicated scope and
add the mapper [**Group Membership**](https://www.keycloak.org/admin-api/protocol-mappers):

| In Keycloak | Choose |
|---|---|
| Token Claim Name | `groups` |
| Full group path | On, as it is, where two groups in different places can have the same name. Then write them in Iglu with the path, for example `/iglu/admins`. Off for the plain name |
| Add to ID token | On |

## 3. What to enter in Iglu

| Setting | Value |
|---|---|
| Issuer | `https://<Keycloak address>/realms/<realm>` |
| Scopes | `openid`, `profile`, `email`, `offline_access` |
| Sign-in name claim | `preferred_username`: the Keycloak user name |

Two settings of the realm matter:

- **Edit username** must stay off (**Realm settings → Login**). Otherwise people could take the
  sign-in name of an admin.
- With `offline_access`, Keycloak gives an [*offline
  token*](https://www.keycloak.org/docs/latest/server_admin/#offline-access). It ends when nobody has used
  it for 30 days (**Offline Session Idle**). Iglu uses each one every 15 minutes, so leave that. Leave
  **Offline Session Max Limited** off too, or everybody is suspended 60 days after their last
  sign-in until they sign in again.

## 4. When somebody leaves

Disable or delete the person in Keycloak. The next check, within 15 minutes, suspends them in Iglu.
Ending only their Keycloak session does not, because the offline token goes on.
