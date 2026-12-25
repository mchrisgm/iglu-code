# Audit events

Every audited action is a row in `audit_events` (spec §21), in one hash chain. This
page lists the action names. They are stable: a name is never reused for something
else, and a renamed action keeps its old name working in filters.

## Rules

- A name is dotted, lower case: `<area>.<object>.<verb>` or `<area>.<verb>`, such as
  `igloo.create` or `policy.change.approve`.
- `outcome` is `success`, `failure` (it went wrong) or `denied` (Iglu refused).
- The actor's name, IP address and browser are sealed with the actor's own data key.
  `details_json` names people by user ID only and never holds tokens, secret values,
  prompts, command text or file contents.
- An event is saved together with the change it records: if one cannot be saved, neither is,
  and the person sees an error. Only work that is not in Iglu's database alone, such as a
  repository made at GitHub, an export or an igloo's file, has its event written right
  after it (D-971).
- An action taken from a page an editor's deep link opened (spec §12.20) carries
  `source: editor` in its details, unless the event names a `source` of its own.
- A decision taken from a ServiceNow or Jira ticket (spec §13.5) carries `source: ticket`
  and the ticket's number as `client`. The actor is who decided there, when they have an
  Iglu account; without one, only the request itself names them.

## Actions

The list grows as each feature records its events. A refused request (403, 404, 409)
changes nothing and records nothing, except a refused sign-in.

| Action | Target | When | Details |
|---|---|---|---|
| `auth.login` | user | Someone signs in (`success`), or a sign-in fails (`failure`) or is refused (`denied`: suspended, kept out by the provider, or a conditional access policy). A failed sign-in has no actor. | `reason` on a failure or refusal: `sign_in_failed`, `access_denied`, `policy` or `not_fresh` (the provider did not say that the person had just signed in) |
| `auth.logout` | user | Someone signs out. | |
| `auth.break_glass` | user | Someone signs in with the [break-glass account](admin/break-glass.md) (`success`), or tries with a wrong or reused password or code, or outside the window (`denied`). | |
| `auth.passcode` | user | Someone enters the passcode of [an Iglu at home](admin/home.md) on a device (`success`), or is refused (`denied`). A refused attempt has no user. | `reason` when refused: `wrong`, `too_many` (30 wrong ones in an hour) or `not_near` (from outside the home network) |
| `first_start.finish` | installation | Somebody sets Iglu up [in the browser](admin/home.md#the-first-start). The actor is the owner at home, and nobody for a company. | `kind`: `home` or `company`; `proxmox`: whether a server was connected |
| `first_start.restore` | installation | Somebody puts a [backup](admin/home.md#restore-from-a-backup) back in the browser instead of setting Iglu up. It has no actor, and follows the events that the backup brought. | `made_at`, `version`, `igloos`: of the backup |
| `home.backup` | home | Iglu makes a backup of itself: the owner downloads one or chooses a folder, or it is the daily one, with Iglu as the actor; or somebody runs `iglu-admin backup`, at a company too, with no actor. | `to`: `download`, the folder or the file; from the command, `host` |
| `home.backup_setup` | home | The owner chooses the passphrase of the backups (`denied` with a wrong passcode), or the folder for the daily ones. | `passphrase`: true; or `folder`, empty when the daily ones end |
| `home.features` | home | The owner switches features on or off. | `off`: the ones that are off now |
| `home.https` | home | The owner makes a certificate for HTTPS, or has Iglu refuse plain HTTP or answer it again. | `host`: the address that the certificate is for; or `only`: whether plain HTTP is refused. Refusing it signs the other devices, the assistants and the `iglu` command out |
| `home.passcode` | home | The owner changes the passcode or where it is taken from (`success`), or gives the present one wrong (`denied`); or somebody runs `iglu-admin home passcode`, with no actor. | `passcode`: whether it changed; `signed_out_others`, `anywhere`; from the command, `host` |
| `home.proxmox` | home | The owner connects a Proxmox server. | `address`, `storage` |
| `home.github` | home | The owner connects GitHub with a token. | `login` |
| `home.github_removed` | home | The owner disconnects GitHub, and Iglu forgets the token. | |
| `home.policy` | policy | Iglu brings the policy "Home" in line with the catalogues, such as a new template or a larger node. The actor is "Iglu (home)". | |
| `cli_login.approve`, `cli_login.deny` | user | Someone approves or refuses a sign-in of the `iglu` command on the Device page (spec §24.7). | `scopes`, `os`, `version` |
| `cli_token.issue` | cli_token | An approved sign-in collects its token, or a person makes a key for an AI assistant. | `scopes`; for assistants also `kind`: `app` or `key`, and a key's `name` and `days` |
| `cli_token.revoke` | cli_token | A machine is signed out or an AI assistant disconnected: by itself, from Profile, or because its refresh token was used twice. | `reason`: `logout`, `profile` or `refresh_token_reused` |
| `ssh_key.add`, `ssh_key.remove` | ssh_key | Someone registers an SSH key on Profile, or removes one (spec §26.3). | `fingerprint`, `type`, `expires_at` |
| `settings_sync.restore` | settings_sync | Someone made an earlier version of their editor settings the one that new igloos start with (spec §26.1). | |
| `settings_sync.clear` | settings_sync | Someone deleted every version of their editor settings. | `versions`: how many |
| `dotfiles.set` | dotfiles | Someone chose the repository their new igloos get dotfiles from (spec §26.2). | `provider`, `repo`, `script` |
| `dotfiles.clear` | dotfiles | Someone removed that choice. | |
| `assistant.connect` | user | A person connected an AI assistant (extension §51.1). | `name`, which the assistant gives itself, `redirect_host`, `rights` |
| `assistant.refuse` | user | A person refused an AI assistant. | `name`, `redirect_host` |
| `assistant.confirm_admin` | cli_token | A person confirmed that an assistant may go on using their admin roles. | |
| `mcp.call` | mcp_tool | An AI assistant called a tool at `/mcp` or through `iglu mcp` (spec §26.4, extension §52), named by the target. A call that policy refuses is `denied`. Calls over the limit per minute are recorded up to that same number per minute. | `arguments` (secrets masked, 200 characters each), `action`, `client` (`mcp`), `result`: `ok`, `preview`, or the refusal's code, such as `mcp_off`, `read_only`, `logs_off`, `rate_limited`, `bad_arguments`, `not_found`, `bad_preview` or `preview_expired` |
| `tunnel.open` | tunnel | The `iglu` command opened a port of an igloo, or one of its sites, on its person's computer. One event for each port or site, not for each connection. | `igloo_id`, `port` and, for a site, `site_id` |
| `tunnel.close` | tunnel | The tunnel ended. | As `tunnel.open`, with `reason` (`finished`, `signed_out`, `killed`, `not_allowed`, `quarantined`, `emergency_stop`, `site_closed`, `not_owner`, `stopping`, `server_stopped` or `unchecked`), `bytes_in` (to the igloo) and `bytes_out` |
| `tunnel.kill` | tunnel | Someone closed a tunnel from the live console. | `igloo_id`, `port` or `site_id`, `owner` |
| `ssh_session.open` | ssh_session | Someone's own editor or terminal connected to an igloo through the SSH gateway (spec §26.3). One event for each connection. A connection that is refused after its key was recognised is `denied`, and its target is the `ssh_key`. | `igloo_id`, `ssh_key_id`; `denied`: `reason` (`suspended`, `key_expired`, `not_found`, `local_ide_off`, `no_ssh_server`, `quarantined` or `emergency_stop`) |
| `ssh_session.close` | ssh_session | The connection ended. | As `ssh_session.open`, with `reason` as for `tunnel.close`, where `signed_out` is a key that was removed or expired, or `unreachable` when the igloo's SSH server could not be reached, `bytes_in` (to the igloo) and `bytes_out` |
| `ssh_session.kill` | ssh_session | Someone closed a connection from the live console. | `igloo_id`, `ssh_key_id`, `owner` |
| `desktop_session.open` | desktop_session | A Windows igloo's desktop opened in someone's browser (spec §12.18). One event for each time it connects. | `igloo_id`, `recorded` (whether the screen is recorded), `copy` and `paste` (whether text and files may leave and enter the igloo) and, for support staff, `owner` and `support`; for a [guest](admin/collaboration.md) `owner`, `guest` (their role), `joined` (the owner's desktop session) and `watches` (whether they only look) |
| `desktop_session.close` | desktop_session | The desktop closed. | `igloo_id`, `owner`, `support` and the guest's details as when it opened, `reason` as for `tunnel.close`, or `owner_left` when the owner closed the desktop a guest looked at, `settings_changed` when its recording, copying or files were set otherwise, `not_recorded` when a desktop that must be recorded was not, `drive_full` when its files passed the limit, `bytes_in` (to the igloo) and `bytes_out` |
| `desktop_session.kill` | desktop_session | Someone closed a desktop from the live console. | `igloo_id`, `owner` |
| `break_glass.setup` | user | `iglu-admin breakglass setup` makes the account or a new key. No actor. | `host` |
| `break_glass.enable` | user | `iglu-admin breakglass enable` switches it on. No actor. | `host`, `until` |
| `break_glass.disable` | user | `iglu-admin breakglass disable` switches it off. No actor. | `host` |
| `identity.link` | user | Someone links another sign-in account. | `provider` |
| `identity.unlink` | user | Someone unlinks one, or an admin takes one off them. | `provider` |
| `identity.test_sign_in` | sign_in_provider | An admin tests sign-in with the firm's [OpenID Connect provider](admin/sign-in-oidc.md) (`success`), or the test fails (`failure`). | `issuer`, `login` the provider sent, `problem`, `refreshed`, `signed_in_again` |
| `identity.oidc_accounts_disable` | sign_in_provider | An admin sets another issuer and confirms that it is another provider: the accounts at the last one are disabled. | `issuer`, the new one, and `accounts`, how many |
| `identity.oidc_client_change` | sign_in_provider | An admin sets another client ID and confirms it: everybody else who signed in with the last one is signed out and has a day to sign in again. | `accounts`, how many |
| `identity.company_change` | sign_in_provider | Another provider becomes the [company sign-in](admin/sign-in-oidc.md#make-it-the-company-sign-in): an admin changes it in Settings, or somebody runs `iglu-admin company-provider` (no actor). | `from`, `sessions_ended`, `assignments_stopped`, `people_lost_roles`, and `host` for the command |
| `scim.token.create` | scim_token | An admin makes a [SCIM](admin/scim.md) token for the firm's identity provider. | `label`, `addresses`, `expires_at` |
| `scim.token.revoke` | scim_token | An admin ends one. | `label` |
| `scim.person.create`, `scim.person.change`, `scim.person.delete` | scim_person | The provider adds, changes or deletes a person's record. Nobody is the actor. A request that changes nothing is not recorded. | `token` (ID), `token_label`, `from` (address); `active` and `restored` when it was made; `fields` that changed, without their values |
| `scim.person.bind` | scim_person | A record turned out to be that of a person in Iglu, whose groups and department come from it afterwards. | `user_id`, and the token when a request brought it about |
| `scim.group.create`, `scim.group.change`, `scim.group.delete` | scim_group | The provider adds, changes or deletes a group, or changes who is in it. | The token's three as above, `name`; `added`, `removed` and `name_before`, and `added_people` and `removed_people`, the records' IDs |
| `scim.sessions.end` | sign_in_provider | **Let in only people of the SCIM directory** is on, and people whom the directory does not have as active were signed out. Nobody is the actor. | `sessions_ended` |
| `scim.directory.delete` | sign_in_provider | An admin sets another issuer: the records and tokens of the last provider are deleted. | `issuer`, the new one, and `records`, how many |
| `identity.ado_push_link` | user | Someone lets Iglu push to Azure DevOps for them (`success`), or the account they chose is refused (`denied`). | `reason` when refused |
| `identity.ado_push_unlink` | user | Someone takes that back. | |
| `user.suspend` | user | An admin suspends a person by hand, or takes off the sign-in page the last provider the person can sign in with; or the SCIM directory says that they left. | `reason` in the second case, and `directory` in the third, with the token's three as for `scim.person.change` |
| `user.reinstate` | user | An admin lets them back in, or the SCIM directory has somebody as active again whom it had suspended. | `reason` `directory` in the second case, with the token's three; `still_refused_by` when something else still keeps them out |
| `user.merge` | user | An admin merges this person into another ([When someone leaves](admin/offboarding.md#merging-two-records-of-one-person)). | `into`, `renamed_igloos` (`old → new`) |
| `user.sessions.revoke` | user | An admin signs a person out everywhere. | |
| `access.check` | user | An admin asks Check access about a person. | `permission`, `target_user_id`, `allowed` |
| `role.create`, `role.change`, `role.delete` | role | A custom role is made, changed or deleted. | `name`, `version` |
| `role.assignment.create`, `role.assignment.delete` | role_assignment | A role is given or taken away. | `role`, `principal_type`, `principal_id`, `scope`, `eligible` |
| `role.activate` | role_assignment | Someone switches on an eligible role. | `role`, `scope`, `until`, `reason` |
| `group.create`, `group.change`, `group.delete` | group | A group is made, changed or deleted. | `name`, `cost_centre`, `version` |
| `group.members_export` | group | Someone downloads a group's members as CSV (spec §13.4). | `rows`, `sha256` |
| `group.members.add` | group | People are added by hand or by import. | `users` (IDs), `expires_at`, `import` (`list` or `csv`) |
| `group.members.remove` | group | A hand-added member is removed. | `users` |
| `group.owners.change` | group | A group's owners are replaced. | `owners` (IDs), `version` |
| `budget.change` | group | A group's monthly budget is set or taken away (§14.4). | `amount` (null for none), `alert_thresholds`, `version` |
| `budget.threshold` | group | What is billed to a group and those below it passes one of its alert percentages. Recorded as done by "Iglu (budgets)". | `month`, `threshold`, `spent`, `budget`, `currency` |
| `budget.top_up_ask` | group | A group owner asks for more budget this month. | `top_up`, `month`, `amount`, `reason` |
| `budget.top_up_approve`, `budget.top_up_reject` | group | Someone else with `budgets.manage` decides it. | `top_up`, `month`, `amount`, `requested_by`, `note` |
| `usage_rates.add` | usage_rates | Someone with `rates.propose` adds rates (§14.3). | `effective_from`, `currency` |
| `usage_rates.remove` | usage_rates | They remove rates that have not begun. | |
| `usage.export` | | Someone downloads usage as CSV (§14.5). | `scope` (`mine`, `groups` or `all`), `detail` (`month` or `hour`), `from`, `to` |
| `usage.chargeback` | | Someone with `usage.read_all` opens or downloads a month's chargeback statement. | `month`, `cost_centre` |
| `group.quotas_change` | group | A group's pooled quotas are set (§5.8). | `limits` (the whole set; a missing limit is none), `version` |
| `group.link.add`, `group.link.remove` | group | A group is linked to, or unlinked from, an Entra group or GitHub team. | `provider`, `ref` |
| `policy.create`, `policy.change` | policy | A policy is made or replaced. | `name`, `kind`, `version`, `fields` (the whole policy) |
| `policy.delete` | policy | A policy is deleted. | |
| `barrier.create`, `barrier.change` | barrier | An information barrier is made or changed, switched off included (spec §5.9). | `name`, `mode`, `enabled`, `owner`, `side_a`, `side_b` (group IDs), `version` |
| `barrier.blocked` | barrier | An information barrier stopped someone reaching a person or their igloo (spec §5.9); outcome `denied`. Hiding people from a search or list is not recorded. | `other` (user ID), `purpose` (`inspect`, `membership`, `site_view`, `site_share`, `share`, `share_view`, `collaborate` or `transfer`), `mode`; `group` for a membership |
| `anomaly_rule.create`, `anomaly_rule.change` | anomaly_rule | Someone with `alerts.manage` adds or changes an anomaly rule (spec §17.2). | The rule: `name`, `version`, `signal`, `condition`, `window_minutes`, `threshold`, `severity`, `scope_groups`, `exempt_groups`, `actions`, `cooldown_minutes`, `enabled` |
| `anomaly_rule.delete` | anomaly_rule | Someone with `alerts.manage` deletes an anomaly rule that did not come with Iglu. | |
| `alert.raise` | alert | An anomaly rule raised an alert (spec §17); no actor. More of the same within the rule's cooldown is counted on the alert and not recorded again. | `rule`, `severity`, `value`, `threshold`; `user_id`, `igloo_id` or `group_id` for what it is about |
| `alert.action` | alert | Iglu did what the rule asks besides alerting, or could not (`failure`); no actor. A stop, a quarantine or a freeze has its own event too. | `rule`, `action` (`notify_owner`, `stop`, `quarantine` or `freeze_user`) |
| `alert.acknowledge` | alert | Someone with `alerts.manage` says they are looking at an alert. | `rule`, `severity` |
| `alert.assign` | alert | Someone gives an alert to a person, or takes it from them. | `rule`, `severity`, `assignee` (null for nobody) |
| `alert.resolve`, `alert.false_positive` | alert | Someone closes an alert. | `rule`, `severity`, `note` |
| `barrier.report` | barrier | Iglu newly finds people on both sides of a barrier in force, or something shared before that it now cuts off (spec §5.9). | `both_sides` (user IDs), or `suspended` (`kind`, `id` and `people` of each) |
| `barrier.override` | group | A `barriers.manage` holder adds people to a group although it puts them on both sides of a barrier (spec §5.9). | `conflicts` (each `user`, `barrier`, `barrier_id`), `reason` |
| `barrier.crossing_request` | barrier_crossing | Someone asks to cross a barrier, for themselves or, with `barriers.manage`, for someone else (spec §5.9). | `barrier`, `user`, `counterpart` (IDs), `reason`, `days`, `status`; for a crossing to one igloo, site or project, `resource_kind` and `resource` too |
| `barrier.crossing_approve`, `barrier.crossing_reject`, `barrier.crossing_revoke` | barrier_crossing | A `barriers.cross_approve` holder decides or ends a crossing. | as `barrier.crossing_request`, plus `note` |
| `barrier.crossings_export` | barrier | Someone downloads the crossings register as CSV. | `rows` |
| `policy.attach`, `policy.detach` | group | A policy is put on, or taken off, a group. | `policy` |
| `policy.group_value.set` | policy | A per-group value is set from Settings. | as `policy.change`, plus `group`, `key` |
| `override.set`, `override.delete` | user | A person's override is set or removed. | `fields`, `reason`, `expires_at`, `version` |
| `change_request.propose` | change_request | A governed change waits for a second person (spec §13.1). The change itself is recorded under its own action when it applies. | `kind`, `target`, `operation`, `mode` |
| `change_request.apply` | change_request | A governed change applies at once with no second person: approval is switched off, or bootstrap mode. The change itself is recorded under its own action. | `kind`, `target`, `operation`, `mode` |
| `change_approval.off` | setting | The server started with change approval switched off (`REQUIRE_FOUR_EYES=false` or the setting); no actor. | |
| `change_request.approve` | change_request | An approver approves it; it applies in the same transaction, recorded under its own action with its author as the actor. | `kind`, `target`, `operation`, `mode` |
| `change_request.reject` | change_request | An approver rejects it. | `kind`, `target`, `operation`, `mode` |
| `change_request.emergency` | change_request | An admin applies a change at once as an emergency, with a reason; the change itself is recorded under its own action. | `kind`, `target`, `operation`, `mode`, and `change_number` when Iglu asked for a ServiceNow change |
| `change_request.review` | change_request | A second person reviews an emergency change, or a bootstrap change once bootstrap mode is over. | `kind`, `target`, `operation`, `mode` |
| `change_request.withdraw` | change_request | Its author takes it back. | `kind`, `target`, `operation`, `mode` |
| `access_review.create` | access_review | Someone with `reviews.manage` schedules an access review (spec §13.3). | `group_ids` (absent: everything), `reviewer_rule`, `cadence`, `due_at` |
| `access_review.start` | access_review | A review opens and lists its items; no actor. | |
| `access_review.decide` | access_review_item | A reviewer keeps, removes or delegates one item. | `review_id`, `decision`, `subject_type`, `subject_id`, `user_id`, `delegated_to` |
| `access_review.remove` | the item's `subject_type` | A removal takes effect, at the close or at once; `failure` when it could not (the item keeps why). The actor is the reviewer, or none for an unanswered item. | `item_id`, `campaign_id`, `user_id`, `group_id` |
| `access_review.close` | access_review | A review closes on its due date; unanswered items follow its rule. No actor. Keeps the review's report summary. | `removals`, `auto_action`, `to_decide`, `answered`, `completion_percent`, `auto_decided`, `kept`, `removed`, `applied`, `failed`, `overdue_reviewers` (`id`, `name`, `items`) |
| `access_review.report` | access_review | Someone with `reviews.manage` downloads a review's report. | `format` |
| `access_request.create` | access_request | Someone asks for access. | `field`, `value`, `days`, `justification` |
| `access_request.withdraw` | access_request | They withdraw it. | |
| `access_request.decide` | access_request | An owner or helpdesk approves or denies it; an approval is the grant. | `status`, `field`, `value`, `days`, `note`, `grant_expires_at` |
| `settings.change`, `settings.ceiling.change` | setting | An admin changes a setting's value or its ceiling, or `iglu-admin dr point` points Iglu at its recovery site (no actor, with `via` and `host`). | `before`, `after` (`masked` for sensitive settings), `reset` |
| `audit.checkpoint` | | Iglu archived and purged expired events (retention). Verification starts here. | `last_id`, `last_hash`, `count`, `archive`, `archive_sha256`, `signature` |
| `command_audit.read` | igloo, or user when no igloo was chosen | A command auditor reads the commands typed in an igloo or by a person (spec §12.13). Written before the commands are shown: without it nothing is. Also written when they join a personal data export or a forensic bundle. | `reason`, `from`, `to`, `user`, `before` (from the second page on), `count`; for an export `for`, `request` and `approved_by`, for a bundle `for`; `left_out` when an export or a bundle could not hold them all |
| `session_recording.list` | igloo, or user when no igloo was chosen | A command auditor lists the recorded desktops of an igloo or a person (spec §12.18). | `reason`, `from`, `to`, `user`, `before` (from the second page on), `count` |
| `session_recording.read` | desktop_session | A command auditor plays a recorded desktop. Written before anything is shown: without it nothing is. Also written when recordings join a personal data export. | `reason`, `igloo_id`, `owner`, `user` (whose browser it was), `started`; for an export `for`, `request`, `approved_by` and `count`, with the person as the target |
| `command_audit.export_ask` | user | A privacy officer asks to include what this person typed in an export of their data (spec §21.1). | `request`, `reason` |
| `command_audit.export_approve`, `command_audit.export_decline` | user | A command auditor answers that request. A yes covers the officer's next export, within 7 days. | `request`, `requested_by`, `comment` |
| `privacy.erase.request` | user | A privacy officer asks for a person's erasure; their igloos are being deleted. | |
| `privacy.erase` | user | *Iglu* erased a person: the certificate of erasure. | `user_id`, `requested_by`, `requested_at`, `erased_at`, `deleted`, `retained`, `data_key` |
| `privacy.export` | user | A privacy officer exports everything Iglu holds about a person (subject access), or a person their own from My data. The file waits in the staging store. | `export`, `audit_events` (how many the bundle holds), `commands` (whether typed commands are in it); `self` for a person's own |
| `privacy.export.download` | user | Whoever asked for an export downloads it, which they can do once. | `export` |
| `privacy.purge` | privacy | The nightly privacy purge job's report (target id is the UTC day). | `counts` per data type; `skipped` with the reason per type it left alone |
| `audit.verify` | | The nightly check of the chain. `failure` means it found a break. | `checked`, or `broken_at` |
| `config.export` | | Someone downloads a configuration bundle (spec §13.4). | `selection`, `format`, `counts`, `sha256` of the bundle, `key_id` that signed it |
| `config.export_object` | | Someone downloads one object or settings category as YAML ("Export as YAML", spec §13.4). | `kind`, `id`, `format`, `group_members`, `entitlements`, `sha256` |
| `config.import` | | A configuration import applied (spec §13.4). | `summary` (objects per action), `strategy`, `mirror`, `mappings` chosen, `signature`, `redacted_filled` |
| `config.import_validate` | | An admin checks a configuration bundle before importing it (spec §13.4). | `import_id`, `signature` (status and key), `schema_version`, `counts`, the number of `problems` and `mappings`; `git_commit` when it was proposed from the configuration repository |
| `config.backup` | | Iglu writes the nightly configuration backup (spec §13.4); it has no actor. | `selection`, `counts`, `sha256` of the bundle, `key_id` that signed it, `path` |
| `config.git_commit` | | Iglu commits its configuration to the configuration repository (spec §13.4); it has no actor. | `repo`, `branch`, `commit`, `counts` of the files written or deleted, `change_requests` the commit names, `selection` |
| `config.git_drift` | | Iglu finds files edited in the configuration repository, or other ones than before (spec §13.4); it has no actor. | `repo`, `branch`, `commit` it read, `counts` of the edited files |
| `config.export_personal` | | Someone downloads their own igloo configurations and presets (spec §13.4). | `format`, `counts`, `sha256` of the bundle, `key_id` that signed it |
| `project.repo_create` | | Iglu creates a project's repository, or fails to. | `provider`, `location`, `name`, `template`, `visibility` |
| `project.create` | project | Someone makes a project (spec §10.1). | `name`, `slug`, `group`, `repos` |
| `project.change` | project | A project's name, description or group is changed. | `name`, `description`, `group`, each with `before` and `after` |
| `project.owner_change` | project | A project is given another owner. | `name`, `before`, `after` (user IDs) |
| `project.archive` | project | A project's owner archives it. | `name` |
| `project.members_change` | project | A project's collaborators change. | `before`, `after` (user IDs) |
| `project.repo_add`, `project.repo_remove` | project | A repository is linked to a project, or unlinked. | `provider`, `repo` |
| `project.team_add` | project | Iglu gives the location's GitHub team access to a repository it made; `failure` when GitHub refused. | `team`, `repo`, `error` |
| `project.starter_download` | project | An igloo fetches the starter files a new repository begins with. | `igloo_id`, `template_id`, `repo` |
| `project.initial_commit` | project | The first igloo pushes the starter's commit; `failure` when it could not. | `igloo_id`, `template_id`, `repo`, `problem` |
| `project.protection_apply` | project | Iglu protects a new repository's default branch with the firm's identity, or a person runs the step again; `failure` when the provider refused. | `profile`, `repo`, `provider`, `branch`, `error` |
| `project.protection_skip` | project | A new repository's default branch was left unprotected, because Iglu has no identity at that provider or the profile is gone. Always `failure`. | `profile`, `repo`, `provider`, `branch`, `reason` |
| `naming_rule.create`, `naming_rule.change`, `naming_rule.delete` | naming_rule | A naming rule is made, changed or deleted. | `name`, `version`, `applies_to`, `template`, `allowed_pattern`, `user_editable`; none on a deletion |
| `branch_protection_profile.create`, `branch_protection_profile.change`, `branch_protection_profile.delete` | branch_protection_profile | What new repositories' default branches ask for is added, changed or deleted. | `name`, `version`, `require_pull_requests`, `min_reviewers`, `block_force_push`, `required_checks`; none on a deletion |
| `repo_location.create`, `repo_location.change`, `repo_location.delete` | repo_location | A place where people may make repositories is added, changed or deleted. | `name`, `version`, `provider`, `org`, `ado_project`, `github_team_slug`, `allowed_visibilities`, `branch_protection_profile_id`, `enabled`; none on a deletion |
| `repo_template.create`, `repo_template.change`, `repo_template.delete` | repo_template | A repository starter is added, changed or deleted. | `name`, `version`, `source`, `ref`, `enabled`; none on a deletion |
| `repo_template.archive_purge` | none | Iglu deletes an uploaded starter that nothing has used for a day. | `ref` |
| `repo_template.archive_upload` | none | An admin uploads a starter's files. | `ref` (their hash), `bytes`, `files` |
| `project.export_settings` | | Someone downloads a project's settings as a file (spec §10.1). | `name`, `sha256` |
| `project.import` | | An approved configuration import writes a project (spec §13.4). | `name`, `owner` |
| `igloo.export_settings` | | Someone downloads an igloo's configuration (spec §13.4). | `igloo_id`, `format`, `sha256` |
| `igloo_definition.save` | igloo_definition | Someone saves an igloo settings file as a saved definition (spec §13.4). An import's definitions are in its `config.import` event. | `name`, `owner`, `template_id` |
| `igloo_definition.provision` | igloo_definition | Someone makes an igloo from a saved definition of theirs, or an admin does for them (the actor is then not the `owner`); the definition is then deleted and the igloo's own `igloo.create` comes with it. | `name`, `owner`, `template_id` |
| `igloo_definition.delete` | igloo_definition | Someone deletes one of their saved definitions. | `name`, `owner`, `template_id` |
| `audit.export` | | Someone downloads the audit log. | `format` and the filters used (`actor_upn` only as `given`) |
| `igloo.recover` | igloo | The startup recovery pass puts an igloo in error because its container is missing, or it or the reconcile loop finds the igloo stuck in a transitional state for over 15 minutes. No actor (Iglu itself). | `from`, `to` (`error`), `reason` (`container_missing` or `stuck`) |
| `igloo.secret_detected` | igloo | A commit or push in the igloo matched a secret-scanning rule (spec §12.12): `denied` when block mode stopped it, `success` when warn mode let it through. The actor is the igloo's owner. Never the secret. | `hook` (`pre-commit` or `pre-push`), `outcome` (`blocked` or `warned`), `repo`, `rule`, `file`, `line`, `commit` (pushes), `at` |
| `igloo.git_credential` | igloo | An igloo asks for a git credential (spec §12.10); `denied` when the repository, the provider or pushing is not allowed. | `host`, `provider`, `repo`, and whether it may push or why it was refused |
| `secret.fetch` | igloo | Iglu reads a catalogue secret from the secrets store for an igloo, or a registry's sign-in; `failure` when it could not. | `owner`, `secret` and `env_var`, or `registry`; `keyvault_secret_name` |
| `personal_secret.create`, `personal_secret.change`, `personal_secret.rotate` | user | Someone adds a personal secret, changes where it goes, or gives it a new value. Never the value. | `secret` (its name), `delivery`, `igloos`, `expires` |
| `personal_secret.delete` | user | Someone deletes one, or *Iglu* does when they have been suspended too long. | `secret`, `reason` |
| `personal_secret.inject` | igloo | Iglu puts a personal secret into its owner's igloo; `failure` when it could not. | `owner`, `secret`, `delivery` |
| `secret_catalog.create`, `secret_catalog.change`, `secret_catalog.delete` | secret | An entry of the secrets catalogue is made, changed or deleted. | `name`, `keyvault_secret_name`, `env_var`, `classification`, `owner`, `version`; none on a deletion |
| `egress.deny` | igloo, or network when no igloo has the address | The egress proxy refuses a connection: the first a minute to the same host for the same reason, at most 20 an igloo a minute. | `user_id`, `host`, `port`, `reason` |
| `egress_set.create`, `egress_set.change`, `egress_set.delete` | egress_set | An egress set is made, changed or deleted. | `name`, `version`, `domains`, `owner`, `review_due`; none on a deletion |
| `package_registry.create`, `package_registry.change`, `package_registry.delete` | package_registry | A package registry is added, changed or deleted. | `name`, `version`, `ecosystem`, `url`, `auth`, `secret_name`, `ca_bundle`, `trusted_host`, `public_upstream`, `enabled`; none on a deletion |
| `package_registry.test` | package_registry | An admin tests one; `failure` when it did not answer well. | `url`, `status`, `error` |
| `package_profile.create`, `package_profile.change`, `package_profile.delete` | package_profile | A registry profile is made, changed or deleted. | `name`, `version`, `entries`, `options`; none on a deletion |
| `ca_bundle.create`, `ca_bundle.change`, `ca_bundle.delete` | ca_bundle | A CA bundle is added, changed or deleted. | `name`, `version`, `fingerprints`; none on a deletion |
| `code_quality_profile.create`, `code_quality_profile.change` | code_quality_profile | A code-quality profile is made or changed. | `name`, `version`, `hooks`, `max_file_kb` |
| `dlp_pattern.create`, `dlp_pattern.change` | dlp_pattern | A pattern the download check looks for is made or changed. | `name`, `version`, `regex` |
| `download.request` | download | Someone asks to take files out of an igloo (spec §16.2), or to publish them as a site (§24.2). | `igloo`, `igloo_name`, `requester`, `files` (paths, sizes, hashes), `total_bytes`, `findings` (how many), `status`; for a site also `site`, `site_name`, `file_count` and `files_sha256` over the whole list, with only the first 20 in `files` |
| `download.blocked` | igloo | The checks refuse a request, to download or to publish; outcome `denied`. | `paths`, `blocked` |
| `download.approve`, `download.reject` | download | An approver decides one. | as `download.request`, plus `comment` |
| `download.cancel` | download | Iglu ends a suspended person's waiting request or unused link and deletes its files. No actor. | `igloo`, `igloo_name`, `requester`, `reason` |
| `duplicate.request` | download | Someone asks for leave to duplicate their igloo once (spec §25.1). | `igloo`, `igloo_name`, `requester`, `status`, `justification` |
| `duplicate.approve`, `duplicate.reject` | download | An approver decides one. | as `duplicate.request`, plus `comment` |
| `export.request` | download | Someone asks to export the work folder of an igloo (spec §25.3): its owner, or for the organisation someone with `igloos.support_access` (`staff`). Iglu begins to make the archive. | `igloo`, `igloo_name`, `owner`, `requester`, `staff`, `justification`, `status` |
| `export.ready`, `export.failed` | download | The archive is made, or could not be (`failure`). | as `export.request`, plus `files` (the archive's name, size and hash), `total_bytes`, `findings` (how many), `file_count` and `unpacked_bytes` (of the files in it), `left_out` (how many were), `without` (the folders left out on request), and for a failure `problem` |
| `export.approve`, `export.reject` | download | An approver decides one. | as `export.ready` without `owner` and `staff`, plus `comment` |
| `export.file` | download | The requester downloads the archive; `failure` when it did not arrive whole. | as `export.approve`, plus `uses_left`, `sent` |
| `download.direct` | igloo | With downloads on, an app of the igloo (JupyterLab, RStudio, VS Code, or the desktop of a Windows igloo) sends its owner's browser a file: when it is saved, or shown and looks like it holds a secret; `denied` when it is a blocked type or too large. | `app`, `file`, `bytes`, `findings` (how many), or `reason` |
| `download.file` | download | The requester uses the link; `failure` when the file did not arrive whole. | as `download.request`, plus `uses_left`, `sent` |
| `igloo.enrol` | igloo | An igloo's agent enrols (`success`) or its enrolment is refused (`denied`). The actor is the agent's address. The target is a `restore_drill` when a restore drill restored it. | `source`, `build_id`, `reason` on a refusal |
| `igloo.reconcile` | igloo | The reconcile loop fixes drift: settings lowered to the owner's entitlements, the agent configuration pushed, or the firewall put back; or it finds that smaller processors, memory or docker wait for a restart and tells the owner (once for each change). No actor. | `what` (`settings`, `agent_config`, `firewall` or `restart_needed`), `changes` |
| `igloo.create` | igloo | Someone makes an igloo from the new-igloo dialog, by moving an igloo to a newer template version, by duplicating one, or an admin by importing a full export for someone; it is queued, or waits for capacity. | `name`, `owner`, `template`, `version`, `repos` (how many), `moved_from` (the old igloo, for a move), `restored_from` (the backup, for a restore as a new igloo), `duplicated_from` and `save_point` (the igloo copied, and the save point if not its disk as it was), `imported` (for an import: `node`, `disk_gb`, and the `export`, `igloo` and `owner` it comes from when Iglu made the file) and the admin's `reason`, `waiting` (the reason, when it waits), `repo_setup` (the repository, file, digest and number of steps, when it is set up from its repository's file), `pr` (`provider`, `repo` and `number`, when it is for a pull request) |
| `igloo.wait` | igloo | A start or resume does not fit a pooled quota and waits (§5.8). | `owner`, `action`, `reason` |
| `igloo.admit` | igloo | A waiting new igloo fits now and joins the provision queue. No actor. A waiting start or resume that gets in is recorded as `igloo.start` or `igloo.restore` with `admitted_after_wait`. | `owner`, `action` |
| `igloo.wait_cancel` | igloo | Someone stops an igloo waiting; a waiting new igloo is deleted. An admin with `ops.queue.manage` may do it for the owner. | `owner`, `by_admin` when an admin did it |
| `igloo.wait_promote` | igloo | An admin with `ops.queue.manage` moves a waiting request to the front of the capacity queue. | `owner`, `by_admin` |
| `igloo.wait_fail` | igloo | A wait passes `capacity.queue_timeout_minutes`, or the action is refused when its turn comes (`failure`). No actor. | `owner`, `reason` |
| `settings.tamper` | user | A request to make an igloo asks for settings or a template beyond the person's entitlement, which the dialog never offers (`denied`, answered 422). The one refusal recorded, as the spec asks. | `fields` (the refused setting keys; `template_id` for the template) |
| `igloo.duplicate` | igloo | Someone duplicates this igloo (spec §25.1): its owner, or an admin with `igloos.control`. The copy has an `igloo.create` event that names this igloo. | `owner`, `duplicate` (the copy's ID), `name`, `save_point`, `stopped`, `jobs` (they were copied too), and an admin's `reason` |
| `igloo.copy` | igloo | Iglu begins to copy an igloo's disk for a duplicate. No actor. | `owner`, `from`, `duplicate`, `save_point` |
| `igloo.transfer_offer` | igloo | Someone offers the igloo to another person (spec §25.2): its owner, or an admin with `igloos.transfer_any`. | `owner`, `to`, `offer` (its ID), `offered_by` when an admin did it, `message` (an admin's reason), `checks` (what the pre-check found: `repos`, `settings`, `data`, `jobs`, `sites`) |
| `igloo.transfer_decline`, `igloo.transfer_withdraw` | igloo | The recipient declines the offer, or the side that made it takes it back. | `owner`, `to`, `offer`, `offered_by` |
| `igloo.transfer_expire` | igloo | Nobody answered an offer within 7 days, or the recipient can no longer accept it. No actor. | `owner`, `to`, `offer`, `offered_by` |
| `igloo.transfer` | igloo | The recipient accepts, and Iglu begins to stop and save the igloo; or that failed (`failure`) and it stays with its owner. An igloo in the archive has no such event. | `owner`, `to`, `offer`, `reason` for a failure |
| `igloo.transfer_out`, `igloo.transfer_in` | igloo | The igloo has its new owner: one event for the previous owner and one for the new one. | `owner` (the previous one in `transfer_out`, the new one in `transfer_in`), `from`, `to`, `offer`, `offered_by`, `name`, `name_before`, `jobs_removed`, `checks` |
| `igloo.export` | igloo | An admin with `igloos.export_any` has the whole igloo backed up to the export storage (spec §25.3), and Iglu begins to stop it; or that failed (`failure`). | `owner`, `export` (its ID), `storage`, `reason` |
| `igloo.export_ready`, `igloo.export_failed` | igloo | The export is on its storage, or could not be made (`failure`). No actor when Iglu was restarted meanwhile. | `owner`, `export`, `file`, `bytes`, and for a failure `problem` |
| `igloo.export_delete` | export | An admin deletes an export and its file. | `owner`, `igloo` (its name), `file` |
| `igloo.settings` | igloo | The owner edits a running, stopped or saved igloo's settings (spec §5.4). Not recorded when nothing changed. | `owner`, `status`, `changes` (each key with `before` and `after`) |
| `igloo.setup` | igloo | An igloo ran the setup steps its repository declares (spec §11.1), or one of them failed. The actor is "Iglu (repository setup)". | `name`, `owner`, `repo`, `file`, `sha256`, `steps`, and for a failure `failed_step` and `result` (failed, timed_out or cancelled) |
| `igloo.setup_retry` | igloo | The owner runs those steps again. | `repo`, `file`, `sha256`, `from_step` |
| `igloo.pr_update` | igloo | The owner brings an igloo to its pull request's newest commit ("Update to latest", spec §11.2). Recorded when it begins; how it ends is in the igloo's events. | `owner`, `from`, `pr` (`provider`, `repo`, `number`), `discarded` (they agreed to lose work that is not pushed) |
| `igloo.pr_keep` | igloo | Someone makes an igloo for a pull request a normal one, which Iglu does not clean up: its owner, or an admin with `igloos.control`. | `name`, `owner`, `pr` |
| `igloo.app.add` | igloo | A workspace app is started in an igloo because its settings now name it (spec §12.15). Not recorded for the apps an igloo is built with. | `app`, `owner` |
| `igloo.app.session_start` | igloo | The browser of the owner, of a guest, or of support staff with access to the workspace trades an app's one-time ticket for a session on that app's address (spec §12.15, §20). | `app`, `until`, `support` (true for support staff), `guest` (a guest's role) |
| `igloo.app.session_end` | igloo | An app session ends (spec §12.13): it reaches its end (`expired`), its igloo stops (`stopped`) or is deleted (`deleted`), the support access or collaboration session it came with is over (`access_ended`), or the sign-in it came from ends (`sign_out`: signing out, being signed out everywhere, a suspension). Recorded within a minute, with the address and browser the session started from. | `app`, `started`, `duration_seconds`, `reason` |
| `igloo.app.remove` | igloo | A workspace app is stopped because the igloo's settings, its template or `features.terminal` no longer allow it (spec §12.15). | `app`, `owner` |
| `runtime.publish` | runtime | An admin publishes a runtime version: its first move to `current` or `supported` (spec §12.22). The target is the language and version, such as `python 3.12.8`. | `from`, `status` |
| `runtime.import` | runtime | An admin imports a runtime version into the runtime store, unpublished. A download whose SHA-256 differs from the published one, or whose upstream signature does not check out, is recorded as a failure and thrown away. | `url`, `sha256`, `signature_ok`; `reason` on failure |
| `runtime.block` | runtime | An admin blocks a runtime version, which starts its grace period. | `from`, `status` |
| `runtime.status` | runtime | Any other change of a runtime version's status. | `from`, `status` |
| `template.status` | template | An admin marks a template version current, deprecated or blocked (spec §12.7). The target is the template and version, such as `base 2026.12.1`. | `from`, `status` |
| `template.scan` | template | `iglu-admin template import-scan` stores a version's vulnerability scan (spec §12.7). The actor is the system, as for other commands run on the host. | `scanner`, `counts`, `fixable`, `threshold`, `deprecated` |
| `team_template.request` | team_template | Someone saves their igloo as a [team template](admin/team-templates.md) (spec §12.16). Every event of its making has `publish` (its ID), `name`, `igloo` and `author`. | `groups`, `keep_work`, `note`, `mode` |
| `team_template.clean` | team_template | The copy's agent removed what is personal. No actor. | `report`: how many files and bytes of each kind |
| `team_template.scan` | team_template | The node's iglu-hostd scanned it, or could not. No actor. | `scanner`, `counts`, `fixable`, `problem` |
| `team_template.approve`, `team_template.deny` | team_template | An owner of its groups, or a manager of templates, answers. | `for_groups`, `reason` |
| `team_template.publish` | team_template | A version is published: by the last approval, or by Iglu for a policy with `auto`. | `version`, `based_on`, `mode` |
| `team_template.withdraw`, `team_template.fail` | team_template | Its author withdraws it, or Iglu does after 30 days without an answer; or it could not be made or published (`failure`). | `error` for a failure |
| `team_template.status` | team_template | Someone who looks after it marks a version current, deprecated or blocked, or Iglu deprecates it. | `name`, `group`, `version`, `from`, `status`; `why` from Iglu |
| `team_template.edit` | team_template | Its name, description or groups change. | `name`, `was`, `group`, `groups` |
| `team_template.delete` | team_template | A version is deleted, or all of them. | `name`, `group`, `version` and `igloos`, or `versions` |
| `igloo.commands_lost` | igloo | An igloo's agent dropped recorded commands because Iglu did not answer, either for long enough to fill its store of 5,000 or when the igloo stopped (`failure`). No actor. | `owner`, `count` |
| `igloo.patch` | igloo | Someone asks for an igloo's security updates ("Patch now"): its owner, or an admin with `igloos.control`. Recorded when the action begins; the packages changed, or the failure, are in the igloo's `patch.done` or `patch.failed` event and the owner's notice. | `owner`, `from` |
| `igloo.runtime.upgrade` | igloo | Someone upgrades an igloo's default version of a language to a newer release line ("Upgrade Python 3.12 → 3.13", spec §12.22): its owner, or an admin with `igloos.control`. Recorded when the action begins, after the unpushed-work check. | `owner`, `from` (the igloo's status), `lang`, `from_version`, `to_version`, `save_point` |
| `igloo.runtime.patch` | igloo | A patch rollout moves an igloo's default version to the new patch (spec §12.22). A `failure` when the agent could not install it; the default stays. | `owner`, `lang`, `from_version`, `to_version`, `error` |
| `runtime.rollout.start` | runtime | Publishing a newer patch of a release line with a published older patch starts its staged rollout at 5%. | `stage` |
| `runtime.rollout.advance` | runtime | The reconcile loop moves a rollout to its next stage after `runtimes.rollout_stage_hours`. | `from`, `stage` |
| `runtime.rollout.pause` | runtime | A rollout pauses: on its own above 2% failures (`automatic`), or by an admin. | `stage`, `reason`, `automatic` |
| `runtime.rollout.resume` | runtime | An admin resumes a paused rollout; its failed igloos are tried again. | `stage` |
| `igloo.runtime.forced_switch` | igloo | Iglu switches an igloo away from blocked versions at its first start after their grace period (`runtimes.block_grace_days`), after an autosave of the stopped disk. | `owner`, `blocked`, `switched` |
| `igloo.archive` | igloo | Iglu moves an igloo saved for `saving.archive_after_days` to the archive (spec §12.8). Recorded when it begins; how it ends is in the igloo's events. No actor. | `owner`, `from`, `reason`, `storage`, `discarded` (the save points that go with its container) |
| `igloo.archive_tidy` | igloo | Iglu removes the container that a failed resume from the archive left. No actor. | `owner`, `from` |
| `igloo.site_recovery` | igloo | An igloo comes back from its newest backup: `iglu-admin dr restore` at the recovery site (spec §15.3, no actor), or the owner of a home, for igloos that Proxmox does not have. | `backup`, `taken` (when the backup was made), `was` (the igloo's status), `starts` (whether it starts by itself), `via`, `host` |
| `igloo.start`, `igloo.stop`, `igloo.restart` | igloo | Someone starts, stops or restarts an igloo: its owner, or an admin with `igloos.control`. A `start` with `from` `archived` resumes it from its archive. A `stop` with `from` `error` is the Retry that brings a failed igloo back, or, with `stop_id`, an emergency stop in `save_and_stop` mode shutting down the container a failed igloo still ran (it stays in error). Recorded when the action begins; how it ends is in the igloo's events. | `owner`, `from` |
| `igloo.snapshot`, `igloo.save_point.delete` | igloo | Someone takes a named save point of an igloo, or deletes one. Who may, as for start. | `owner`, `from`, `save_point` |
| `igloo.restore`, `igloo.reset` | igloo | Someone returns an igloo to a save point, or to `base`; on a saved igloo this resumes it from there. | `owner`, `from`, `save_point`, `discarded` (the later save points deleted with it) |
| `igloo.finish` | igloo | Someone finishes work on a running igloo: it saves (a named save point, or an autosave when the policy allows none) and stops. Who may, as for start. | `owner`, `from`, `save_point`, `replaced` (the named save point it took the place of, if any) |
| `igloo.finish_after_jobs` / `igloo.finish_after_jobs_cancel` | igloo | Someone asks for the igloo to be finished once its jobs have ended, or takes that back (§12.8). | `owner` |
| `igloo.open` | igloo | The igloo's owner, a guest, or support staff with access to its workspace opens it: Iglu mints a one-time ticket and sends them to the workspace host. | `app` |
| `igloo.autosave` | igloo | Iglu takes the live autosave of a running igloo every `saving.autosave_interval_hours`. No actor. | `owner`, `from`, `save_point` |
| `igloo.park` | igloo | Iglu saves and stops a running igloo because a rule says so: its owner is suspended, it reached its maximum lifetime, its blocked template's grace period ended, nobody used it for `igloos.idle_stop_minutes`, or its pull request was merged or closed (by "Iglu (pull request igloos)", with `pr`). Otherwise no actor, except when a group's owner saves and stops an idle team igloo (§5.8). An emergency stop in `save_and_stop` mode records it too, with the admin as actor. | `owner`, `from`, `reason`, `save_point` (the autosave), `group` (for a group owner's stop), `stop_id` (from an emergency stop) |
| `igloo.hard_stop` | igloo | An emergency stop stops a running igloo, or the container a failed one still runs (`from` `error`), at once, without a save point. | `owner`, `from`, `stop_id`, `reason` |
| `igloo.network_cut` | igloo | An emergency stop cuts an igloo off the network; it keeps running. | `owner`, `status`, `stop_id`, `reason` |
| `igloo.quarantine` | igloo | Security, helpdesk or an admin quarantines an igloo (alone, or as one of a person's): network cut to the agent, secrets removed, forensic save points taken, legal hold set. | `owner`, `from`, `reason`, `snapshots`, `secrets_cleared`, `token_revoked`, `problems` (steps that failed) |
| `igloo.release` | igloo | Security or an admin ends a quarantine; the igloo becomes saved, and its next start issues a new agent token. | `owner`, `reason`, `new_token` |
| `igloo.destroy` | igloo | Security or an admin deletes a quarantined igloo whose legal hold was removed, having typed its name. | `reason` |
| `igloo.legal_hold` | igloo | Someone with `igloos.legal_hold` puts an igloo on legal hold, or its removal is applied after a second admin approves it. With no actor, a new igloo starts on hold because its owner is in one of `saving.legal_hold_groups`. | `owner`, `on`, `reason` |
| `igloo.quota_exclusion` | igloo | Security or an admin stops a quarantined igloo counting toward its owner's limit, or counts it again. | `owner`, `excluded` |
| `igloo.forensic_export` | igloo | Someone with `forensics.export` writes a quarantined igloo's forensic bundle on the Iglu host. | `owner`, `reason`, `file`, `sha256` (of the tar), `files` |
| `igloo.file_view` | igloo | Someone with `forensics.export` opens a file of a quarantined igloo in the read-only viewer. Listing folders is not recorded. | `owner`, `path`, `bytes` |
| `cluster.node.drain` | node | Someone with `cluster.manage`, signed in within the step-up window, drains a node for maintenance. | `reason`, `urgent`, `drain_at` |
| `cluster.node.return` | node | Someone with `cluster.manage`, signed in within the step-up window, returns a draining or maintenance node to service. | |
| `igloo.move_off` | igloo | A drain moves an igloo off its node (no actor: the drain worker). | `owner`, `from`, `drain` (the node) |
| `cluster.node.recover` | node | Someone with `cluster.manage`, signed in within the step-up window, confirms an offline node is powered off and starts recovering its igloos. | `reason`, `powered_off` |
| `igloo.recover` | igloo | An igloo on a failed node is taken over by another node, by an admin or by a node's recovery (no actor). | `owner`, `from`, `node`, `to`, `backup` and `taken` when restored from a backup, `reason` |
| `cluster.node.hostd_update` | node | A node in maintenance gets the `iglu-hostd` that came with Iglu, or could not (no actor). | `from_version`, `to_version`, `error` |
| `agent.rollout.start` / `agent.rollout.resume` | agent | Someone with `upgrades.manage` starts the rollout of the agent that came with Iglu, or resumes one (spec §15.4). The target is the agent's version. | `stage` (percent) |
| `agent.rollout.pause` | agent | They pause it, or Iglu does after too many failures (no actor). | `stage`, `reason`, `automatic` |
| `agent.rollout.advance` | agent | The rollout moves to its next stage (no actor). | `from`, `stage` |
| `igloo.agent.update` | igloo | An igloo has the new agent, or has no working new agent (no actor). | `from_version`, `to_version`, `error` |
| `feature_flag.update` | feature_flag | Someone with `upgrades.manage` turns a feature on or off for a release channel. The target is its policy field. | `before`, `after` |
| `server.upgrade` | server | `iglu-admin upgrade run` ended on a server (no actor). The target is the host's name. | `from`, `to`, `state` (`done`, `failed` or `rolled_back`), `detail` |
| `server.rollback` | server | `iglu-admin upgrade rollback` ended on a server (no actor). | `from`, `to`, `state`, `detail` |
| `cluster.node.change` | node | Someone with `cluster.manage` sets a node's labels in Admin → Cluster. | `labels` |
| `cluster.gpu.change` | gpu | Someone with `cluster.manage` chooses what a graphics card is for (spec §12.17). | `node`, `pci`, `model`, `from`, `to` |
| `storage.check` | cluster | Someone with `settings.manage` asks every node whether its storage is encrypted (spec §18). | `unanswered` (the nodes that did not answer) |
| `storage.checked` | host | The result of a check of a host's storage is stored: from its iglu-hostd when it says something new, or from `iglu-admin storage import-check` every time. No actor for a node's. | `source` (`node` or `import`), `checked` (how many storages and folders), `unencrypted` (their names) |
| `igloo.restore_backup` | igloo | Someone who may start an igloo replaces its disk with one of its backups, having confirmed the save points that go. The igloo then starts and enrols again. | `owner`, `from`, `backup`, `taken`, `discarded` |
| `backup.drill.start` | restore_drill | A restore drill is due (no actor), or someone with `backups.manage` asks for one (spec §15.3). | `scheduled` |
| `backup.drill.finish` | restore_drill | A restore drill ends: `failure` when a backup did not come back, or there was none. No actor. | `passed` (igloo names), `failed` (each igloo with what was wrong), `detail` |
| `igloo.save_point.prune` | igloo | Iglu deletes an autosave beyond the newest three. No actor. | `owner`, `save_point` |
| `igloo.delete` | igloo | Someone deletes an igloo, having typed its name: the owner, or an admin with `igloos.delete_any`. Iglu also deletes, with no actor and a `reason`, the igloos of people suspended longer than `identity.suspended_delete_days`, and, as "Iglu (pull request igloos)" with a `reason` and `pr`, those of pull requests closed longer than `source.pr_igloo_grace_hours`; and archived igloos kept for `saving.archive_retention_days`, with a `reason`. Recorded when the delete begins; the igloo's record and events go once the container is gone. | `owner`, `from` |
| `live.open` | live_console | Someone opens the live operations console. Once per session; watching it is not logged. | `everywhere`, or `cost_centres` and `groups` (what their role reaches) |
| `workspace_logs.open` | igloo | An admin opens a session on the logs inside a running igloo, before any line is read. | `owner`, `unit`, `reason`, `security_investigation`, `notified` (whether the owner was told), `since` (when the session read from a time) |
| `support_access.start` | igloo | Someone with `igloos.support_access` starts looking into an igloo to help its owner (§20). For the workspace, once a second admin approved it. | `owner`, `session_id`, `level` (`view` or `workspace`), `reason`, `minutes`, `security_investigation`, `owner_told` |
| `support_access.view` | igloo | They open a file of the igloo, before it is shown. Listing folders and commits is not recorded. | `owner`, `session_id`, `path`, `bytes` |
| `support_access.end` | igloo | They end it early, or its time is up (no actor). | `session_id`, `reason` (`ended` or `expired`), `level` and `user_id` when it expired |
| `share.create` | igloo | An igloo's owner shares its files with someone, read only (§12.14), or starts their share anew. | `share_id`, `with` (user ID), `mode`, `expires_at` |
| `share.view` | igloo | Someone an igloo is shared with opens one of its files, before it is shown. Listing folders and commits is not recorded. | `owner`, `share_id`, `path`, `bytes` |
| `share.revoke` | igloo | A share ends: its owner stops it, its time is up, or one of the two is suspended (no actor for the last two). | `share_id`, `with`, `reason` (`owner`, `expired` or `suspended`) |
| `collab.invite` | igloo | An igloo's owner invites someone into it (spec §12.19). One event for each person. An approved ticket sends an invitation too, with no actor. | `session_id`, `user_id`, `role` (`watch` or `pair`), `ends_at`; `ticket` when one approved it |
| `collab.request` | igloo | An invitation outside the owner's groups waits for its ticket. | `request_id`, `user_id`, `role`, `minutes`, `reason` |
| `collab.request_withdraw` | igloo | The owner takes a waiting invitation back. | `request_id`, `user_id` |
| `collab.approve`, `collab.reject` | igloo | A ticket decided an invitation. | `request_id`, `user_id`, `role`, `minutes`, `ticket` |
| `collab.join` | igloo | A guest joins. | `session_id`, `user_id`, `role` |
| `collab.leave` | igloo | A guest is out: they left or turned the invitation down, or Iglu took them out. | `session_id`, `user_id`, `role`, `reason` (`left`, `declined`, `expired`, `away`, `suspended`, or `access` when the policies or a barrier no longer allow it) |
| `collab.role` | igloo | The owner changes what a guest may do. | `session_id`, `user_id`, `role`, `was` |
| `collab.remove` | igloo | The owner, or someone in the live console, takes a guest out. | `session_id`, `user_id`, `role`, `owner` |
| `collab.end` | igloo | The session ends. | `session_id`, `reason` (`owner`, `expired`, `empty`, `stopped`, or `policy` when the owner may no longer have guests) |
| `collab.view` | igloo | A guest opens one of the igloo's files in the read-only viewer, before it is shown. | `owner`, `session_id`, `path`, `bytes` |
| `igloo.ask_to_finish` | igloo | A group's owner asks a team igloo's owner to finish their work (§5.8). | `owner`, `group`, `note`, `delivered` |
| `igloo.message` | igloo | An admin sends an igloo's owner an in-app message from the live console. | `owner`, `text` (as sent), `delivered` (false when the owner muted these messages or cannot sign in) |
| `status.override_set` | status_component | Someone with `status.manage` sets a component's state on the status page by hand. | `state`, `message`, `expires_at` when set |
| `status.override_cleared` | status_component | They clear it, and the page goes back to the worked-out state. | |
| `status.incident_create` | status_incident | Someone with `status.manage` posts an incident or schedules maintenance on the status page, or an admin posts one with `iglu-admin status post` while the database answers (no actor; `host` names the machine). | `kind`, `title`, `components`, `impact`, `host` |
| `status.incident_change` | status_incident | They edit a post, add an update or resolve it. | `changed` (field names), `update` (whether one was added), `resolved` |
| `data_source.delete` | data_source | Someone with `catalog.data.manage` deletes a data source (creating and changing one go through change approval). | |
| `data_source.create`, `data_source.change` | data_source | A data source is added or changed (spec §8.1). | the whole entry: `name`, `version`, `type`, `environment`, `classification`, `owners`, `steward`, `config`, `auth_modes`, `secrets` (names in the secrets store), `discoverable`, `barrier_side`, `owner_can_grant`, `enabled` |
| `data_source.test` | data_source | Someone runs Test connection on a source (`success` when every target answered, else `failure`). | `results`: target, ok, step, latency |
| `data_request.create` | data_access_request | Someone asks for access to a data source. | `source`, `mode`, `days`, `approval`, `rule`, `justification` |
| `data_request.decide` | data_access_request | An owner or the requester's manager approves or rejects a request. | `status`, `source`, `mode`, `days`, `note`; `grant_id` and `grant_expires_at` once approved |
| `data_request.withdraw` | data_access_request | The requester withdraws a pending request. | |
| `data_grant.create` | data_access_grant | A source owner grants access directly. | `source`, `user_id`, `mode`, `auth_mode`, `subpaths`, `expires_at`, `reason` |
| `data_grant.revoke` | data_access_grant | A source owner revokes a grant. | `source`, `user_id`, `mode` |
| `data.test` | igloo | The owner tries an attached data source from inside the igloo. | `source`, `check` |
| `data.attach` | igloo | Someone attaches a data source to an igloo. | `source`, `mode`, `auth_mode`, and `grant_id` or `rule` |
| `data.detach` | igloo | Someone detaches a data source from an igloo. | `source` |
| `data_credential.store` | data_source | Someone stores their own sign-in for a source (Profile → Data credentials). Never the user name or password. | `source`, `remember` |
| `data_credential.delete` | data_source | Someone deletes their own sign-in for a source. | `source` |
| `data_credential.issue` | igloo | The data broker hands an igloo the credential of an attached source, or refuses it. The actor is the owner. Never the value. | `source`, `purpose`, `mode`, `auth_mode`; `reason` when refused |
| `data.report` | data_source | Someone with `data.report.read` reads or downloads the data access report. | `format`, `rows` |
| `learning.report` | tutorial | Someone with `learning.report`, or a group's owner, reads or downloads tutorial completion (spec §29.3). | `format`, `rows` |
| `tutorial.passed` | tutorial | A person passes a tutorial their policies require (spec §29.3). | `version`, `score`, `required` |
| `tutorial.gate_unlocked` | tutorial | A pass unlocks data a `require_tutorials` rule gated (spec §8.3, §29.3). | `version`, `data_sources` |
| `setup.step` | setup_step | Someone with `settings.manage` confirms, skips or reopens a first-run setup step (spec §29.3). | `state` |
| `setup.web_zone_test` | | The setup wizard tests the web zone's DNS and TLS; failure when it does not pass (spec §29.3, §24.4). | `zone`, `message` |
| `tutorial.image_upload` | tutorial_image | Someone with `learning.manage` uploads a picture for a tutorial step, or an import stores one (spec §29.3). | `content_type`, `bytes`, `import` |
| `tutorial.workspace_step` | tutorial_step | The igloo's agent reports a step of an in-workspace tutorial done (VS Code walkthrough, `~/tutorials` notebook or R Markdown file); recorded as the igloo's owner, target `walkthrough/step` (spec §29.3). | `igloo` |
| `tutorial.preview_as` | user | An author previews a tutorial with someone else's access. | `tutorial` |
| `tutorial.create`, `tutorial.change`, `tutorial.delete` | tutorial | Someone with `learning.manage` publishes, changes or deletes a custom tutorial (spec §29.3). | `version`, `title` |
| `ops.freeze` | freeze | Someone with `ops.freeze` freezes creates, starts and resumes, now or from a later time (§15.1). | `scope`, `targets`, `message`, `starts_at`, `eta`, `reason` |
| `ops.freeze_lift` | freeze | They lift a freeze, or cancel one that has not started. | |
| `ops.emergency_stop` | emergency_stop | They start an emergency stop, or the host tool does (no actor). Each igloo's own record (`igloo.park`, `igloo.hard_stop`, `igloo.network_cut`) carries its `stop_id`. | `scope`, `targets`, `mode`, `reason`, `igloos` (how many it reaches) |
| `ops.emergency_stop_restore` | emergency_stop | They give the igloos a `network_cut` stop reached their network back. | `reason`, `restored` (how many were still cut) |
| `job.create` | job | An igloo's owner makes a job (§23.1). The program is named, never its arguments, parameters or variables. | `name`, `igloo`, `owner`, `type`, `program` and `arguments` (how many), or `notebook` and `parameters` (how many), `variables` and `outputs` (how many), `workdir`, `timeout_minutes`, `concurrency`, `after_run`, `notify_on`, `enabled`, and with a schedule `schedule`, `tz`, `starts_on`, `ends_on` |
| `job.change` | job | The owner changes a job, or switches its schedule on or off. | `name`, `igloo`, `owner`, and each changed field's `before` and `after`; `edited` for one whose values are not recorded |
| `job.delete` | job | The owner deletes a job with its run history. | `name`, `igloo`, `owner` |
| `job.run` | job | A run is asked for, by the owner or by the schedule (then by "Iglu (jobs)"). | `name`, `igloo`, `owner`, `run`, `trigger`, `due_at` |
| `job.finish` | job | A run ends, or is skipped. Recorded as done by "Iglu (jobs)". | `name`, `igloo`, `owner`, `run`, `trigger`, `status`, `exit_code`, `reason` |
| `job.cancel` | job | The owner, an administrator, or a rule of Iglu's ends a run early. | `name`, `igloo`, `owner`, `run`, `trigger`, `status`, `reason` |
| `job.log_download` | job | The owner downloads the log of a run. | `run`, `igloo`, `owner`, `bytes` |
| `site.create` | site | An igloo's owner hosts a site (§24.6). | `name`, `type`, `igloo`, `owner`, `port`, `folder`, `exposure`, `expires_at` |
| `site.rename` | site | The owner renames it; the old name redirects for 30 days. | each changed field's `before` and `after` |
| `site.change` | site | The owner changes its target, audience, end or options, or an admin narrows it, or *Iglu (site lifecycle)* narrows it to fit its owner's shrunken policies (with `reason`). | each changed field's `before` and `after` |
| `site.pause` / `site.resume` | site | The owner takes it offline or puts it back. | `name`, `igloo`, `owner` |
| `site.publish` | site | The owner copies a snapshot site's folder into a new live version (§24.2), at once or when an approver agrees. | `version`, `files`, `bytes`, and `request` (the approved download request) |
| `site.rollback` | site | The owner serves an earlier version again. | `version`, `from` |
| `site.inspect` | site | Someone with `hosting.inspect` opens a site as an administrator (§24.8). The owner is told unless it is a security investigation. | `reason`, `security_investigation` |
| `site.suspend` / `site.unsuspend` | site | Someone with `hosting.revoke_any` holds it offline or lifts that; or *Iglu (site lifecycle)* does, while its igloo is quarantined or its owner's policies no longer allow it. | `reason` |
| `site.revoke` | site | The owner ends it, an admin takes it offline, or its igloo is deleted or changes owner; its name goes on cooldown. | `reason`, `cooldown_days` |
| `site.expire` | site | Its sharing period ends; its name goes on cooldown. The owner was warned a day before. | `reason`, `cooldown_days` |
| `site.access_summary` | site | Once a day, per viewer who opened it since the last summary (§24.6). | `viewer`, `requests`, `last_seen` |
| `site.name_reserve` / `site.name_release` | site_name | Someone with `hosting.names.manage` reserves a name (for everyone or one group) or frees a held one. | `group`, `reason` |
| `ai_provider.create` / `ai_provider.change` | ai_provider | Someone with `settings.manage` adds an AI provider to the catalogue or changes one (spec §12.11), after change approval. | `name`, `version`, `egress_domains`, `extension_ids`, `via_gateway`, `enabled` |
| `ticket_integration.create` / `ticket_integration.change` | ticket_integration | Someone with `integrations.manage` adds or changes a connection to ServiceNow or Jira (spec §13.5), after change approval. | `name`, `provider`, `base_url`, `auth`, `enabled`, `version` |
| `ticket_integration.test` | ticket_integration | Someone with `integrations.manage` tests a connection. Outcome `failure` when it does not work. | `error` when it failed |
| `ticket.create` | ticket | Iglu made the ticket of a request in ServiceNow or Jira (spec §13.5). | `object_type` and `object_id` (the request), `connection`, `ticket` (its number) |
| `ticket.sync` | ticket | The ticket's state there changed. | as above, `from`, `to` |
| `ticket.close` | ticket | The request is over, and Iglu closed the ticket. | as above, `outcome` |
| `ticket.fail` | ticket | A step with the ticketing tool failed, the first time in a row; Iglu goes on trying. Outcome `failure`. | as above, `status` (what the tool answered, 0 for none), or `error` `gone` when it no longer has the ticket |
| `ticket.decide` | ticket | A request was decided in its ticket and Iglu took the decision, or did not (outcome `denied`). The actor is who decided there, when they have an Iglu account; the request's own event follows with `source: ticket`. | as above, `decision`, and `error` when it was not taken: `own_request`, `unknown_decider`, `suspended`, `barrier`, `own_change` or what the request's page would answer |
| `problem_report.send` | problem_report | Someone sent a [problem report](admin/ticketing.md#problem-reports) (spec §13.5). | `igloo`, when it is about one |
| `problem_report.view` | problem_report | Helpdesk read someone's report with its diagnostics. | `user`, who sent it, and `igloo` |
| `problem_report.close` | problem_report | Helpdesk closed a report, or closing its ticket did (`source: ticket`). | `user`, who sent it, and `igloo` |
| `ticket.retry` | ticket | Someone with `integrations.manage` had a waiting ticket tried at once. | |
| `ticket_mapping.change` | ticket_mapping | Someone with `integrations.manage` says what a kind of request becomes in a ticketing tool, after change approval. | `create_ticket`, `connection`, `target`, `approval_source`, `version` |
| `ai_policy.acknowledge` | ai_provider | Someone ticks the firm's AI usage policy for a provider in the new-igloo dialog, the first time only. | `text` (the wording they ticked) |
| `pending_user.invite` / `pending_user.change` | pending_user | Someone with `users.preprovision` sets a person up by email before their first sign-in, or changes the invitation (spec §4.2). One that gives roles waits for change approval. | `groups`, `roles`, `github_login`, `persona`, `active_from`, `expires_at`, `lookup` |
| `pending_user.lookup` | pending_user | Someone asks the directory about an open invitation again, or *Iglu* does in its daily retry of those not found yet. | `result` (`found`, `not_found`, `failed`); `reason` (`exists`, `taken`) when the account already signs in or another invitation holds it |
| `pending_user.message_ticket` | pending_user | Someone adds an open invitation's message to an onboarding ticket (spec §4.2, §13.5). | `connection`, `ticket` (its number) |
| `pending_user.revoke` | pending_user | Someone closes an open invitation; the person can no longer claim it. | |
| `pending_user.claim` | pending_user | A person's first sign-in claims the invitation it matches, in the same transaction (spec §4.2). The actor is the new user. | `match_method` (`oid`, `email`, `github_login`, `github_email`), `user`, `invited_by`, `groups`, `roles`, `applied` (false when they signed in before their start date), `active_from` |
| `pending_user.start` | pending_user | *Iglu* gives a person who signed in early their groups and roles on their start date. | as `pending_user.claim` |
| `pending_user.expire` | pending_user | *Iglu* closes an invitation nobody signed in to within `identity.pending_expiry_days`. | `after_days` |
| `pending_user.lapse` | user | *Iglu* suspends someone whose invitation's access ended and whom nothing else gives access; once per invitation. | `pending_user` |
