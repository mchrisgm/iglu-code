# Change approval

Iglu keeps a second pair of eyes on changes to its control plane (spec §13.1). A
change to a policy, a role, a role assignment, a group's parents or external links,
a person's override, a setting marked for it, or a catalogue (egress sets, package
registries, their CA bundles and profiles, the secrets catalogue), a template or runtime
version's status, or a component's state on the status page does not apply when it is saved. It waits as a **change
request** until someone else who holds `changes.approve` (the `approver` and `admin`
roles) approves it.

## Proposing a change

Make the change as usual and give a reason: the approver reads it. Iglu checks the
change as if it applied, so a change it would refuse is refused straight away, with
the usual message, and nothing waits. A change that would apply answers `202` with
the change request, and the approvers are notified.

You can withdraw your own pending request. A request nobody decides expires after
`admins.change_request_expiry_days` (7 by default), and you are told.

## Impact analysis

Every change request carries an impact analysis, worked out when the change is
made: Iglu tries the change, compares everyone's entitlements and permissions
before and after, and undoes the trial. It shows:

- the **people** whose entitlements or permissions change, the **groups** whose
  effective settings change, and the **igloos** of those people;
- each **entitlement** that moves, with how many people gain it, lose it, or see it
  change sideways (a preference, or one list swapped for another), judged by the
  field's own ceiling rule;
- each **permission** people gain or lose (roles are counted as in a Microsoft
  sign-in, the only kind in which they count);
- the **running igloos it tightens**: those whose settings the new limits refuse.
  Settings that need a restart (cores, memory, disk and the like) take effect at the
  igloo's next restart; the rest are clamped by the reconcile loop as soon as the
  change applies.

The analysis is of the moment it was proposed. Lists name the first twenty; the
counts are whole.

## Saving a change in the admin pages

When a save needs a second person, Iglu asks **Why this change?** before sending it.
The reason is required. An admin (the built-in `admin` role for the whole
organisation) also sees **Emergency, apply now**. Sending opens the new request,
marked "Waiting for approval"; nothing has changed yet. Cancelling sends nothing
and keeps what you typed.

## The Change requests page

**Admin → Change requests** lists requests in queues. Approvers start at **Awaiting
my approval** and also have **Needs review** (emergency and bootstrap changes that
applied without a second person); everyone with `policies.read` has **My requests**
and **All**. A request shows what it does, its flags (stale, emergency, bootstrap),
who proposed it and why, the fields it changes with From and To, and its impact.
Approve, Reject (with a comment for the author), Review and Withdraw appear only to
those who may use them. Approving and reviewing ask for a recent sign-in.

## Approving

Approvers see the requests waiting for them, with the object before and after the
change and the author's reason. Approving runs the change in the author's name and
marks the request applied in one transaction, so both happen or neither does.
Rejecting needs a comment for the author.

- **Nobody approves their own change**, and nobody approves a role assignment for
  themselves, whoever proposed it: directly, through a group they are in, or by
  bringing them into a group that holds a role (a Microsoft group link, nesting a group
  of theirs under it, or adding them). Iglu enforces this on the server.
- **Conflicting requests go stale.** When a change to an object applies, the other
  open requests on that object are marked "stale, rebase needed". A request also goes
  stale when Iglu would now refuse it, when a configuration import would no longer do
  exactly what it shows, or when its author's account is no longer
  active. The author withdraws a stale request and proposes the change again.
- The author's eligible roles count as switched on when their change is approved:
  they proposed it with the role active, and approval can take longer than an
  activation lasts.

## What is not governed

Suspending, reinstating and signing out people, merging accounts and setting group
owners apply at once: they are urgent helpdesk actions or covered by access
reviews. Adding and removing group members applies at once unless
`admins.membership_changes_need_approval` is on. A settings change waits only when
one of its settings is marked "Two-person approval" or it changes a ceiling; then
the whole set waits together.

## Small deployments and the first days

- **Bootstrap mode.** On a fresh install there is only one admin, so nobody could
  approve. While fewer than two people can approve, changes apply at once and are
  kept as change requests marked `bootstrap`. Bootstrap mode ends for good as soon
  as a second approver exists. Every change made in bootstrap mode then waits in the
  review queue for a second person to look at it.
- **Switching approval off.** `REQUIRE_FOUR_EYES=false` (the setting
  `admins.require_four_eyes`) makes every change apply at once, kept as a request
  marked `off`. Switching it off is itself a change that needs approval.

A change that applies with no second person (bootstrap or `off`) is audited as
`change_request.apply`, and a server that starts with approval off records
`change_approval.off`.

## Emergency changes

Someone with the `admin` role for the whole organisation can tick "Emergency, apply
now" (the `Iglu-Change-Emergency: true` header) and give a reason. The change applies
at once, is flagged as an emergency, and the approvers are told. Another approver
must review it within 24 hours; until someone does, every admin and approver gets a
critical alert each day. Reviewing records that a second person looked; to undo the
change, roll it back. A configuration import and the removal of a legal hold
cannot be emergency changes: they wait for a second approver.

With `change_requests.require_ticket_ref` on, an emergency change also needs the number
of an open change in ServiceNow, such as `CHG0030001` (the `Iglu-Change-Ticket` header).
Iglu looks the number up through the [ServiceNow connection](ticketing.md) and keeps it
with the change. When ServiceNow does not have it, has closed it or cannot be reached,
the change does not apply as an emergency, and a second approver can still approve it
the usual way. Changes to the ticketing connections and mappings need no number, so that
a broken connection can always be repaired.

## Warnings

The admin pages warn while change approval is switched off, while Iglu is in
bootstrap mode, when fewer than two people can approve after bootstrap mode (a
change by the only approver can then apply only as an emergency, and admins get a
critical alert each day), and while emergency or bootstrap changes wait for review.

## Where changes are recorded

A setting, a ceiling and a role assignment name the change request that last set
them (`change_request_id`). A direct change, one that needed no approval, clears it.

## History and roll back

Every applied change to a governed object keeps an immutable version of the object
as the change left it: with or without a change request, and a deletion too. That
covers policies, the list of policies on a group, roles and role assignments, groups,
their quotas and budgets, usage rates, user overrides, settings, the catalogues, template and runtime
version statuses, tutorials and states set on the status page. Two kinds keep no
version: a group's member list, which access reviews cover, and invitations. A
version number follows the object's own, so "policy Dev-Standard v7" means the same
thing on the policy, its history and an igloo's explanation.

`GET /api/admin/history/{kind}/{id}` lists the versions and
`GET /api/admin/history/{kind}/{id}/{version}` returns one with its content. Seeing
them needs `policies.read` and the right to see the object. Rolling back
(`POST …/{version}/rollback`) sends the old content to the object's own change
route, as you and with your reason, so it is checked and approved like the same
edit made by hand. A deleted object cannot be rolled back: create it again. A role
assignment never changes, so its history is its making and its removal.

Most objects have a **History** tab. For a group's policies, a role assignment, a
template or runtime version and a component of the status page, the **History** link
is beside the item in its list. In the API a template or runtime version is named
`<template or language>@<version>`, such as `python@3.14.2`.

On the page each of these objects has, the **History** tab lists its versions with
who applied each and the change request behind it, compares any two versions field
by field, and offers **Roll back to this version**, which asks for a reason when the
change needs approval.

Each setting keeps its own history too (kind `setting`, the setting's key as its
id): every save that changes it keeps its value and ceiling. The **History** link
beside each setting on the Settings page opens it, and rolling back sends the old
value and ceiling as a settings change. Sensitive settings show their history but
cannot be rolled back. A group's own value for a setting is kept on that group's
policy.

## Access reviews

Access reviews (recertification, spec §13.3) ask people to confirm that each
access is still needed. Admins and policy admins (`reviews.manage`) schedule
them with `POST /api/admin/access-reviews`:

- **Scope:** some groups, or everything. A review of groups lists their direct
  members; members through a linked Entra group or GitHub team are listed for
  information, since only Entra or GitHub can remove them; everyone with a member of the
  group to review sees them. A review of
  everything also lists user overrides, temporary grants, role assignments,
  data access grants (reviewed by the source's owners), wall crossings in force
  (§5.9) and hosted sites shared with the whole firm that are older than 30
  days. Removing a site makes it private and tells its owner why.
- **Reviewers:** the group's owners (who take turns), each person's manager, or
  named people. Nobody reviews their own access: such an item goes to another
  owner, or to the helpdesk (everyone holding `access_requests.decide`) when
  there is none. Role assignments go to admins (`roles.assign`) other than the
  assignee (for a role given to a group, other than anyone who holds it through
  that group), and wall crossings to compliance (`barriers.cross_approve`) other than
  the two people in them; removing a crossing revokes it.
- **Cadence:** once, quarterly, every six months or yearly. A recurring review
  schedules its next run when it starts.

Admin → **Access reviews** lists every review with its progress, starts a new
one, and shows each review's items with their reviewer and decision. Reviewers
get a **Reviews** link in the top bar while they have items, which opens their
list grouped by group: each person's last sign-in and last igloo use, what the
group gives them (its policies, and the settings it changes from what everyone
has), a filter for people inactive for 60 days or more, and Keep all
or Remove all for the items they tick.

Each reviewer finds their items with `GET /api/reviews/mine` and keeps, removes
(with a reason) or delegates each one: a group's items to another owner of the
group. Removals take effect when the review closes on its due date, or at once
when **Access review removals take effect at once**
(`admins.review_remove_immediately`) is on. Items nobody answered follow the
review's rule: keep or remove. A review that removes unanswered items must be
due at least 7 days after its start, and at least 7 days after you create it.
Reminders go out 7, 3 and 1 day before the due
date. Every decision, removal and close is in the audit log.

Each review's page has a report: **Report (CSV)**, one row per item for a
spreadsheet, and **Report to print**, a page to print or save as PDF with the
completion rate (items a person answered out of those to decide), the
removals, and reviewers with items still unanswered past the due date
(`GET /api/admin/access-reviews/{id}/report?format=csv|html`). The same
summary goes into the audit log when the review closes.

A removal that cannot take effect, such as a role assignment the admin minimum
protects, stays on the item with the reason. Reviews are not themselves change
requests: the reviewers' decisions are the second look.
