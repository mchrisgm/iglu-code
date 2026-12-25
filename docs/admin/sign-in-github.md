# Sign in with GitHub

How to let people sign in to Iglu with GitHub. Iglu signs people in through your
firm's **GitHub App** (the same app it will later use to reach repositories), and lets
in only active members of the GitHub organisations you list.

## What you need

- The address people will open Iglu at, over HTTPS, for example
  `https://iglu.firm.example`.
- Owner access to the firm's GitHub organisation, to register and install an app.

Your organisation should **require two-factor authentication** and, where you have it,
**SAML single sign-on**. Iglu relies on GitHub for both; it cannot add them itself.

## 1. Register the GitHub App

Follow GitHub's guide to
[register a GitHub App](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/registering-a-github-app)
under your organisation, with these choices:

| Choice | Value |
|---|---|
| Callback URL | `https://<your Iglu address>/auth/callback/github` |
| Organisation permissions | **Members: Read-only** |
| Repository permissions | **Contents: Read-only** (Metadata: Read-only comes with it); **Administration: Read and write** if people may create repositories from projects, or Iglu protects their branches; **Pull requests**, **Checks** and **Commit statuses: Read-only** for [pull request igloos](pr-environments.md) |
| Where can this app be installed? | Only on this account |
| Expire user authorization tokens (Optional features) | On, which is GitHub's default |

Then generate a **client secret**, note the **Client ID** (not the App ID), and
**install the app** on each organisation whose members may sign in. Iglu asks GitHub
about a person's membership as that person, and GitHub answers only for organisations
the app is installed on.

The same installations decide which repositories people can pick when they clone into
an igloo: Iglu lists, as the person, the repositories they can see on organisations
the app is installed on and that `identity.github_orgs` allows, then narrows them with
the `source.repo_allow_patterns` policy setting.

When a policy turns on `projects.create_repos`, Iglu creates repositories as the
person, with their own user token: `POST /orgs/{org}/repos`, or
`POST /repos/{template_owner}/{template_repo}/generate` for a template repository,
then `PUT /orgs/{org}/teams/{team}/repos/{org}/{repo}` when the location names a
team. GitHub's REST reference lists **Administration: write** (or Repository
creation: write) for creating an organisation repository and Administration: write
for adding a team, so the app needs Administration: Read and write. GitHub still
decides whether the person may create repositories in the organisation.

GitHub then issues tokens that expire, each with a refresh token. Iglu stores the
refresh token encrypted ([Encryption keys](encryption-keys.md)) and asks for expiring
tokens even if the option above is off.

## 2. Configure Iglu

Set these where Iglu's environment is defined, then start (or restart) Iglu:

| Variable | Value |
|---|---|
| `IGLU_BASE_URL` | The address people open Iglu at. It must match the callback URL above. |
| `IGLU_GITHUB_CLIENT_SECRET` | The client secret. It stays in the environment and is never stored in the database or shown. |
| `GITHUB_CLIENT_ID` | The app's client ID. |
| `GITHUB_ORGS` | Your organisations, comma-separated, for example `firm,firm-ds`. |

`GITHUB_CLIENT_ID` and `GITHUB_ORGS` set the `identity.github_client_id` and
`identity.github_orgs` settings on first start only. After that the stored settings
win; changing them needs a restart.

On start, the log says one of:

- `GitHub sign-in is on`, with the organisations and the callback URL Iglu will use;
- `GitHub sign-in is off: its configuration is incomplete`, naming what is missing;
- `GitHub sign-in is off: it is not configured`.

The sign-in page shows **Sign in with GitHub** only when it is on and
`identity.login_providers` includes `github`.

## Protect branches of new repositories

A [branch protection profile](projects.md#branch-protection) is put on by the app itself,
so Iglu needs one of its private keys. Skip this if no repository location names a profile.

1. Give the app **Administration: Read and write** and **Contents: Read-only** (above), and
   accept the new permission on each installation if the app was already installed.
2. On the app's page, under **Private keys**, generate a key. GitHub downloads a `.pem`
   file and keeps no copy.
3. Give Iglu the key in one of two ways:
   - **The secrets store**: store the file's contents as a secret, and enter the secret's name in
     **Admin → Settings → Source control → GitHub App private key**. To change the key,
     store a new version of the secret. No restart is needed.
   - **A file** on the Iglu host that only Iglu's account can read, named in
     `IGLU_GITHUB_APP_KEY_FILE`. Iglu does not start if it cannot read the key.

For each repository Iglu asks GitHub for a token that lasts an hour, covers that one
repository and may only manage its settings and read its contents. Then it makes a
ruleset named **Iglu branch protection**. Rulesets on private repositories
need a paid GitHub plan; on a plan without them GitHub refuses, and the project page shows
the reason with **Retry**.

## What Iglu checks

At every sign-in Iglu asks GitHub whether the person is an **active** member of one of
the listed organisations. Someone who is not a member, has only been invited, or whose
organisation blocks the app is refused and sees "Your account doesn't have access to
Iglu. Contact IT if you need it." The refusal is in Iglu's log as a `sign-in refused`
warning with their GitHub login and numeric ID.

At every sign-in, and every 15 minutes after, Iglu also reads the person's **teams**
in the listed organisations (teams elsewhere are ignored) and keeps them with the
account, by team ID. If the teams cannot be read, the sign-in fails with "Sign-in
didn't complete. Try again."; between sign-ins the last list is kept until GitHub
answers again.

People are identified by their numeric GitHub user ID, never by login name: a renamed
account stays the same person, and a login someone else takes over does not become
them.

Membership is checked again every 15 minutes while the person is away or working; see
[When someone leaves](offboarding.md).

If GitHub cannot be reached or answers with an error, the sign-in fails with "Sign-in
didn't complete. Try again." A GitHub outage is never treated as a refusal.

## Changing the client ID

Another GitHub App cannot use the refresh tokens of the one before. So after you set another
`identity.github_client_id` and restart Iglu, the sessions of people who signed in with GitHub
end, and everybody with a linked GitHub account has a day to sign in with it once more. After
that Iglu switches the account off until they do. People who have no other account are
suspended until then, with their jobs and sites.

## When sign-in fails

| Log reason | Likely cause |
|---|---|
| `github: redeem code: …` | Wrong client secret or client ID, or the callback URL does not match the app's. |
| `… is not an active member of an allowed organisation` | The person is not an active member, or the app is not installed on that organisation, or it lacks **Members: Read-only**. |
| `github: teams: status …` | GitHub would not list the person's teams. Check that the app is installed on the organisation with **Members: Read-only**, then [githubstatus.com](https://www.githubstatus.com). |
| `github: membership of "…": status …` | GitHub returned an unexpected error. Try again; check [githubstatus.com](https://www.githubstatus.com). |
| `state does not match` | The person took more than ten minutes, or opened an old link. They should start again. |

## Good to know

- To give people access through a GitHub team, link the team to an Iglu group
  ([Groups](groups.md)).
- Iglu talks to github.com. GitHub Enterprise Server is not supported.
