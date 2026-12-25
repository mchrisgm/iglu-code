# Admin guide

How IT runs Iglu day to day: who may do what, what they can reach, and what to check. It
starts with five worked examples that cover most of the work, then lists every admin page.
To install Iglu first, follow the [README](../README.md#setup). For one person on a home server
there is [a page of its own](admin/home.md): groups, policies and roles are not needed there.

## How access works

- **People** sign in with Microsoft, GitHub or the firm's own OpenID Connect provider. Nobody is given anything by hand: what they
  get comes from the groups they are in.
- **Groups** hold people, and can sit under other groups. A member of a group also counts in
  every group above it.
- **Policies** are named sets of values, such as how many igloos a person may run. A *grant*
  policy adds; a *restrict* policy caps. A policy does nothing until it is on a group.
- Someone in several groups gets the best of every grant, then every restriction is applied,
  then their own [override](admin/policies.md#user-overrides) if they have one, and last the
  global ceilings in Settings. [The policy reference](policy-reference.md) says how each
  field combines.
- **Everyone** is the built-in group all people are in. It carries the policy `no-access`,
  so a person who is in no other group can sign in and do nothing.
- **Roles** are for admins, and separate from all of this: they say who may change Iglu
  itself. [Roles and permissions](roles-and-permissions.md) lists them.

Most changes on the admin pages go through [change approval](admin/change-approval.md): you
say why, Iglu shows who it affects, and a second person approves it before it applies. Iglu
asks you to sign in again if your last sign-in is more than ten minutes old.

## Worked examples

The names here are made up. Each example works in the demo too (`make demo`), where Carol
Clark is an admin. `make demo-fresh` shows Iglu as a new installation, with the setup wizard
half done.

### A new team

The rates desk needs igloos: up to three each, two running at once, 8 cores at most, made
from the Python template.

1. **Admin → Groups → New group.** Name it `Rates desk`, add its lead as an owner, and choose
   the group it sits under, such as `Trading`. Whatever `Trading` gives, the desk now has too.
2. On the group's page, choose **Link a group** and enter the object ID of the desk's Entra
   group. Whoever joins or leaves that group in Entra joins or leaves here. If there is no
   such group, use **Add people** and paste their sign-in names instead.
3. **Admin → Policies → New policy.** Call it `rates-igloos`, kind **grant**. Use **Add a
   field** for each of these, then **Create policy**:

   | Field | Value |
   |---|---|
   | Igloos per person | 3 |
   | Running igloos per person | 2 |
   | Cores per igloo | 8 |
   | Memory per igloo | 16384 (MB) |
   | Templates | `python-data` |

4. Back on the group's page, **Attach a policy** and pick `rates-igloos`.
5. Read **Effective settings** on the same page. It shows what a member now gets, and which
   policy each value came from.

If a value is lower than you set, a restrict policy on this group or one above it, or a
global ceiling, is capping it; the page names it. To cap the whole team instead of each
person, open the group's **Quotas** tab ([Groups](admin/groups.md#quotas)).

### One setting for one group

Contractors must not download files, and nothing else about them changes.

1. **Admin → Settings**, and search for `File download`.
2. Open **Per-group values** under it and choose **Add a value for a group**.
3. Pick `Contractors`, choose **off**, and save.

The other values are **approval**, where each download waits for someone's yes, and **on**.

Iglu makes a small policy named `Contractors · File download` and puts it on the group. That
is a *grant*, though, and grants add up: a contractor who is also in `Developers` still gets
what `Developers` gives. To make sure that no contractor can download whatever else they are
in, make a policy of kind **restrict** instead, with **File download** set to **off**, and
attach it to `Contractors`.

To check one person, open **Admin → Roles & admins → Check access**, or have them open their
**Profile**, where each setting says why it has the value it has.

### Packages from the firm's mirror

Igloos should install Python packages from the firm's Nexus, not from PyPI.

1. If the mirror's certificate comes from the firm's own CA, add it first in **Admin → CA
   bundles**.
2. **Admin → Package registries → New registry.** Choose the package manager **pip**, give the
   index address (`https://nexus.firm.example/repository/pypi/simple`), and pick the CA
   bundle. If it needs a sign-in, name the secret in the secrets store that holds it. Create it, then
   **Test connection**.
3. **Admin → Registry profiles → New profile.** Call it `Firm Python`, and choose the registry
   under pip. **Files this profile writes** shows the exact `pip.conf` igloos will get.
4. Add **Package profiles** with this profile to a policy on each group that should have it,
   or on `Everyone`.
5. Leave **Public registries** off, so that PyPI itself stays out of reach.

New igloos have it from their first start, and running ones within a few minutes. More in
[Package registries](admin/packages.md).

### A database the team may read

The rates desk may read the UAT trades database without asking, and the production one only
with its owner's approval, for 30 days at a time.

1. Put each database's read-only account in the secrets store, as [Data
   sources](admin/data-sources.md#credentials-for-igloos) describes. Use one account per
   source: the database only ever sees that account, so sharing one makes its own logs
   useless.
2. In Settings, make sure the databases' addresses are inside **Networks data sources may be
   in**. With nothing listed there, no database can be used.
3. **Admin → Data sources → New data source**, twice: `trades-uat` (environment **uat**) and
   `trades-prod` (environment **prod**). Give each at least one owner, who will decide the
   requests, and the name of its secret. **Test connection** on each.
4. In the policy on the group, add **Data access rules** and press **Add rule** twice. A part
   you leave at *Not set* adds no limit.

   | Part | First rule | Second rule |
   |---|---|---|
   | Sources | `slug:trades-uat` | `slug:trades-prod` |
   | Mode | `read` | `read` |
   | Sign-in | `service` | `service` |
   | Approval | `none` | `owner` |
   | Approval lasts | | 30 days |
   | Conditions → Only with network access | | `none`, `allowlist` |

   The condition keeps production data out of igloos that have open internet.
5. The desk can now attach `trades-uat` in the new-igloo dialog, and sees **Request access**
   beside `trades-prod`.

**Who has access** on the source's page lists everyone who can use it now, and how they came
to. Rules can also name sources by tag, environment or classification, such as
`tag:market-data`, and then cover new sources by themselves; a *restricted* source has to be
named by its slug.

### A quarterly access review

Every quarter, the owners of the trading groups confirm who still belongs.

1. **Admin → Access reviews → New review.** Name it, choose **Some groups**, and tick them.
2. **Who reviews:** the groups' owners. **How often:** quarterly.
3. **If nobody answers:** choose **Remove the access** if the firm's rules ask for it. The
   review then has to be due at least seven days after it starts.
4. **Start review**, or give a later start date.

Each owner gets a notice and finds their people under **Reviews** in the top bar, with when
each last signed in and last used an igloo, and what their igloos cost this quarter. Removals apply on the due date. Afterwards,
**Report to print** is the page to file for the auditors. More in [Access
reviews](admin/change-approval.md#access-reviews).

## Every admin page

The API itself is documented at `/api/docs` (also linked from **System status**). Only people
who hold an admin permission, signed in with their company account, can open it.

**Admin → Settings** and the role editor ask before you leave with changes you have not saved.

### People and access

| Guide | What it covers |
|---|---|
| [Sign in with Microsoft](admin/sign-in-microsoft.md) | The Entra app registration, conditional access, Azure DevOps |
| [Sign in with OpenID Connect](admin/sign-in-oidc.md) | Okta, authentik or another provider of the firm's own, claims, Test sign-in, making it the company sign-in, no Entra at all |
| [Okta](admin/sign-in-okta.md), [PingOne](admin/sign-in-pingone.md), [JumpCloud](admin/sign-in-jumpcloud.md), [OneLogin](admin/sign-in-onelogin.md), [authentik](admin/sign-in-authentik.md), [Keycloak](admin/sign-in-keycloak.md) | What to choose at each of these for sign-in and SCIM |
| [People and groups by SCIM](admin/scim.md) | Letting that provider push its people and groups to Iglu, tokens, what it needs to reach |
| [Sign in with GitHub](admin/sign-in-github.md) | The GitHub App and its permissions |
| [Groups](admin/groups.md) | Members, links, owners, pooled quotas |
| [Policies](admin/policies.md) | Policies, per-group values, overrides, access requests |
| [Roles and admins](admin/roles.md) | Admin roles, scopes, eligible roles, Check access |
| [Invitations](admin/invitations.md) | Setting people up before their first sign-in |
| [Offboarding](admin/offboarding.md) | When someone leaves, and merging two records of one person |
| [Information barriers](admin/barriers.md) | Keeping two sides of the firm apart |
| [Break-glass account](admin/break-glass.md) | Getting in when sign-in is down |

### What igloos get

| Guide | What it covers |
|---|---|
| [Template versions](admin/templates.md) | Building, scanning, retiring templates |
| [Team templates](admin/team-templates.md) | Letting people share the igloo they set up, what is removed from it, who approves it |
| [Language versions](admin/runtimes.md) | Which Python, Node or R versions igloos may use |
| [Workspace apps](admin/workspace-apps.md) | VS Code, JupyterLab, RStudio, the terminal |
| [Editor integrations](admin/editor-integrations.md) | What Iglu adds inside the editors |
| [Settings sync and dotfiles](admin/settings-sync.md) | A person's own editor and shell setup in each new igloo |
| [Package registries](admin/packages.md) | Mirrors, CA bundles, registry profiles |
| [Secrets](admin/secrets.md) | The secrets store (Azure Key Vault, HashiCorp Vault or OpenBao), and people's own secrets |
| [Data sources](admin/data-sources.md) | The catalogue, access, credentials, network drives |
| [Repository setup](admin/repo-setup.md) | Trusted repositories, `.iglu.yml`, setup steps |
| [Pull request igloos](admin/pr-environments.md) | Reviewing in an igloo, forks, cleaning up, webhooks |
| [Projects](admin/projects.md) | Projects, new repositories, naming rules |
| [Git credentials](admin/git-credentials.md) | How igloos clone and push |
| [Code quality](admin/code-quality.md) | Hooks and the firm's checks |
| [AI assistants](admin/ai-assistants.md) | Which AI providers igloos may reach |
| [Jobs](admin/jobs.md) | Commands and notebooks that run without a browser open, now or on a schedule |
| [Copying igloos](admin/copies.md) | Duplicating an igloo: who may, and what comes along |
| [Handing over igloos](admin/transfers.md) | Giving an igloo another owner: who may, what Iglu checks and what is removed |
| [Usage, rates and budgets](admin/usage.md) | What igloos cost, who pays, monthly budgets and the statement for finance |

### What may leave

| Guide | What it covers |
|---|---|
| [Igloo network](admin/network.md) | The firewall, the egress proxy, egress sets |
| [Download approval](admin/downloads.md) | Levels, checks, approvers |
| [Exporting and importing igloos](admin/exports.md) | A work folder as one file, whole igloos on a storage of their own, making a new igloo from one |
| [Secret scanning](admin/secret-scanning.md) | Catching secrets before they are committed |
| [Hosted sites](admin/hosting.md) | Sharing an app from an igloo inside the firm |
| [Sharing and support access](admin/sharing.md) | Reading a colleague's files, and looking into an igloo to help its owner |
| [Live collaboration](admin/collaboration.md) | Inviting people into a running igloo to watch or work along, the collaboration server, what guests can do |
| [The iglu command](admin/command-line.md) | An igloo's ports and sites on a person's own computer |
| [Iglu for AI assistants](admin/mcp.md) | People's own AI assistants working in Iglu as them: what you allow, how they connect, what is recorded |
| [Local editors over SSH](admin/local-editor.md) | VS Code and terminals on a person's own computer, connected to their igloos |

### Governance and records

| Guide | What it covers |
|---|---|
| [Change approval](admin/change-approval.md) | Two-person changes, history, rolling back, access reviews |
| [Configuration export](admin/config-export.md) | Moving and keeping Iglu's configuration |
| [Audit log](admin/audit.md) | Reading, verifying, exporting and archiving it |
| [Command audit](admin/command-audit.md) | Recording what is typed in igloos' terminals, or the desktops of Windows igloos: what it misses, who may read it |
| [Privacy and records](admin/privacy.md) | Retention, legal hold, requests from people about their data |
| [Tutorials](admin/tutorials.md) | Onboarding, required training, your own tutorials |
| [Writing tutorials](tutorial-authoring.md) | The tutorial format, events and targets |
| [Notifications](admin/notifications.md) | What Iglu tells people, and which they can turn off |

### Running it

| Guide | What it covers |
|---|---|
| [Installing](admin/installing.md) | The host, the environment file, the reverse proxy |
| [Iglu at home](admin/home.md) | One person on a home server: the first start in the browser, the passcode, features |
| [Upgrading](admin/upgrading.md) and [which versions work together](compatibility.md) | A new release, going back, agents and iglu-hostd, release channels |
| [Proxmox](admin/proxmox.md) | Connecting the cluster, how igloos are built and stopped |
| [Virtual machine igloos](admin/vm-igloos.md) | Allowing them, saving running programs, what differs from containers |
| [Windows igloos](admin/windows-igloos.md) | Licences, the desktop gateway, building the template, clipboard and files, recording |
| [Graphics cards](admin/gpu.md) | Preparing nodes, sharing, splitting or giving out cards, templates, driver updates |
| [Cluster](admin/cluster.md) | Nodes, placement, draining, failures |
| [iglu-hostd](admin/iglu-hostd.md) | The helper on each node |
| [Capacity](admin/capacity.md) | How much is admitted, and the queue |
| [Workspaces](admin/workspaces.md) | The workspace domain |
| [Operations](admin/operations.md) | Freezes, emergency stop, quarantine |
| [High availability](admin/high-availability.md) | Two or more Iglu servers, and what they share |
| [Igloo backups](admin/backups.md) and [platform backups](admin/platform-backups.md) | Backing up igloos, and Iglu itself |
| [Disaster recovery runbook](dr-runbook.md) | Bringing Iglu and its igloos back at a second site |
| [The archive](admin/archive.md) | Moving igloos saved for long to cheaper storage, resuming them, legal hold |
| [Encryption at rest](admin/storage-encryption.md) | What Iglu checks on the nodes, backups and its own folders, and how to set each up |
| [Encryption keys](admin/encryption-keys.md) and the [key register](../README.md#key-register) | Iglu's own keys and their rotation; who holds every key |
| [Live console](admin/live-console.md) and [platform logs](admin/logs.md) | What is happening now |
| [Alerts](admin/alerts.md) | What the anomaly rules notice, and dealing with it |
| [Metrics](admin/metrics.md) | Prometheus, Grafana and their alerts |
| [Status page](admin/status-page.md) | Telling people what is down or planned |
| [Installable app](admin/installable-app.md) | Iglu as an app from Chrome or Edge |
