# Writing tutorials

The format of a tutorial, every event a step can wait for, and every place it can point at.
Most people write tutorials in the editor (**Admin → Learning → Tutorials**, see
[Tutorials](admin/tutorials.md#writing-your-own-tutorials)), which fills this in for you. Use
this page when you write one as a file: for a [configuration
import](admin/config-export.md), or to add one to Iglu itself under `tutorials/`.

## An example

```yaml
id: name-a-dashboard
version: 1
title: Share a dashboard with your team
summary: Give the app in your igloo an address that only your team can open.
audience: [developer, analyst]
duration_min: 5
prerequisites: [first-igloo]
practice: true
requires: "hosting.enabled && hosting.max_exposure >= 'groups'"
steps:
  - title: Start the app
    body: "Run `streamlit run app.py` in the terminal and leave it running."
  - title: Give it a name
    body: "On your igloo's **Hosting** tab, choose **Name it** next to the app, then pick a short name."
    target: host-name
    where: the Name box in the Host dialog
    complete_when: { event: site.named, owner: me }
  - title: Who can open it?
    quiz:
      question: Someone outside the audience opens the address. What do they see?
      options: [A page asking them to sign in, "The same \"not found\" as for a name nobody uses", Your app]
      answer: 1
```

## The tutorial

| Field | Needed | What it is |
|---|---|---|
| `id` | yes | Lower-case words joined by hyphens, at most 60 characters. A built-in tutorial's file has the same name. |
| `version` | yes | 1 or more. Raise it when the content changes: people part way through start again, and a required tutorial is due again. |
| `title` | yes | At most 120 characters. |
| `summary` | | One sentence, shown on the card under Learn. |
| `audience` | yes | Who it is written for, one or more of the values below. It decides whose first-day path the tutorial is on; `requires` decides who is offered it at all. |
| `duration_min` | yes | About how long it takes, 1 to 120 minutes. |
| `prerequisites` | | The ids of tutorials to take first. They must exist, and none may lead back to this one. |
| `practice` | | `true` offers a [practice igloo](admin/tutorials.md#practice-igloos) on the first step. |
| `requires` | | An [expression](#expressions) about the person. The tutorial is offered only when it holds. |
| `pass_mark` | | The share of quiz answers that passes, 0 to 100. 80 when left out. |
| `steps` | yes | 1 to 50 steps. |

The audiences are `everyone`, `developer`, `analyst`, `group_owner`, `approver`, `admin`,
`compliance` and `privacy_officer`.

A field that is not listed here is refused, so a misspelt one cannot be lost quietly.

## A step

| Field | Needed | What it is |
|---|---|---|
| `title` | yes | What to do, in a few words. |
| `body` | | More about it. Paragraphs (a blank line apart), `- ` and `1. ` lists, `**bold**`, `` `code` `` and `[links](/learn)` to an https address or a page of Iglu work; other markup shows as typed. It can hold [variables](#variables). |
| `target` | | The element the step points at: one of the [targets](#targets). |
| `where` | with `target` | That element in words, such as "the Name box in the Host dialog", so nobody depends on seeing the spotlight. |
| `route` | | The page the target is on, starting with `/`. The panel offers **Take me back to this step** when the person is elsewhere. |
| `when` | | An [expression](#expressions). The step is skipped for people it does not hold for. |
| `complete_when` | | The [event](#events) that finishes the step. Without it the step has a **Next** button. |
| `quiz` | | A question instead of a task. A step has a quiz or `complete_when`, not both. |
| `image` | | The id of a picture uploaded in the editor (its SHA-256). |
| `image_alt` | with `image` | What the picture shows, for people who cannot see it. At most 300 characters. |
| `video` | | The https address of a video, on one of the hosts in the setting `learning.video_hosts`. It never plays by itself. |
| `video_caption` | with `video` | The video in words: captions or a transcript. At most 5000 characters. |

A quiz has a `question`, two or more `options`, and `answer`: the number of the right one,
counting from 0. The server marks it, and the answer never reaches the browser before then.

## Expressions

`requires` and `when` are [CEL](https://cel.dev) expressions that give true or false. They can
read:

| Name | What it holds |
|---|---|
| A policy field, such as `hosting.enabled` or `workspace.apps` | The person's effective value. [The policy reference](policy-reference.md) lists every field. |
| `data_access` | The data sources they may use, each with `slug`, `classification`, `environment` and `type`. |
| `permissions` | The admin permissions they hold, from [Roles and permissions](roles-and-permissions.md). |
| `home` | True where Iglu is one person's, at home. `!home` keeps out what needs other people. |

```
hosting.enabled && 'streamlit' in hosting.site_types
hosting.max_exposure >= 'iglu_users'
data_access.any(source.type == 'smb')
'groups.manage' in permissions
```

A setting whose options have an order compares by it, as in the second line. Compare a setting
that is not simply on or off with a value: `hosting.max_exposure` alone is refused when you save.
An expression that cannot be worked out for a person counts as false. Give a tutorial for admins the permission it teaches, so
that only people who can do the task see it.

## Variables

| In `title` or `body` | Becomes |
|---|---|
| `{{data.tutorial_source}}` | A data source the person may use that is tagged `tutorial-safe`, or else the demo database |
| `{{first_entitled('templates')}}` | The first template their policies allow. Also `apps`, `egress_sets`, `runtimes` and `site_types`. |

## Events

`complete_when` names an event, and any values it must carry. All of them have to match:

```yaml
complete_when: { event: dialog.opened, dialog: new-igloo }
```

**From the app**, when the person does something on the page:

| Event | When | Values |
|---|---|---|
| `page.opened` | A page opens | `route`, such as `/learn` |
| `dialog.opened` | The igloo dialog or the live drawer opens | `dialog`: `new-igloo`, `edit-igloo` or `live-drawer` |
| `dialog.field_set` | A field of the new-igloo dialog changes | `field`: `name` or `template`; `value` |
| `palette.opened` | The search palette opens | |
| `help.opened` | The help panel opens | |

**From the server**, when the person's own action is in the audit log, so it counts however
they did it. Each carries `target_type` and `target_id` as [the audit log](audit-events.md) has
them. `owner: me` may be added to say so, and changes nothing: nobody else's actions are sent.

| Event | When the person |
|---|---|
| `igloo.created` | makes an igloo |
| `igloo.started`, `igloo.resumed` | starts an igloo, saved or not |
| `igloo.opened` | opens an igloo's workspace |
| `igloo.saved` | finishes work and saves it |
| `access_request.submitted` | asks for access to a group or a data source |
| `access_request.decided` | decides someone's request |
| `download.requested` | asks to download files |
| `download.decided` | approves or rejects a download |
| `site.named` | names a hosted site |
| `project.created` | makes a project |
| `data_source.attached` | attaches a data source to an igloo |
| `group.created`, `group.members_added` | makes a group, adds people to one |
| `policy.attached` | attaches a policy to a group |
| `setting.changed`, `setting.group_value_set` | changes a setting, or sets a group's value |
| `data_source.created`, `data_source.tested` | adds a data source, tests one |
| `package_registry.created`, `package_registry.tested` | adds a package registry, tests one |
| `config.exported`, `config.checked` | exports configuration, checks a bundle to import |
| `barrier.created`, `barrier.crossing_decided` | makes a barrier, decides a wall crossing |
| `person.exported` | exports a person's data |
| `team.asked_to_finish` | asks a team member to finish |
| `emergency_stop.started` | starts an emergency stop |
| `emergency_stop.released` | releases an emergency stop |
| `review.decided` | keeps or removes someone's access in a review |
| `change.decided` | approves or rejects a change request |
| `tutorial.workspace_step` | does a step inside an editor; `target_id` is the tutorial and step, such as `walkthrough/terminal` |
| `job.scheduled` | makes a job with a schedule, or changes a job’s schedule |

A step that waits for an event can always be skipped, so nobody gets stuck.

## Targets

A target is the `data-tour` id of an element. In the editor, **Pick on the page** finds it for
you. These are all of them, by the part of the app that shows them; an element that only some
people see is only there for them. Elements in lists that repeat, such as one per language, have
ids of their own that are not listed.

<!-- targets:start (generated from web/src by `make generate`) -->
| Page or part | Targets |
|---|---|
| Update Toast | `update-toast` |
| AIProviders | `ai-provider-edit`, `ai-provider-form`, `ai-provider-save`, `ai-providers-list`, `ai-providers-new`, `ai-providers-usage` |
| AIUsage | `ai-usage-days`, `ai-usage-period`, `ai-usage-totals` |
| Access | `profile-access-requests`, `profile-access`, `request-access-send` |
| Access Reviews | `access-review-create`, `access-review-items`, `access-review-report`, `access-review-summary`, `access-reviews-list`, `access-reviews-new` |
| Admin Backups | `backups-coverage`, `backups-drill-run`, `backups-drills`, `backups-targets-edit`, `backups-targets` |
| Admin Downloads | `dlp-pattern-edit`, `dlp-pattern-form`, `dlp-pattern-new`, `dlp-pattern-save`, `dlp-patterns`, `downloads-report` |
| Admin Hosting | `admin-hosting`, `hosting-action-confirm`, `hosting-admin-list`, `hosting-filters`, `hosting-names-tab`, `hosting-names` |
| Admin Privacy | `privacy-blockers`, `privacy-erase-result`, `privacy-erase-submit`, `privacy-erase`, `privacy-erasures`, `privacy-export`, `privacy-person`, `privacy-purges`, `privacy-search` |
| Admin Usage | `rates-add`, `rates-remove-confirm`, `rates-remove`, `rates-save`, `rates`, `usage-statement` |
| Admins | `admins-last-action`, `admins-list` |
| Ado Push | `ado-push-allow-button`, `ado-push-stop-button`, `ado-push-stop-confirm`, `profile-ado-push` |
| Agent Rollouts | `upgrades-agent-failures`, `upgrades-agent-pause`, `upgrades-agent-resume`, `upgrades-agent-start`, `upgrades-agents` |
| Alert Rules | `alert-rule-actions`, `alert-rule-edit`, `alert-rule-facts`, `alert-rule-form`, `alert-rule-save`, `alert-rule-signal`, `alert-rule-suggestion`, `alert-rule-threshold`, `alert-rules-list`, `alert-rules-new` |
| Alerts | `alert-ack`, `alert-actions`, `alert-assignee`, `alert-close`, `alert-evidence`, `alert-facts`, `alert-handle`, `alert-note`, `alert-quarantine`, `alert-resolve`, `alert-status`, `alerts-counts`, `alerts-filters`, `alerts-list`, `alerts-rules-tab`, `alerts-tabs` |
| Approvals | `approvals` |
| Ask For Data | `ask-data-folders`, `ask-data-igloos`, `ask-data-send` |
| Assignments | `assignments-list`, `give-role` |
| Assistant Calls | `assistant-calls-all`, `assistant-calls` |
| Assistant Rights | `assistant-rights` |
| Assistants | `assistant-confirm`, `assistant-disconnect`, `assistant-key-days`, `assistant-key-done`, `assistant-key-name`, `assistant-key-new`, `assistant-key-save`, `assistant-setup-which`, `assistant-setup`, `assistants-off`, `profile-assistants` |
| Audit | `audit-export`, `audit-filters`, `audit-list`, `audit-verify` |
| Barriers | `barrier-attempts`, `barrier-edit`, `barrier-form`, `barrier-members`, `barrier-save`, `barrier-suspended`, `barriers-list`, `barriers-new`, `crossing-approve`, `crossing-decide`, `crossing-row`, `crossings-export`, `crossings-register` |
| Break Glass | `break-glass-code`, `break-glass-form`, `break-glass-password`, `break-glass-submit` |
| Budgets | `budget-approve`, `budget-ask-send`, `budget-ask`, `budget-decide`, `budget-history`, `budget-month`, `budget-reject`, `budget-save`, `budget-set`, `budget-topups`, `budgets` |
| CABundles | `bundle-certificates`, `bundle-edit`, `bundle-form`, `bundle-pem`, `bundle-save`, `bundles-list`, `bundles-new` |
| Capacity | `capacity-cancel`, `capacity-forecast`, `capacity-gauges`, `capacity-history`, `capacity-idle`, `capacity-promote`, `capacity-queue`, `capacity-range`, `capacity-top` |
| Change Reason Prompt | `change-emergency`, `change-number`, `change-reason-send`, `change-reason` |
| Change Requests | `change-actions`, `change-approve`, `change-confirm`, `change-diff`, `change-facts`, `change-impact`, `change-review`, `change-stand-ins`, `changes-list`, `changes-tabs` |
| Check Access | `check-access-answer`, `check-access-form` |
| Clone Repo | `igloo-clone` |
| Cluster | `cluster-drain-progress`, `cluster-drain`, `cluster-labels-save`, `cluster-labels`, `cluster-nodes`, `cluster-orphans`, `cluster-recover-all`, `cluster-recover-progress`, `cluster-recover`, `cluster-return` |
| Cluster GPUs | `cluster-gpu-save`, `cluster-gpu-use`, `cluster-gpus` |
| Code Quality Profiles | `code-quality-checks`, `code-quality-edit`, `code-quality-form`, `code-quality-list`, `code-quality-new`, `code-quality-report-link`, `code-quality-save` |
| Code Quality Report | `code-quality-report` |
| Command Audit | `command-audit-agree`, `command-audit-decide`, `command-audit-form`, `command-audit-list`, `command-audit-read`, `command-audit-requests`, `command-audit-watch`, `command-audit-what` |
| Command Line | `cli-sign-out`, `profile-command-line` |
| Command Request | `privacy-ask-commands-send`, `privacy-ask-commands`, `privacy-commands` |
| Company Sign In | `company-sign-in-change`, `company-sign-in-conditions`, `company-sign-in-confirm`, `company-sign-in-managers`, `company-sign-in-people`, `company-sign-in-preview`, `company-sign-in` |
| Config Transfer | `config-backups`, `config-export-categories`, `config-export`, `config-git-drift`, `config-git-propose`, `config-git`, `config-import-mappings`, `config-import-objects`, `config-import-propose`, `config-import-review`, `config-import` |
| Connect | `connect-approve`, `connect-back`, `connect-off`, `connect-problem`, `connect-refuse`, `connect-request` |
| Copy From | `duplicate-adjusted`, `duplicate-jobs`, `duplicate-source`, `duplicate-stop` |
| Dashboard | `access-starts`, `connect-proxmox`, `dashboard-pending`, `dashboard-project`, `igloo-archive`, `igloo-backups`, `igloo-cancel-wait`, `igloo-card-data`, `igloo-card-jobs`, `igloo-card-sites`, `igloo-card`, `igloo-cards`, `igloo-delete-confirm`, `igloo-delete-old`, `igloo-delete`, `igloo-details`, `igloo-downloads-link`, `igloo-duplicate`, `igloo-edit`, `igloo-export`, `igloo-finish-after-jobs`, `igloo-finish-confirm`, `igloo-finish-jobs`, `igloo-finish-replace`, `igloo-finish`, `igloo-host-unavailable`, `igloo-idle-stop`, `igloo-more`, `igloo-move-confirm`, `igloo-move`, `igloo-moved`, `igloo-open-apps`, `igloo-open`, `igloo-patch`, `igloo-policies`, `igloo-practice`, `igloo-refresh-secrets`, `igloo-reset`, `igloo-restart-needed`, `igloo-restart`, `igloo-retry`, `igloo-save-as-template`, `igloo-save-points`, `igloo-start`, `igloo-stop`, `igloo-template-blocked`, `igloo-transfer`, `igloo-under-review`, `igloo-vulnerabilities`, `igloo-waiting`, `new-igloo`, `quick-start-pr`, `quick-start` |
| Data Access Report | `data-report-csv`, `data-report-filters`, `data-report-rows` |
| Data Credentials | `data-credentials-confirm-delete`, `data-credentials-delete`, `data-credentials-list`, `data-credentials-password`, `data-credentials-remember`, `data-credentials-save`, `data-credentials-set`, `data-credentials-username`, `profile-data-credentials` |
| Data Sources | `data-source-access`, `data-source-add-owner`, `data-source-auth-modes`, `data-source-edit`, `data-source-facts`, `data-source-form`, `data-source-grant-save`, `data-source-grant`, `data-source-needs-microsoft`, `data-source-save`, `data-source-test`, `data-source-type`, `data-sources-filters`, `data-sources-list`, `data-sources-new`, `data-sources-report` |
| Decide | `access-requests-queue`, `data-requests-queue`, `decide-access-confirm`, `my-data-requests` |
| Design System | `new-igloo-button` |
| Desktop | `desktop-again`, `desktop-clipboard-copy`, `desktop-clipboard-paste`, `desktop-key`, `desktop-page`, `desktop-screen`, `desktop-send`, `desktop-sign-in`, `desktop-transfers` |
| Desktop Player | `command-audit-player` |
| Device | `device-approve`, `device-code`, `device-continue`, `device-deny`, `device-enter`, `device-other`, `device-request` |
| Dotfiles | `dotfiles-change`, `dotfiles-choose`, `dotfiles-locked`, `dotfiles-remove`, `dotfiles-repo`, `dotfiles-save`, `dotfiles-script`, `profile-dotfiles` |
| Downloads | `download-all-files`, `download-approvals`, `download-approve`, `download-decide`, `download-duplicate`, `download-files`, `download-findings`, `download-manifest-more`, `download-manifest`, `download-preview`, `download-reject`, `download-site`, `downloads-all-link`, `downloads-ask`, `downloads-choose`, `downloads-files`, `downloads-left-out`, `downloads-not-running`, `downloads-ready-link`, `downloads-reason`, `downloads-requests`, `igloo-downloads` |
| Drawer Stats | `live-drawer-charts`, `live-drawer-ports`, `live-drawer-processes` |
| Duplicate | `duplicate-admin`, `duplicate-ask`, `duplicate-refused` |
| Editor Settings | `editor-settings-clear`, `editor-settings-confirm-clear`, `editor-settings-download`, `editor-settings-locked`, `editor-settings-use`, `editor-settings-version`, `profile-editor-settings` |
| Egress Sets | `egress-set-domain-list`, `egress-set-domains`, `egress-set-edit`, `egress-set-form`, `egress-set-owner`, `egress-set-save`, `egress-sets-list`, `egress-sets-new` |
| Encryption | `encryption-check`, `encryption-items`, `encryption-status` |
| Export | `export-form`, `export-refused`, `export-scope`, `export-without` |
| Exports | `export-delete`, `export-import`, `exports-list`, `exports-problem`, `import-form` |
| Feature Flags | `upgrades-flags` |
| File Viewer | `ops-file-viewer` |
| First Day | `first-day-preview` |
| First Start | `set-up-back`, `set-up-code`, `set-up-later`, `set-up-next` |
| First Start Frame | `set-up-start` |
| First Start Pages | `github-new-token`, `github-token`, `proxmox-connected`, `set-up-address`, `set-up-domain`, `set-up-name`, `set-up-passcode-again`, `set-up-passcode`, `set-up-provider`, `set-up-zone` |
| First Start Restore | `set-up-back`, `set-up-next`, `set-up-restore-file`, `set-up-restore-passphrase` |
| Give Role | `assignment-eligible`, `assignment-group`, `assignment-kind`, `assignment-not-in-use`, `assignment-person`, `assignment-role`, `assignment-save`, `assignment-scope-groups`, `assignment-scope-warning`, `assignment-scope` |
| Group Edit | `group-barrier-reason`, `group-link-save`, `group-name`, `group-parent`, `group-save` |
| Group Members | `group-add-people`, `group-barrier-reason`, `group-import-preview`, `group-invite-send` |
| Group Onboarding | `group-onboarding-edit`, `group-onboarding-save`, `group-onboarding` |
| Group Policies | `group-attach`, `group-effective`, `group-policies-history`, `group-policies` |
| Group Quotas | `quota-bars`, `quota-changes`, `quota-history`, `quotas-edit`, `quotas-save`, `team-ask-send`, `team-ask`, `team-igloos`, `team-quotas`, `team-save-stop` |
| Group Values | `settings-add-group-value`, `settings-group-values` |
| Groups | `group-add`, `group-delete`, `group-edit`, `group-facts`, `group-invite`, `group-link`, `group-members-csv`, `group-members`, `group-pending`, `groups-list`, `groups-new`, `groups-search` |
| History | `export-yaml`, `history-compare`, `history-diff`, `history-rollback-confirm`, `history-rollback`, `history-versions`, `object-budget`, `object-history`, `object-quotas`, `object-tabs` |
| Home Backups | `home-backups-again`, `home-backups-change`, `home-backups-daily`, `home-backups-folder`, `home-backups-lost-restore`, `home-backups-lost`, `home-backups-now`, `home-backups-passcode`, `home-backups-passphrase`, `home-backups-save`, `home-backups-stop`, `home-backups` |
| Home Connections | `home-github-disconnect`, `home-github-replace`, `home-github-save`, `home-github`, `home-proxmox-change`, `home-proxmox-save`, `home-proxmox` |
| Home Https | `home-https-make`, `home-https-only`, `home-https`, `https-certificate`, `https-device`, `https-go` |
| Home Passcode | `home-forget-device`, `home-passcode-again`, `home-passcode-anywhere-save`, `home-passcode-anywhere`, `home-passcode-new`, `home-passcode-now`, `home-passcode-others`, `home-passcode-save`, `home-passcode` |
| Home Settings | `home-advanced`, `home-features` |
| Hosting | `host-audience`, `host-dialog`, `host-name`, `host-save`, `host-summary`, `hosting-detected`, `hosting-folder`, `hosting-sites`, `hosting-suggested`, `igloo-hosting` |
| Igloo Data | `igloo-data-ask`, `igloo-data-attach`, `igloo-data-needs-microsoft`, `igloo-data-pending`, `igloo-data-restart`, `igloo-data-snippet`, `igloo-data-test`, `igloo-data` |
| Igloo Page | `igloo-archive`, `igloo-charts`, `igloo-clean-up`, `igloo-crossing`, `igloo-disk-usage`, `igloo-downloads-tab`, `igloo-event-output`, `igloo-export-settings`, `igloo-host-unavailable`, `igloo-hosting-tab`, `igloo-jobs-tab`, `igloo-now`, `igloo-page`, `igloo-practice`, `igloo-recorded`, `igloo-report-problem`, `igloo-tabs`, `igloo-timeframe`, `igloo-timeline`, `igloo-under-review` |
| Insecure Bar | `insecure-bar` |
| Integrations | `ticket-connection-new`, `ticket-connections`, `ticket-mappings`, `ticket-queue`, `ticket-retry` |
| Job Editor | `job-command`, `job-editor`, `job-name`, `job-next-runs`, `job-notebook-picker`, `job-notebook`, `job-save`, `job-schedule` |
| Jobs | `igloo-jobs`, `job-cancel-confirm`, `job-cancel`, `job-delete-confirm`, `job-delete`, `job-edit`, `job-new`, `job-outputs`, `job-page`, `job-row`, `job-run-open`, `job-run-row`, `job-run`, `job-switch`, `jobs-suggested`, `my-jobs` |
| Languages | `igloo-change-languages`, `igloo-check-pins`, `igloo-languages`, `igloo-upgrade-confirm` |
| Learn | `learn-tutorials`, `learn-workspace` |
| Learning Report | `learning-report-csv`, `learning-report`, `learning-tutorials` |
| Live | `live-alerts`, `live-columns`, `live-connection`, `live-events`, `live-export`, `live-filters`, `live-halts`, `live-header`, `live-igloos`, `live-views`, `live-workers` |
| Live Drawer | `live-actions`, `live-drawer`, `live-duplicate`, `live-export`, `live-legal-hold`, `live-quarantine`, `live-support-access`, `live-transfer` |
| Live Drawer Parts | `live-close-tunnel`, `live-drawer-data`, `live-drawer-sessions`, `live-drawer-sites`, `live-revoke-site` |
| Live Logs | `live-logs-controls`, `live-logs` |
| Merge User | `merge-user-people`, `merge-user-search`, `merge-user-submit` |
| Mock Directory | `mock-scim-token` |
| Mock Sign In | `mock-people`, `mock-switches` |
| Mock Tickets | `mock-ticket` |
| Month So Far | `dashboard-budget`, `dashboard-usage` |
| My Crossings | `profile-crossing-ask`, `profile-crossing-send`, `profile-crossings` |
| My Data | `my-data-download`, `my-data-holds`, `my-data-locations`, `my-data-monitoring`, `my-data-notice`, `my-data-retention` |
| My Secrets | `my-secrets-change`, `my-secrets-confirm-delete`, `my-secrets-delete`, `my-secrets-delivery`, `my-secrets-expires`, `my-secrets-list`, `my-secrets-locked`, `my-secrets-name`, `my-secrets-new`, `my-secrets-save`, `my-secrets-scope`, `my-secrets-value`, `profile-my-secrets` |
| New Igloo | `duplicate-disk`, `edit-igloo-restart`, `edit-igloo-save`, `new-igloo-ai`, `new-igloo-billing`, `new-igloo-budget`, `new-igloo-capacity`, `new-igloo-cost`, `new-igloo-create`, `new-igloo-data`, `new-igloo-discard`, `new-igloo-gpu`, `new-igloo-kind`, `new-igloo-languages`, `new-igloo-name`, `new-igloo-pr`, `new-igloo-preset-save`, `new-igloo-presets`, `new-igloo-progress`, `new-igloo-recorded`, `new-igloo-reset`, `new-igloo-save-preset`, `new-igloo-start`, `new-igloo-summary`, `new-igloo-team-templates`, `new-igloo-team`, `new-igloo-template-scan`, `new-igloo-templates` |
| Notifications | `mark-all-read-button`, `notification-kinds`, `notifications-list` |
| Nudge | `profile-learning`, `profile-nudges` |
| Oidc Group | `oidc-group-chosen`, `oidc-group` |
| Onboarding | `getting-started-dismiss`, `getting-started-finish-work`, `getting-started-new-igloo`, `getting-started-open-igloo`, `getting-started`, `help-button`, `help-learn`, `help-panel`, `help-report`, `help-section`, `help-support`, `help-welcome`, `recommended`, `required-training`, `welcome-persona`, `welcome-skip`, `welcome-tour`, `welcome`, `whats-new-dismiss`, `whats-new` |
| Operations | `ops-freezes`, `ops-live-stop`, `ops-new-freeze`, `ops-new-stop`, `ops-stop-confirm`, `ops-stops` |
| Overrides | `override-edit`, `override-form`, `override-save`, `overrides-list`, `overrides-new` |
| Package Profiles | `profile-edit`, `profile-files`, `profile-form`, `profile-save`, `profiles-list`, `profiles-new` |
| Package Registries | `registries-list`, `registries-new`, `registry-ca-bundle`, `registry-ecosystem`, `registry-edit`, `registry-facts`, `registry-form`, `registry-save`, `registry-secret`, `registry-test` |
| Palette | `palette-all`, `palette-input`, `palette`, `search-box` |
| Pending Import | `pending-import-apply`, `pending-import-check`, `pending-import-preview`, `pending-import-text` |
| Pending Users | `pending-copy`, `pending-edit`, `pending-facts`, `pending-first-day`, `pending-form`, `pending-groups`, `pending-import`, `pending-list`, `pending-lookup`, `pending-new`, `pending-preview`, `pending-revoke`, `pending-save`, `pending-ticket` |
| Pick Banner | `pick-bar` |
| Policies | `policies-list`, `policies-new`, `policy-edit`, `policy-form`, `policy-save` |
| Problems | `my-problems`, `problem-close`, `problem-page`, `problems-list`, `problems-tabs` |
| Profile | `account-subject`, `activate-role-confirm`, `confirm-unlink-button`, `link-oidc-button`, `profile-account`, `profile-accounts`, `profile-eligible-roles`, `profile-export-button`, `profile-export`, `profile-import-igloo`, `profile-my-data-link`, `profile-my-data`, `profile-permissions`, `profile-sessions`, `refresh-groups-button`, `sign-out-others-button` |
| Project Fields | `new-igloo-project-create`, `new-igloo-project`, `project-default-branch`, `project-existing-repos`, `project-name-preview`, `project-new-repo` |
| Projects | `project-activity`, `project-add-member`, `project-add-repo`, `project-archive`, `project-change-owner`, `project-create-repo-save`, `project-create-repo`, `project-create`, `project-crossing`, `project-edit-save`, `project-edit`, `project-export`, `project-form`, `project-igloos`, `project-list`, `project-members`, `project-new-igloo`, `project-new`, `project-repos`, `project-retry`, `project-setup`, `project-start-from` |
| Proxmox Server | `proxmox-address`, `proxmox-certificate`, `proxmox-connected`, `proxmox-refused`, `proxmox-secret`, `proxmox-storage`, `proxmox-token-help`, `proxmox-token-id` |
| Pull Request | `igloo-pr-delete`, `igloo-pr-discard`, `igloo-pr-keep`, `igloo-pr-kept`, `igloo-pr-notice`, `igloo-pr-update`, `igloo-pr` |
| Quarantine | `ops-forensic-export`, `ops-quarantine-person`, `ops-quarantine-retry`, `ops-quarantine-stop`, `ops-quarantined-row`, `ops-quarantined`, `ops-release`, `ops-remove-hold`, `ops-view-files` |
| Repo Catalog | `branch-protection-identity`, `naming-rule-preview`, `repo-template-upload` |
| Repo File | `new-igloo-repo-file` |
| Report Problem | `report-diagnostics`, `report-problem`, `report-send`, `report-sent` |
| Repos Page | `repo-pull-list`, `repo-pull-open`, `repo-pulls`, `repos-list`, `repos-providers`, `repos-refresh`, `repos-search` |
| Repositories | `new-igloo-repo`, `new-igloo-repos` |
| Reviews | `review-item-cost`, `review-item-gives`, `review-item-training`, `review-item`, `review-remove-confirm`, `reviews-bulk`, `reviews-filters`, `reviews-progress` |
| Role Editor | `role-checklist`, `role-gives`, `role-graph`, `role-impact`, `role-name`, `role-parents`, `role-save` |
| Roles | `new-role`, `role-delete`, `role-edit`, `role-facts`, `role-map-banner`, `role-permissions`, `roles-list`, `roles-tabs` |
| Run Log | `job-log` |
| Runtime Import | `runtimes-import` |
| Runtime Report | `runtime-report-eol`, `runtime-report-groups`, `runtime-report-risk` |
| Runtime Rollouts | `runtimes-rollouts` |
| Runtimes | `runtimes-actions`, `runtimes-group`, `runtimes-report`, `runtimes-updates`, `runtimes-versions` |
| Save As Template | `save-template-as`, `save-template-begun`, `save-template-form`, `save-template-group`, `save-template-name`, `save-template-refused`, `save-template-save`, `save-template-secrets`, `save-template-work` |
| Save Points | `backup-confirm`, `backup-list`, `backup-new-confirm`, `backup-restore-new`, `backup-restore`, `igloo-unsaved-work`, `save-point-confirm`, `save-point-list` |
| Saved Definitions | `saved-definitions` |
| Scim Directory | `scim-directory`, `scim-errors`, `scim-health`, `scim-silent`, `scim-token-copied`, `scim-token-label`, `scim-token-make`, `scim-token-new`, `scim-token-revoke`, `scim-tokens` |
| Search Page | `search-page-input`, `search-page-type` |
| Secrets | `secret-edit`, `secret-facts`, `secret-form`, `secret-save`, `secrets-list`, `secrets-new` |
| Session Page | `session-apps`, `session-join`, `session-leave`, `session-page`, `session-people` |
| Settings | `settings-catalogues`, `settings-categories`, `settings-ceiling`, `settings-environment`, `settings-history`, `settings-list`, `settings-search`, `settings-unsaved` |
| Settings Edit | `settings-confirm`, `settings-left-out`, `settings-save` |
| Setup Panel | `igloo-setup-retry`, `igloo-setup` |
| Setup Wizard | `setup-demo-data`, `setup-progress` |
| Shared Page | `shared-igloos`, `shared-list`, `shared-sessions` |
| Shared Viewer | `shared-commits`, `shared-file`, `shared-show`, `shared-tree`, `shared-viewer`, `shared-waiting`, `support-actions`, `support-end`, `support-open-workspace` |
| Sharing | `igloo-share-form`, `igloo-share`, `igloo-sharing` |
| Shell | `admin-link`, `admin-mode-bar`, `admin-sections`, `approvals-link`, `break-glass-bar`, `freeze-banner`, `home-sections`, `home-settings-link`, `jobs-link`, `learn-link`, `notifications-bell`, `profile-link`, `projects-link`, `repos-link`, `requests-link`, `reviews-link`, `session-ended`, `setup-card`, `shared-link`, `sign-out-button`, `status-dot`, `status-incident-banner`, `team-templates-link`, `usage-link`, `user-menu` |
| Sign In | `passcode-enter`, `passcode` |
| Sign In Test | `sign-in-test-found`, `sign-in-test-start`, `sign-in-test` |
| Site Not Found | `site-not-found` |
| Site Page | `site-actions`, `site-address`, `site-ask-publish`, `site-logs`, `site-page`, `site-publish`, `site-qr`, `site-requests`, `site-traffic`, `site-versions`, `site-viewers`, `site-waiting` |
| Ssh Keys | `profile-ssh-keys`, `ssh-keys-confirm-remove`, `ssh-keys-connect`, `ssh-keys-expiry`, `ssh-keys-label`, `ssh-keys-locked`, `ssh-keys-new`, `ssh-keys-public-key`, `ssh-keys-remove`, `ssh-keys-save` |
| Status Admin | `status-admin-components`, `status-admin-new`, `status-admin-override`, `status-admin-posts` |
| Step Up | `step-up-sign-in` |
| Support Form | `live-support-form` |
| System Status | `system-checks`, `system-servers`, `system-versions`, `system-workers` |
| Team Templates | `team-template-actions`, `team-template-approve`, `team-template-cleaned`, `team-template-decide`, `team-template-deny`, `team-template-edit`, `team-template-packages`, `team-template-publish`, `team-template-publishes`, `team-template-withdraw`, `team-template` |
| Templates | `templates-actions`, `templates-cves`, `templates-group`, `templates-versions` |
| Ticket | `request-ticket` |
| Ticket Connection | `ticket-connection-edit`, `ticket-connection-form`, `ticket-connection-save`, `ticket-connection-test` |
| Ticket Mapping | `ticket-mapping-edit`, `ticket-mapping-form`, `ticket-mapping-save`, `ticket-preview` |
| Together | `igloo-end-session`, `igloo-invite-form`, `igloo-invite`, `igloo-together` |
| Transfer | `dashboard-transfers`, `transfer-accept`, `transfer-check`, `transfer-decline`, `transfer-form`, `transfer-offer`, `transfer-refused`, `transfer-withdraw` |
| Tutorial Editor | `tutorial-add-step`, `tutorial-delete-confirm`, `tutorial-delete`, `tutorial-duplicate`, `tutorial-form`, `tutorial-history`, `tutorial-preview`, `tutorial-save` |
| Tutorial Library | `tutorials-list`, `tutorials-new` |
| Tutorial Player | `tutorial-answer`, `tutorial-back`, `tutorial-done`, `tutorial-exit`, `tutorial-next`, `tutorial-panel`, `tutorial-pause`, `tutorial-practice-status`, `tutorial-practice`, `tutorial-quiz`, `tutorial-result`, `tutorial-resume`, `tutorial-retry`, `tutorial-skip`, `tutorial-take-back` |
| Unlink Account | `unlink-account-choice`, `unlink-account-submit` |
| Upgrades | `upgrades-next`, `upgrades-now`, `upgrades-past` |
| Usage | `usage-breakdown`, `usage-budget`, `usage-export`, `usage-filters`, `usage-igloos`, `usage-months`, `usage-rows`, `usage-tabs`, `usage-total` |
| User Definitions | `users-build-saved` |
| Users | `users-invitations`, `users-list`, `users-merge`, `users-saved-igloos`, `users-search`, `users-unlink` |
| Workspace Logs | `live-workspace-logs` |
| use Leave Guard | `leave-unsaved` |
| use Microsoft | `no-azure-devops` |
<!-- targets:end -->

## Checking a tutorial

The editor shows a preview, with a person's access if you choose one, and says what is wrong as you type. The
import checks the same rules before anything is saved. A tutorial that ships with Iglu is
checked by `make test`: its fields, its expressions, that somebody could be offered it, and that
every target is in the web app.
