# Change approval

Iglu keeps a second pair of eyes on changes to its control plane (spec §13.1). A
change to a policy, a role, a role assignment, a group's parents or external links,
a person's override, a setting marked for it, or a catalogue (egress sets, package
registries, their CA bundles and profiles, the secrets catalogue) or a template version's
status does not apply when it is saved. It waits as a **change
request** until someone else who holds `changes.approve` (the `approver` and `admin`
roles) approves it.

## Proposing a change

Make the change as usual and give a reason: the approver reads it. Iglu checks the
change as if it applied, so a change it would refuse is refused straight away, with
the usual message, and nothing waits. A change that would apply answers `202` with
the change request, and the approvers are notified.

You can withdraw your own pending request. A request nobody decides expires after
`admins.change_request_expiry_days` (7 by default), and you are told.

## Approving

Approvers see the requests waiting for them, with the object before and after the
change and the author's reason. Approving runs the change in the author's name and
marks the request applied in one transaction, so both happen or neither does.
Rejecting needs a comment for the author.

- **Nobody approves their own change**, and nobody approves a role assignment for
  themselves, whoever proposed it. Iglu enforces this on the server.
- **Conflicting requests go stale.** When a change to an object applies, the other
  open requests on that object are marked "stale, rebase needed". A request also goes
  stale when Iglu would now refuse it, or when its author's account is no longer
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
  as a second approver exists.
- **Switching approval off.** `REQUIRE_FOUR_EYES=false` (the setting
  `admins.require_four_eyes`) makes every change apply at once, kept as a request
  marked `off`. Switching it off is itself a change that needs approval.

Emergency changes, the review of bootstrap changes, the impact analysis and the
screens come in the next parts of this feature (STATUS.md, row 7).
