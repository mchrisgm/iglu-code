# Sign in with PingOne

How to set up [sign-in with OpenID Connect](sign-in-oidc.md) and [SCIM](scim.md) with PingOne.
Those two guides explain what each part does; this one says what to choose in PingOne.

Written from Ping Identity's documentation in December 2026. Nobody has tried Iglu with a real
PingOne environment yet, so let **Test sign-in** decide before you put the button on the sign-in
page.

## 1. Make the application

Under **Applications → Applications**, add an application of the kind **OIDC Web App**. On its
[**Configuration** tab](https://docs.pingidentity.com/pingone/applications/p1_edit_application_oidc.html):

| In PingOne | Choose |
|---|---|
| Response type | **Code** |
| Grant type | **Authorization Code** and **Refresh Token** |
| PKCE enforcement | **S256 required**, if you like. Iglu always uses it |
| Refresh token duration | 90 days or more. It starts at 30 |
| Refresh token rolling duration | As long as you can: 1,826 days at most. It starts at 180 |
| **Keep tokens valid after session ends** | **On** |
| Redirect URIs | `https://<your Iglu address>/auth/callback/oidc` |
| Token endpoint authentication method | **Client Secret Basic** |

**Keep tokens valid after session ends** matters most. Without it, PingOne refuses the refresh
token as soon as somebody signs out of PingOne or their session there ends, and Iglu
takes that for somebody who left. The rolling duration counts from the last sign-in, so whoever
has not signed in for longer is suspended until they do.

On the **Resources** tab, add the scopes `profile`, `email` and `offline_access`. On the **Access**
tab, choose the groups that use Iglu. Then turn the application on with its switch.

## 2. Claims

On the **Attribute Mappings** tab, add these. PingOne puts them in the ID token.

| Application attribute | PingOne attribute |
|---|---|
| `preferred_username` | **Username** |
| `email` | **Email Address** |
| `groups` | **Group IDs**, or **Group Names**. IDs are safer: see [Roles and groups](sign-in-oidc.md#roles-and-groups) |

## 3. What to enter in Iglu

| Setting | Value |
|---|---|
| Issuer | `https://auth.pingone.com/<environment ID>/as`, or the same at your own domain or region. The **Issuer** on the **Configuration** tab |
| Scopes | `openid`, `profile`, `email`, `offline_access` |
| Sign-in name claim | `preferred_username` |

## 4. SCIM

PingOne calls Iglu from the internet: see [What the provider needs to
reach](scim.md#what-the-provider-needs-to-reach). Under **Integrations → Provisioning**, add a
[connection of the kind **SCIM Outbound**](https://docs.pingidentity.com/pingone/integrations/p1_create_scim_connection.html):

| In PingOne | Choose |
|---|---|
| SCIM Base URL | `https://<your Iglu address>/scim/v2` |
| Users Resource, Groups Resource | `/Users` and `/Groups` |
| SCIM Version | 2.0 |
| Authentication Method | **OAuth 2 Bearer Token**, with the token from Iglu |
| Auth Type Header | **Bearer** |
| User Filter Expression | `userName Eq "%s"` |
| User Identifier | `userName` |
| Group Membership Handling | **Overwrite** |
| Users creation, updating, disabling, deprovisioning | All on |

Then add a rule for the connection with the people who use Iglu. In its attribute mapping, map
**User ID** to `externalId`, and set **Match people by** in Iglu to `external_id`. If **Test sign-in**
then does not find your record, choose `user_name`.

Pick Iglu's groups in the rule, on the **Directory** tab. Ping recommends
[at most 1,000 groups](https://docs.pingidentity.com/pingone/integrations/p1_provisioning_configuring_outbound_group_provisioning.html)
for a rule, and sends only its own groups, not those of an outside provider.
