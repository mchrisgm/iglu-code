# Tutorials

Iglu ships a library of hands-on tutorials (spec §29.3). People find the ones offered to
them under **Learn** in the top bar. A tutorial runs in a panel beside the real interface:
it spotlights the element each step is about, names it in words too, and moves on when the
person actually does the step.

## Who sees which tutorial

A tutorial's `requires` and each step's `when` are expressions over the person:

| Name | What it holds |
|---|---|
| `igloos`, `hosting`, `workspace`, ... | the person's effective entitlements, one map per group of policy fields, such as `hosting.enabled` or `'jupyterlab' in workspace.apps` |
| `data_access` | the data sources they may use, each with `slug`, `classification`, `environment` and `type`: `data_access.any(source.type == 'smb')` |
| `permissions` | the admin permissions they hold: `'groups.manage' in permissions` |

An ordered setting compares by its options, so `hosting.max_exposure >= 'iglu_users'` means
"at least Iglu users". An expression that cannot be worked out (a field with no value)
counts as false. Admin tutorials name the permission they teach, so only people who can do
the task are offered them.

## Steps

- A step with `complete_when` moves on when the event happens, such as
  `{ event: dialog.opened, dialog: new-igloo }` or `{ event: igloo.saved }`. Events from the
  server come from the person's own audited actions, so a step also completes when they
  act from the CLI. Such a step can still be skipped.
- A step without `complete_when` moves on with **Next**.
- A `quiz` step is marked by the server. The pass mark is 80% unless `pass_mark` says
  otherwise; the last score is kept and a pass is never lost to a later retry.
- `target` is a `data-tour` id, `where` names it in words, and `route` is the page it is
  on, so the panel can offer **Take me back to this step**.
- Step text can use `{{data.tutorial_source}}` (a data source tagged `tutorial-safe` the
  person may use, otherwise the demo source) and `{{first_entitled('templates')}}`
  (also `apps`, `egress_sets`, `runtimes` and `site_types`).

Progress is kept per person, so people can pause, close the browser and resume where they
left off.

## Practice igloos

A tutorial with `practice: true` offers **Use a practice igloo** on its first
step. A practice igloo:

- comes from the template in `learning.practice_template` (default `base`),
  with 1 core, 2 GB of memory and a 10 GB disk;
- runs in the practice pool: all running practice igloos together stay within
  `learning.practice_cores` and `learning.practice_memory_gb`. When the pool is
  full, the person is told to try later;
- counts against no personal or team quota;
- has network mode `none`, no egress sets, AI assistants, secrets, GPUs or
  package profiles, and hosts private sites only, named
  `practice-<user>-<name>`. No other site may take a `practice-` name;
- reaches the demo market-data source and no other data, whatever the person's
  rules and grants;
- is labelled **Practice** on the Dashboard and its page, and is deleted 24
  hours after it was made.

A person has at most one; asking again returns it. The policy field
`learning.practice_igloos` (default on) decides who may have one.

## The demo market-data database

`deploy/docker-compose.yml` ships it as the `demo-market-data` service, in the
`demo-data` profile: a small Postgres with fictional instruments, daily prices
and trades (`deploy/demo-market-data`). Start it with
`DEMO_MARKET_DATA_ADMIN_PASSWORD` and `DEMO_MARKET_DATA_READER_PASSWORD` set;
Iglu reads it as the read-only `reader` role. Register it in the data catalogue
as `demo-market-data` (type Postgres, host `demo-market-data`, database
`market`, classification public, environment dev, service sign-in with the Key
Vault secret `demo-market-data-reader` holding the reader password). Mock mode
registers it for you. Only practice igloos may attach it.

## Onboarding and help

New people see a welcome the first time they sign in, then a getting-started checklist on
their Dashboard until they finish it or hide it. Set these under **Settings → General →
Onboarding**:

- **Welcome message:** what new people read first, in plain text (a blank line starts a
  new paragraph). Empty shows Iglu's own welcome.
- **Tour required for new people:** new people cannot skip the welcome tour. They can
  still pause it, and anyone can take it again from Help.
- **Firm support** and **Extra help links:** https links the help panel (the **?** in the
  top bar) shows under "Still stuck?".

The help panel shows `docs/user-guide.md`, built into Iglu, opening at the section about
the page the person is on. "What's new" comes from the release notes built into each
release (`releasenotes/notes.yaml`): after an upgrade, each person sees the notes for
features they are entitled to, once, and gets one [notification](notifications.md) that
names them.

Two guided samples, **Analyst sample** and **Developer sample**, are built-in repository
starters with a README walkthrough. Making a project from one ticks "Run a sample" on the
checklist, which shows to people who may create repositories. The policy field
`learning.samples` (on by default) offers them without listing them in
`projects.repo_templates`; turn it off for a group to hide them.

## First-day path and required training

Each person's first-day path lists, in order, the tutorials their policies require
(`learning.required_tutorials`), the ones their groups pin (Admin → Groups →
Onboarding), then the rest written for their persona and roles that their access
offers. Admin → Users → a person → First day, and the same preview on an
invitation, show the whole path with a reason for each tutorial, including those
skipped. The welcome asks for a persona only when neither the invitation nor a
group sets one.

Required training is due `due_days` after a person's first sign-in. Set
`learning.recert_days` to have passes lapse; a new version of a tutorial also
makes it due again. People are reminded when a pass lapses, and they and their
groups' owners are told when it is overdue. Overdue training does not stop
anyone's work unless a data access rule requires it (`require_tutorials`), in
which case the locked source says which tutorial unlocks it and the pass unlocks
it straight away. Passes of required tutorials and the unlocks are audited.

`learning.practice_before_start` (Settings → General → Learning) lets people
invited with a later start date use practice igloos before then.

`templates.require_tutorials` lists tutorials to pass before someone may publish a
[team template](team-templates.md), and `hosting.require_tutorials` those before
[firm-wide sharing](hosting.md#training-before-firm-wide-sharing). `collab.require_tutorials` lists those before
inviting anyone into an igloo ([live collaboration](collaboration.md)).

## Nudges

Where `learning.nudges` is on (the default), a feature's page shows a "New to this?"
chip offering its short tutorial: the new-igloo dialog, an igloo's Data and Hosting
tabs, Access requests, and the Groups, Data sources, Package registries, Live and
Settings pages. A chip shows only while the tutorial is offered to the person and
never started; it goes for good for that feature when they dismiss or start it. A
policy can turn nudges off for a group; each person can turn them off under Profile →
Learning. A release note in `releasenotes/notes.yaml` can name a `tutorial`, which What's
new offers as "Show me" when that tutorial is offered to the person.

## Completion report

Admin → Learning shows, for each group and tutorial, how many members have a pass
that still counts, how many are part way through, how many are overdue on required
training, and the average of their last quiz scores. A group's count includes the
members of the groups nested under it, and Everyone counts everyone. It needs
`learning.report`; a scope to groups or cost centres covers their people. A group's
owners see their own group without the permission. **Download CSV** saves the same
rows. Access reviews show each person's required training beside them ("Training 1
of 2 passed, 1 overdue"), so a reviewer can weigh it.

## Writing your own tutorials

[Writing tutorials](../tutorial-authoring.md) describes the format, every event and every target.

Admin → Learning → **Tutorials** lists your own tutorials and the built-in ones. A
built-in cannot be changed, so open it and choose **Duplicate to change it**, or
start with **New tutorial**. The editor has the tutorial's details, its steps and a
preview of the current step. **As** says whether it is recommended to any audience.
**Show what they would see** fills in the variables and leaves out the steps that do not
apply, using your own access or that of a person you choose under **With the access of**
(someone else's needs `roles.read`, and is audited). For each step, choose the
page and **Pick on the page**: Iglu opens that page with a bar at the top, and the
next element you click is taken as the step's target instead of being used. You can
also choose it from the list on the bar, and Esc cancels. Steps can end on an event
(for example "an igloo was created") and can be quiz questions with one right
answer. **Publish** makes it live, as a new version you can roll back from
**History**. With `learning.publish_needs_approval` on, publishing waits for a second
admin. A tutorial that a policy requires cannot be deleted.

A step can show a picture: choose **Image** (PNG, JPEG, GIF or WebP, at most 2 MB)
and say in words what it shows, for people who cannot see it. Iglu draws an uploaded
picture again and keeps only that, so a photo's metadata (place, author) and anything
hidden behind the image are gone. A JPEG stays a JPEG; a PNG, a WebP and a GIF are kept
as a PNG, and a GIF animation becomes its first frame. A photo that relies on its
metadata to stand upright shows as the camera held it: rotate it before uploading.
Custom tutorials and their pictures are part of configuration export and import
(object type `tutorials`); an imported picture is kept as the bundle carries it.

A step may show a video from one of your own hosts. List them in **Settings → General →
Learning → Video hosts for tutorials** (`learning.video_hosts`): saving a step with a video
from any other host is refused, and the browser loads video only from the listed hosts. Every
video needs its words (captions or a transcript). Removing a host stops its videos playing.

## Tutorials inside the editors

Igloos also teach inside the editors. The Iglu VS Code extension contributes a **Get
started in your igloo** walkthrough (the terminal and files, commit and push, querying data
with `iglu-data`, naming a site, getting help), and its steps tick as people do them. In
igloos with JupyterLab or RStudio, the agent writes five read-only notebooks or R Markdown
files to `~/tutorials` on every start: basics, loading the demo data, a chart, scheduling,
and sharing a dashboard. The last cell of each ticks its step. Every step is reported through
the igloo's agent, audited as `tutorial.workspace_step`, and shown on Learn under **In your
igloo**. The data notebooks need the `demo-market-data` source attached to the igloo; R
needs the `DBI` and `odbc` packages in the template.

## First-run setup

Admin → **Setup** walks a fresh install through eight steps: test each sign-in provider,
connect Proxmox and run `scripts/verify-network.sh`, check storage encryption, set and test
the web zone, import a configuration or start from the starter set, give a second person the
admin role and someone the approver role, build or register a template, and review the
security defaults. Iglu ticks the steps it can see done itself; you confirm the others. A step
can be skipped, but it stays flagged, and every admin page shows "Setup: 6 of 8 done" until all
eight are done. The wizard also registers the demo market-data database that tutorials use.
