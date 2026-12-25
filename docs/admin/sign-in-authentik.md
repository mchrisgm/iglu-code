# Sign in with authentik

How to set up [sign-in with OpenID Connect](sign-in-oidc.md) and [SCIM](scim.md) with
authentik, which you run yourself. Those two guides explain what each part does; this one says what
to choose in authentik.

Iglu's own checks run all of this against a real authentik 2026.11: signing in, being asked
to sign in again, the 15-minute check, people and groups by SCIM, and somebody leaving
(`make test-idp`).

## 1. Make the application and its provider

Under **Applications → Applications**, choose [**New
Application**](https://docs.goauthentik.io/add-secure-apps/providers/oauth2/create-oauth2-provider/) and the
provider type **OAuth2/OpenID**.

| In authentik | Choose |
|---|---|
| Client type | **Confidential** |
| Redirect URIs | **Strict**: `https://<your Iglu address>/auth/callback/oidc` |
| **Signing Key** | **A certificate, such as the self-signed one authentik comes with.** Without one, authentik signs with the client secret, and Iglu refuses that |
| Encryption Key | None. Iglu does not read encrypted tokens |
| Refresh token validity | `days=90` or more. It starts at 30 |
| Scopes | `openid`, `profile`, `email` and **`offline_access`**, which is not there from the start |
| Subject mode | **Based on the User's hashed ID**, as it is |
| Include claims in ID token | On, as it is |

Bind the groups that use Iglu to the application. If nothing is bound to it, everybody may use it.

People can change their own **name** in authentik from the start, but not their **user name**. Leave
**Allow users to change username** off under **System → Settings**: the user name is the sign-in name in
Iglu.

## 2. What to enter in Iglu

| Setting | Value |
|---|---|
| Issuer | `https://<authentik address>/application/o/<application slug>/`, **with** the slash at the end |
| Scopes | `openid`, `profile`, `email`, `offline_access` |
| Sign-in name claim | `preferred_username`: the authentik user name |
| Groups claim | `groups`: the names, which come with `profile` |

authentik says of every address that it is [not
verified](https://docs.goauthentik.io/add-secure-apps/providers/oauth2/#email-scope-verification), because
it cannot know better, so Iglu does not go by it. If your admins alone set addresses, make a
scope mapping for `email` of your own that sends `email_verified` as true, and choose it in the
provider in place of authentik's.

## 3. SCIM

Add a provider of the type **SCIM** under **Applications → Providers**:

| In authentik | Choose |
|---|---|
| URL | `https://<your Iglu address>/scim/v2` |
| Token | The token from Iglu |
| Compatibility mode | **Default** |
| Group filter | The groups Iglu uses. Without a filter, authentik sends all of them |

Then edit the application of step 1 and add this provider under [**Backchannel
Providers**](https://docs.goauthentik.io/add-secure-apps/providers/scim/create-scim-provider/). After that, open
the provider once more and save it: authentik then sends the people who are bound to the application at once,
and not only within the hour. It sends each change as it happens, and everything again every hour.

In Iglu, set **Match people by** to `external_id`: authentik sends the hashed user ID there, which is also
the `sub` of the sign-in.

authentik has no fields for department, job title or manager. If you keep them as attributes, a
[property mapping](https://docs.goauthentik.io/add-secure-apps/providers/scim/#attribute-mapping) can send them:

```python
ENTERPRISE = "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"
a = request.user.attributes
return {
    "schemas": [ENTERPRISE],
    "title": a.get("title", ""),
    ENTERPRISE: {"department": a.get("department", "")},
}
```

Choose it in the provider next to authentik's own user mapping, not instead of it.

## 4. When somebody leaves

Deactivate or delete the person in authentik, or take them out of the groups that are bound to the
application. With SCIM they are out within seconds, otherwise within 15 minutes.
