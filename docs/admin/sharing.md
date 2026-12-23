# Sharing and support access

Two ways to look into someone else's igloo: its owner shares its files with a colleague, or support
staff look in to help. Both use the same read-only viewer. To work in one together, there is
[live collaboration](collaboration.md).

## Sharing files read only

An owner shares from the **Sharing** card on their igloo's page. The other person finds the igloo under
**Shared with me** and needs no policy of their own, only to be able to sign in.

Nobody can share until a policy allows it. The fields are under **Igloos & resources → Sharing**:

| Policy field | What it does | Where nothing is set |
|---|---|---|
| `sharing.share_view` | Whether the person may share | No |
| `sharing.share_scope` | `same_group`: people in one of the owner's groups. `any_user`: everyone who uses Iglu | `same_group` |
| `sharing.share_max_days` | The longest share, in days. A share lasts 7 days unless the owner chooses otherwise | 7 |

Someone who is only in the group *Everyone* with the owner is not in the same group. An igloo can be
shared with 50 people at a time.

A share ends on its date, or when the owner stops it or either person is suspended. It is checked
again each time something is opened, so it also stops working when:

- the owner's policies no longer allow it,
- the two people no longer have a group in common, where that is asked, or
- an [information barrier](barriers.md) comes between them. The attempt is recorded like any other.

### What the viewer shows

- The files of the work folder (`~/work`) and the last 20 commits of each repository in it, while the
  igloo runs. Links are not followed.
- The first 2 MB of a text file. Other files show their size and date only.
- No downloads, and nothing can be changed or run. What a person can read they can still copy, so
  share data only with people who may have it.

Never shown: `.git` folders, names that begin with `.env`, and names on the list **Files never shared**
(`sharing.deny_globs`, under **Settings → Files & downloads**, first set from `SHARE_DENY_GLOBS`). It begins with
keys, certificates and the credential files of common tools. The list goes by name: a password in
`notes.md` is shown. [Secret scanning](secret-scanning.md) helps keep those out of files.

Igloo secrets are kept in memory outside the work folder, so the viewer cannot reach them.

### Saved igloos

The viewer says "The owner must start the igloo to share files." Turn on **Opening a share starts the
igloo** (`sharing.share_starts_igloo`, first set from `SHARE_STARTS_IGLOO`) to have a visit start it
instead. The start counts against the owner's limits and costs, and the capacity rules hold.

## Support access

Open an igloo in the [live console](live-console.md) and choose **Support access**. Give a reason of at least 10
characters and how long it lasts, 2 hours at most. A recent sign-in is asked for.

| Access | Who may ask | Starts |
|---|---|---|
| Its files, read only | Holders of `igloos.support_access` (helpdesk and admins), for owners within their role's reach | At once |
| Its workspace | People with the admin role for the whole organisation | When a second admin approves it, even where [change approval](change-approval.md) is off |

- The owner gets a notice with the name and the reason. They cannot turn this kind off.
- **Security investigation** leaves the owner out. It needs `forensics.export` as well, which security staff
  and admins have. For the workspace it is refused when the owner can read change requests, or
  could switch on a role that can, because they would find it there: use the files, which need no
  approval. The live console never shows people who else is in their own igloo. An editor or terminal opened in
  the workspace is still a program there, which the owner can find when they list what runs. Looking at files
  opens no program in the igloo.
- The time runs from the approval. The person ends it early with **End support access**, and it ends by
  itself when they lose the role or a barrier comes between them.
- An igloo in quarantine has [a viewer of its own](operations.md) for security.

In the workspace the person has the owner's apps and can change files, but cannot download any and cannot
open the owner's ports. Open windows close within half a minute of the end. VS Code and the terminal are their own, so where
[command audit](command-audit.md) is on, what they type there is recorded under their name. JupyterLab and RStudio run as the
owner. Commands in RStudio's terminal are recorded under the owner's name, and support staff have no terminals in JupyterLab.

## What is recorded

| Event | When |
|---|---|
| `share.create`, `share.revoke` | An igloo is shared, and the share ends |
| `share.view`, `support_access.view` | Someone opens a file, with its path. No record, no file |
| `support_access.start`, `support_access.end` | Support access begins, with its reason, and ends |
| `igloo.open`, `igloo.app.session_start`, `igloo.app.session_end` | Support staff open an app, under their own name |

Browsing folders and commits is not recorded. [Audit events](../audit-events.md) lists every detail.
Neither shares nor sessions are kept once they end; the audit log is the history.
