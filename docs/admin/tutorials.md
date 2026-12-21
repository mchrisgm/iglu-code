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
