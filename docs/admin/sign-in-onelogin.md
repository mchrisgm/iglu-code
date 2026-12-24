# Sign in with OneLogin

How to set up [sign-in with OpenID Connect](sign-in-oidc.md) and [SCIM](scim.md) with
OneLogin. Those two guides explain what each part does; this one says what to choose in
OneLogin.

Written from OneLogin's documentation in December 2026. Nobody has tried Iglu with a real
OneLogin account yet, so let **Test sign-in** decide before you put the button on the
sign-in page.

OneLogin needs **two applications**: one for the sign-in and one for SCIM.

## 1. Make the application for the sign-in

Under **Applications**, add the application [**OpenId Connect
(OIDC)**](https://developers.onelogin.com/openid-connect/connect-to-onelogin).

| In OneLogin | Choose |
|---|---|
| Redirect URIs | `https://<your Iglu address>/auth/callback/oidc` |
| Application type | **Web** |
| Token endpoint | **Basic** |
| Refresh token timeout | 90 days or more, in minutes: 129,600. [Without a value](https://developers.onelogin.com/openid-connect/api/authorization-code-grant) OneLogin gives no refresh token |

Give the application to the roles that use Iglu.

## 2. Groups

On the **Parameters** tab, open **Groups**. Set the default to **User Roles** and the field beside it
to [**Semicolon Delimited input (Multi-value
output)**](https://developers.onelogin.com/openid-connect/scopes). OneLogin then sends a person's
roles as their groups, by name.

## 3. What to enter in Iglu

| Setting | Value |
|---|---|
| Issuer | `https://<firm>.onelogin.com/oidc/2` |
| Scopes | `openid`, `profile`, `email`, `groups`. **Take `offline_access` out**: OneLogin [refuses the sign-in](https://developers.onelogin.com/openid-connect/api/authorization-code) with it, and gives the refresh token without it |
| Sign-in name claim | `preferred_username`: the OneLogin user name |

## 4. SCIM

OneLogin calls Iglu from the internet: see [What the provider needs to
reach](scim.md#what-the-provider-needs-to-reach). Add the application [**SCIM Provisioner with SAML
(Enterprise Schema)**](https://developers.onelogin.com/scim/create-app), hide it from people,
and give it to the same roles. On its **Configuration** tab:

| In OneLogin | Choose |
|---|---|
| SCIM Base URL | `https://<your Iglu address>/scim/v2` |
| SCIM Bearer Token | The token from Iglu |
| SCIM JSON Template | The one below |

```json
{
  "schemas": [
    "urn:ietf:params:scim:schemas:core:2.0:User",
    "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"
  ],
  "userName": "{$parameters.scimusername}",
  "externalId": "{$user.id}",
  "name": {
    "givenName": "{$user.firstname}",
    "familyName": "{$user.lastname}",
    "formatted": "{$user.display_name}"
  },
  "emails": [{ "value": "{$user.email}", "type": "work", "primary": true }],
  "title": "{$parameters.title}",
  "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User": {
    "department": "{$parameters.department}"
  }
}
```

OneLogin's own template has the older names of SCIM 1.0, which Iglu does not read, and it leaves the
user's ID out.

1. On **Parameters**, set `scimusername` to the user name, the same one people sign in with.
2. Choose **Enable** on **Configuration**, and turn on provisioning on the **Provisioning** tab. For a
   deleted user, choose to delete or to suspend them in Iglu. Both are fine.
3. For groups, make a [rule](https://developers.onelogin.com/scim/create-app) that sets the
   groups in the application from the roles, and choose **Include in User Provisioning** for the
   **Groups** parameter.

In Iglu, set **Match people by** to `external_id`: the template sends the OneLogin user ID there, which is
also the `sub` of the sign-in. If **Test sign-in** then does not find your record, choose
`user_name`.
