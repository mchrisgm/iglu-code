# Projects and new repositories

A **project** groups the repositories, igloos and sites that belong to one piece of
work (spec §10.1). People see their projects, and those shared with them, under
**Projects** in the top bar. From there they can make a project with a new repository
that Iglu creates at GitHub or Azure DevOps, named by the firm's rules and started from
a template.

What people may do comes from their policies (category *Projects and repositories*):

| Field | What it allows |
|---|---|
| `projects.enabled` | Making projects at all |
| `projects.max_projects` | Open (not archived) projects a person may own |
| `projects.create_repos` | Asking Iglu to create a repository at the provider |
| `projects.repo_locations` | Where those repositories may be made |
| `projects.naming_rules` | The naming rules people may choose; the first is the default |
| `projects.repo_templates` | The starters people may begin from |
| `projects.allowed_visibility` | `private`, or `internal` as well |
| `projects.collaborators` | Sharing a project with other people |
| `source.git_push` | Needed for starters: the first igloo pushes the starter's commit |

The four catalogues below live under **Admin**. Anyone with `policies.read` can read
them, so policy editors can choose entries. Changing them needs
`catalog.projects.manage` and a recent sign-in. Changes go through change approval
(four-eyes) when it is on, appear on each object's **History** tab, are audited as
`naming_rule.*`, `repo_location.*`, `branch_protection_profile.*` and `repo_template.*`,
and travel in configuration bundles ([Configuration export](config-export.md)).

## Naming rules

**Admin → Naming rules** (`/api/admin/naming-rules`). A rule makes a name from a
template and checks names people type. It applies to repositories, projects, igloos or
sites.

- **Template**: tokens `{project}`, `{name}`, `{user}`, `{group}`, `{costcentre}`,
  `{yyyy}`, `{yy}`, `{mm}` and `{seq}` (`{seq:3}` pads to three digits), with filters
  `|lower`, `|upper`, `|kebab`, `|snake`, `|trunc:N` and `|ascii`. For example
  `{group|kebab}-{project|kebab}` or `quant-{yyyy}-{project|kebab|trunc:30}`.
  `{group}` is the person's first group, counting groups they hold through an Entra or
  GitHub link.
- **Allowed pattern**, **shortest** and **longest**, **letter case** and **reserved
  words** check the result. Each provider's own rules for repository names are checked
  as well.
- **Must be unique** within the provider organisation, or across all of Iglu: every
  repository any project has linked or had made. That tells a person such a name is in
  use, whoever's project it is.
- `{seq}` is the next free number. When a name is taken and the template has no `{seq}`,
  Iglu offers the next free name, joined with the rule's **separator** (`name-2`). It
  tries at most 100 names.
- **People may change the name**: *locked* uses the generated name as it is;
  *editable within the rule* lets people change it, keeping the template's fixed start
  (for `quant-{project}`, `quant-`).

While you edit a rule, the **Example** box renders it for a project name and a person
you pick, and shows what breaks the rule. The same check runs for everyone through
`POST /api/naming/preview`.

**Igloo names** follow the rules a policy lists in `igloos.naming_rule`, and **project
names** the project rules among `projects.naming_rules`. A name must follow one of them,
with locked and editable meaning what they do for
[site names](hosting.md). The new-igloo dialog suggests a name from the first rule.
Practice igloos and names that already exist are exempt; with no rule any valid name
will do.

A rule that a policy names cannot be deleted. Remove it from those policies first.

## Repository locations

**Admin → Repository locations** (`/api/admin/repo-locations`). Where new repositories
are made: a GitHub organisation, or an Azure DevOps organisation and project. A
location also holds the visibilities people may pick and the one chosen first, the
default branch, the [branch protection](#branch-protection) new repositories get, and,
for GitHub, a team added to every new repository. A location that is turned off stays in policies but takes no new repositories.

Iglu creates the repository **as the person**, with the token from their own sign-in,
so the provider's permissions still apply. Someone who has not signed in with that
provider is asked to sign in from their Profile first; someone the provider refuses is
told to ask its admins.

## Branch protection

**Admin → Branch protection** (`/api/admin/branch-protection-profiles`). A profile says
what a new repository's default branch asks for. A repository location names the profile
its new repositories get, so a location without one protects nothing.

| Rule | On GitHub | On Azure DevOps |
|---|---|---|
| Require pull requests, with 0 to 6 approvals | A ruleset rule; a push to the pull request takes earlier approvals away | The minimum-reviewers policy, reset by each push. It counts to one at least: with 0 approvals, the author's own is enough |
| Block force pushes | A ruleset rule | Follows from pull requests or checks, because a branch with a required policy refuses every direct push. A profile with this rule alone cannot be used there |
| Checks that must pass | The names of the jobs, such as `checks` for the [firm's code-quality workflow](code-quality.md#pull-request-checks) | A status policy for each `genre/name` that something posts on the pull request |

A required check that never runs blocks every pull request, so name only checks that each
new repository runs. An Azure DevOps **build validation** policy needs a pipeline that
exists, which a new repository does not have: add it in Azure DevOps once the
pipeline is there.

**When it happens.** A protected branch refuses the first commit, so Iglu waits for it:
the starter's commit, or the first push to a repository without a starter. It looks every
15 seconds after a starter's commit. For an empty repository it looks less often the longer the
first push takes, up to once a day. The project page shows the step.

**Whose identity.** Iglu uses the firm's own identity at the provider, set up once.
Without one it leaves the branch open, says so on the project page and on **Admin →
Branch protection**, and records `project.protection_skip`. After you set one up,
**Retry** on the project page protects a repository that was skipped.

- **GitHub**: the private key of the firm's GitHub App
  ([how to set it up](sign-in-github.md#protect-branches-of-new-repositories)).
- **Azure DevOps**: a Microsoft Entra app registration that acts as a service identity.
  1. Register an app in Entra and give it a client secret. Store the secret in Key Vault.
  2. In Azure DevOps, under **Organization settings → Users**, add its service principal
     with **Basic** access, and add it to the project.
  3. In **Project settings → Repositories → Security**, allow it **Edit policies**
     and **Read**.
  4. In **Admin → Settings → Source control → Azure DevOps**, enter its client ID and the
     name of the Key Vault secret. No restart is needed.

Changing a profile changes only repositories made from then on. A profile that a location
names cannot be deleted. People who administer a repository can still change or remove
its rules at the provider; Iglu does not put them back.

## Repository templates (starters)

**Admin → Repository templates** (`/api/admin/repo-templates`). A starter is the first
commit of a new repository. Iglu ships six built-in starters: Blank, Python package,
Data analysis, Streamlit app, FastAPI service and React + Vite app, each with a
`.iglu.yml`. You can add:

- **Uploaded files**: a `.tar.gz` of at most 20 MB (packed and unpacked) and 5,000
  entries, holding only files and folders. It is uploaded when you choose the file, and
  stored encrypted with the platform keyring under its SHA-256, which becomes the
  template's reference. Uploading alone changes no template.
- **A template repository**: `owner/repo` on GitHub, or `org/project/repo` on Azure
  DevOps. Into a GitHub location, GitHub copies a GitHub template repository itself. That is
  the only combination Iglu can use today: an Azure DevOps source, or any template
  repository with an Azure DevOps location, is refused and not offered on the form.

Write `{{project}}`, `{{repo}}`, `{{package}}` (the repository name in snake case),
`{{owner_name}}`, `{{owner_email}}` or `{{year}}` in file contents or file names, and
Iglu fills them in. List any other placeholders the files use.

The starter is committed **by the person's first running igloo for the project**, as
the person, and pushed through Iglu's credential broker ([Git
credentials](git-credentials.md)). Until then the project page says the starter is
waiting for an igloo.

An upload that no template ends up using is deleted after a day. One that a template used
is kept while an earlier version of that template, or a change waiting for approval, names
it.

## What happens when someone makes a project

1. Iglu checks the name against the rule and, with the person's token, that it is free
   at the provider. A taken name comes back with a suggestion; the project is not made.
2. It creates the repository, then adds the location's team (GitHub). Each step is
   recorded on the project page. The branch is protected after the first commit.
3. If a step after creation fails, the project stays and its owner (or a holder of
   `catalog.projects.manage`) can press **Retry**. A branch left unprotected can be
   retried the same way. A failed starter commit is retried
   from a running igloo of the owner's for the project.
4. Collaborators the owner adds see the project and can make igloos for it. Owners find
   them by name (`GET /api/projects/people`), without the admin list of people, and
   never across an information barrier. The provider still decides who can use each
   repository, and the project page warns when a collaborator cannot.

**New igloo for this project** opens the igloo dialog with the project's repositories
ready to clone. The dashboard groups igloo cards by project. **Export settings** on the
project page downloads its repositories, collaborators, igloos and sites as YAML; the
file is a record and cannot be imported.

Everything above is audited: `project.create`, `project.repo_create`, `project.team_add`,
`project.initial_commit`, `project.protection_apply`, `project.protection_skip`, `project.repo_add`, `project.repo_remove`,
`project.members_change`, `project.archive`, `project.export_settings`, and the starter download.

## A new repository for an existing project

**New repository** on the project's page (`POST /api/projects/{id}/create-repo`) makes one
as the person asking, with their policies, exactly as for a new project. The page's setup
steps follow the newest repository, so it is refused while the last one has a failed or
waiting step.

## Changing the owner

On the project's page, **Change owner** gives the project to someone else. Its owner can
do it, and so can someone with `catalog.projects.manage` (tick **Show everyone's projects**
on the Projects page to find it), for an archived project too. The new owner must be an
active user whose policies allow projects, with room under `projects.max_projects` if the
project is open, and no information barrier between them and the current owner or a
collaborator. The old owner stays as a collaborator, unless their account is suspended or
being erased. The repositories, and who may open them at the provider, do not change.

## Mock mode

`make demo` seeds two naming rules (`team-repos`, `personal-repos`), two locations
(`firm-github` and `quant-ado`), two branch protection profiles and a **Projects-Dev** policy on Developers, so Alice
can make a project at once. It adds two of her projects, a `quant-{project|kebab}` rule
that no policy offers yet, and a `{name}` rule for sites. Mock repositories are created in memory and named
`taken-…` collide, to show a suggestion. Those named `refused-…` fail branch protection once,
to show **Retry**. The mock GitHub App has its key; the Azure DevOps identity counts as set
up once both its settings have a value, so until then those branches stay open, with the warning.
