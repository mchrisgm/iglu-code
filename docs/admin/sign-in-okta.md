# Sign in with Okta

How to set up [sign-in with OpenID Connect](sign-in-oidc.md) and [SCIM](scim.md) with Okta.
Those two guides explain what each part does; this one says what to choose in Okta.

Written from Okta's documentation in December 2026. Nobody has tried Iglu with a real Okta
organisation yet, so let **Test sign-in** decide before you put the button on the sign-in page.

## 1. Make the application

In the Admin Console, under **Applications and Resources → Applications**, choose
[**Create App Integration**](https://help.okta.com/en-us/content/topics/apps/apps_app_integration_wizard_oidc.htm),
then **OIDC - OpenID Connect** and **Web Application**.

| In Okta | Choose |
|---|---|
| Grant type | **Authorization Code** and **Refresh Token** |
| Sign-in redirect URIs | `https://<your Iglu address>/auth/callback/oidc` |
| Controlled access | **Limit access to selected groups**: the people who use Iglu |
| Client authentication | **Client secret** |
| Proof Key for Code Exchange | Required, if you like. Iglu always uses it |
| Require Demonstrating Proof of Possession (DPoP) | Off. Iglu does not send it |

## 2. Groups

Okta fails the whole sign-in when a groups claim matches more than 100 groups, so send
only Iglu's groups, or let SCIM bring them. For the claim, open the application's
[**Sign On** tab](https://developer.okta.com/docs/guides/customize-tokens-groups-claim/main/),
edit **OpenID Connect ID Token**, and set the groups claim filter to `groups`, **Starts with**,
`iglu-`. The filter finds groups made in Okta. Groups from Active Directory need an expression
instead.

## 3. What to enter in Iglu

| Setting | Value |
|---|---|
| Issuer | `https://<firm>.okta.com`, or your own Okta domain, without a slash at the end |
| Scopes | `openid`, `profile`, `email`, `offline_access`, and `groups` if you use the claim |
| Sign-in name claim | `preferred_username`: the Okta username |

This is Okta's *org authorization server*. A custom one works too: its issuer is
`https://<firm>.okta.com/oauth2/<id>`, and it needs an access policy that lets Iglu's
application in and keeps refresh tokens for 90 days or more.

Okta ends a refresh token that [nobody has used for seven
days](https://developer.okta.com/docs/guides/refresh-tokens/main/). Iglu uses each one every
15 minutes, so this matters only when Iglu itself was off for a week: people are then
suspended until they next sign in.

## 4. SCIM

Okta calls Iglu from the internet. If Iglu can be reached only inside the firm, either publish
`/scim/v2` as the [SCIM guide](scim.md#what-the-provider-needs-to-reach) says, or use Okta's
[provisioning agent](https://help.okta.com/en-us/content/topics/provisioning/opp/opp-architecture.htm).
Okta supports the agent only where its own consultants or a certified partner set it up, or with
its On-prem Connector.

Okta [does not offer SCIM](https://help.okta.com/en-us/content/topics/apps/apps_app_integration_wizard_scim.htm)
on an OpenID Connect application that was made as above. So make a second application for it, of
the kind **SWA**, and hide it from people:

1. On its **General** tab, set **Provisioning** to **SCIM**.
2. On **Provisioning → Integration**, enter:

   | In Okta | Choose |
   |---|---|
   | SCIM connector base URL | `https://<your Iglu address>/scim/v2` |
   | Unique identifier field for users | `userName` |
   | Supported provisioning actions | **Push New Users**, **Push Profile Updates**, **Push Groups**. Leave the import off |
   | Authentication Mode | **HTTP Header**, with the token from Iglu |

3. On **To App**, turn on creating, updating and deactivating users. Leave passwords off.
4. Assign the **same people** as in the first application, with the same user names, and add the
   groups under **Push Groups**.

In Iglu, set **Match people by** to `external_id`: Okta sends its own user ID there, which is also
the `sub` of the sign-in.
