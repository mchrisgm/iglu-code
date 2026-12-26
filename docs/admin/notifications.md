# Notifications

Iglu tells people about things that need their attention inside the app (spec §22).
Each notice goes to one person, has a title, a short body, often a link to the screen
where they can act, and a severity: info, warning or critical. Email and Teams
delivery are not part of Iglu.

## What is sent, and to whom

| Kind | Sent to | When |
|---|---|---|
| `access_request.pending` | The owners of the requester's groups; when the requester is in no group that someone else owns, everyone whose role gives `access_requests.decide` for the whole organisation | A person asks for access |
| `access_request.pending` | Everyone whose role gives `access_requests.decide` for the whole organisation | Again, when the group owners have left a request for two business days |
| `access_request.decided` | The requester | Their request is approved (info) or denied (warning) |
| `device.new` | The owner of an Iglu [at home](home.md) | A device opens Iglu with the passcode for the first time, with its address (warning, critical so it cannot be muted) |
| `home.backup_failed` | The owner of an Iglu [at home](home.md#backups) | A daily backup fails after one that worked (warning). Iglu tries again every 15 minutes |
| `role.expiring` | The person an assignment gives the role to, and whoever gave it; for a group's assignment, whoever gave it | 7 days and again 1 day before a role assignment ends |
| `grant.expiring` | The person | A day before a temporary grant from an access request ends |
| `secret.expiring` | The secret's owner | 7 days and again 1 day before one of their [personal secrets](secrets.md#personal-secrets) expires (warning); a new expiry date counts down again |
| `igloo.settings_tightened` | The igloo's owner | The reconcile loop lowered an igloo's settings because the owner's entitlements shrank (warning) |
| `igloo.admission` | The igloo's owner | A create, start or resume waited longer than `capacity.queue_timeout_minutes` for capacity and was given up, with why (warning) |
| `igloo.gpu_soon` | The igloo's owner | Their igloo uses more than its share of a shared [GPU](gpu.md), or has nearly held its GPU for as long as their policy allows, with when Iglu saves and stops it (warning) |
| `igloo.gpu_stopped` | The igloo's owner | It was saved and stopped for one of these reasons (warning for the first, info for the second) |
| `igloo.finish_asked` | The igloo's owner | An owner of the igloo's team asks them to finish their work, with a note (info) |
| `igloo.workspace_logs` | The igloo's owner | An administrator opens a session on the logs inside their igloo, with who, which service and the reason (warning, critical so it cannot be muted). Not sent for a security investigation |
| `igloo.host_maintenance` | The owner of each running igloo on a node being drained | Their igloo will stop, move to another server and start again, in about 10 minutes or at once for an urgent drain (warning, critical so it cannot be muted) |
| `igloo.emergency_stop` | Each owner of an igloo an emergency stop reaches | An emergency stop is saving and stopping, stopping, or cutting off their igloos (warning, critical so it cannot be muted). Names no reason |
| `alert.group_quota` | The group's owners | A group has used over 90% of one of its pooled limits for the last hour; once a day for each limit (warning). The anomaly rule **Team quota pressure** sends it |
| `alert.raised` | The roles in **Who hears of alerts**, for high alerts and backup gaps also those in **Who also hears of urgent alerts**; whoever is given an alert | An [anomaly rule](alerts.md#who-is-told) raises an alert (warning). Never sent to the person it is about |
| `alert.critical` | As above | An anomaly rule raises a critical alert (critical so it cannot be muted) |
| `igloo.alert` | The igloo's owner | An anomaly rule that tells the owner fired, such as for a GPU nobody uses, with what happens next (warning) |
| `alert.budget` | The group's owners, and everyone whose role gives `budgets.manage` for it | A group's monthly budget passes one of its alert percentages; one notice for the highest, again after a top-up or a changed budget (warning) |
| `budget.top_up_pending` | Everyone whose role gives `budgets.manage` for the group, apart from the person who asked | A group owner asks for more budget this month, with the reason (warning) |
| `budget.top_up_decided` | The person who asked | Their top-up is approved or rejected, with the note (info) |
| `alert.barrier_attempts` | `barriers.manage` holders other than the person stopped | Someone was stopped by information barriers a fourth time in a day (warning). The anomaly rule **Information barrier attempts** sends it |
| `barrier.report` | `barriers.manage` holders and the barrier's owner | People are on both sides of a barrier in force, naming them, or it cuts off something shared before (warning) |
| `barrier.suspended` | The owner of the site or project, or the owners of the data source | An information barrier newly keeps people from it (warning) |
| `barrier.crossing_pending` | `barriers.cross_approve` holders other than the person crossing | Someone asks to cross an information barrier, with whom, for how long and why (info) |
| `barrier.crossing_decided` | The person who asked | Their crossing is approved (info), rejected or revoked (warning), with the note |
| `privacy.command_request` | `command_audit.read` holders other than the officer who asks and the person whose commands they are | A privacy officer asks to include typed commands in an export of someone's data, with the reason (info) |
| `privacy.command_decision` | The officer who asked | A command auditor agreed (info) or declined (warning), with their comment |
| `role.activated` | Everyone holding the `admin` role (`roles.manage`), apart from the person who activated | Someone activates an eligible role |
| `alert.audit_chain` | Everyone whose role gives `audit.read` or `alerts.read` for the whole organisation | The nightly check finds the audit chain broken |
| `change_request.pending` | Everyone whose role gives `changes.approve` for the whole organisation, apart from the author | A change waits for approval, or an admin made an emergency change (warning) |
| `change_request.decided` | The change's author | Their change is approved, rejected (warning), goes stale (warning) or expires (warning) |
| `access_review.due` | Everyone with undecided items in an open access review: their own reviewer, or for items left to a permission, everyone holding it for the whole organisation | 7, 3 and 1 day before the review's due date (one reminder for each that is still ahead when the review starts) |
| `alert.change_approval` | Everyone whose role gives `changes.approve` for the whole organisation; for too few approvers, everyone whose role gives `roles.assign` | Once a day while an emergency change has waited more than a day for review, and once a day while fewer than two people can approve after bootstrap mode |
| `alert.drive_unavailable` | The source's owners | Once per outage, when a network drive's mount on a node has not answered for 10 minutes (spec §8.5) |
| `alert.break_glass` | Everyone whose role gives `roles.manage` | The [break-glass account](break-glass.md) is switched on, or someone signs in with it |
| `alert.company_sign_in` | Everyone whose role gives `roles.manage`, before or after it | Another provider becomes the [company sign-in](sign-in-oidc.md#make-it-the-company-sign-in), in Settings or with `iglu-admin company-provider` |
| `alert.scim_directory` | Everyone whose role gives `settings.manage` | The identity provider has sent nothing by [SCIM](scim.md) for longer than **Warn when SCIM is silent for**, once per silence, or a SCIM token expires within 30 days, once per token (warning) |
| `alert.scim_leavers` | Everyone whose role gives `settings.manage` | The identity provider says by [SCIM](scim.md#when-somebody-leaves) that more people left within 10 minutes than **Warn when more people leave than** allows, or that an admin left and fewer than `admins.min_admins` are left (critical, so it cannot be muted) |
| `igloo.update_available` | The igloo's owner | A [current template version](templates.md#what-owners-see) built after the igloo's exists; once per version, from the reconcile loop (info) |
| `igloo.patched` | The igloo's owner | "Patch now" finished: the packages that changed (info), or why the upgrade failed (warning) |
| `igloo.moved` | The igloo's owner | "Move to new template" copied the work folder into the new igloo (info, with how much), or the copy failed and the work is still in the old igloo (warning) |
| `team_template.approval` | The owners of the groups a [team template](team-templates.md) is to be shared with, apart from its author; for a group nobody else owns, everyone whose role gives `catalog.templates.manage` | It is made and scanned, and waits for them |
| `team_template.decided` | The template's author | It is published, denied with a reason, failed, or was not answered within 30 days (warning, but for a published one) |
| `team_template.deprecated` | The owners of its group and its author | The official version it came from was blocked, or a nightly scan found something with a fix (warning) |
| `collab.invited` | The person invited | Someone invites them [into an igloo](collaboration.md), to watch or to work in it, with for how long (info) |
| `collab.decided` | The igloo's owner | A ticket approved their invitation of someone outside their groups (info) or rejected it (warning) |
| `problem_report.new` | Everyone whose role gives `igloos.support_access` for the person who sent it, on their side of any information barrier | Someone sent a [problem report](ticketing.md#problem-reports), and those make no ticket |
| `problem_report.closed` | Who sent it | Helpdesk closed their problem report, or its ticket was closed (info, with the note) |
| `alert.template_vulnerable` | Everyone whose role gives `catalog.templates.manage` for the whole organisation | A [vulnerability scan](templates.md#vulnerability-scans) deprecates a template version (warning) |
| `data_request.pending` | The owners of the data source | Someone asks to use it (info) |
| `data_request.decided` | The requester | Their request for data is approved (info) or denied (warning), with the note |
| `data_grant.changed` | The person | An owner gives them data access, changes it (info) or takes it away (warning) |
| `data_attachment.changed` | The igloo's owner; for a source that is switched off, also its owners | Data stops working in an igloo or its source is disabled (warning), works again, or closes in 15 minutes for the day (info) |
| `igloo.ready` | The igloo's owner | Their new igloo is built, or one is back from the archive (info) |
| `igloo.error` | The igloo's owner | Their igloo stopped with an error, or something failed that left it unharmed, with why (warning) |
| `igloo.restored` | The igloo's owner | Their igloo was put back from a [backup](backups.md), on request or because its node failed, with the time of the backup (info) |
| `igloo.restart_needed` | The igloo's owner | New limits on processors, memory or Docker apply only after a restart (warning) |
| `igloo.expiring` | The igloo's owner | A day before it reaches its maximum lifetime (warning) |
| `igloo.template_blocked` | The igloo's owner | The template version it was built from is blocked, with when Iglu stops it (warning) |
| `igloo.clone_failed` | The igloo's owner | A repository could not be cloned, or their dotfiles could not be applied (warning) |
| `igloo.setup_failed` | The igloo's owner | A [setup step](repo-setup.md) of a repository failed (warning) |
| `igloo.pr_closed` | The igloo's owner | Their [pull request igloo](pr-environments.md) stopped because the pull request closed, and again when it is about to be deleted (warning) |
| `igloo.runtime_fallback` | The igloo's owner | A repository asks for a language version that is not allowed, and which one it gets instead (warning) |
| `igloo.runtime_blocked` | The igloo's owner | A language version in it is blocked, and again when it was switched (warning) |
| `igloo.archive` | The igloo's owner | Their saved igloo is about to move to the [archive](archive.md), or an archived one is about to be deleted (warning) |
| `igloo.idle_soon` | The igloo's owner | 10 minutes before an idle igloo is saved and stopped (warning) |
| `igloo.idle_stopped` | The igloo's owner | Their igloo was saved and stopped for being idle, or by an owner of its team (info) |
| `igloo.budget_stopped` | The igloo's owner | Their igloo was saved and stopped because the team's [budget](usage.md) is used up (warning) |
| `igloo.admin_message` | The igloo's owner | An administrator writes to them about their igloo (warning), or built one for them from their definition (info) |
| `igloo.duplicated` | The igloo's owner | An administrator duplicates their igloo, with the reason (critical, so it cannot be muted) |
| `igloo.exported` | The igloo's owner; the administrator, for a full export they asked for | An administrator exports their work or their whole igloo; the export is ready or failed (critical, so it cannot be muted) |
| `igloo.transfer` | Whoever is offered the igloo, whoever offered it, and its owner | An igloo is [offered](transfers.md), accepted, declined, withdrawn or not handed over |
| `igloo.support_access` | The igloo's owner | An administrator looks into their igloo to help them, with the reason (critical, so it cannot be muted). Not sent for a security investigation |
| `igloo.shared` | The person it is shared with | Someone [shares an igloo's files](sharing.md) with them (info) |
| `job.finished` | The job's owner | A [job](jobs.md) finished, if they asked to hear of it (info) |
| `job.failed` | The job's owner | A job failed, was cancelled or did not run, with why, if they asked to hear of it (warning) |
| `site.changed` | The site's owner | Their [hosted site](hosting.md) was narrowed, suspended, taken offline or is back online, by an administrator or the rules, or its health check fails |
| `site.expiring` | The site's owner | A day before the site's sharing period ends |
| `site.inspected` | The site's owner | An administrator opened their site, with the reason (critical, so it cannot be muted). Not sent for a security investigation |
| `download.pending` | Whoever may approve the [download](downloads.md) | A download, export, duplicate or site waits for their decision |
| `download.decided` | The requester | Their request is approved, denied or expired, or the export is ready |
| `download.taken` | The requester | Files were downloaded with their link, where the policy asks for this notice |
| `training.due` | The person | A required [tutorial](tutorials.md) has to be taken again, with by when (info) |
| `training.overdue` | The person and the owners of their groups | Required training was not passed in time (warning) |
| `iglu.whats_new` | Everyone, for what they may use | The first time they open Iglu after an upgrade that brought them something (info) |
| `alert.address_pool` | Everyone whose role gives `roles.manage` | The igloo subnet has no free address left; at most once an hour (warning) |
| `alert.igloo_misplaced` | Everyone whose role gives `roles.manage` | Proxmox restarted an igloo on a node where Iglu would not have put it (warning) |
| `alert.archive_failed` | Everyone whose role gives `roles.manage` | An igloo could not be moved to or from the archive (warning) |

Roles count only while they are in effect: an eligible role reaches its holder only
while activated, and a role scoped to some cost centres or groups does not make its
holder a recipient of organisation-wide notices. People who are suspended or
offboarded get nothing.

Timed notices are checked every 15 minutes, and each goes out once, however many
Iglu instances run.

## The bell and the Notifications page

The bell in the top bar shows how many notices are unread (9+ above nine). It
checks again on every page change and every minute. It opens **Notifications**,
which lists every notice newest first, unread ones marked with a dot. Opening a
notice's link marks it read; **Mark read** and **Mark all read** do the same without
leaving the page.

![The Notifications page](../screenshots/notifications-desktop.png)

## Muting

Under **What you hear about** on the same page, people turn off any kind that is not
critical. A critical kind, such as the broken audit chain alert, is always on.

## API

All routes act for the signed-in person only.

| Route | What it does |
|---|---|
| `GET /api/notifications?limit=&before=` | Newest first, 20 by default and at most 100, with the unread count. `next_before` is set when the page is full: pass it as `before` for the next page. |
| `POST /api/notifications/read` | Marks the listed `ids` read, or every notice when no ids are given. Answers with the unread count. Ids that are not yours are ignored. |
| `GET /api/notifications/kinds` | Every kind, its label, whether it is critical and whether you muted it. |
| `PUT /api/notifications/kinds/{kind}` | `{"muted": true}` or `false`. 422 for an unknown or critical kind. |

A notice that cannot be stored is logged as an error; the change that caused it
stands.
