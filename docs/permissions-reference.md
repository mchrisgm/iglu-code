# Permissions and built-in roles

<!-- Generated from internal/roles by `make generate`. Do not edit. -->

Administering Iglu is built on permissions, grouped into roles. The permissions are
fixed; roles are yours to build from them. A permission that cannot be scoped counts
only when its role is assigned for the whole organisation.

## Permissions

### System

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `system.read` | open the admin dashboard and see the platform's state | yes |

### Users

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `users.read` | see users, their accounts and their sessions | yes |
| `users.suspend` | suspend and reinstate users, and sign them out everywhere | yes |
| `users.merge` | merge two users into one | yes |
| `users.preprovision` | set people up before their first sign-in | yes |

### Groups

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `groups.read` | see groups, their members and what they are linked to | yes |
| `groups.manage` | create, change and delete groups | yes |
| `groups.members.manage` | add and remove group members | yes |

### Policies and changes

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `policies.read` | see policies and what they give each person | yes |
| `policies.propose` | propose changes to policies | yes |
| `changes.approve` | approve changes that need a second person | no |

### Roles

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `roles.read` | see roles, who holds them and why | no |
| `roles.manage` | create and change roles | no |
| `roles.assign` | assign roles to users and groups | no |

### Catalogues

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `catalog.egress.manage` | manage the catalogue of network destinations | no |
| `catalog.data.manage` | manage the catalogue of data sources | no |
| `catalog.registries.manage` | manage package registries and registry profiles | no |
| `catalog.templates.manage` | manage igloo templates | no |
| `catalog.ai.manage` | manage the AI assistants igloos may use | no |
| `catalog.secrets.manage` | manage the secrets Iglu hands to igloos | no |
| `catalog.dlp.manage` | manage the rules that scan downloads | no |
| `catalog.projects.manage` | manage projects and their repositories | no |

### Data

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `data.grants.approve` | approve requests for access to data | yes |
| `data.report.read` | read the report of who can reach which data | yes |

### Igloos

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `igloos.read_all` | see every igloo, not only their own | yes |
| `igloos.control` | start, stop and restart other people's igloos | yes |
| `igloos.delete_any` | delete other people's igloos | yes |
| `igloos.support_access` | open someone's igloo to help them, with a reason | yes |
| `igloos.quarantine` | cut an igloo off from the network | yes |
| `igloos.legal_hold` | put an igloo on legal hold so it cannot be deleted | yes |
| `igloos.transfer_any` | move an igloo to another owner | yes |
| `igloos.export_any` | export the contents of other people's igloos | yes |

### Hosting

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `hosting.read_all` | see every hosted site | yes |
| `hosting.revoke_any` | take any hosted site offline | yes |
| `hosting.names.manage` | manage the names hosted sites may use | yes |
| `hosting.inspect` | open a hosted site as an admin, with a reason | yes |

### Operations

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `ops.live.view` | watch the live view of igloos and sites | yes |
| `ops.logs.read` | read the platform's logs | yes |
| `ops.logs.read_workspace` | read logs and processes inside an igloo, with a reason | yes |
| `ops.freeze` | freeze changes across the platform | no |
| `ops.emergency_stop` | stop every igloo in an emergency | no |
| `ops.queue.manage` | manage the queue of igloos waiting for capacity | yes |

### Security

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `alerts.read` | see security alerts | yes |
| `alerts.manage` | handle security alerts and their rules | yes |
| `forensics.export` | export an igloo for a security investigation | yes |

### Finance

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `usage.read_all` | see everyone's usage and costs | yes |
| `budgets.manage` | set budgets | yes |
| `rates.propose` | propose changes to the rates usage is charged at | no |

### Reviews and requests

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `reviews.manage` | run access reviews | yes |
| `downloads.approve_any` | approve any download request | yes |
| `access_requests.decide` | decide requests for locked features | yes |

### Audit

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `audit.read` | read the audit log | no |
| `audit.export` | export the audit log | no |
| `command_audit.read` | read the commands people ran in their igloos | no |

### Configuration

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `settings.manage` | change Iglu's settings | no |
| `config.export` | export Iglu's configuration | yes |
| `config.import` | import a configuration into Iglu | no |

### Compliance

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `barriers.manage` | define information barriers | no |
| `barriers.cross_approve` | approve a crossing of an information barrier | no |
| `barriers.exempt` | work across information barriers without a crossing; it does not open data sources that have a barrier side | no |
| `privacy.manage` | export and erase a person's data | no |

### Platform

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `cluster.manage` | manage the Proxmox cluster Iglu runs igloos on | no |
| `backups.manage` | manage backups and restores | no |
| `upgrades.manage` | upgrade Iglu | no |
| `integrations.manage` | manage Iglu's connections to other systems | no |

### Learning and status

| Permission | Allows the holder to | Can be scoped |
|---|---|---|
| `learning.manage` | manage tutorials and who must take them | yes |
| `learning.report` | see who has completed which tutorial | yes |
| `status.manage` | set the status shown on the status page | yes |

## Built-in roles

A role holds its own permissions and everything its parents hold. Built-in roles
cannot be changed or deleted, but your own roles can inherit from them.

### `viewer`

Sees the admin dashboard without changing anything.

Own permissions: `system.read`, `users.read`, `groups.read`, `policies.read`, `roles.read`, `igloos.read_all`, `hosting.read_all`.

Holds 7 of the 68 permissions in all.

### `auditor`

Reads and exports the audit log and the data access report.

Inherits from: `viewer`.

Own permissions: `audit.read`, `audit.export`, `data.report.read`, `config.export`.

Holds 11 of the 68 permissions in all.

### `command_auditor`

An auditor who may also read the commands people ran.

Inherits from: `auditor`.

Own permissions: `command_audit.read`.

Holds 12 of the 68 permissions in all.

### `helpdesk`

Supports users day to day: suspends accounts, controls igloos, decides requests.

Inherits from: `viewer`.

Own permissions: `users.suspend`, `users.preprovision`, `status.manage`, `igloos.control`, `igloos.support_access`, `access_requests.decide`, `downloads.approve_any`, `ops.live.view`, `ops.queue.manage`.

Holds 16 of the 68 permissions in all.

### `security`

Helpdesk, plus responding to incidents: alerts, quarantine, legal hold, freeze and emergency stop.

Inherits from: `helpdesk`.

Own permissions: `alerts.read`, `alerts.manage`, `igloos.quarantine`, `igloos.legal_hold`, `forensics.export`, `ops.freeze`, `ops.emergency_stop`, `ops.logs.read`, `ops.logs.read_workspace`, `hosting.revoke_any`, `hosting.names.manage`.

Holds 27 of the 68 permissions in all.

### `finance`

Sees all usage, sets budgets and proposes rates.

Inherits from: `viewer`.

Own permissions: `usage.read_all`, `budgets.manage`, `rates.propose`.

Holds 10 of the 68 permissions in all.

### `policy_admin`

Manages groups, the catalogues, reviews and learning, and proposes policy changes.

Inherits from: `viewer`.

Own permissions: `policies.propose`, `groups.manage`, `groups.members.manage`, `catalog.egress.manage`, `catalog.data.manage`, `catalog.registries.manage`, `catalog.templates.manage`, `catalog.ai.manage`, `catalog.secrets.manage`, `catalog.dlp.manage`, `catalog.projects.manage`, `reviews.manage`, `learning.manage`, `learning.report`.

Holds 21 of the 68 permissions in all.

### `approver`

Approves changes that need a second person, and requests for data.

Inherits from: `viewer`.

Own permissions: `changes.approve`, `data.grants.approve`.

Holds 9 of the 68 permissions in all.

### `compliance`

Manages information barriers and approves crossings.

Inherits from: `viewer`.

Own permissions: `barriers.manage`, `barriers.cross_approve`, `barriers.exempt`, `audit.read`, `data.report.read`.

Holds 12 of the 68 permissions in all.

### `privacy_officer`

Exports and erases a person's data on request.

Inherits from: `viewer`.

Own permissions: `privacy.manage`, `audit.read`.

Holds 9 of the 68 permissions in all.

### `admin`

Runs Iglu: everything helpdesk, security, finance, policy admins and approvers can do, plus roles, settings and the platform.

Inherits from: `helpdesk`, `security`, `finance`, `policy_admin`, `approver`.

Own permissions: `roles.manage`, `roles.assign`, `settings.manage`, `config.export`, `config.import`, `cluster.manage`, `backups.manage`, `upgrades.manage`, `integrations.manage`, `users.merge`, `igloos.delete_any`, `igloos.transfer_any`, `igloos.export_any`, `hosting.inspect`, `ops.logs.read`.

Holds 60 of the 68 permissions in all.
