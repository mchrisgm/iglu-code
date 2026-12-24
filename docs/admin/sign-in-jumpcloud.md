# Sign in with JumpCloud

How to set up [sign-in with OpenID Connect](sign-in-oidc.md) and [SCIM](scim.md) with
JumpCloud. Those two guides explain what each part does; this one says what to choose in
JumpCloud.

Written from JumpCloud's documentation in December 2026. Nobody has tried Iglu with a real
JumpCloud organisation yet, so let **Test sign-in** decide before you put the button on the
sign-in page.

## 1. Make the application

In the Admin Portal, under **Access → Applications**, choose **Add application**, then
**Custom application** with
[**OIDC**](https://jumpcloud.com/support/sso-with-oidc). On its **SSO** tab:

| In JumpCloud | Choose |
|---|---|
| Grant types | **Refresh Token**, next to the authorization code that is always on |
| Redirect URIs | `https://<your Iglu address>/auth/callback/oidc` |
| Client authentication type | **Client Secret Basic** |
| Login URL | `https://<your Iglu address>` |
| Subject claim | **JumpCloud User ID**, as it is |
| Refresh token lifetime | 129,600 minutes, which is 90 days and the most there is. It starts at 30 days |

JumpCloud shows the client secret once. Nobody may use the application until you give it to the
user groups that use Iglu.

## 2. Claims

Under **Attribute Mapping**, select the scopes **Email** and **Profile**, and add:

| Service provider attribute | JumpCloud attribute |
|---|---|
| `preferred_username` | `username` |

JumpCloud's **Profile** brings only the [first and last
name](https://jumpcloud.com/support/oidc-attributes-claims), so without this line Iglu does not
learn the sign-in name.

For groups, select **include group attribute** and call it `groups`. JumpCloud then sends the names
of the groups through which a person reaches the application.

## 3. What to enter in Iglu

| Setting | Value |
|---|---|
| Issuer | `https://oauth.id.jumpcloud.com/`, **with** the slash at the end. In the EU `https://oauth.id.eu.jumpcloud.com/`, in India `https://oauth.id.in.jumpcloud.com/` |
| Scopes | `openid`, `profile`, `email`, `offline_access` |
| Sign-in name claim | `preferred_username` |

All JumpCloud customers of a region share the issuer. Your client ID is what tells yours
apart, and the application lets in only your own people.

## 4. SCIM

JumpCloud calls Iglu from the internet: see [What the provider needs to
reach](scim.md#what-the-provider-needs-to-reach). Its guide to [custom SCIM
integrations](https://jumpcloud.com/support/provision-and-manage-users-and-groups-in-apps-using-custom-scim-identity-management-integration) puts them on a
SAML application or a **bookmark**, so make a bookmark for it. Give it to the same user groups. On
its **Provisioning** tab:

| In JumpCloud | Choose |
|---|---|
| Base URL | `https://<your Iglu address>/scim/v2` |
| Token | The token from Iglu |
| Test user email | An address that nobody has. JumpCloud makes a person and a group with it and deletes both |
| Enable management of User Groups | On |
| Passwords | Off |

Choose **Activate**, not **Save**: saving loses what you entered.

JumpCloud sends no `externalId`. In Iglu, set **Match people by** to `user_name`, and make sure that
people cannot change their own user name. Records find their accounts when people next sign in.
