# Status

The working log for the Iglu build. Read this first in every session. The specification
is `Iglu-build-prompt.md`; section numbers below refer to it. Sections 34 to 43 are in
[docs/spec-without-entra.md](docs/spec-without-entra.md), 44 to 49 and 56 to 58 in
[docs/spec-home.md](docs/spec-home.md), and 50 to 55 in
[docs/spec-assistants.md](docs/spec-assistants.md), which extend it.

**Current tier:** none. P0, P1, P2, the full audit, P3 (Iglu with Entra optional), P4 (Iglu at home, AI assistants) and Windows igloos (#414) are closed.
**Next task:** none waits. `make test-proxmox` and `make test-proxmox-home`
run every night; what waits for other real systems is under "Known gaps" and "Blockers".

## Open pull requests

None.

## Merged pull requests

- [#2](https://github.com/mchrisgm/iglu-code/pull/2) Go module, `iglu-server` skeleton, Makefile, CI, PR template, STATUS and DECISIONS (§3).
- [#3](https://github.com/mchrisgm/iglu-code/pull/3) Licence (Apache-2.0), CONTRIBUTING, SECURITY, CODE_OF_CONDUCT, CHANGELOG.
- [#4](https://github.com/mchrisgm/iglu-code/pull/4) Licence decision (D-007) and README links.
- [#5](https://github.com/mchrisgm/iglu-code/pull/5) Removed a built binary committed by mistake.
- [#6](https://github.com/mchrisgm/iglu-code/pull/6) Postgres pool, embedded goose migrations run at startup, sqlc-generated `store` (§3, §27).
- [#7](https://github.com/mchrisgm/iglu-code/pull/7) `api/openapi.yaml`, generated strict server, error shape, route check, `/healthz`, `/readyz` (§3, §19.1, §28).
- [#8](https://github.com/mchrisgm/iglu-code/pull/8) Request IDs, access log, panic recovery, security headers, body limit (§3, §31).
- [#9](https://github.com/mchrisgm/iglu-code/pull/9) Settings registry: definitions, categories, validation, generated reference (§5.7).
- [#10](https://github.com/mchrisgm/iglu-code/pull/10) `internal/settings`: global values served from memory, validated writes, reload across instances (§5.7).
- [#11](https://github.com/mchrisgm/iglu-code/pull/11) Client IP behind trusted proxies, `system.trusted_proxy_cidrs`, global per-client rate limit (§31).
- [#12](https://github.com/mchrisgm/iglu-code/pull/12) Design system: `web/` scaffold, tokens with measured contrast, core components, Vitest, Playwright and `npm audit` in the gate (§29).
- [#13](https://github.com/mchrisgm/iglu-code/pull/13) Web build embedded in the server binary, served with deep-link fallback and cache headers (§3).
- [#14](https://github.com/mchrisgm/iglu-code/pull/14) The `IGLU_MOCK` switch and `make demo` (§30).
- [#15](https://github.com/mchrisgm/iglu-code/pull/15) Users, identities and server-side sessions (§4).
- [#16](https://github.com/mchrisgm/iglu-code/pull/16) Sign-in routes, session cookie, Origin check, login rate limit and the mock identity provider (§4, §30, §31).
- [#17](https://github.com/mchrisgm/iglu-code/pull/17) Sign-in page, mock person picker and the signed-in shell (§4, §29, §30).
- [#18](https://github.com/mchrisgm/iglu-code/pull/18) Encryption keyring for stored secrets and `IGLU_ENC_KEYS` (§3).
- [#19](https://github.com/mchrisgm/iglu-code/pull/19) First-start setting values from the environment, and the `identity.login_providers` setting (§5.7, §4).
- [#20](https://github.com/mchrisgm/iglu-code/pull/20) Microsoft sign-in, the conditional access page and `IGLU_BASE_URL` (§4, §31).
- [#21](https://github.com/mchrisgm/iglu-code/pull/21) GitHub sign-in through the GitHub App, organisation membership (§4).
- [#22](https://github.com/mchrisgm/iglu-code/pull/22) The Profile page with your sessions and "Sign out other sessions" (§4).
- [#23](https://github.com/mchrisgm/iglu-code/pull/23) Link and unlink accounts from the Profile page (§4).
- [#24](https://github.com/mchrisgm/iglu-code/pull/24) Stored refresh tokens (keyring) and `iglu-admin rotate-keys` (§3, §4).
- [#25](https://github.com/mchrisgm/iglu-code/pull/25) The 15-minute token refresh; refused accounts disabled, users suspended, verified sign-in readmits (§4).
- [#26](https://github.com/mchrisgm/iglu-code/pull/26) Entra groups and GitHub teams stored per account (§4).
- [#28](https://github.com/mchrisgm/iglu-code/pull/28) Department, job title, cost centre and manager from Microsoft Graph (§4).
- [#29](https://github.com/mchrisgm/iglu-code/pull/29) Permission catalogue, built-in roles and inheritance rules (§4.1).
- [#30](https://github.com/mchrisgm/iglu-code/pull/30) Roles and their parents stored, built-in roles written at start (§4.1).
- [#31](https://github.com/mchrisgm/iglu-code/pull/31) Role assignments, effective permissions per user and `authorize` (§4.1).
- [#32](https://github.com/mchrisgm/iglu-code/pull/32) Browser tests treat a cancelled animation as settled.
- [#33](https://github.com/mchrisgm/iglu-code/pull/33) `ROLE_MAP` import, the mock cast's roles, permissions on `/api/me` (§4.1).
- [#34](https://github.com/mchrisgm/iglu-code/pull/34) The emergency admin list `IGLU_BOOTSTRAP_ADMIN_UPNS` (§4).
- [#36](https://github.com/mchrisgm/iglu-code/pull/36) The admin account rule `ADMIN_UPN_PATTERN` (§4.1).
- [#37](https://github.com/mchrisgm/iglu-code/pull/37) Admin session limits and the "Admin mode" bar (§4.1).
- [#39](https://github.com/mchrisgm/iglu-code/pull/39) Sessions record the last authentication; `fresh=true` sign-in; re-sign-in replaces the session (§4).
- [#40](https://github.com/mchrisgm/iglu-code/pull/40) The admin gate, `GET /api/admin/roles`, `/roles/{id}` and `/permissions` (§4.1).
- [#42](https://github.com/mchrisgm/iglu-code/pull/42) Step-up enforced on admin changes, `identity.step_up_window`, `POST /api/admin/roles` (§4, §4.1).
- [#43](https://github.com/mchrisgm/iglu-code/pull/43) `PATCH` and `DELETE /api/admin/roles/{id}` (§4.1).
- [#44](https://github.com/mchrisgm/iglu-code/pull/44) `GET` and `POST /api/admin/role-assignments` (§4.1).
- [#45](https://github.com/mchrisgm/iglu-code/pull/45) `DELETE /api/admin/role-assignments/{id}`, `MIN_ADMINS` (§4.1).
- [#46](https://github.com/mchrisgm/iglu-code/pull/46) The roles list and role page under Admin (§4.1, §29).
- [#47](https://github.com/mchrisgm/iglu-code/pull/47) `GET /api/admin/roles/{id}/impact`, the editor's impact preview (§4.1).
- [#48](https://github.com/mchrisgm/iglu-code/pull/48) The role editor, deleting a role, and the step-up prompt (§4.1, §29).
- [#49](https://github.com/mchrisgm/iglu-code/pull/49) `GET /api/admin/role-assignments/people`, the person search for giving a role (§4.1).
- [#50](https://github.com/mchrisgm/iglu-code/pull/50) The Assignments screen: giving and removing roles in the dashboard (§4.1, §29).
- [#51](https://github.com/mchrisgm/iglu-code/pull/51) Test fix: the give-a-role step-up test waits for the played refusal.
- [#52](https://github.com/mchrisgm/iglu-code/pull/52) The `ROLE_MAP` banner on Roles & admins, with `GET /api/admin/role-map` (§4.1).
- [#53](https://github.com/mchrisgm/iglu-code/pull/53) "I just activated a role": `POST /api/me/groups/refresh` and the Profile button (§4.1).
- [#55](https://github.com/mchrisgm/iglu-code/pull/55) Eligible (just-in-time) assignments and their activation in the API (§4.1).
- [#56](https://github.com/mchrisgm/iglu-code/pull/56) "Sign out other sessions" counts only sessions that were still live (§4).
- [#57](https://github.com/mchrisgm/iglu-code/pull/57) Eligible (just-in-time) roles in the dashboard and in the mock cast (§4.1, §30).
- [#58](https://github.com/mchrisgm/iglu-code/pull/58) Your own permissions: `GET /api/me/permissions` and **What you can do** on Profile (§4.1).
- [#60](https://github.com/mchrisgm/iglu-code/pull/60) The admin directory and signing a person out everywhere (§4.1).
- [#61](https://github.com/mchrisgm/iglu-code/pull/61) Check access: "can this person do this, and why?" (§4.1).
- [#62](https://github.com/mchrisgm/iglu-code/pull/62) Suspend, reinstate and sign out by hand; roles limited to cost centres reach their own people (§4).
- [#63](https://github.com/mchrisgm/iglu-code/pull/63) `GET /api/admin/users`, the list of people for the admin area (§28).
- [#64](https://github.com/mchrisgm/iglu-code/pull/64) Admin → Users: the list of people, with suspend, reinstate and sign out (§4, §29).
- [#65](https://github.com/mchrisgm/iglu-code/pull/65) Settings read API: definitions and the values in force (§5.7, §28).
- [#66](https://github.com/mchrisgm/iglu-code/pull/66) Settings change API: `PATCH /api/admin/settings`, all or none (§5.7, §28).
- [#67](https://github.com/mchrisgm/iglu-code/pull/67) Admin → Settings: browsing, search and filters (§5.7, §29).
- [#69](https://github.com/mchrisgm/iglu-code/pull/69) Changing settings on the Settings screen, with review and reset (§5.7, §29).
- [#70](https://github.com/mchrisgm/iglu-code/pull/70) Settings → System: the values Iglu takes from its environment, read-only and never with their values (§5.7).
- [#71](https://github.com/mchrisgm/iglu-code/pull/71) Stored groups with owners and nesting; the built-in group `Everyone` (§5.1).
- [#72](https://github.com/mchrisgm/iglu-code/pull/72) Group members, links to Entra groups and GitHub teams, a person's groups (§5.1, §5.3).
- [#73](https://github.com/mchrisgm/iglu-code/pull/73) Groups read API: the list, one group with its links, a group's members (§5.1, §28).
- [#74](https://github.com/mchrisgm/iglu-code/pull/74) Groups write API: creating, changing and deleting groups (§5.1, §28).
- [#75](https://github.com/mchrisgm/iglu-code/pull/75) Group members API: adding by hand, importing a pasted list or a CSV file with a preview, removing (§5.1, §28).
- [#76](https://github.com/mchrisgm/iglu-code/pull/76) Group owners and external links routes (§5.1, §28).
- [#77](https://github.com/mchrisgm/iglu-code/pull/77) What a group's owners may see and do without an admin role (§5.1).
- [#79](https://github.com/mchrisgm/iglu-code/pull/79) Roles given to Iglu groups (§4.1, §5.1).
- [#80](https://github.com/mchrisgm/iglu-code/pull/80) Roles scoped to Iglu groups (§4.1).
- [#82](https://github.com/mchrisgm/iglu-code/pull/82) Give-role screen for Iglu groups and group scopes (§4.1, §29).
- [#83](https://github.com/mchrisgm/iglu-code/pull/83) Admin → Groups list and a group's page (§5.1, §29).
- [#84](https://github.com/mchrisgm/iglu-code/pull/84) Adding, importing and removing group members from a group's page (§5.1, §29).
- [#85](https://github.com/mchrisgm/iglu-code/pull/85) Owners without a role reach Groups from the Admin link (§5.1).
- [#86](https://github.com/mchrisgm/iglu-code/pull/86) The first policy fields in the settings registry and the README control table (§5.2, §5.6).
- [#87](https://github.com/mchrisgm/iglu-code/pull/87) The other plain policy fields (§5.2).
- [#89](https://github.com/mchrisgm/iglu-code/pull/89) Policy fields with object values and preferences (§5.2, §5.3).
- [#90](https://github.com/mchrisgm/iglu-code/pull/90) Data access rules and download approval as policy fields (§8.3, §16.1).
- [#91](https://github.com/mchrisgm/iglu-code/pull/91) The defaults block (§5.2).
- [#92](https://github.com/mchrisgm/iglu-code/pull/92) Stored policies and the built-in no-access policy (§5.1).
- [#93](https://github.com/mchrisgm/iglu-code/pull/93) Attaching policies to groups (§5.1).
- [#94](https://github.com/mchrisgm/iglu-code/pull/94) The policies API (§5.1, §28).
- [#95](https://github.com/mchrisgm/iglu-code/pull/95) The entitlements merge (§5.3).
- [#96](https://github.com/mchrisgm/iglu-code/pull/96) Cross-field rules in entitlements (§5.3).
- [#97](https://github.com/mchrisgm/iglu-code/pull/97) Stored global ceilings (§5.3, §5.7).
- [#98](https://github.com/mchrisgm/iglu-code/pull/98) Ceilings in Admin → Settings (§5.7).
- [#99](https://github.com/mchrisgm/iglu-code/pull/99) Entitlements from the database and `GET /api/entitlements` (§5.3).
- [#100](https://github.com/mchrisgm/iglu-code/pull/100) Entitlements cached per person (§5.3, §26).
- [#102](https://github.com/mchrisgm/iglu-code/pull/102) `validate_settings` and the dry-run route (§5.4).
- [#103](https://github.com/mchrisgm/iglu-code/pull/103) Admin → Policies, the policy list and editor (§5.2).
- [#104](https://github.com/mchrisgm/iglu-code/pull/104) Policies and effective settings on a group's page (§5.1, §5.7).
- [#105](https://github.com/mchrisgm/iglu-code/pull/105) Per-group values on a setting in Admin → Settings (§5.7).
- [#106](https://github.com/mchrisgm/iglu-code/pull/106) User overrides: storage, merge and API (§5.1).
- [#107](https://github.com/mchrisgm/iglu-code/pull/107) Admin → Overrides: the list and the editor (§5.1).
- [#109](https://github.com/mchrisgm/iglu-code/pull/109) Access requests and temporary grants: backend (§5.5).
- [#110](https://github.com/mchrisgm/iglu-code/pull/110) Profile → What you can use, Request access, your requests (§5.5).
- [#111](https://github.com/mchrisgm/iglu-code/pull/111) The access requests queue for deciders (§5.5).
- [#112](https://github.com/mchrisgm/iglu-code/pull/112) The append-only audit store and its hash chain (§21).
- [#114](https://github.com/mchrisgm/iglu-code/pull/114) Sign-in, user and role events in the audit log (§21).
- [#115](https://github.com/mchrisgm/iglu-code/pull/115) Group, policy and settings events in the audit log (§21).
- [#116](https://github.com/mchrisgm/iglu-code/pull/116) Search, export and verify the audit log (§21).
- [#118](https://github.com/mchrisgm/iglu-code/pull/118) The Admin → Audit log screen (§21).
- [#120](https://github.com/mchrisgm/iglu-code/pull/120) Audit file sink and nightly chain check (§21).
- [#121](https://github.com/mchrisgm/iglu-code/pull/121) Audit retention, signed checkpoints and archives (§21).
- [#122](https://github.com/mchrisgm/iglu-code/pull/122) Notifications store, API, mutes and the first notices (§22).
- [#123](https://github.com/mchrisgm/iglu-code/pull/123) Notifications bell, page and mute settings (§22).
- [#124](https://github.com/mchrisgm/iglu-code/pull/124) Timed notices for roles, grants and escalated requests (§22).
- [#125](https://github.com/mchrisgm/iglu-code/pull/125) Proxmox client, mock Proxmox, settings and startup checks (§12.1).
- [#126](https://github.com/mchrisgm/iglu-code/pull/126) Igloo records, container ids under a lock, startup recovery and the orphans list (§12.1).
- [#127](https://github.com/mchrisgm/iglu-code/pull/127) Igloo addresses, fixed MACs and the baseline firewall (§7.1, §7.3).
- [#129](https://github.com/mchrisgm/iglu-code/pull/129) Templates table, the provision queue and its steps (§12.2).
- [#130](https://github.com/mchrisgm/iglu-code/pull/130) Internal CA, internal listener, agent enrolment and template registration (§12.3).
- [#131](https://github.com/mchrisgm/iglu-code/pull/131) The igloo agent, pinned TLS, control token, first configure and `base` snapshot (§12.4).
- [#132](https://github.com/mchrisgm/iglu-code/pull/132) Agent apply-config for code-server and sudo (§12.4).
- [#133](https://github.com/mchrisgm/iglu-code/pull/133) Reconcile loop: settings re-clamped, agent configuration, baseline firewall (§12.5).
- [#134](https://github.com/mchrisgm/iglu-code/pull/134) Listing igloos, start and stop, the per-igloo lock and `Idempotency-Key` (§12.6, §12.1).
- [#135](https://github.com/mchrisgm/iglu-code/pull/135) Save points: list, snapshot, delete, restore and reset with confirmation (§12.6, §12.8).
- [#136](https://github.com/mchrisgm/iglu-code/pull/136) Deleting an igloo after its name is typed (§12.6).
- [#137](https://github.com/mchrisgm/iglu-code/pull/137) Smaller resources on the next restart, restart action (§12.5).
- [#138](https://github.com/mchrisgm/iglu-code/pull/138) Saving and stopping igloos past their lifetime or of suspended owners (§12.5, §12.8).
- [#139](https://github.com/mchrisgm/iglu-code/pull/139) Suspended owners' igloos deleted after `identity.suspended_delete_days`; blocked templates' grace period (§4, §12.7).
- [#140](https://github.com/mchrisgm/iglu-code/pull/140) Repositories and branches a person may clone, GitHub and mock (§10).
- [#141](https://github.com/mchrisgm/iglu-code/pull/141) Azure DevOps repositories with the person's `vso.code` token (§10).
- [#142](https://github.com/mchrisgm/iglu-code/pull/142) Cloning into an igloo through the agent with the owner's token (§10, §12.2).
- [#143](https://github.com/mchrisgm/iglu-code/pull/143) Git status of an igloo's repositories in the agent's status (§12.4).
- [#144](https://github.com/mchrisgm/iglu-code/pull/144) Making igloos through the API, with the dialog's choices (§6, §12.2).
- [#145](https://github.com/mchrisgm/iglu-code/pull/145) The demo organisation of §30 seeded in mock mode (§30).
- [#146](https://github.com/mchrisgm/iglu-code/pull/146) Igloo cards on the Dashboard: status, start, stop and delete (§6, §29).
- [#147](https://github.com/mchrisgm/iglu-code/pull/147) The new-igloo setup dialog (§6).
- [#148](https://github.com/mchrisgm/iglu-code/pull/148) Personal presets in the new-igloo dialog (§6).
- [#149](https://github.com/mchrisgm/iglu-code/pull/149) Finish work, Resume, autosave interval and the unsaved-work warning (§12.8).
- [#150](https://github.com/mchrisgm/iglu-code/pull/150) Save points on the card, resume from a save point (§12.8).
- [#151](https://github.com/mchrisgm/iglu-code/pull/151) Open a workspace on its own origin: ticket, cookie, proxy (§20).
- [#152](https://github.com/mchrisgm/iglu-code/pull/152) Workspace activity, idle stop, port preview and file-read refusals (§20, §12.5).
- [#153](https://github.com/mchrisgm/iglu-code/pull/153) P0 audit fixes: WebSockets close on sign-out, cookie cache sweep, workspace edge middleware (§20, §31).
- [#154](https://github.com/mchrisgm/iglu-code/pull/154) README "Not implemented" by section, stale known gaps removed, rows 19a to 19g (§0).
- [#155](https://github.com/mchrisgm/iglu-code/pull/155) Break-glass account: `iglu-admin breakglass`, one-time password plus TOTP, red bar, alerts, audit (§4, §31).
- [#156](https://github.com/mchrisgm/iglu-code/pull/156) Merge users: everything moves to the person kept, the other stays suspended as merged (§4).
- [#157](https://github.com/mchrisgm/iglu-code/pull/157) Too-few-admins warning in the admin area (§4.1).
- [#158](https://github.com/mchrisgm/iglu-code/pull/158) Edit a running, stopped or saved igloo's settings, with restart notes (§5.4).
- [#159](https://github.com/mchrisgm/iglu-code/pull/159) Worker heartbeats and Entra keys in `/readyz`, admin System status page (§19.1).
- [#160](https://github.com/mchrisgm/iglu-code/pull/160) Igloo ready and error notices for the owner (§22).
- [#161](https://github.com/mchrisgm/iglu-code/pull/161) P0 tier summary and the P1 order of work (§0).
- [#162](https://github.com/mchrisgm/iglu-code/pull/162) `iglu-hostd`: daemon, its own CA, mutual TLS, credentials and mount listing (§8.5).
- [#163](https://github.com/mchrisgm/iglu-code/pull/163) `iglu-hostd` mounts and unmounts SMB and NFS drives (§8.5).
- [#164](https://github.com/mchrisgm/iglu-code/pull/164) iglu-hostd `conntrack_flush` (§8.6).
- [#165](https://github.com/mchrisgm/iglu-code/pull/165) The egress proxy core (§7.5).
- [#166](https://github.com/mchrisgm/iglu-code/pull/166) The egress set catalogue and admin API (§7.6).
- [#167](https://github.com/mchrisgm/iglu-code/pull/167) The egress sets admin page (§7.6).
- [#168](https://github.com/mchrisgm/iglu-code/pull/168) Egress set names in the new-igloo dialog (§7.6).
- [#169](https://github.com/mchrisgm/iglu-code/pull/169) Allowed egress counted per igloo, host and minute (§7.5).
- [#170](https://github.com/mchrisgm/iglu-code/pull/170) Per-igloo egress connection and bandwidth limits (§7.5).
- [#171](https://github.com/mchrisgm/iglu-code/pull/171) Open egress connections end once they are no longer allowed (§7.5).
- [#172](https://github.com/mchrisgm/iglu-code/pull/172) Proxy variables in igloos, the gateway config, network limits and `scripts/verify-network.sh` (§7.2, §7.5, §7.7).
- [#173](https://github.com/mchrisgm/iglu-code/pull/173) The package registry catalogue and its admin API (§9.1).
- [#174](https://github.com/mchrisgm/iglu-code/pull/174) Registry profiles, their typed options and their admin API (§9.2).
- [#175](https://github.com/mchrisgm/iglu-code/pull/175) Profile names in the new-igloo dialog, profile hosts in the egress allowlist (§9.2, §9.4).
- [#176](https://github.com/mchrisgm/iglu-code/pull/176) The files profiles write, rendered on the server, with an admin preview (§9.2, §9.3).
- [#177](https://github.com/mchrisgm/iglu-code/pull/177) The agent writes the package files and keeps them current (§9.3).
- [#179](https://github.com/mchrisgm/iglu-code/pull/179) The package registries pages (§9.1).
- [#183](https://github.com/mchrisgm/iglu-code/pull/183) The registry profiles pages, with the file preview (§9.2).
- [#186](https://github.com/mchrisgm/iglu-code/pull/186) The CA bundle catalogue and a registry's bundle (§9.1).
- [#190](https://github.com/mchrisgm/iglu-code/pull/190) CA bundles installed in igloos (§9.1, §9.3).
- [#191](https://github.com/mchrisgm/iglu-code/pull/191) The CA bundles pages (§9.1).
- [#194](https://github.com/mchrisgm/iglu-code/pull/194) Test connection (§9.1).
- [#199](https://github.com/mchrisgm/iglu-code/pull/199) The apt signing key (§9.2, §9.3).
- [#207](https://github.com/mchrisgm/iglu-code/pull/207) The secrets catalogue and its admin API (§12.10).
- [#178](https://github.com/mchrisgm/iglu-code/pull/178) Apply migrations that land out of number order.
- [#180](https://github.com/mchrisgm/iglu-code/pull/180) Let a service run inside a caller's transaction.
- [#181](https://github.com/mchrisgm/iglu-code/pull/181) List template versions and set their status.
- [#182](https://github.com/mchrisgm/iglu-code/pull/182) Serve Prometheus metrics at /metrics.
- [#184](https://github.com/mchrisgm/iglu-code/pull/184) Import template vulnerability scans.
- [#187](https://github.com/mchrisgm/iglu-code/pull/187) Hold control-plane changes for a second approver.
- [#188](https://github.com/mchrisgm/iglu-code/pull/188) Import template manifests, SBOMs and Grype scans.
- [#189](https://github.com/mchrisgm/iglu-code/pull/189) Serve an igloo's CPU, memory, disk and network graphs.
- [#192](https://github.com/mchrisgm/iglu-code/pull/192) List what happened to an igloo on its timeline.
- [#196](https://github.com/mchrisgm/iglu-code/pull/196) Build and scan igloo templates on the Proxmox node.
- [#200](https://github.com/mchrisgm/iglu-code/pull/200) Admin Templates page with scan findings and status changes.
- [#202](https://github.com/mchrisgm/iglu-code/pull/202) Lock user-level package settings and report drift.
- [#203](https://github.com/mchrisgm/iglu-code/pull/203) Offer the newest unblocked template version with its scan.
- [#206](https://github.com/mchrisgm/iglu-code/pull/206) Show Update available and the blocked warning on igloo cards.
- [#209](https://github.com/mchrisgm/iglu-code/pull/209) Notify owners when a newer template version is current.
- [#212](https://github.com/mchrisgm/iglu-code/pull/212) Read Key Vault and deliver secrets to igloos.
- [#214](https://github.com/mchrisgm/iglu-code/pull/214) Sample the live console and serve its snapshot.
- [#223](https://github.com/mchrisgm/iglu-code/pull/223) The live console page.
- [#228](https://github.com/mchrisgm/iglu-code/pull/228) Saved views, column chooser, CSV and owners' groups.
- [#234](https://github.com/mchrisgm/iglu-code/pull/234) The detail drawer with row actions and owner messages.
- [#247](https://github.com/mchrisgm/iglu-code/pull/247) Egress and provisioning log sources.
- [#251](https://github.com/mchrisgm/iglu-code/pull/251) Stream allowlisted units' logs with secrets masked.
- [#258](https://github.com/mchrisgm/iglu-code/pull/258) Owners watch their own igloos live.
- [#263](https://github.com/mchrisgm/iglu-code/pull/263) Stats stream and busiest processes.
- [#268](https://github.com/mchrisgm/iglu-code/pull/268) The drawer charts at 5 seconds and lists processes.
- [#271](https://github.com/mchrisgm/iglu-code/pull/271) Template versions and runtimes (rows 13f-13g, 20a-20g1).
- [#272](https://github.com/mchrisgm/iglu-code/pull/272) Key Vault and personal secrets, row 4 (§12.10).
- [#274](https://github.com/mchrisgm/iglu-code/pull/274) The status page, its feed, static copy and header dot.
- [#276](https://github.com/mchrisgm/iglu-code/pull/276) Mark rows 26c2 and 27 merged.
- [#277](https://github.com/mchrisgm/iglu-code/pull/277) Config import, saved igloo definitions and nightly backups.
- [#278](https://github.com/mchrisgm/iglu-code/pull/278) Finish row 20: upgrades, staged patch rollouts, R/.NET pins, Artifactory.
- [#279](https://github.com/mchrisgm/iglu-code/pull/279) Run JupyterLab, RStudio and a terminal as workspace apps.
- [#281](https://github.com/mchrisgm/iglu-code/pull/281) Information barriers and wall crossings.
- [#282](https://github.com/mchrisgm/iglu-code/pull/282) Kill switch and quarantine, agent token rotation (row 14).
- [#283](https://github.com/mchrisgm/iglu-code/pull/283) Iglu inside VS Code, JupyterLab and RStudio.
- [#284](https://github.com/mchrisgm/iglu-code/pull/284) Firm code-quality hooks, profiles and reports.
- [#286](https://github.com/mchrisgm/iglu-code/pull/286) Scan igloo commits and pushes for secrets.
- [#292](https://github.com/mchrisgm/iglu-code/pull/292) Pooled team quotas with a waiting room.
- [#293](https://github.com/mchrisgm/iglu-code/pull/293) LAN hosting with web names (row 24).
- [#296](https://github.com/mchrisgm/iglu-code/pull/296) Admit igloos within the cluster's capacity.
- [#300](https://github.com/mchrisgm/iglu-code/pull/300) Download approval workflow.
- [#302](https://github.com/mchrisgm/iglu-code/pull/302) Add data sources and data access.
- [#303](https://github.com/mchrisgm/iglu-code/pull/303) Control which AI assistants igloos reach.
- [#306](https://github.com/mchrisgm/iglu-code/pull/306) Placement, node drain, failure recovery and igloo backups.
- [#308](https://github.com/mchrisgm/iglu-code/pull/308) Set people up before their first sign-in.
- [#313](https://github.com/mchrisgm/iglu-code/pull/313) Projects, new repositories, naming rules and starters.
- [#318](https://github.com/mchrisgm/iglu-code/pull/318) Retention, subject access, erasure and My data.
- [#323](https://github.com/mchrisgm/iglu-code/pull/323) Show apps, sessions, data and sites in the live console.
- [#324](https://github.com/mchrisgm/iglu-code/pull/324) Make Iglu an installable app.
- [#326](https://github.com/mchrisgm/iglu-code/pull/326) Reach dev's folders only through an os.Root.
- [#374](https://github.com/mchrisgm/iglu-code/pull/374) P1 close, part 1: the audit, 13 confirmed findings fixed, the ship checklist and the tier summary. P1 stays open.
- [#375](https://github.com/mchrisgm/iglu-code/pull/375) P1 close, part 2: the 22 must-fix audit issues ([#327](https://github.com/mchrisgm/iglu-code/issues/327) to [#348](https://github.com/mchrisgm/iglu-code/issues/348)) traced, all real, all fixed with tests. P1 stays open for row 33.
- [#377](https://github.com/mchrisgm/iglu-code/pull/377) P1 close, part 3: the should-fix audit issues ([#349](https://github.com/mchrisgm/iglu-code/issues/349) to [#356](https://github.com/mchrisgm/iglu-code/issues/356)), row 31's leftovers ([#372](https://github.com/mchrisgm/iglu-code/issues/372)) and the quiz test ([#373](https://github.com/mchrisgm/iglu-code/issues/373)) traced; the real findings fixed with tests (D-187 to D-193). What stays open is one issue ([#376](https://github.com/mchrisgm/iglu-code/issues/376)).
- [#378](https://github.com/mchrisgm/iglu-code/pull/378) P1 close, part 4: the reported spec gaps ([#357](https://github.com/mchrisgm/iglu-code/issues/357) to [#370](https://github.com/mchrisgm/iglu-code/issues/370)).
- [#379](https://github.com/mchrisgm/iglu-code/pull/379) P1 close, part 5: the rest of the audit ([#371](https://github.com/mchrisgm/iglu-code/issues/371)), the small things ([#376](https://github.com/mchrisgm/iglu-code/issues/376)) and the end of the tier.
- [#380](https://github.com/mchrisgm/iglu-code/pull/380) P2 planned as 24 rows, with the groups that can run side by side.
- [#381](https://github.com/mchrisgm/iglu-code/pull/381) CI runs the Go tests, the browser tests and lint with audit side by side.
- [#385](https://github.com/mchrisgm/iglu-code/pull/385) P2 row 1: scheduled and long-running jobs (§23).
- [#384](https://github.com/mchrisgm/iglu-code/pull/384) P2 row 9: the `iglu` command, device sign-in and tunnels (§24.7).
- [#387](https://github.com/mchrisgm/iglu-code/pull/387) P2 row 2: usage metering, rates, budgets and chargeback (§14).
- [#388](https://github.com/mchrisgm/iglu-code/pull/388) P2 row 10: settings sync, dotfiles and the SSH gateway (§26.1 to §26.3).
- [#389](https://github.com/mchrisgm/iglu-code/pull/389) P2 row 11: `iglu mcp` for AI assistants (§26.4).
- [#390](https://github.com/mchrisgm/iglu-code/pull/390) P2 row 3: command auditing (§12.13).
- [#391](https://github.com/mchrisgm/iglu-code/pull/391) P2 row 14: branch protection profiles for new repositories (§10.1).
- [#392](https://github.com/mchrisgm/iglu-code/pull/392) P2 row 15: the configuration in a git repository (§13.4).
- [#394](https://github.com/mchrisgm/iglu-code/pull/394) P2 row 12: repository setup from `.iglu.yml` (§11.1).
- [#396](https://github.com/mchrisgm/iglu-code/pull/396) P2 row 13: pull request igloos (§11.2).
- [#395](https://github.com/mchrisgm/iglu-code/pull/395) P2 row 5: anomaly rules and alerts (§17).
- [#400](https://github.com/mchrisgm/iglu-code/pull/400) P2 row 8: the archive (§12.8).
- [#401](https://github.com/mchrisgm/iglu-code/pull/401) P2 row 4: encryption-at-rest checks (§18).
- [#402](https://github.com/mchrisgm/iglu-code/pull/402) P2 row 6: read-only sharing and support access (§12.14, §20).
- [#403](https://github.com/mchrisgm/iglu-code/pull/403) P2 row 17: several servers, restore drills and disaster recovery (§15.3).
- [#404](https://github.com/mchrisgm/iglu-code/pull/404) P2 row 18: upgrades, staged agent rollout, release channels (§15.4).
- [#405](https://github.com/mchrisgm/iglu-code/pull/405) P2 row 7: duplicating, transferring and exporting igloos (§25).
- [#407](https://github.com/mchrisgm/iglu-code/pull/407) P2 row 16: team templates (§12.16).
- [#408](https://github.com/mchrisgm/iglu-code/pull/408) P2 row 19: virtual machine igloos and their Packer templates (§12.18, §12.7).
- [#410](https://github.com/mchrisgm/iglu-code/pull/410) P2 row 20: graphics cards for igloos (§12.17).
- [#413](https://github.com/mchrisgm/iglu-code/pull/413) P2 row 23: tickets in ServiceNow and Jira, and Report a problem (§13.5).
- [#416](https://github.com/mchrisgm/iglu-code/pull/416) P2 row 21: Windows igloos and their desktops in the browser (§12.18, §12.7).
- [#412](https://github.com/mchrisgm/iglu-code/pull/412) The encryption checks' tests and simulated nodes use one clock.
- [#418](https://github.com/mchrisgm/iglu-code/pull/418) P2 row 22: live collaboration (§12.19).
- [#419](https://github.com/mchrisgm/iglu-code/pull/419) P2 row 24: the audit, its fixes and the end of the tier.
- [#420](https://github.com/mchrisgm/iglu-code/pull/420) The must-fix findings of the full audit (D-948).
- [#421](https://github.com/mchrisgm/iglu-code/pull/421) The should-fix findings of the full audit (D-949).
- [#422](https://github.com/mchrisgm/iglu-code/pull/422) The nice-to-have findings of the full audit (D-950).
- [#423](https://github.com/mchrisgm/iglu-code/pull/423) The agent and `iglu-hostd` answer an update before they end.
- [#424](https://github.com/mchrisgm/iglu-code/pull/424) The specification of Iglu with Entra optional, and the plan of P3.
- [#425](https://github.com/mchrisgm/iglu-code/pull/425) P3 row 1: the company sign-in is a setting (§35.1).
- [#426](https://github.com/mchrisgm/iglu-code/pull/426) P3 row 2: sign-in with any OpenID Connect provider (§34).
- [#428](https://github.com/mchrisgm/iglu-code/pull/428) P3 row 3: roles and groups from that provider, the guarded switch of the company sign-in, and a new installation without Entra (§35.2 to §35.5).
- [#430](https://github.com/mchrisgm/iglu-code/pull/430) P3 row 4: people and groups by SCIM (§36.1 to §36.3, §36.5, §36.8).
- [#431](https://github.com/mchrisgm/iglu-code/pull/431) P3 row 5: leavers, managers and invitations by SCIM (§36.4, §36.6, §36.7).
- [#432](https://github.com/mchrisgm/iglu-code/pull/432) P3 row 6: HashiCorp Vault and OpenBao as the secrets store (§37).
- [#427](https://github.com/mchrisgm/iglu-code/pull/427) A desktop recording plays again from its end.
- [#429](https://github.com/mchrisgm/iglu-code/pull/429) An igloo is locked before what hangs on it, so that deleting one cannot block the end of its transfer offer.
- [#433](https://github.com/mchrisgm/iglu-code/pull/433) P3 row 7: Iglu with no Microsoft at all, the tests against real servers and the close of P3 (§38, §41).
- [#436](https://github.com/mchrisgm/iglu-code/pull/436) The agent finds a slice of a graphics card that no program has open; part of [#409](https://github.com/mchrisgm/iglu-code/issues/409) (§12.17).
- [#435](https://github.com/mchrisgm/iglu-code/pull/435) Audit events saved together with the change they record; closes [#113](https://github.com/mchrisgm/iglu-code/issues/113) (§21, D-971).
- [#437](https://github.com/mchrisgm/iglu-code/pull/437) A recent sign-in before linking or unlinking an account; closes [#41](https://github.com/mchrisgm/iglu-code/issues/41) (§4.1, §4.5).
- [#439](https://github.com/mchrisgm/iglu-code/pull/439) Iglu says what Entra leaves out; part of [#27](https://github.com/mchrisgm/iglu-code/issues/27) and [#38](https://github.com/mchrisgm/iglu-code/issues/38).
- [#440](https://github.com/mchrisgm/iglu-code/pull/440) Another Entra or GitHub client ID suspends nobody; closes [#434](https://github.com/mchrisgm/iglu-code/issues/434) (§4, §34.3, D-972).
- [#438](https://github.com/mchrisgm/iglu-code/pull/438) CI builds and starts the collaboration image; part of [#417](https://github.com/mchrisgm/iglu-code/issues/417).
- [#441](https://github.com/mchrisgm/iglu-code/pull/441) The tour's browser test waits for the last save.
- [#442](https://github.com/mchrisgm/iglu-code/pull/442) Iglu tries at each start whether Proxmox enforces an igloo's firewall, and the gateway's rules work with that firewall on (§7, §12.1, D-973, D-974).
- [#443](https://github.com/mchrisgm/iglu-code/pull/443) Iglu works on a real Proxmox VE 9, and CI takes an igloo through its life on one every night; part of [#415](https://github.com/mchrisgm/iglu-code/issues/415) and [#417](https://github.com/mchrisgm/iglu-code/issues/417) (§12, §15.3, D-975).
- [#444](https://github.com/mchrisgm/iglu-code/pull/444) Guests of live collaboration get their VS Code on Proxmox, and the nightly check lets two people edit one file; part of [#417](https://github.com/mchrisgm/iglu-code/issues/417) (§12.18, §12.19, D-976).
- [#445](https://github.com/mchrisgm/iglu-code/pull/445) A group made while all are read no longer ends the server (§5.1).
- [#466](https://github.com/mchrisgm/iglu-code/pull/466) The test against authentik starts its first sync itself, and the guide says how (§36, §41.2).
- [#470](https://github.com/mchrisgm/iglu-code/pull/470) Iglu asks Proxmox itself whether a guest runs before it deletes it, and a restore drill in mock mode goes on when its igloo is deleted (§12.6, §15.1, §15.3, §30).
- [#485](https://github.com/mchrisgm/iglu-code/pull/485) The checks no longer fail for reasons of their own: runs on `main` finish, Go tests copy a ready database, desktop and phone browser tests have a server each, and the Windows check answers on every pull request (§3, §30, D-1023).

## P0 order of work

One feature is one branch and one pull request. Dependencies first.

| # | Slice | Spec | State |
|---|---|---|---|
| 1 | Stack skeleton, Makefile, CI, PR template | §3 | merged (#2) |
| 2 | Postgres, migrations, `store` (sqlc, goose); job tables arrive per domain (D-008) | §3, §27 | merged (#6) |
| 3 | API foundations: OpenAPI, generated server, error shape, route check, health endpoints | §3, §19.1, §28 | merged (#7) |
| 4 | HTTP middleware: request ID, logging, recovery, security headers, size limits | §3, §31 | merged (#8) |
| 5 | Settings registry: definitions, validation, generated reference | §5.7, §3 | merged (#9) |
| 5b | Setting values: storage, validated writes, reload across instances | §5.7 | merged (#10) |
| 4b | Client IP behind trusted proxies, global rate limit | §31 | merged (#11) |
| 6 | Design system: tokens and core components (first UI PR) | §29 | merged (#12) |
| 6b | Web app embedded in the server binary and served by it | §3 | merged (#13) |
| 7 | Admin Settings area, in slices: | §5.7 | |
| 7a | Reading: `GET /api/admin/settings/registry` (definitions) and `GET /api/admin/settings?category=` (values, who changed them, "differs from environment seed") (D-066) | §5.7, §28 | merged (#65) |
| 7b | Changing: `PATCH /api/admin/settings`, all or none, reset to default, refusing a change that would lock admins out (D-067). Applies at once until change approval (§13.1, P1) | §5.7, §28 | merged (#66) |
| 7c1 | **Admin → Settings**: categories, search across all settings, "Only changed" and "Only two-person approval" filters, value in force with default, who changed it, badges (D-068) | §5.7, §29 | merged (#67) |
| 7c2 | Changing settings on the screen: a control per type, numbers checked as entered, Review changes with From and To, reset to default, the server's refusals shown per change, changes kept across a fresh sign-in (D-069) | §5.7, §29 | merged (#69) |
| 7c3 | Settings → System: `GET /api/admin/settings/system` and the list of values Iglu takes from its environment, never with their values, marked "Set in environment" (D-070) | §5.7, §28 | merged (#70) |
| 8 | Mock mode foundations and `make demo` | §30 | merged (#14) |
| 9a | Users, identities and server-side sessions | §4 | merged (#15) |
| 9b | Sign-in routes, session cookie, Origin check, login rate limit, mock identity provider | §4, §30, §31 | merged (#16) |
| 9c | Sign-in page and signed-in shell (routing, generated API types) | §4, §29 | merged (#17) |
| 9d | Encryption keyring for stored secrets (`IGLU_ENC_KEYS`) | §3 | merged (#18) |
| 9d1 | First-start setting values from the environment; `LOGIN_PROVIDERS` | §5.7, §4 | merged (#19) |
| 9d2 | Microsoft sign-in (Entra OIDC, PKCE, nonce), conditional access page, `IGLU_BASE_URL` | §4, §31 | merged (#20) |
| 9e | GitHub sign-in (GitHub App), organisation membership | §4 | merged (#21) |
| 9f1 | Profile page: your sessions, "Sign out other sessions" | §4 | merged (#22) |
| 9f2 | Linking and unlinking accounts from Profile; identities on `/api/me` | §4 | merged (#23) |
| 9f3a | Stored refresh tokens (keyring), `iglu-admin rotate-keys` | §4, §3 | merged (#24) |
| 9f3b | Token refresh task every 15 minutes, GitHub membership on refresh; refused accounts disabled, users suspended, verified sign-in readmits | §4 | merged (#25) |
| 9f4a | External groups: Entra security groups and GitHub teams, stored per account, refreshed at sign-in and every 15 minutes | §4 | merged (#26) |
| 9f4b | Graph profile attributes: department, job title, cost centre, manager | §4 | merged (#28) |
| 9f5a | Suspension by hand: `POST /api/admin/users/{id}/suspend`, `/reinstate`, `/signout`; `MIN_ADMINS` on suspension; the admin gate honours a role limited to some cost centres for routes about a person (D-063) | §4, §4.1 | merged (#62) |
| 9f5b1 | Users list API: `GET /api/admin/users` with search and status, 50 at a time; a role limited to some cost centres lists only its people (D-064) | §4, §28 | merged (#63) |
| 9f5b2 | **Admin → Users**: the list with search and status, suspend, reinstate and sign out; navigation between the parts of the admin area (D-065). A person's sessions (`users.read`) are not shown to an admin yet; they come with a person's own admin page | §4, §29 | merged (#64) |
| 10a | Permission catalogue, built-in roles, inheritance rules (cycles, depth, effective permissions), permissions reference | §4.1 | merged (#29) |
| 10b1 | Stored roles: `roles` and `role_parents`, built-in roles written at start | §4.1, §27 | merged (#30) |
| 10b2 | Assignments (user and Entra group), scope, expiry, effective permissions per user, `authorize` with explanations | §4.1 | merged (#31) |
| 10b3 | `ROLE_MAP` import at first start, roles for the mock cast through Entra groups, permissions on `/api/me` | §4.1, §30 | merged (#33) |
| 10b4 | `IGLU_BOOTSTRAP_ADMIN_UPNS` emergency allowlist | §4 | merged (#34) |
| 10c1 | Admin account rule `ADMIN_UPN_PATTERN`: roles of non-matching accounts are inactive | §4.1 | merged (#36) |
| 10c2 | Admin sessions (`ADMIN_SESSION_HOURS`, 15-minute idle), "Admin mode" bar | §4.1 | merged (#37) |
| 10c3 | Step-up groundwork: sessions record when the person last authenticated (`auth_time`), `fresh=true` sign-in sends `prompt=login`, re-sign-in replaces the session | §4 | merged (#39) |
| 10d1 | Admin gate (each `/api/admin` operation names its permission, closed by default), `GET /api/admin/roles`, `/roles/{id}`, `/permissions` | §4.1 | merged (#40) |
| 10d2a | Step-up enforced on admin changes (`identity.step_up_window`, the `step_up_required` answer); `POST /api/admin/roles` with cycle and depth refusals and anti-escalation | §4, §4.1 | merged (#42) |
| 10d2b | Custom roles: change (with the role's version) and delete | §4.1 | merged (#43) |
| 10d3a | Role assignments API: list (with active, expired, inactive) and give; anti-escalation by scope, no self-benefit, `admin` never scoped, accounts off the admin account rule refused | §4.1 | merged (#44) |
| 10d3b | Role assignments API: remove; `MIN_ADMINS` (`admins.min_admins`) on removal | §4.1 | merged (#45) |
| 10d4a | Roles & admins screens: the Admin link, the roles list, a role's page with what it gives and where each permission comes from | §4.1, §29 | merged (#46) |
| 10d4b1 | Impact preview API: `GET /api/admin/roles/{id}/impact` says how many people a change to a custom role reaches and what it gives and takes | §4.1 | merged (#47) |
| 10d4b2 | Role editor: permission checklist, parent picker, inheritance graph (SVG), impact preview; create, change and delete, with the step-up prompt and a way back | §4.1 | merged (#48) |
| 10d4c1 | People search API: `GET /api/admin/role-assignments/people` finds a person to give a role to | §4.1 | merged (#49) |
| 10d4c2 | Assignments screen: give and remove, scope with the warning for permissions a scoped assignment ignores, ends-soon marks; marks in the role editor and the give form for permissions the person does not hold. The 7-day and 1-day expiry notices are sent with notifications (row 13) | §4.1, §29 | merged (#50) |
| 10d4c3 | The `ROLE_MAP` banner: `GET /api/admin/role-map` compares at each request, and Roles & admins shows the banner on both tabs | §4.1 | merged (#52) |
| 10e1 | "I just activated a role": `POST /api/me/groups/refresh` asks the provider for the session's account now, and the Profile button for it (Entra PIM) | §4.1 | merged (#53) |
| 10e2 | Eligible assignments in the API: `eligible` and `max_activation_hours` when giving a role, `role_activations`, `GET`/`POST /api/me/role-activations`, counted only while activated, the `admins.activation_max_hours` setting. An activation is logged; telling admins needs notifications (row 13) and auditing it needs the audit log (row 12): [#54](https://github.com/mchrisgm/iglu-code/issues/54) | §4.1 | merged (#55) |
| 10e3 | Eligible assignments in the dashboard: **Only when activated** when giving a role, **Roles you can activate** on Profile with step-up, and the mock cast's eligible `security` role for `maya` through an on-call Entra group (§30) | §4.1 | merged (#57) |
| 10f1 | Your own permissions: `GET /api/me/permissions` with how each one is held, and **What you can do** on Profile as a tree (D-060) | §4.1 | merged (#58) |
| 10f2 | Admin directory: `GET /api/admin/admins`, `POST /api/admin/admins/{user}/revoke-sessions` and the **Admins** tab (D-061). "Last admin action" and the audit event for a revocation need the audit log (row 12): [#59](https://github.com/mchrisgm/iglu-code/issues/59) | §4.1 | merged (#60) |
| 10f3 | "Check access": `POST /api/admin/check-access` and the **Check access** tab (D-062). The audit event for a query needs the audit log (row 12): [#59](https://github.com/mchrisgm/iglu-code/issues/59) | §4.1 | merged (#61) |
| 11 | Groups with nesting, policies, entitlements, in slices: | §5 | |
| 11a1 | Stored groups: name, description, cost centre, owners (at least one), parents without loops and at most 5 deep, built-in `Everyone` (D-071) | §5.1, §27 | merged (#71) |
| 11a2 | Members: added by hand with an optional end, or through links to Entra groups and GitHub teams; a group's members marked direct, via a link or inherited from a group below; a person's groups with every group above (D-072) | §5.1, §5.3, §27 | merged (#72) |
| 11b1 | Groups read API: `GET /api/admin/groups`, `/groups/{group}` with links, `/groups/{group}/members`; `groups.read` checked against the group's cost centre and id (D-073) | §5.1, §28 | merged (#73) |
| 11b2 | Groups write API: `POST /api/admin/groups`, `PATCH` and `DELETE /groups/{group}`; `groups.manage` checked for the cost centre it leaves and enters and for every parent it is put under or taken out of (D-074) | §5.1, §28 | merged (#74) |
| 11b3 | Group members API: `POST /groups/{group}/members`, `/members/import` (a pasted list of UPNs, emails or GitHub logins, or a CSV file; a preview without `apply`), `DELETE /members/{user}` (D-075). Pending members wait for §4.2 | §5.1, §28 | merged (#75) |
| 11b4 | Group `PUT /owners`, `POST /external-links` and `DELETE /external-links/{provider}/{ref}`, all needing `groups.manage` (D-076) | §5.1, §28 | merged (#76) |
| 11b5 | Group owners without an admin role: see the groups they own and the groups below, manage the members of the groups they own; everything else needs `groups.manage` (D-077) | §5.1 | merged (#77) |
| 11c1 | A role given to an Iglu group reaches its members and the groups nested under it; GitHub-team membership does not count; a group that holds a role cannot be deleted (D-078). Gap: the fewest-admins guard on group changes ([#78](https://github.com/mchrisgm/iglu-code/issues/78)) | §4.1, §5.1 | merged (#79) |
| 11c2 | The `groups` scope of an assignment: checked group ids, `include_descendants`, the Users and Groups lists it opens (D-079) | §4.1, §5.1 | merged (#80) |
| 11c3 | Give-role screen: pick an Iglu group as the holder and as the scope; group names in Assignments and the admin directory (D-080) | §4.1, §29 | done (#82) |
| 11d1 | **Admin → Groups**: list with search, a group's page (parents, children, owners, links, members marked direct, via external link or inherited) (D-081) | §5.1, §29 | done (#83) |
| 11d2 | Adding, importing (list or CSV, with preview) and removing members from a group's page (D-082) | §5.1, §29 | done (#84) |
| 11d3 | A way into Groups for owners without a role (`/api/me` says they own groups; Admin link and Groups section) (D-083) | §5.1, §29 | done (#85) |
| 11e1 | Policy fields in the settings registry, first blocks (igloos, network, features, audit, sharing, hygiene, sync, budget): types, defaults, merge rules, enum order, hard or advisory; README control table (D-084) | §5.2, §5.6 | done (#86) |
| 11e2 | The other plain policy fields: packages, source, projects, workspace apps and kinds, gpu, templates, collab, saving, jobs, the plain parts of hosting, ai, secrets (D-085) | §5.2 | done (#87) |
| 11e3a | Policy fields with object values and preferences: object parts in the registry, workspace default_app and VM sizes, hosting ports and max_days, runtimes, code_quality, backup, the learning block (D-086) | §5.2, §5.3 | done (#89) |
| 11e3b | data_access and data_access_restrict, download_from_drives, download_approval, with their validators; Settings lists only values for everyone (D-087) | §5.2, §8.3, §16.1 | done (#90) |
| 11e3c | The `defaults` block (pre-selected dialog values, one part per dialog field; within the entitlement checked in 11h) (D-088) | §5.2, §5.4 | done (#91) |
| 11f1 | Stored policies (grant and restrict, versioned), fields checked against the registry and kind; built-in `no-access` on `Everyone` (D-089) | §5.1, §5.2 | done (#92) |
| 11f2 | Attaching policies to groups and taking them off (D-090) | §5.1 | done (#93) |
| 11f3 | Policies API: `/api/admin/policies`, `/api/admin/groups/{id}/policies` (D-091) | §28 | done (#94) |
| 11g1 | Entitlements merge: grants by each field's rule, restrictions and ceilings as caps, preferences from the nearest group, the steps behind each value (D-092) | §5.3, §5.7 | done (#95) |
| 11g2 | Cross-field rules: local editor, export and local forwarding off unless file transfer allows them (D-093) | §5.3 | done (#96) |
| 11g3a | Stored global ceilings and the settings API for them (D-094) | §5.3, §5.7 | done (#97) |
| 11g3b | Ceilings shown and edited in Admin → Settings (D-095) | §5.7 | done (#98) |
| 11g4 | A person's groups and policies from the database, `GET /api/entitlements` with the explanation map (D-096) | §5.3 | done (#99) |
| 11g5 | Entitlements cached per person, invalidated on every related change (`LISTEN/NOTIFY`, §26) (D-097) | §5.3 | done (#100) |
| 11h | `validate_settings(entitlements, settings)` and the dry-run route (D-098) | §5.4 | done (#102) |
| 11i1 | Admin → Policies: list, editor drawn from the registry, delete (D-099) | §5.2, §5.6 | done (#103) |
| 11i2 | Attach and detach policies on a group's page; the group's **Effective settings** (D-100) | §5.1, §5.7 | done (#104) |
| 11i3 | Per-group values on a setting in Admin → Settings, with **Add a value for a group** (D-101) | §5.7 | done (#105) |
| 11j1 | User overrides: storage, the merge, the API (D-102) | §5.1, §5.3 | done (#106) |
| 11j2 | Admin → Overrides: the list and the editor (D-103) | §5.1 | done (#107) |
| 11k1 | Access requests and temporary grants: storage, routing, the merge, the API (D-104) | §5.5 | done (#109) |
| 11k2a | Profile: What you can use with locks, Request access, your requests (D-105) | §5.5 | done (#110) |
| 11k2b | The deciders' queue screen: Requests page for group owners and holders of `access_requests.decide` (D-106) | §5.5 | done (#111) |
| 12a | Audit store: append-only chain under an advisory lock, per-user data keys, verify (D-107) | §21, §21.1 | done (#112) |
| 12b1 | Record sign-in, sign-out, links, user and role events (D-108) | §21 | done (#114) |
| 12b2 | Record group, policy, override, access request and settings events (D-109) | §21 | done (#115) |
| 12c | Audit API: filters, CSV and JSON export, verify chain (D-110) | §21 | done (#116) |
| 12d | Admin → Audit screen; fixed mock-mode key (D-111) | §21 | done (#118) |
| 12e1 | JSONL file sink (`AUDIT_LOG_FILE`) and nightly chain check (D-112) | §21 | done (#120) |
| 12e2 | Retention (`AUDIT_RETENTION_DAYS`, `AUDIT_ARCHIVE_DIR`) with signed checkpoints and archive (D-113) | §21 | done (#121) |
| 13a | Notifications store and API, mutes, notices for access requests, role activations and a broken audit chain (D-114) | §22 | done (#122) |
| 13b | Bell with unread count, Notifications page, mark read, mute settings (D-115) | §22 | done (#123) |
| 13c | Timed notices: role assignment expiry (7 days, 1 day), grant ending in 24 h, escalated access requests (D-116) | §22, §4.1, §5.5 | done (#124) |
| 14 | Igloo lifecycle on Proxmox, in slices: | §12.1–12.6 | |
| 14a | Proxmox client: API token, TLS, timeouts, retries that never repeat a write, typed errors, task waits, storage check at startup, `/readyz`, mock Proxmox, `cluster.pve_*` settings, token script (D-117) | §12.1 | done (#125) |
| 14b | Igloo records (`igloos`, `igloo_events`, `igloo_orphans`), container ids under a DB lock checked against the cluster, startup recovery (orphans, missing containers, stuck states), `GET /api/admin/igloos/orphans` (D-118) | §12.1, §27 | done (#126) |
| 14c1 | Igloo network: `network.*` settings, static addresses with cool-down, fixed MACs, Proxmox firewall calls, the baseline firewall and applying it (D-119) | §7.1, §7.3 | done (#127) |
| 14c2 | Provisioning queue and steps: `templates` table, FIFO queue shared by instances, clone, configure, resize, firewall, start, statuses, step durations as events (D-120) | §12.2, §12.7 | done (#129) |
| 14d | Internal CA, internal listener on `:8788`, agent enrolment (`POST /internal/enrol`, per-igloo token), `iglu-admin template register` and `internal-ca` (D-121) | §12.3, §12.7 | done (#130) |
| 14e1 | The agent (`iglu-agent`): enrolment, pinned TLS, control token, address and timestamp checks, `/status`, `/heartbeat`, `/sync`; the first configure (agent check, `base` snapshot, `running`); mock agent (D-122) | §12.4, §12.2 | done (#131) |
| 14e2 | Agent `apply-config`: code-server flags and the sudoers entry, pushed in the first configure; settings hash recorded (D-123) | §12.4, §12.2 | done (#132) |
| 14f1 | Reconcile loop (60 s and on entitlement change, one instance, 8 workers): settings re-clamped with audit and owner notice, agent configuration, baseline firewall (D-124) | §12.5, §5.4 | done (#133) |
| 14g1 | `GET /api/igloos`, `GET /api/igloos/{id}`, start and stop (owner or `igloos.control` with step-up), the status as the per-igloo lock, `Idempotency-Key` (D-125) | §12.6, §12.1 | done (#134) |
| 14g2a | Save points: list, snapshot (`saving.save_points_max`), delete, restore and reset with confirmation and later save points discarded (D-126) | §12.6, §12.8 | done (#135) |
| 14g2b | Delete an igloo (typed name, `iglu-deleting-…` rename first, address released, `igloos.delete_any`) (D-127) | §12.6 | done (#136) |
| 14f2a | Smaller resources and docker on the next restart, the owner told once, `POST /api/igloos/{id}/restart` (D-128) | §12.5 | done (#137) |
| 14f2b | Saving and stopping by rule: max lifetime (24 h warning), suspended owners; autosaves kept to three; start from `saved` (D-129) | §12.5, §12.8 | done (#138) |
| 14f2c | Deleting suspended owners' igloos after `SUSPENDED_DELETE_DAYS`; blocked templates' grace period (D-130) | §4, §12.7 | done (#139) |
| 15a | Listing the repositories and branches a person may clone; GitHub and mock providers (D-131) | §10 | done (#140) |
| 15b | Azure DevOps repository provider, `vso.code` consent at sign-in (D-132) | §10 | done (#141) |
| 15c | Clone into an igloo through the agent with the owner's token; clones at first configure (D-133) | §10, §12.2 | done (#142) |
| 15d | Agent git status of cloned repositories, for the dirty-work warning (row 17) (D-134) | §12.4 | done (#143) |
| 16a | Making an igloo: `POST /api/igloos` (settings checked again, `settings.tamper`, counts, unique names, Idempotency-Key) and `GET /api/igloos/choices`; running limit at start (D-135) | §6, §12.2 | done (#144) |
| 16b | Mock seed groups and policies of §30 (All Staff, Technology, Developers, Research, Analysts, Contractors; Firm-Ceilings, Dev-Standard, Analyst-Notebook, Contractor-Basic, No-Download-No-AI) as far as built features go (D-136) | §30 | done (#145) |
| 16c | Dashboard igloo cards with status, start, stop and delete, refreshed while busy (D-137) | §6, §29 | done (#146) |
| 16d | New-igloo dialog: Start from (clone a repo, blank workspace), sections drawn from the igloo settings, live validation, sticky summary with policy chips, Request access on locked items, "Reset to my defaults", progress stepper (D-138) | §6 | done (#147) |
| 16e | Up to 5 personal presets in the new-igloo dialog ("Save as my preset", validated again on use) (D-139) | §6 | done (#148) |
| 17a | Finish work (unsaved-work check with changed files, save `save-…` or replace one when full, stop, `saved`), Resume re-applying settings, live autosaves every `autosave_interval_hours`, the warning on Finish and Delete (D-140) | §12.8 | done (#149) |
| 17b | Resume from a chosen save point, the igloo's save-point list (live saves said to be crash-consistent), restore, reset and delete there with the warning on reset and restore (D-141) | §12.8 | done (#150) |
| 18a | Workspace origin: 12-character short id, `IGLU_WORKSPACE_DOMAIN` (required outside dev) and path mode, Open with a one-time ticket, `__Host-iglu-ws` cookie re-checked every 5 min, 404 for anyone else, HTTP and WebSocket proxy with credentials stripped and Origin checked, friendly pages, mock workspace (D-142) | §20 | done (#151) |
| 18b | User-activity `last_active_at` (once a minute), idle stop through Park with its warning, blocking code-server upload/download and `/proxy/`, `/absproxy/` by setting (D-129, D-142, D-143) | §20, §12.5 | done (#152) |
| 19 | P0 close: `ponytail-audit`, ship checklist, fixes, tier summary | §31, §33 | done: audit fixes (#153, D-144), ship-checklist rows 19a to 19g, tier summary below |
| 19a | README "Not implemented" by section; stale "Known gaps" removed | §0 | done (#154) |
| 19b | Break-glass account: `iglu-admin breakglass enable --minutes 60`, one-time password plus TOTP, red banner, alert to all admins, audited | §4, §31 | done (#155) |
| 19c | Merge users (`users.merge`), audited | §4 | done (#156) |
| 19d | Warning in the admin area when fewer than 2 active people hold `admin` | §4.1 | done (#157) |
| 19e | Edit settings on a saved or running igloo, with restart notes | §5.4, §12.6 | done (#158) |
| 19f | `/readyz` checks Entra JWKS and worker heartbeats; admin System status page | §19.1 | done (#159) |
| 19g | Igloo "ready" and "error" notices | §22 | done (#160) |

Large rows (11, 14) will be split into several PRs when they are planned. Mock mode
for each feature lands in that feature's PR (§30).

## P0 tier summary

P0 (core) closed on 2026-12-18 after roughly 160 pull requests. Everything §0 lists for
P0 is built and works end to end in mock mode (`make demo`):

- **Stack and platform:** Go server with the React app embedded, Postgres with goose
  migrations and sqlc, spec-first OpenAPI with a route check, middleware (request ID,
  logging, recovery, security headers, size and rate limits, trusted proxies), CI
  (§3, §31).
- **Settings:** the registry, validated values that reload across instances, the
  admin Settings area and the generated reference (§5.7).
- **Identity and admin:** Microsoft and GitHub sign-in, linking, stored tokens and
  their refresh, offboarding, break-glass, merging users; roles, permissions,
  inheritance, eligible roles and the too-few-admins warning (§4, §4.1).
- **Groups and policy:** nested groups, policies, overrides, entitlements and access
  requests (§5).
- **Igloos:** the new-igloo dialog with Start from and presets, cloning, the Proxmox
  lifecycle (create, enrol, configure, start, stop, restart, delete, recovery,
  reconcile), edit settings, Finish and save points (§6, §10, §12.1–12.6, §12.8).
- **Workspace proxy** with its own origin, tickets and idle stop (§20).
- **Audit log** with its hash chain, archive and daily check (§21); **notifications**
  with mutes, including igloo ready and error (§22); **health**: `/healthz`,
  `/readyz` with Entra and worker checks, and the System status page (§19.1).
- **Quality bar:** the last gate ran golangci-lint (with gosec) clean, Go tests with
  `-race`, 175 Vitest and 165 Playwright tests (axe scans, desktop and 360 px),
  govulncheck and npm audit with nothing found.

How it closed: `ponytail-audit` over the repository and its fixes (#153, D-144), then
the ship checklist, whose gaps became rows 19a to 19g (#154 to #160). What P0 leaves
for later tiers is under "Known gaps", each with its section and decision or issue,
and the README's "Not implemented" lists every later-tier feature by section.

## P1 order of work

Dependencies first: the node daemon and the network path that most P1 features sit
on, then secrets and credentials, data, governance, then the features that build on
them. Each row is planned into slices (a, b, ...) when it starts, as in P0.

| # | Slice | Spec | State |
|---|---|---|---|
| 1 | `iglu-hostd` on each Proxmox node: mTLS on the management network, drive mounts, conntrack, checks; `keyctl=1` for Docker igloos ([#128](https://github.com/mchrisgm/iglu-code/issues/128)) | §2, §7, §8.5 | done; 1d moved (D-154, D-155) |
| 1a | Daemon on the management address with its own CA and mutual TLS, `list_mounts`, `put_credential`, `drop_credential`, `scripts/install-hostd.sh` | §8.5 | done (#162) |
| 1b | `mount_source` and `unmount_source` with the SMB and NFS options | §8.5 | done (#163) |
| 1c | `conntrack_flush` | §8.6 | done (#164) |
| 1d | Iglu's side (node addresses, client certificate, a fake for mock mode) moves to row 2, its first caller; drive mount health to row 6 (D-154) | §8.5, §30 | moved |
| 2 | Network control and the egress proxy: per-igloo allowlists, firewall rules, `/readyz` proxy check; Iglu's `iglu-hostd` client moves to row 6 (D-155) | §7, §19.1 | done (D-155) |
| 2a | Egress proxy core: CONNECT and plain HTTP on `:3128`, the igloo by source address, decisions per mode, blocklist and public registries, internal addresses refused, refusals audited | §7.5 | done (#165) |
| 2b | Egress sets: admin-managed named domain lists with owner, description and review date | §7.6 | done (D-156) |
| 2b1 | The egress set catalogue, its admin API and the proxy reading it | §7.6 | done (#166) |
| 2b2 | The admin page for egress sets (D-157) | §7.6 | done (#167) |
| 2b3 | Egress set names in the new-igloo dialog (D-158) | §7.6, §6 | done (#168) |
| 2c | Allow aggregation per igloo, host and minute with byte counts; connection and bandwidth limits | §7.5 | done (D-159) |
| 2c1 | Allow aggregation per igloo, host and minute with bytes each way | §7.5 | done (#169) |
| 2c2 | Per-igloo connection limit (200) and bandwidth limit (`EGRESS_MBPS_PER_IGLOO`) (D-160) | §7.5 | done (#170) |
| 2c3 | Open tunnels end when the igloo's settings, entitlements or state stop allowing them (D-161) | §7.5 | done (#171) |
| 2d | The agent's proxy variables, README limits, host nftables and gateway config, `scripts/verify-network.sh` (D-162) | §7.2, §7.5, §7.7 | done (#172) |
| 3 | Package registries and mirrors through the proxy | §9 | done (D-163) |
| 3a | The registry catalogue and its admin API | §9.1 | done (#173) |
| 3b | Registry profiles, the policy and dialog choice, profile hosts in the egress allowlist (D-164) | §9.2, §9.4 | done (#174, #175) |
| 3b1 | The profile catalogue, its options and its admin API | §9.2 | done (#174) |
| 3b2 | Profile names in the new-igloo dialog, profile hosts in the egress allowlist | §9.2, §9.4 | done (#175) |
| 3c | The agent writes each package manager's files, credentials on tmpfs once Key Vault lands (row 4) (D-165) | §9.3 | done (#176, #177); credentials with row 4 |
| 3c1 | The files rendered on the server, and their admin preview | §9.2, §9.3 | done (#176) |
| 3c2 | The agent writes and removes the files, kept current at reconcile | §9.3 | done (#177) |
| 3d | Admin pages for registries and profiles, with the file preview (D-166) | §9.1, §9.2 | done ([#179](https://github.com/mchrisgm/iglu-code/pull/179), [#183](https://github.com/mchrisgm/iglu-code/pull/183)) |
| 3d1 | The package registries pages | §9.1 | done (#179) |
| 3d2 | The registry profiles pages, with the file preview | §9.2 | done (#183) |
| 3e1 | The CA bundle catalogue and a registry's bundle | §9.1 | done (#186) |
| 3e2 | CA bundles installed in igloos, and each tool pointed at them | §9.1, §9.3 | done (#190) |
| 3e3 | The CA bundles pages, and the bundle on a registry's page | §9.1 | done (#191) |
| 3e4 | Test connection | §9.1 | done (#194) |
| 3e5 | The apt signing key | §9.2, §9.3 | done (#199) |
| 3e6 | Locked settings: user-level overrides and their drift check | §9.3 | merged (#202) |
| 4 | Key Vault secrets and personal secrets (D-168) | §12.10 | merged (#272) |
| 4a | The secrets catalogue and its admin API | §12.10 | done (#207) |
| 4b | The Key Vault client, a fake vault, and delivery at configure and start | §12.10 | done (#212) |
| 4c | The dialog's choice, Refresh secrets, and the reconcile loop removing secrets | §12.10 | merged (#272) |
| 4c1 | The choice by name, Refresh secrets, and reconcile | §12.10 | merged (#272) |
| 4c2 | The new-igloo dialog's secret picker and a Refresh secrets button | §12.10 | merged (#272) |
| 4d | Personal secrets | §12.10 | merged (#272) |
| 4d1 | Personal secrets: storage, API, delivery as variable or file, reconcile | §12.10 | merged (#272) |
| 4d2 | Profile → My secrets page, mock seed for alice | §12.10 | merged (#272) |
| 4d3 | Expiry reminders at 7 days and 1 day | §12.10 | merged (#272) |
| 4e | Registry credentials on tmpfs | §9.1, §12.10 | merged (#272) |
| 4e1 | netrc (pip, uv, conda, go) and npmrc on tmpfs, only for secrets the owner is entitled to | §9.1, §9.3, §12.10 | merged (#272) |
| 4e2 | A profile whose secret the user lacks is unavailable in the dialog, with the reason; secrets masked in the admin preview | §9.2, §12.10 | merged (#272) |
| 4e3 | Maven, Gradle, NuGet, cargo and apt credential files | §9.3 | merged (#272) |
| 4e3a | Gradle (init script reads a properties file) and cargo (token-from-stdout provider) credentials | §9.3 | merged (#272) |
| 4e3a-fix | Gradle, cargo and NuGet files moved to where the tools read them (3c1 wrote them where none look) | §9.3 | merged (#272) |
| 4e3b | Maven and NuGet credentials: their settings in /etc link to the copy on tmpfs | §9.3 | merged (#272) |
| 4e3c | apt credentials: /etc/apt/auth.conf.d/iglu.conf links to the copy on tmpfs | §9.3 | merged (#272) |
| 4f | The secrets catalogue pages | §12.10 | merged (#272) |
| 5 | The credential broker (D-169) | §10 | done ([#273](https://github.com/mchrisgm/iglu-code/pull/273)); #273 |
| 5a | The broker on the server: `POST /internal/git-credential`, its checks, 60 an hour, audit | §10 | done ([#273](https://github.com/mchrisgm/iglu-code/pull/273)) |
| 5b | GitHub tokens for the broker: the person's own token, not read-only (D-169) | §10 | done ([#273](https://github.com/mchrisgm/iglu-code/pull/273)) |
| 5c | The Azure DevOps write scope for pushing: the push app, a second app registration (D-169) | §10 | done ([#273](https://github.com/mchrisgm/iglu-code/pull/273)) |
| 5c1 | The push app on the server: consent, the stored link, the broker's write token, `/api/me/azure-devops-push`, mock | §10 | done ([#273](https://github.com/mchrisgm/iglu-code/pull/273)) |
| 5c2 | Profile page: link and unlink the push app | §10 | done ([#273](https://github.com/mchrisgm/iglu-code/pull/273)) |
| 5d | `git-credential-iglu`, git's configuration and the template | §10 | done ([#273](https://github.com/mchrisgm/iglu-code/pull/273)) |
| 6 | Data sources and data access policies, including restrict entries (D-093); hours windows with hostd `suspend_mount` and `resume_mount` (D-153) (D-170) | §8 | merged (#302) |
| 6a | The catalogue: table, checks per type, network targets, `DATA_ALLOWED_CIDRS` | §8.1 | done |
| 6b | The admin API for data sources, under change approval and versioned | §8.1, §13.1–13.2 | done |
| 6c | The rules engine: selectors, restrict limits as ceilings, firm guardrails, unmet conditions, hours windows | §8.3 | done |
| 6d1 | Data access requests and grants: ask through an approval rule, owner and manager decisions, grants that last while still askable, notices | §8.3, §8.4 | done |
| 6d2a | Who has access (every way a person may use a source), owner direct grants, revoke | §8.1, §8.3 | done |
| 6d2b | Test connection: TCP and a handshake per type (Postgres SSLRequest, MySQL greeting, TDS prelogin, SMB2 negotiate, TLS, S3 HEAD bucket), only at allowed addresses. The authenticated test with the service credential comes with the broker (6g) | §8.1 | done |
| 6e1 | Attaching data to igloos: checks against rules, grants and conditions, the Data tab API, data in a new igloo, attach on approval, re-attach on move, `system.display_tz` | §8.4 | done |
| 6e2a | Mock data sources and rules (§30); the igloo page's Data section: attachments with status, waiting requests, attach and detach | §8.6, §30 | done |
| 6e2b | The new-igloo dialog's Data section (grouped, PROD marked, auto-attach ticked, unmet conditions with one-click fixes); Ask for access from the dialog and the igloo page; command audit condition read as the registry's enum | §8.6, §8.4 | done |
| 6e2c | Data requests on the Requests page: owners and managers decide, requesters follow and withdraw; `Me.data_requests` opens the page | §8.4 | done |
| 6f1 | Delivery, network: the reconcile loop re-checks attachments and records their status, opens firewall rules to resolved targets inside `DATA_ALLOWED_CIDRS`, removes them when access ends and ends their flows (hostd in 6h) | §8.6 | done |
| 6f2 | Delivery, HTTPS and gateway: attached HTTPS sources in the igloo's egress allowlist (internal answers only inside `DATA_ALLOWED_CIDRS`); Iglu keeps its entries of the `iglu_services` IPSet | §8.6, §7.2 | done |
| 6f3 | Delivery, files: agent `POST /apply-data` writes ODBC DSNs (and missing driver entries), `pg_service.conf`, `tnsnames.ora`, MySQL and AWS profiles, JSON settings, `/etc/profile.d/iglu-data.sh` and `~/data/README.md`; the loop sends them when attachments change | §8.6 | done |
| 6g1 | Profile → Data credentials: people store their own sign-in for `user_password` sources, sealed with the keyring or kept for the session only; never shown again | §8.2, §26 | done |
| 6g2 | Data broker: `POST /internal/data-credential` re-checks status, owner, attachment and policy, issues service (Key Vault) or personal credentials, 120 an hour per igloo, records and audits each issuance; merged accounts drop sealed sign-ins | §8.6 | done |
| 6g3 | Broker `entra_token` (refresh token redeemed per source scope, `token_scope` for Snowflake and APIs) and S3 STS `AssumeRole` sessions named after the owner | §8.2, §8.6 | done |
| 6g4 | Helpers: agent socket relay `POST /v1/data-credential`, `iglu-data` CLI (`env`, `get`, `aws-credentials`, tmpfs cache), `iglu_data` Python module (pyodbc, psycopg, PyMySQL, SQLAlchemy, boto3, Snowflake, Databricks, pandas), shipped in templates | §8.6 | done |
| 6g5 | Test connection signs in with the service credential (Postgres, S3, HTTP APIs; other types reported as skipped) | §8.1 | done |
| 6h1 | Iglu's side of `iglu-hostd`: `IGLU_HOSTD_NODES` and the client certificate, an in-memory helper in mock mode, open flows ended when a data rule goes | §8.5, §8.6 | done |
| 6h2 | Drives: mounted on the node before each start (shared for service accounts, per igloo for personal sign-ins, one per subpath), bound at `/mnt/drives/<slug>` by iglu-hostd `bind_drives`, the igloo's own unmounted at stop; drives open no igloo firewall rule | §8.5 | done |
| 6h3 | Drive health: `list_mounts` marks stale mounts (5 s check), the igloo shows Drive unavailable, owners alerted after 10 minutes, host mounts unbound for 5 minutes unmounted. Follow-up for row 15 and site snapshots: refuse `/mnt/drives` unless `data.download_from_drives` | §8.5 | done |
| 6i1 | Hours windows: a warning 15 minutes before the end, rules and cached credentials gone outside the window (6f, 6g), drives bound at every start and closed outside the window by iglu-hostd `suspend_mount` / `resume_mount` | §8.4 | done |
| 6i2 | Activity: `data_usage` per igloo, source and hour, from the egress proxy for proxied sources and from the gateway's counted nft sets through iglu-hostd `flow_counts` for direct ones; kept 25 months. Follow-up for §17: the bulk data extraction rule reads `data_usage` | §8.7 | done |
| 6i3 | Data access report (`GET /api/admin/data-access-report`, `data.report.read`, filters, CSV); Who has access gains igloos, last credential and 30-day bytes; issuances and usage purged after 25 months | §8.7, §8.6 | done |
| 6j1 | Data sources in configuration export and import (`data-sources/<slug>.yaml`, Export as YAML at `GET /api/admin/data-sources/{slug}/export`); igloo files carry their data attachments, saved definitions keep them and attach them when provisioned | §13.4, §8.1 | done |
| 6j2 | Admin → Data sources pages: list with search and environment filter, create, edit, delete, Test connection and Who has access (grant, revoke); owners and stewards get Who has access on 403; drive alerts link to the source | §8.1, §8.5 | done |
| 6j3 | Access report page at `/admin/data-sources/report`: rows grouped by source, filters by owner, classification and environment, Download CSV with the same filters | §8.7 | done |
| 7 | Change approval, policy history and access reviews; four-eyes warning (D-147), settings through change requests (D-067) | §13.1–13.3 | done ([#270](https://github.com/mchrisgm/iglu-code/pull/270)); D-201 |
| 7a | A change can run inside a caller's transaction, so it can be tried and rolled back, and applied in one piece | §13.1 | merged (#180) |
| 7b | Change requests: saving proposes, another person approves or rejects, the author withdraws; expiry after 7 days; conflicting requests go stale (D-202) | §13.1 | done (#270) |
| 7c | Emergency changes with retrospective approval, bootstrap mode and its review queue, `REQUIRE_FOUR_EYES=false` warnings and alerts (D-203) | §13.1 | done (#270) |
| 7d | Impact analysis: people, groups and igloos affected, features gained and lost (D-204) | §13.1 | done (#270) |
| 7e1 | Admin → Change requests: the queues (awaiting my approval, needs review, mine, all), each request with its diff, reason, impact and approve, reject, review and withdraw (D-205) | §13.1, §28 | done (#270) |
| 7e2 | The reason prompt and "Emergency, apply now" on every governed save, "sent for approval" opening the request, browser tests with approval on (D-206) | §13.1, §28 | done (#270) |
| 7f | Versions of every applied change, history, diff and roll back; igloos record the policy versions behind their entitlements | §13.2 | done (#270) |
| 7f1 | Versions of every applied change to a versioned object, the history API and roll back through a change request (D-207) | §13.2 | done (#270) |
| 7f2 | The History tab on each versioned object, with a diff between any two versions and "Roll back to this version" (D-208) | §13.2, §28 | done (#270) |
| 7f3 | Igloos record which policy versions shaped their entitlements at each reconcile; the explanation names "policy Dev-Standard v7" (D-209) | §13.2 | done (#270) |
| 7f4 | A setting's history (§5.7) from the same versions, with roll back (D-210) | §5.7, §13.2 | done (#270) |
| 7g | Access reviews: campaigns, items, the reviewer page, outcomes, reminders and reports | §13.3 | done ([#270](https://github.com/mchrisgm/iglu-code/pull/270)); D-211 |
| 7g1 | Campaigns, items, reviewer rules, decisions, removals at close or at once, the recurring schedule and reminders, API (D-211) | §13.3 | done (#270) |
| 7g2 | "My reviews" and the Access reviews admin page: context per item (last sign-in, last igloo use, what the group gives), filters, bulk actions, progress (D-212) | §13.3, §28 | done (#270) |
| 7g3 | Campaign report (completion, removals, overdue reviewers) as CSV and HTML, kept with the audit log (D-213) | §13.3 | done (#270) |
| 8 | Configuration export and import (not config-as-code) | §13.4 | done (#270, #277) |
| 8a | Signed bundle (zip of YAML or JSON per object, manifest with SHA-256s, Ed25519 signature); settings and policies; `GET /api/admin/config/export` (D-214) | §13.4 | done (#270) |
| 8b | Groups (owners, parents, external links, policies, optional members), roles and role assignments (D-215) | §13.4 | done (#270) |
| 8c | Catalogues (egress sets, registries, profiles, CA bundles, secrets catalogue, template metadata) and access review definitions; each later row adds its own kinds (D-216) | §13.4 | done (#270) |
| 8d1 | "Export as YAML" on object pages, settings categories, templates and access reviews; a group also with its entitlements, a role with its assignments (D-217) | §13.4 | done (#270) |
| 8d2 | Scoped admins export only objects inside their scope: groups, role assignments and access reviews (D-218) | §13.4 | done (#270) |
| 8d3 | Igloo configurations and presets: kind `igloos` in bundles, an igloo's settings as a starting `.iglu.yml` (`GET /api/igloos/{id}/export-settings`), a person's own bundle (`GET /api/me/export`); projects join when row 21's projects land (D-219) | §13.4 | done (#270) |
| 8d4 | Export routes as §28 names them (`POST /api/admin/export`, `GET /api/admin/{type}/{slug}/export`, by slug or id); every bundle kept in `config_exports` (D-220) | §13.4, §27, §28 | done (#270) |
| 8e | Import validate: signature, schema, references, mapping of external references, diff per object (`POST /api/admin/import/validate`); bundles kept in `config_imports` (D-221) | §13.4, §27 | done (#277) |
| 8f | Import as one change request, applied in one transaction; conflict strategies, mirror mode | §13.4 | done (#277) |
| 8f1 | `POST /api/admin/import`: one change request (always four-eyes), applied through the admin routes in one transaction; skip, overwrite, keep both; mirror mode; mappings; settings, policies, roles, groups, role assignments (D-222) | §13.4 | done (#277) |
| 8f2 | Import of the catalogues, template version statuses and access review definitions; CA bundles and template statuses join the request's transaction (D-223) | §13.4 | done (#277) |
| 8f3 | Igloo configurations and presets as saved definitions; `POST /api/igloos/import-settings`; provision or delete a definition (D-224) | §13.4 | done (#277) |
| 8g | Admin → Settings → Configuration export & import page: export picker, upload, dry-run review, mappings, strategy, mirror mode, propose (D-225) | §13.4 | done (#277) |
| 8g2 | Saved definitions on the Dashboard (provision, delete) and "Import an igloo file" on Profile (D-224) | §13.4 | done (#277) |
| 8h | Nightly signed backup bundle to `configio.backup_path`, pruned after `configio.backup_retention_days` (D-226) | §13.4 | done (#277) |
| 9 | Information barriers | §5.9 | done (#281, D-227 to D-233) |
| 9a | Barrier definitions: `barriers`, sides, crossings and events tables; `GET/POST/PATCH /api/admin/barriers`; governed with history (D-227) | §5.9 | done (#281) |
| 9b | `barrier_check` in authorization: approvals routing, people pickers, admin inspection; blocked attempts audited (D-228) | §5.9 | done (#281) |
| 9c | Group conflicts refused with the barrier named; compliance override with a reason (D-229) | §5.9 | done (#281) |
| 9d | Wall crossings: request, approve, reject, revoke, expiry, register export (D-230) | §5.9 | done (#281) |
| 9e | Anomaly rule (more than 3 blocked a day), reconcile of existing objects with a report | §5.9 | done (#281, D-231) |
| 9f | Admin → Barriers & crossings page; crossing request UI; crossing badge; mock barrier and crossing | §5.9 | done (#281, D-232) |
| 9g | Active wall crossings as access review items, reviewed by compliance | §5.9, §13.3 | done (#281, D-233) |
| 10 | Pooled team quotas | §5.8 | done (#292, D-234 to D-239) |
| 10a | `group_quotas`, the quotas API for admins and owners, use counted up the group tree, change approval and history (D-234) | §5.8 | done |
| 10b | Billing group at create; admission checks every pooled quota up the chain at create, start and resume (D-235) | §5.8 | done |
| 10c | The group's waiting room: queue, cancel, timeout, admitted when capacity frees (D-236) | §5.8 | done |
| 10d | Group owners' view: running igloos by idle time, ask to finish, save & stop (D-237) | §5.8 | done |
| 10e | Quotas tab with usage bars and 30-day history, Team quotas settings, the dialog's team line, the waiting card with Cancel, Live console group filter (already there) | §5.8 | done |
| 10f | Usage samples and 30-day history API, `iglu_group_quota_used_ratio`, the 90% rule, mock quotas (D-238) | §5.8 | done |
| 11 | Capacity and admission control | §12.9 | done (#296, D-240 to D-244) |
| 11a | Capacity settings (overcommit, disk ceiling, global running cap, priority groups); the 60 s sampler, `capacity_nodes` and `capacity_samples` (90 days, hourly after 7) (D-240) | §12.9 | done |
| 11b | Host admission in the same transaction as team quotas: locked node rows, committed CPU, memory, disk and the global cap; "Waiting for capacity (position N)" (D-241) | §12.9 | done |
| 11c | Priority groups jump the queue; admins cancel and promote waiting requests (D-242) | §12.9 | done |
| 11d | `GET /api/admin/capacity` (gauges, history, queue, top consumers, idle igloos, 14-day forecast), `GET /api/capacity/estimate`, `iglu_capacity_committed_ratio` and `iglu_host_usage_ratio` (D-243) | §12.9 | done |
| 11e | Admin capacity page and the dialog's estimate; mock data, docs, e2e (D-244) | §12.9 | done |
| 12 | Cluster placement, node drain and igloo backups (not server HA or DR drills) | §15.3 | done (#306, D-245..D-252) |
| 12a | Igloo backups: Proxmox backup jobs from `backup.schedule` and `backup.retention`, restore in place or as a new igloo from Save points (D-245) | §15.3 | done |
| 12b | Admin → Cluster: node state (active, draining, maintenance, offline after 2 minutes), labels, GPUs, storages, last seen (D-246) | §15.3 | done |
| 12c | Placement scheduler in admission: hard filters (state, labels, GPUs, storage, room per node), scoring, moves before start and after clone, reasons in igloo events; template `--node-labels` (D-247). GPU models and VM support wait on their features (#305); the drive filter is 12g | §15.3 | done |
| 12d | Drain a node (step-up, reason, urgent): owners of running igloos told 10 minutes ahead, igloos stop, move and start elsewhere one at a time, progress on the Cluster page, maintenance when empty, return to service, `scripts/patch-node.sh` and the kernel-patching runbook (D-248) | §15.3 | done |
| 12f | `capacity.n_plus_one`: admission keeps the busiest node's running commitment free (D-249) | §15.3 | done |
| 12g | Placement's drive filter: an igloo with SMB or NFS drives goes only to a node with iglu-hostd; drives mount on the new node before it starts (D-250) | §15.3 | done |
| 12e1 | "Host unavailable" on the igloo card and page while its node is offline (spec §15.3) | §15.3 | done |
| 12e2 | Recover a failed node's igloos, one or all, after the admin confirms it is powered off: iglu-hostd `adopt_guest` (quorum and offline checks), start from the shared disk or restore the newest backup (D-251) | §15.3 | done |
| 12e3 | `ha.auto_recover`: igloos on shared storage become Proxmox HA resources, HA tasks waited to their end, Iglu follows guests Proxmox moved (D-252). `ha.recover_after_minutes` dropped: Chris accepted Proxmox HA's timing (#304) | §15.3 | done |
| 13 | Template versioning, patching and vulnerability scanning | §12.7 | done (#271, D-400; 13h is P2) |
| 13a | Every version listed with its igloos; marking a version current, deprecated or blocked | §12.7 | done (#181) |
| 13b | Vulnerability scan import (Trivy), `VULN_BLOCK_SEVERITY` deprecating a version, the admin alert (D-401) | §12.7 | done (#184) |
| 13c | `scripts/build-template.sh` and `scripts/scan-template.sh`, manifest and SBOM import, Grype reports | §12.7 | done (D-402) |
| 13c1 | `template register --manifest --sbom` (derived SBOM without syft), Grype reports in `import-scan` | §12.7 | done (#188) |
| 13c2 | `scripts/build-template.sh`, `scripts/scan-template.sh`, the nightly rescan on the host (D-403) | §12.7 | done (#196) |
| 13d | The admin Templates page (D-404) | §12.7 | done (#200) |
| 13e | Version badges, vulnerability counts and version choice in the dialog; "Update available" and the blocked banner | §12.7 | done (D-405) |
| 13e1 | Dialog template cards with vulnerability counts and the analyst tag; newest unblocked version | §6, §12.7 | done (#203) |
| 13e2 | "Update available" and the blocked warning on the Dashboard (D-406) | §12.7 | done (#206) |
| 13e3 | The "update available" notification to owners when a newer version becomes current (D-407) | §12.7, §22 | done (#209) |
| 13f | "Patch now" (D-408) | §12.7 | done (#271) |
| 13g1 | "Move to new template": agent work-folder archive (D-409) | §12.7 | done (#271) |
| 13g2 | "Move to new template": the move and its UI (D-410) | §12.7 | done (#271) |
| 13g3 | "Move to new template" from a stopped igloo, including one blocked past its grace period (D-411) | §12.7 | done (#271) |
| 13h | Packer VM templates and `iglu-admin template build` | §12.7 | P2 (spec §0 lists Packer-built VM templates in P2) |
| 14 | Kill switch and quarantine; agent token rotation and revocation (D-122) | §15 | done ([#282](https://github.com/mchrisgm/iglu-code/pull/282)); D-324 to D-329 |
| 14a | Freezes: scope all, groups, templates or users; scheduled; banner with message and ETA; blocks creates, starts, resumes (D-324) | §15.1 | done ([#282](https://github.com/mchrisgm/iglu-code/pull/282)) |
| 14b | Emergency stop: save_and_stop (batches of 10), hard_stop, network_cut; preview, typed confirmation, step-up; live progress; freeze left on; owner notices; one audit event with per-igloo children (D-325) | §15.1 | done ([#282](https://github.com/mchrisgm/iglu-code/pull/282)) |
| 14c | `iglu-admin emergency-stop` through the database and Proxmox (D-325) | §15.1 | done ([#282](https://github.com/mchrisgm/iglu-code/pull/282)) |
| 14d | Quarantine (one igloo or a person's), release to saved, destroy after the hold, legal hold removal always four-eyes, quota exclusion, owner view (D-326) | §15.2 | done ([#282](https://github.com/mchrisgm/iglu-code/pull/282)) |
| 14e | Agent tokens rotated on every start, the agent token revoked on quarantine (D-327) | §12.3, §15.2 | done ([#282](https://github.com/mchrisgm/iglu-code/pull/282)) |
| 14f | Signed forensic bundle written to `IGLU_FORENSIC_EXPORT_PATH` (D-328) | §15.2 | done ([#282](https://github.com/mchrisgm/iglu-code/pull/282)) |
| 14g | Read-only, audited file viewer for security (D-329) | §15.2 | done ([#282](https://github.com/mchrisgm/iglu-code/pull/282)) |
| 15 | Download approval | §16 | done ([#300](https://github.com/mchrisgm/iglu-code/pull/300)); D-500..D-507; the follow-ups #297, #298 and #299 came with row 33b (D-614, D-615) |
| 15a | DLP pattern library: governed catalogue, export and import (D-500) | §16.1, §5.7 | done |
| 15b | Downloads panel API: owner browses the work folder (agent `GET /files?root=work`), agent stages 1 to 20 files, staging store with hash, size and sniffed type (D-501) | §16.2 | done |
| 15c | Checks: blocked and allowed types, size, archive contents, gitleaks and library patterns with masked matches (D-502) | §16.2 | done |
| 15d | Approvers resolved per request (line manager, granting group owners, groups, roles, people), auto-approval, My approvals API, `download.pending` notices (D-503) | §16.2 | done |
| 15e | Decisions (no self-approval, two distinct approvers, reasoned rejection), the download link (requester only, expiry and uses, attachment and nosniff, zip for several), sweep of expired and spent files (D-504) | §16.2 | done |
| 15f | Safe preview: 200 text lines, CSV and first XLSX sheet as 100-row tables, re-drawn image thumbnails, PDF page count (D-505) | §16.2 | done |
| 15g | UI: Downloads tab and card link, Approvals, My downloads, Admin → Downloads (report per group, DLP library with history); rules read from the requester's policies; merge users; mock analysts; e2e (D-506) | §16.2, §16.3 | done |
| 16 | AI assistant control | §12.11 | done (#303, D-453 to D-457; the extension allowlist came with row 33b, D-603) |
| 17 | Secret scanning | §12.12 | done (#286, D-449 to D-452) |
| 18 | Projects, new repositories, naming rules, repo locations and starters (not branch protection) | §10.1 | done ([#313](https://github.com/mchrisgm/iglu-code/pull/313)); on `feat/p1-10.1-projects`: 18a naming rules and preview (D-171), 18b repo locations and starter templates (D-172), 18c projects, linked repos, collaborators (D-173), 18d creating the repository at GitHub or Azure DevOps with recorded steps and Retry (D-174), 18g1 export and import of the projects catalogues (D-175), 18e starter content committed and pushed through the broker by the first running igloo (D-176), 18g2 encrypted starter uploads (D-177), igloos linked to projects and `GET /api/projects/choices`, 18f Projects pages, Admin → Naming rules, Repository locations and Repository templates, dashboard grouping and collaborator search (D-178). Guide: docs/admin/projects.md. Follow-ups in #309 |
| 19 | Pre-provisioning users by email, first-day tutorial paths | §4.2 | done ([#308](https://github.com/mchrisgm/iglu-code/pull/308)) |
| 19a | Pending people: store, directory lookup (delegated `User.ReadBasic.All` or the app permission), admin API with scoped reach, barrier and role checks, change approval for roles (D-458, D-459) | §4.2 | done |
| 19b | Claim at first sign-in in the same transaction: oid, member email in the firm's domains, GitHub login, verified GitHub email when allowed; access applied on the start date (D-460) | §4.2 | done |
| 19c | Invitations pages, invite form with directory badge, Copy invite message, group owners' invites, "Not signed in yet", start-date notice (D-461) | §4.2 | done |
| 19d | CSV import with a validation preview, all or nothing (D-462) | §4.2 | done |
| 19e | Daily lookup retry, expiry after `identity.pending_expiry_days`, flag at 60 days, access reviews | §4.2, §13.3 | done (D-463) |
| 19f | Group persona, welcome message and onboarding tutorials; Preview first day | §4.2, §29 | done (D-464; path ordering #307) |
| 19g | Config export and import of pending users | §4.2, §13.4 | done (D-465) |
| 20 | Languages and runtimes managed from the dashboard | §12.22 | done (#271, #278; D-412) |
| 20a | Runtime catalogue: table, list and publish/block API, mock catalogue | §12.22 | done (#271) |
| 20b | Runtime store and import (D-413) | §12.22 | done (#271, #278) |
| 20b1 | Import: allowed hosts, checksum check, content-addressed store, mock upstream | §12.22 | done (#271) |
| 20b2 | OpenPGP signature check for Node.js, Temurin and Rust (D-414) | §12.22 | done (#271) |
| 20b3 | Trivy scan at import; publishing needs a clean scan (D-415) | §12.22 | done (#271) |
| 20c | Check for updates from upstream release indexes (D-416) | §12.22 | done (#271, #278) |
| 20c1 | Python, Node.js, Java, Go and Rust indexes, mock indexes | §12.22 | done (#271) |
| 20c2 | .NET (SHA-512 checksums) and Posit R builds (D-417) | §12.22 | done (#271) |
| 20c3 | The firm's Artifactory as the index source | §12.22 | done (#278, D-431) |
| 20d | Admin Runtimes page and report | §12.22 | done (#271, #278; D-418) |
| 20d1 | Admin → Runtimes: catalogue, check for updates, import, publish and block | §12.22 | done (#271) |
| 20d2 | Admin → Runtimes → Report: versions in use by group, deprecated and blocked use, 90-day end-of-life warning (D-419) | §12.22 | done (#271) |
| 20e | Install in igloos (`POST /runtimes/apply`, mise), Languages picker, Jupyter kernels | §12.22 | done (#271, #278; D-420) |
| 20e1 | The runtime store served to enrolled agents on the internal listener | §12.22 | done (#271) |
| 20e2 | Agent `POST /runtimes/apply`: download, verify, unpack side by side, mise (D-421) | §12.22 | done (#271) |
| 20e3 | Install at configure from policy defaults; the Languages picker in the dialog (D-422) | §12.22 | done (#271) |
| 20e4 | Jupyter kernels for each Python and R version (D-423) | §12.22 | done (#271) |
| 20f | Repo pins | §12.22 | done (#271, #278; D-424) |
| 20f1 | Pins read at clone; allowed ones installed, others fall back to the nearest allowed with a notice | §12.22 | done (#271) |
| 20f2 | The fallback warning in the terminal and the Iglu extension; R and .NET pins | §12.20, §12.22 | done (#278, D-429, D-430); the Iglu extension's warning comes with row 22 |
| 20g | Upgrades: staged patch rollout, opt-in minor upgrades, blocked grace | §12.22 | done (#271, #278; D-425) |
| 20g1 | Blocked-version grace period: owner notices, switch at the next start after a save point. Gap: the mock seeds no igloo inside the grace period (§30) | §12.22 | done (#271) |
| 20g2 | Opt-in minor upgrade on the igloo's Settings, with the dirty-work check and a snapshot (D-427) | §12.22 | done (#278) |
| 20g3 | Staged automatic patch rollout (canary, then wider) (D-428) | §12.22, §15.4 | done (#278) |
| 21 | Workspace apps (JupyterLab, RStudio) | §12.15 | done (#279, D-432) |
| 21a | Templates declare their apps; the igloo's apps from policy, template and `features.terminal`; the dialog offers only those | §12.15 | done (#279, D-432) |
| 21b | Agent `POST /apps/apply`: each app a systemd unit as dev, health; live add and remove from Edit settings; audit | §12.15 | done (#279, D-433) |
| 21c | `https://<short>--<app>.ws…/` with the ticket handshake; Open menu on the card; app sessions audited | §12.15, §20 | done (#279, D-434) |
| 21d | Per-app download and upload controls (JupyterLab ContentsManager hook and proxy blocking, RStudio `rsession.conf`) | §12.15 | done (#279, D-435) |
| 21e | Templates ship JupyterLab with collaboration, RStudio Server and ttyd; mock, docs and screenshots | §12.15 | done (#279, D-436); not yet run on a real Proxmox build |
| 22 | Iglu VS Code extension and JupyterLab sidebar | §12.20 | done (#283, D-437 to D-442) |
| 22a | Agent socket `/run/iglu/agent.sock` (0660, group dev): read-only igloo information Iglu sends, Keep working | §12.20 | done (D-437) |
| 22b | Deep links `?action=…&source=editor` on the igloo page; actions audited with `source=editor` | §12.20 | done (D-438) |
| 22c | VS Code extension `clients/vscode-iglu`: status bar, idle warning, Iglu view panels, commands, ruff and prettier defaults | §12.20, §12.21 | done (D-439). Test connection, Request access and Name this port came with row 33b (D-613). Run now came with P2 row 1, Report a problem with P2 row 23 |
| 22d | JupyterLab extension `clients/jupyterlab-iglu`: sidebar, Insert data snippet, `%iglu` magic, idle notification | §12.20 | done (D-440). Same gaps as 22c |
| 22e | RStudio addin `igluaddin`: Insert data snippet, Finish | §12.20 | done (D-441). `R CMD check` OK; its checks skip in CI, which has no R |
| 22f | Templates install the extensions; pushed with agent updates | §12.20, §15.4 | done (D-442): `make clients`, build-template.sh and provision.sh install all three; the agent adds the addin to each R. Running igloos get them with the agent rollout (P2 row 18, D-907); not yet built on a real Proxmox node |
| 23 | Firm code-quality hooks | §12.21 | done ([#284](https://github.com/mchrisgm/iglu-code/pull/284)); D-443 to D-448 |
| 23a | Code-quality profiles: store, firm default, governed admin API, generated local-hook config | §12.21, §13.1 | done ([#284](https://github.com/mchrisgm/iglu-code/pull/284)); D-443 |
| 23b | Admin page: Settings → Languages, tools & code quality → Code quality profiles | §12.21 | done ([#284](https://github.com/mchrisgm/iglu-code/pull/284)); D-443: Admin → Code quality, with history |
| 23c | Agent `POST /hooks/apply` and the root-owned commit hook dispatcher: firm profile first (warn or enforce), then the repo's own config | §12.21, §12.12 | done (D-444) |
| 23d | Templates ship pre-commit, ruff, prettier, nbstripout, pre-commit-hooks, jupyterlab-code-formatter; editor formatters read the firm configs | §12.21 | done (D-445) |
| 23e | CI templates `ci/github-actions.yml` and `ci/azure-pipelines.yml` | §12.21 | done (D-446) |
| 23f | Weekly per-group report of enforce-mode blocks (counts only); mock seed; config export | §12.21, §13.4, §30 | done (D-447, D-448) |
| 17a | Firm secret-scanning rules (`hygiene.secret_rules`) and the gitleaks config igloos scan with | §12.12 | done (D-449) |
| 17b | The dispatcher scans commits and pushes in warn or block mode, with the firm rules, and notes each detection (rule, file, line, repo; never the secret) | §12.12 | done (D-450) |
| 17c | Detections reach Iglu's audit log through the agent; README advisory note; mock | §12.12, §30 | done (D-451) |
| 17d | Personal secrets' values are flagged if committed (§12.10 rule): the agent writes a per-user gitleaks config on tmpfs | §12.10, §12.12 | done (D-452) |
| 16a | AI provider catalogue (`/api/admin/ai-providers`, governed `ai_provider`), settings `ai.gateway_url` (seed `AI_GATEWAY_URL`), `ai.gateway_only`, `ai.usage_ack_text`; mock providers | §12.11, §30 | done (D-453) |
| 16b | Admin → AI providers page; config export of the catalogue | §12.11, §13.4 | done (D-454) |
| 16c | Egress: catalogue domains blocked unless the igloo chose the provider, in every mode; gateway-only | §12.11 | done (D-455); the extension allowlist in code-server came with row 33b (D-603) |
| 16d | New-igloo dialog AI step: domains, gateway badge, data terms, the once-per-provider acknowledgement (`ai_policy_acks`, audited) (D-456) | §12.11 | done |
| 16e | Per-provider usage aggregates (requests and bytes per igloo per day) from the egress counts (D-457) | §12.11, §14 | done |
| 24 | LAN hosting with web names (not the CLI) | §24 | done ([#293](https://github.com/mchrisgm/iglu-code/pull/293)); D-330–D-335 |
| 24a | Sites, web names, cooldowns, reserved names, hosting settings and the sites API | §24.3–24.5 | done ([#293](https://github.com/mchrisgm/iglu-code/pull/293)); D-330 |
| 24b | Edge router on Iglu's listener: Host routing, ticket handshake, re-checks, pass identity, short-name listener, inspect | §24.1, §24.4, §24.8 | done ([#293](https://github.com/mchrisgm/iglu-code/pull/293)); D-331 |
| 24c | Agent serves sites in-process (relay, static folder, managed process units); reconciler keeps them | §24.1, §24.2 | done ([#293](https://github.com/mchrisgm/iglu-code/pull/293)); D-332 |
| 24d | Published snapshots in Postgres, sealed per file, with versions and rollback | §24.2 | done ([#293](https://github.com/mchrisgm/iglu-code/pull/293)); D-333 |
| 24f | Lifecycle: follows the igloo and policies, expiry and warning, health checks, keep awake, daily access summary | §24.3, §24.5, §24.6 | done ([#293](https://github.com/mchrisgm/iglu-code/pull/293)); D-334 |
| 24e | Hosting tab, host dialog, site page (QR, traffic, viewers, versions, process logs), port preview, sites in the editor, Admin → Hosting | §24.1, §24.3, §24.6 | done ([#293](https://github.com/mchrisgm/iglu-code/pull/293)); D-335. Gaps: the mock seeds no sites, because it seeds no igloos (as 20g1); naming rules wait on row 18, data `max_site_exposure` on row 6, publish approval on row 15, project collaborators and information-barrier crossings on their rows, budgets and the always-on hard stop on the budgets row; DLP is warn-only for now; the Finish warning for kept-awake sites and live console chips (26g, 26c3) follow; the CLI (§24.7) is a separate row. All tracked in #285 |
| 25 | Metrics and per-igloo graphs | §19.1–19.4 | done (D-300) |
| 25a | `GET /metrics` behind `METRICS_TOKEN` or `METRICS_ALLOW_CIDRS`; igloos by status and template, agent versions, queue length, worker last run | §19.2 | done (#182) |
| 25b | Counters and histograms of what exists: provision steps, queue wait, egress, reconcile, sign-ins, external systems. Metrics of later rows arrive with those rows (D-301) | §19.2 | done |
| 25c | Per-igloo graph data: Proxmox `rrddata` proxied and cached 60 s, disk usage per path, event timeline; mock series (D-302) | §19.3, §30 | done |
| 25c1 | `GET /api/igloos/{id}/graphs`: Proxmox `rrddata` for hour, day and week, cached 60 s, storage only when saved; mock series | §19.3, §30 | done |
| 25c2 | `GET /api/igloos/{id}/timeline`: the igloo's events (created, actions, saves, policy changes applied, clones, failures); jobs and alerts join when they exist (D-303) | §19.3 | done |
| 25c3 | `GET /api/igloos/{id}/disk-usage`: the agent's ten largest folders in `/home/dev/work`, cached 10 min; the clean-up hint is on the page (25d) (D-304) | §19.3 | done |
| 25d | The igloo page (`/igloos/{id}`, Overview): charts (in-house SVG) for hour, day and week, disk usage with the clean-up hint, events (D-305) | §19.3 | done |
| 25e1 | `deploy/grafana/iglu-dashboard.json`, `deploy/prometheus/alerts.yml` (with promtool unit tests), `iglu_ready{check}` (D-306) | §19.4 | done |
| 25e2 | Log fields: `ts`, `level`, `request_id`, `user_id`, `igloo_id`, `event`, `msg` on every line (D-307) | §19.4 | done |
| 26 | The live operations console | §19.5 | done (#214 to #268, [#323](https://github.com/mchrisgm/iglu-code/pull/323)); D-308 |
| 26a1 | The fast sampler (one Proxmox call for every container, only while asked), snapshot and delta model, `GET /api/admin/live/snapshot` (scoped, audited once per session) | §19.5 | done |
| 26a2 | `wss://…/api/admin/live`: session and Origin checked, snapshot then 2 s deltas, topics, hidden tabs at 15 s, 10 consoles per admin and 100 in all; Server-Sent Events fallback (D-309) | §19.5 | done |
| 26b1 | The Live page: header strip, virtualised igloos table (sort, filters, search), events feed; WebSocket → SSE → polling (D-310) | §19.5, §29 | done |
| 26b2 | Saved views, column chooser, CSV export of the current view, owner's primary group and the group filter (D-311) | §19.5, §29 | done |
| 26g | Table columns and filters that need other rows: workspace apps (row 21), GPU, active sessions, running jobs, data sources, hosted sites and "has firm-wide site" (row 24), alert badge and "has alerts", update-available and blocked-template flags (row 13) | §19.5 | done ([#323](https://github.com/mchrisgm/iglu-code/pull/323)); D-508): apps, GPU count, browser sessions, data sources, site chips, firm-wide filter, update/blocked/setup-failed flags. Running jobs, SSH/tunnel/desktop/collaboration sessions, alerts and GPU utilisation wait on their features (#322 |
| 26c1 | The detail drawer (facts, Proxmox charts, disk usage, events) with start, stop, save and stop, and messaging the owner (D-312) | §19.5 | done (#234) |
| 26c2a | The agent's `GET /stats/stream` (5 s samples from the cgroup and network counters) and `GET /ps` (top 15 by CPU, command lines redacted and cut to 120 characters, listening ports with process names) | §19.5, §12.3 | done (#263) |
| 26c2b | Drawer at 5 s from `/stats/stream` (falling back to Proxmox), processes and ports from `/ps` (`ops.logs.read_workspace`) | §19.5 | done (#268) |
| 26c3 | Drawer parts and row actions that come with other rows: sessions, data attachments with connection counts, hosted sites with rates and access-log tail (row 24, §6), quarantine and legal hold (row 14), support access (P2, §12.14), revoke a site and kill a tunnel or SSH session (row 24) | §19.5 | done ([#323](https://github.com/mchrisgm/iglu-code/pull/323)); D-508): sessions, data connections this hour, site traffic and access-log tail, inspect and revoke, legal hold (quarantine was already there). Support access (P2) and killing tunnels or SSH sessions wait (#322 |
| 26d1 | Live logs, platform and audit sources: 50,000-line ring copied to `platform_logs` (7 days), console topics `logs:platform` and `logs:audit` with permission checks, history endpoints | §19.5 | done (#247) |
| 26d2 | Log viewer on the Live page: follow and pause, level filter, search with highlighting, jump to time, wrap, copy and download only with `audit.export` | §19.5 | done (#247) |
| 26d3 | Egress (≤200 lines/s) and provisioning log sources; Data and Edge sources come with their rows | §19.5 | done (#247) |
| 26e1 | The agent's `GET /logs/stream?unit=&since=&follow=1`: allowlisted units' journal as JSON lines, injected secrets and token patterns masked | §19.5, §12.3 | done (#251) |
| 26e2 | Workspace logs in the console's igloo drawer: relayed from the agent, `ops.logs.read_workspace`, a typed reason per session, each session audited, the owner told unless flagged `security_investigation` by a `forensics.export` holder | §19.5 | done (#258) |
| 26f | Owners' own live view, `wss://…/api/live`, scoped to their igloos | §19.5 | done (#258) |
| 27 | The status page | §19.6 | done (#274, D-321 to D-323) |
| 27a | Component states from readiness checks, worker heartbeats, external error rates and compute nodes ("Compute node N"); `/status` and `/status.json`; `status.public_on_lan`; admin overrides (`status.manage`) | §19.6 | done (#274) |
| 27b | Incidents and scheduled maintenance (sanitised markdown, affected components, updates, resolution), 90 days of history with uptime per component, the admin screen for overrides (D-322) | §19.6 | done (#274) |
| 27c | `/status/feed.atom`, `status.static_export_path` written every minute, `iglu-admin status post`, the header dot and incident banner; freeze and kill switch set states when row 14 adds them (D-323) | §19.6 | done (#274) |
| 28 | Privacy and retention tooling | §21.1 | done ([#318](https://github.com/mchrisgm/iglu-code/pull/318)); branch `feat/p1-21.1-privacy`, migration 00316, D-466 to D-471 |
| 28a | Retention per data type in Settings → Privacy & records; one nightly purge job, batched, skipping legal holds, reporting counts; inactive viewers deleted and suspended people pseudonymised | §21.1 | done ([#318](https://github.com/mchrisgm/iglu-code/pull/318)); D-466 |
| 28b | Subject access export: one zip of JSON and a readable summary, audited | §21.1 | done ([#318](https://github.com/mchrisgm/iglu-code/pull/318)); D-467; delivered through the staging store since row 33b (D-614) |
| 28c | Erasure: blockers listed, suspend, igloos deleted, account deleted and data key destroyed, certificate in the audit log | §21.1 | done ([#318](https://github.com/mchrisgm/iglu-code/pull/318)); D-468 |
| 28d | My data for each person: holdings, monitoring on their igloos, retention, locations, notice, self-download | §21.1 | done ([#318](https://github.com/mchrisgm/iglu-code/pull/318)); D-469 |
| 28e | Personal data inventory `docs/privacy.md` generated from annotations; every table classified | §21.1 | done ([#318](https://github.com/mchrisgm/iglu-code/pull/318)); D-470 |
| 28f | My data and Admin → Privacy screens, e2e at desktop and 360 px | §21.1 | done ([#318](https://github.com/mchrisgm/iglu-code/pull/318)) |
| 29 | Onboarding, tutorials with practice igloos, global search; the `data-tour` check ([#1](https://github.com/mchrisgm/iglu-code/issues/1)) | §29.1–29.3 | done ([#325](https://github.com/mchrisgm/iglu-code/pull/325)); [#325](https://github.com/mchrisgm/iglu-code/pull/325); approval thread, branch `feat/p1-29-onboarding-learning-search`, migrations 00119+, D-253+ |
| 29a | Tutorial catalogue: YAML format, the built-in library, CEL `requires`/`when` over entitlements, progress and quiz marking, `GET /api/tutorials` (D-253) | §29.3 | done |
| 29b | Tutorial player (panel, spotlight, live events over the `activity` topic, quizzes, pause and resume, "Take me back"), the Learn page, step variables, `permissions` in expressions (D-254) | §29.3 | done |
| 29c | Practice igloos (pool, no quota, network none, demo data only, 24-hour delete, Practice label, `practice-<user>-` site names) and the demo market-data database (D-255) | §29.3 | done |
| 29d | Welcome dialog (organisation message, tour, skip unless mandatory, again from help), getting-started checklist, "?" help panel from `docs/user-guide.md`, What's new from embedded release notes, General → Onboarding settings (D-256). The samples came with row 33b (D-617). Report a problem came with P2 row 23 ([#312](https://github.com/mchrisgm/iglu-code/issues/312)) | §29.1 | done |
| 29e | Global search over igloos, projects, repos, sites, names, data, people, help and admin objects: `search_index` kept by triggers, prefix full-text with a typo-tolerant fallback, visibility (ownership, groups, admin reach, data entitlements, barriers) filtered in SQL before ranking, recent and pinned results, Ctrl+K palette (combobox, grouped counts, live region, actions) and `/search` page with filters (D-257). Provider repositories, scoped hosting admins, held names and suspended people came with row 33b (D-617). Jobs and alerts wait for P2 ([#315](https://github.com/mchrisgm/iglu-code/issues/315)) | §29.2 | done |
| 29f1 | First-day path (required, then group-pinned, then entitled tutorials, each with a reason) on the welcome, previews, Dashboard and Learn; persona question in the welcome; group welcomes and required tour; `learning.practice_before_start` (D-258). Closes #307, #310 | §4.2, §29.3 | done |
| 29f2 | Required training: due dates, retakes after a new version or `learning.recert_days`, hourly overdue and retake notices (person and group owners), Dashboard and Learn cards, data `require_tutorials` gates read real passes with "Complete … to unlock" and Start, audit of required passes and gate unlocks (D-259, mig 00122). The gate on firm-wide hosting came with row 33b (D-617); those on team templates and collaboration wait for P2 ([#319](https://github.com/mchrisgm/iglu-code/issues/319)) | §29.3 | done |
| 29f3 | Contextual "New to this?" nudges on the setup dialog, Data and Hosting tabs, Access requests and admin catalogues, dismissible per feature, Profile switch, `learning.nudges` policy; What's new "Show me" for notes that name a tutorial (D-260, mig 00123) | §29.3 | done |
| 29f4 | Admin → Learning completion report by group and tutorial (passed, in progress, overdue, average score; nested groups and Everyone counted), CSV, `learning.report` scoped and group owners; required training beside each person in access reviews (D-261) | §29.3, §13.3 | done |
| 29g1 | Custom tutorials: Admin API to list, read (answers included), publish, change and delete, built-ins duplicated not edited, prerequisites and CEL checked, versions with roll back (§13.2), four-eyes when `learning.publish_needs_approval`, deletion refused while a policy requires it, audit (D-262, mig 00124) | §29.3 | done |
| 29g2 | Tutorial editor: Admin → Learning → Tutorials library, built-ins read-only with duplicate, form for every field, step reorder, quiz builder, persona preview, picking a target on the real page (pick mode, no iframe, CSP kept), history (D-263) | §29.3 | done |
| 29g3 | Tutorial images (upload ≤ 2 MB, raster only, content-addressed, served sandboxed; alt text required; in editor, preview and player) and custom tutorials with their images in configuration export and import (D-264, mig 00125) | §29.3, §13.4 | done |
| 29h | Admin first-run setup wizard: eight steps, resumable, skippable but flagged, Iglu-checked where it can see (sign-ins, web zone DNS/TLS test, configuration, admins and approvers, template) and confirmed otherwise; "Setup: 6 of 8 done" card on admin pages; starter set as a signed import; demo data registration (D-265, mig 00126) | §29.3 | done |
| 29i | In-workspace tutorials: VS Code walkthrough (terminal, git, iglu-data, sites, help) ticked by real actions; read-only `~/tutorials` notebooks and R Markdown written by the agent on each start; steps reported through the agent socket to `POST /internal/tutorial-events` (audited) and shown on Learn under "In your igloo" (D-266). Gap: Windows "Start here" shortcut is §12.18, P2 (#321) | §29.3 | done |
| 29j | The `data-tour` check: every built-in tutorial's targets must be `data-tour` ids in the built web app (`internal/webui`, read from the embedded bundle; fails in CI when the app is not built) as well as in the source (`internal/learning`); closes the last gate of #1 (D-267) | §29.3, §33 | done |
| 30 | The installable PWA | §29.4 | done ([#324](https://github.com/mchrisgm/iglu-code/pull/324)); D-509: manifest with icons from the igloo mark, a service worker that keeps only the app shell (never API answers), the offline page, the new-version toast, caches cleared on sign-out |
| 31 | P1 close, part 1: `ponytail-audit`, ship checklist, fixes for the confirmed findings, tier summary | §31, §33 | done ([#374](https://github.com/mchrisgm/iglu-code/pull/374)); the audit was stopped early and the tier stays open, see "P1 tier summary" |
| 32 | P1 close, part 2: the must-fix findings nobody double-checked ([#328](https://github.com/mchrisgm/iglu-code/issues/328) to [#348](https://github.com/mchrisgm/iglu-code/issues/348)) and the "Barrier side" label ([#327](https://github.com/mchrisgm/iglu-code/issues/327)): trace each, then fix it or close it with the reason | §31, §33 | done ([#375](https://github.com/mchrisgm/iglu-code/pull/375)); all 22 were real and each is fixed with a test that failed first, D-180 to D-186; what the fixes left open is noted on the should-fix issues |
| 33a | P1 close, part 3: the should-fix findings by area ([#349](https://github.com/mchrisgm/iglu-code/issues/349) to [#356](https://github.com/mchrisgm/iglu-code/issues/356)), what row 31's fixes left open ([#372](https://github.com/mchrisgm/iglu-code/issues/372)) and the quiz test that passed once per database ([#373](https://github.com/mchrisgm/iglu-code/issues/373)): trace each, then fix or record | §31, §33 | done ([#377](https://github.com/mchrisgm/iglu-code/pull/377)); what stays open is [#376](https://github.com/mchrisgm/iglu-code/issues/376) |
| 33b | P1 close, part 4: the reported spec gaps by spec part ([#357](https://github.com/mchrisgm/iglu-code/issues/357) to [#370](https://github.com/mchrisgm/iglu-code/issues/370)): look for the code again, then build what is missing or close the item with the reason | §0, §33 | done ([#378](https://github.com/mchrisgm/iglu-code/pull/378)); what was built is D-600 to D-618, and the tier summary lists what waits for P2 |
| 33c | P1 close, part 5: finish the audit ([#371](https://github.com/mchrisgm/iglu-code/issues/371)), the small things in [#376](https://github.com/mchrisgm/iglu-code/issues/376), and close P1 in the tier summary | §31, §33 | done ([#379](https://github.com/mchrisgm/iglu-code/pull/379)); D-619 to D-622 |

Admin UI for each feature lands in that feature's row.

## P1 tier summary

P1 (governed use) closed on 2026-12-22. Its 30 feature rows merged between 2026-12-18
and 2026-12-21 in about 75 pull requests (#162 to #326), and the close took five more
(#374, #375, #377, #378 and #379). Everything §0 lists for P1 is built and works end to end in mock
mode (`make demo`), except the parts that need a P2 feature:

- **Network and packages:** `iglu-hostd` on each node, the egress proxy with per-igloo
  allowlists and firewall rules, package registries and mirrors (§2, §7, §9).
- **Secrets, credentials and data:** Key Vault and personal secrets, the credential
  broker, data sources with access rules, requests and grants, network drives and
  database connections (§8, §10, §12.10).
- **Governance:** four-eyes change approval, policy history, access reviews,
  configuration export and import, information barriers, pooled team quotas, capacity
  and admission control (§5.8, §5.9, §12.9, §13).
- **Operations:** placement, node drain and igloo backups; template versions, patching
  and scanning; freeze, emergency stop and quarantine; download approval; privacy and
  retention tools (§12.7, §15, §16, §21.1).
- **Developer tools:** AI assistant control, secret scanning, projects and new
  repositories with naming rules and starters, managed runtimes, workspace apps, the
  VS Code extension and JupyterLab sidebar, firm code-quality hooks (§10.1, §12.11,
  §12.12, §12.15, §12.20 to §12.22).
- **Hosting and observability:** LAN hosting with web names, metrics and graphs, the
  live operations console, the status page (§19, §24).
- **People:** pre-provisioning by email, onboarding, tutorials with practice igloos,
  global search, the installable app (§4.2, §29).
- **Quality bar:** the last gate ran golangci-lint (with gosec) clean, 62 Go packages with
  `-race`, 513 Vitest and 421 Playwright tests (axe scans, desktop and 360 px), the
  editor client tests, govulncheck and npm audit with nothing found.

How it closed (rows 31 to 33c, 2026-12-21 and 2026-12-22):

- **Audit.** `ponytail-audit` read 8 of 11 code areas and reported 89 findings; a second
  reader checked four of the areas and refuted two findings. A pass of the P1 spec
  sections against the code covered 14 of 18 parts and reported 266 gaps (9 large, 111
  medium, 146 small), second-checked for three parts only. Both were stopped early to
  save model usage, so the rest became row 33c ([#371](https://github.com/mchrisgm/iglu-code/issues/371)).
- **Fixed in the close.** The 13 findings a second reader or a failing test confirmed, each with a test (D-179):
  invitations and merges that gave roles or crossed barriers unchecked; approvers
  approving a role for their own group; barriers not checked for project collaborators,
  hosted-site viewers and download approvers; runtime publish and block skipping change
  approval; limits that never reached restricted data sources; requests that dropped
  their rule's folders; hosting caps that failed open; audit events lost when the caller
  hung up; download links spent on an instance without the files; and a new igloo
  listing the backups of a deleted one. What those fixes left open is one issue
  ([#372](https://github.com/mchrisgm/iglu-code/issues/372)). Two ship-checklist gaps were also fixed: the single large script,
  and an environment variable missing from the README.
- **Must-fix findings (row 32).** The 20 must-fix findings nobody had double-checked, the
  rest of the backup finding and the "Barrier side" label ([#327](https://github.com/mchrisgm/iglu-code/issues/327) to [#348](https://github.com/mchrisgm/iglu-code/issues/348)) were each
  traced through the code. All 22 were real, and each is fixed with a test that failed
  first (D-180 to D-186): the agent following links and pipes that the untrusted `dev`
  user plants; `max_site_exposure` never applied; terminals and site connections that
  outlived quarantine; a failed save point putting a working igloo in `error`, stuck
  igloos waiting for a restart, idle stops defeated by autosaves, and practice igloos
  edited past their limits; restores that skipped admission, two starts admitted at
  once, the team queue jumped, and igloos in `error` left running through an emergency
  stop; backups left behind under a reused container id (the Proxmox role also lacked
  `VM.Backup`, so a real cluster listed no backups); data access that stayed when the
  agent did not answer, data files missing after a reset, and data traffic counted once
  per server. A data source's barrier side is now a group and is enforced.
- **Should-fix findings (row 33a).** The findings grouped by area ([#349](https://github.com/mchrisgm/iglu-code/issues/349) to [#356](https://github.com/mchrisgm/iglu-code/issues/356)),
  what the first fixes had left open ([#372](https://github.com/mchrisgm/iglu-code/issues/372)) and one test that passed only once per
  database ([#373](https://github.com/mchrisgm/iglu-code/issues/373)) were each traced. Nearly all were real; a few were already fixed
  or could not happen, and each is fixed with a test or recorded (D-187 to D-193).
  The larger ones: roles limited to some groups did nothing on an igloo's details or on
  sites; a GitHub sign-in renamed people; "this session only" data passwords worked on
  one server only and are now in a table Postgres keeps out of its log and backups;
  read-only S3 access was not read-only at the store; reviews that remove access could
  be due at once, and removals of a closed review could be lost; an import could skip
  its second approval; a hosted site could get past the edge's header rules with an
  early answer; site naming rules were stored and never applied; removing a viewer took
  five minutes on other servers and never cut a download in progress; with several
  servers a site was marked down too soon and a drive could be unmounted under an igloo
  that was starting; a burst of creates made everyone wait for the whole queue; a lost
  answer to a token rotation locked Iglu out of an igloo; an owner whose limits had
  shrunk was refused and logged as tampering; a build finished and started after STOP
  ALL; a failed quarantine step could not be tried again; and an approver could approve
  a group change that gave them a role.
- **Spec gaps (row 33b, 2026-12-22).** Each reported gap ([#357](https://github.com/mchrisgm/iglu-code/issues/357) to [#370](https://github.com/mchrisgm/iglu-code/issues/370)) was
  looked for in the code again. Some were already built; nearly all the rest are built now
  (D-600 to D-617), and five earlier decisions that went against the spec were reversed
  (D-609). Three old follow-ups closed with them: publishing a site through download
  approval ([#298](https://github.com/mchrisgm/iglu-code/issues/298)), settings edited as JSON ([#88](https://github.com/mchrisgm/iglu-code/issues/88)) and an admin building someone's saved
  igloo ([#275](https://github.com/mchrisgm/iglu-code/issues/275)). What needs a P2 feature waits for it: always-on budgets (§14.4),
  `.iglu.yml` sites (§11.1), usage in reviews (§14), jobs in bundles (§23), commands,
  recordings and tickets in the privacy tools (§12.13, §12.18, §13.5), jobs and alerts in
  search, pull requests on the Repos page, shared files, and cost on the Dashboard. Recorded
  limits: sign-in probes for five kinds of data source (D-611) and Sigstore checks (D-612).
- **The rest of the audit (row 33c, 2026-12-22).** The code areas the first audit had not
  read (operations and status, the database, the web app and the API) and the spec parts
  nobody had second-checked were read; what was wrong is fixed. The larger finds: rotating
  the encryption key left audit keys, personal secrets, data credentials and published
  files on the old one, and removing that key would have lost them; MySQL and PostgreSQL
  sources ignored the encryption their settings asked for; Iglu left a connection open to
  each running igloo's agent every minute; a retry after a lost answer could do an action
  twice; a group change could remove the last admins; one slow or odd request could mark a
  healthy service as failing or stop the log archive; and an audit event about a person
  whose key was lost was not written. Docker igloos get `keyctl=1` ([#128](https://github.com/mchrisgm/iglu-code/issues/128)), projects can be
  edited and change owner ([#317](https://github.com/mchrisgm/iglu-code/issues/317)), and `/api/docs`, the demo story and `make demo-fresh` exist.
- **Checked against the spec.** Each point of the §31 checklist names its test in
  [the threat model](docs/threat-model.md); the 26 §32.6 scenarios that had none have one;
  §33's quality bar was gone through, and both demos were started and walked through as
  each of the cast.
- **Small things ([#376](https://github.com/mchrisgm/iglu-code/issues/376)).** Thirteen of its eighteen are done and one in part. The rest stay as
  recorded limits under "Known gaps".
- **Ship checklist.** Passed for code quality, dependency audits, migrations (every one
  has a Down), secrets and documentation. The web app was one 300 kB (gzip) script; pages
  now load when first opened and the first script is 179 kB (18 kB of it React Router's
  data router, which the unsaved-changes warning needs). Page loads are timed by a
  browser test; Core Web Vitals from real users need an installation.
- **Not tried for real.** Entra, GitHub, Azure DevOps and Proxmox: all tests run against
  Iglu's simulations of them (see Blockers). No test walks every tutorial from start to
  end; tests hold each one's targets, events and expressions to the app.

**Six choices for the owner** ([#376](https://github.com/mchrisgm/iglu-code/issues/376)). Each works today as described, and each can be changed later:

1. A build that failed is deleted and created again; it cannot be retried in place (§12.2).
2. A build caught by a freeze ends in `error`; it is not held until the freeze lifts (§15.1).
3. Detaching a data source lifts its cap on how widely the igloo's sites may be shared (§8.3).
4. Deleting a data source deletes its old requests, grants and usage (§8, D-188).
5. A waiting request too big for its team's pool holds back that team's later starts until it
   times out (§5.8).
6. The barrier exemption at hosted sites and download approvals goes by the person, not by
   the session they signed in with (§5.9).

The audit report and the ship checklist are kept with the project's files
(`audits/p1-audit.md`, `audits/p1-ship-checklist.md`).

## P2 order of work

Everything §0 lists for P2, dependencies first: what others measure or call comes before
what uses it, and the two rows that touch every kind of request and session (collaboration,
ticketing) come last. One row is one branch and one pull request, with a commit per slice.
Mock mode, tests and docs land with the row. The issues named in a row close with it.

| # | Row | Spec | Needs | State |
|---|---|---|---|---|
| 1 | Scheduled and long-running jobs: definitions, runs, the scheduler, the agent's job units, admission, after-run, the Jobs tab and My jobs; jobs in search, bundles and the live console ([#295](https://github.com/mchrisgm/iglu-code/issues/295), part of [#315](https://github.com/mchrisgm/iglu-code/issues/315) and [#322](https://github.com/mchrisgm/iglu-code/issues/322)) | §23, §12.9 | none | done ([#385](https://github.com/mchrisgm/iglu-code/pull/385)); D-623 to D-627 |
| 2 | Usage metering and chargeback: samples, hourly rows, billing group choice, rates, budgets with hard stop and top-ups, My usage, finance reports, the Dashboard widget, always-on sites and usage in access reviews ([#290](https://github.com/mchrisgm/iglu-code/issues/290), part of [#285](https://github.com/mchrisgm/iglu-code/issues/285)); a budget's hard stop also holds job starts (§23.3, [#383](https://github.com/mchrisgm/iglu-code/issues/383)) | §14, §24.5 | 1 | done ([#387](https://github.com/mchrisgm/iglu-code/pull/387)); D-628 to D-631. GPU hours and Windows hours fill in with rows 20 and 21 |
| 3 | Command auditing: the shell hook, redaction, `command_events` with its own retention, audited reads for `command_auditor`, the notices, commands in the privacy tools | §12.13 | none | done ([#390](https://github.com/mchrisgm/iglu-code/pull/390)); D-632 to D-635. The person behind a command in a shared session came with row 22 |
| 4 | Encryption-at-rest checks: the host script, `iglu-admin storage import-check`, the status card, `REQUIRE_ENCRYPTED_STORAGE`, the staging-volume check, key management docs | §18 | none | done ([#401](https://github.com/mchrisgm/iglu-code/pull/401)); D-700 to D-702. The script was run against made-up `zfs`, `lsblk` and `pvesm` output, not on a real Proxmox node |
| 5 | Anomaly detection and alerts: rules under change approval, evaluator and baselines, actions, the Alerts page, the webhook; alerts in search and the live console (rest of [#315](https://github.com/mchrisgm/iglu-code/issues/315), part of [#322](https://github.com/mchrisgm/iglu-code/issues/322)) | §17 | 1, 2, 3 | done ([#395](https://github.com/mchrisgm/iglu-code/pull/395)); D-636 to D-640. The GPU rule has nothing to measure until row 20 |
| 6 | Read-only sharing and support access: shares, the file viewer, "Shared with me", reasoned and time-limited support access (part of [#280](https://github.com/mchrisgm/iglu-code/issues/280) and [#322](https://github.com/mchrisgm/iglu-code/issues/322)) | §12.14, §20 | none | done ([#402](https://github.com/mchrisgm/iglu-code/pull/402)); D-703 to D-705. Commands support staff type are recorded under their own name since row 22. My data still counts investigations of an igloo's logs ([#398](https://github.com/mchrisgm/iglu-code/issues/398)) |
| 7 | Duplicate, transfer and export, with import of a full igloo by an admin (the rest of [#101](https://github.com/mchrisgm/iglu-code/issues/101), part of [#280](https://github.com/mchrisgm/iglu-code/issues/280)) | §25 | 1, 6 | done ([#405](https://github.com/mchrisgm/iglu-code/pull/405)); D-706 to D-710, migrations 00702 to 00705. Tried against the simulated Proxmox only: cloning, exports to a real storage and imports are not |
| 8 | Cold archive: archive to `PVE_ARCHIVE_STORAGE`, resume from it, expiry with warnings, legal hold | §12.8 | 7 (backup and restore path) | done ([#400](https://github.com/mchrisgm/iglu-code/pull/400)); D-822 to D-826, before row 7, which reuses its backup calls; tried against the simulated Proxmox only |
| 9 | The user CLI: device sign-in, CLI tokens, tunnels, `.localhost` names, `iglu host` (rest of [#285](https://github.com/mchrisgm/iglu-code/issues/285), part of [#101](https://github.com/mchrisgm/iglu-code/issues/101) and [#322](https://github.com/mchrisgm/iglu-code/issues/322)) | §24.7 | none | done; signing the command for Windows and macOS is [#382](https://github.com/mchrisgm/iglu-code/issues/382) |
| 10 | Settings sync, dotfiles and the SSH gateway (rest of [#101](https://github.com/mchrisgm/iglu-code/issues/101), part of [#322](https://github.com/mchrisgm/iglu-code/issues/322)) | §26.1 to §26.3 | 9 (session and port rules) | done; tried with OpenSSH and mock igloos, not with VS Code or code-server themselves |
| 11 | `iglu mcp`: read and action tools with previews, policy, audit and limits | §26.4 | 1, 9 | done; tried over the protocol itself, not with a real assistant |
| 12 | Repo-declared setup: `.iglu.yml` and the devcontainer subset, setup steps, suggested sites and jobs ("Add suggested job", §23.4, [#383](https://github.com/mchrisgm/iglu-code/issues/383)) | §11.1 | 1 | done (D-814 to D-817); tried with mock igloos and repositories |
| 13 | PR environments: open pull requests on the Repos page, PR igloos, the watcher and the GitHub and Azure DevOps webhooks | §11.2 | 12 (setup steps) | done (D-818 to D-821); tried with mock igloos, repositories and events |
| 14 | Branch protection profiles for new repositories ([#309](https://github.com/mchrisgm/iglu-code/issues/309)) | §10.1 | none | done (D-810, D-811); not tried against the real GitHub and Azure DevOps |
| 15 | Configuration as code: commits to `configio.git_repo`, drift, Propose from git | §13.4 | none | done (D-812, D-813); not tried against the real GitHub and Azure DevOps |
| 16 | Team templates: publish, sanitise, scan, approve, version, use ([#288](https://github.com/mchrisgm/iglu-code/issues/288), part of [#280](https://github.com/mchrisgm/iglu-code/issues/280) and [#319](https://github.com/mchrisgm/iglu-code/issues/319)) | §12.16, §5.8 | 7 (clone path) | done ([#407](https://github.com/mchrisgm/iglu-code/pull/407)); D-711 to D-714, migration 00706. Tried against the simulated Proxmox and made-up scanner output, not with a real `pct`, Trivy or Grype. Containers only: a virtual machine igloo is refused |
| 17 | Iglu server high availability, DR targets and restore drills: leader election, shared limits, single samplers, `iglu-admin dr`, the DR runbook | §15.3 | 5, 8 | done ([#403](https://github.com/mchrisgm/iglu-code/pull/403)); D-900 to D-905. Tried with several servers on one database and the simulated Proxmox, not with a real Proxmox, Proxmox Backup Server, Patroni or keepalived |
| 18 | Rolling upgrades and staged agent rollout: upgrade check and rollback, signed agent updates, release channels and feature flags | §15.4 | 17 | done ([#404](https://github.com/mchrisgm/iglu-code/pull/404)); D-906 to D-910. Tried for real with Docker Compose and under systemd: an upgrade, one that was cut off, a broken release that goes back, a rollback, and iglu-hostd updating itself. Agents were updated in mock mode and tests only, and no load balancer was tried |
| 19 | VM igloos (Linux) and Packer-built VM templates (part of [#305](https://github.com/mchrisgm/iglu-code/issues/305)) | §12.18, §12.7 | 8 | done ([#408](https://github.com/mchrisgm/iglu-code/pull/408)); D-911 to D-917. Network drives came with row 24 (D-943). The template's install, seal and first start were tried in QEMU, not on a real Proxmox |
| 20 | GPU workspaces: inventory, shared, MIG and dedicated modes, placement, limits, use on graphs and in metering (rest of [#305](https://github.com/mchrisgm/iglu-code/issues/305), part of [#322](https://github.com/mchrisgm/iglu-code/issues/322)) | §12.17 | 2, 5, 19 | done ([#410](https://github.com/mchrisgm/iglu-code/pull/410)); D-918 to D-924. Nobody can say how busy a slice is, so the rule for idle GPUs does not see one ([#409](https://github.com/mchrisgm/iglu-code/issues/409)). The templates' driver and PyTorch were tried in Debian; nothing was tried with a real card, a real `nvidia-smi` or a real Proxmox |
| 21 | Windows workspaces and the browser desktop: Windows agent, `guacd` tunnel, recordings, licensing ([#321](https://github.com/mchrisgm/iglu-code/issues/321), part of [#322](https://github.com/mchrisgm/iglu-code/issues/322)) | §12.18, §12.7 | 3, 19 | done ([#416](https://github.com/mchrisgm/iglu-code/pull/416)); D-925 to D-933. The features it left to Linux igloos came later, see "Windows igloos (#414)" below. Tried on a real Windows Server 2025, the desktop with a real `guacd`, and the template's build and first starts in virtual machines like Proxmox's (D-1022), not on a real Proxmox ([#415](https://github.com/mchrisgm/iglu-code/issues/415)) |
| 22 | Live collaboration: invites, watch and pair, the co-editing server, desktop sharing (rest of [#280](https://github.com/mchrisgm/iglu-code/issues/280), [#319](https://github.com/mchrisgm/iglu-code/issues/319) and [#322](https://github.com/mchrisgm/iglu-code/issues/322)) | §12.19 | 3, 6, 21 | done ([#418](https://github.com/mchrisgm/iglu-code/pull/418)); D-934 to D-942, migration 00913. Tried with real code-server, JupyterLab, ttyd, `guacd` and collaboration server, in a container and not in an igloo on a real Proxmox. RStudio was not tried; that is [#417](https://github.com/mchrisgm/iglu-code/issues/417) |
| 23 | Ticketing (ServiceNow and Jira) and Report a problem ([#312](https://github.com/mchrisgm/iglu-code/issues/312)) | §13.5 | 7, 16 | done ([#413](https://github.com/mchrisgm/iglu-code/pull/413)); D-715 to D-721, migrations 00707 to 00710. Row 22 added the ninth kind of request, the collaboration invite. Tried against simulated tools that follow the makers' documentation, not with a real ServiceNow or Jira ([#411](https://github.com/mchrisgm/iglu-code/issues/411)) |
| 24 | P2 close: audit, ship checklist, fixes and the tier summary | §31 to §33 | all | done ([#419](https://github.com/mchrisgm/iglu-code/pull/419)); D-943 to D-947, migrations 00914 and 00915. See "P2 tier summary" |

**What can run side by side.** These groups touch different packages, so each could have its
own thread. Inside a group the order above holds.

| Group | Rows | Mostly in | Migrations | Decisions |
|---|---|---|---|---|
| A. Running and measuring | 1, 2, 3, 5 | `internal/jobs`, `internal/usage`, `internal/alerts`, the agent | 00600 to 00699 | D-623 to D-699 |
| B. Copies and storage | 4, 6, 7, 8, 16 | `internal/igloos`, `internal/downloads`, `internal/proxmox` | 00700 to 00799 | D-700 to D-799 |
| C. Clients and source control | 9, 10, 11, 14, 15, 12, 13 | `cmd/iglu`, `internal/source`, `internal/projects`, `internal/configio` | 00800 to 00899 | D-800 to D-899 |
| D. Platform | 17, 18, 19, 20, 21 | `cmd/iglu-server`, `internal/proxmox`, `internal/hostd`, `deploy/` | 00900 to 00999 | D-900 to D-999 |

- Row 7 leaves job removal and copying to whichever of rows 1 and 7 lands second; the same
  goes for rows 11 and 12 with row 1.
- Group D starts after rows 5 and 8. Rows 22 to 24 run alone, at the end.
- Every row edits `api/openapi.yaml`, `internal/registry` and `cmd/iglu-server/main.go`, so
  a branch merges `origin/main` and regenerates before its pull request opens.

## P2 tier summary

P2 (scale and convenience) closed on 2026-12-23. Its 23 feature rows merged on 2026-12-22 and
2026-12-23 in one pull request each (#384 to #418), and this close is the last row. Everything §0
lists for P2 is built and works end to end in mock mode (`make demo`):

- **Running and measuring:** jobs on a schedule, usage metering with rates and budgets, command
  auditing, anomaly rules with alerts and a webhook (§12.13, §14, §17, §23).
- **Copies and storage:** encryption checks, the archive, read-only sharing and support access,
  duplicating, handing over, exporting and importing igloos, team templates (§12.8, §12.14,
  §12.16, §18, §20, §25).
- **Clients and source control:** the `iglu` command with tunnels, the SSH gateway, settings
  sync, dotfiles, `iglu mcp`, `.iglu.yml` setup, pull request igloos, branch protection, the
  configuration in git (§10.1, §11, §13.4, §24.7, §26).
- **Platform:** several servers with one leader, restore drills and disaster recovery, upgrades that
  go back by themselves, staged agent rollout, Linux and Windows virtual machines, graphics
  cards (§12.17, §12.18, §15.3, §15.4).
- **Working together:** live collaboration, and tickets in ServiceNow and Jira (§12.19, §13.5).
- **Quality bar:** the last gate ran golangci-lint (with gosec) clean, 84 Go packages with `-race`, 730 Vitest and
  531 Playwright tests (axe scans, desktop and 360 px), the editor client tests, govulncheck and npm audit with
  nothing found.

How it closed (row 24):

- **Audit.** Two readers read the code that P2 added and reported ten findings, all of them real. Each is
  fixed with a test (D-944). The larger ones: a new owner whose igloo went from the archive without a
  warning; job history and recordings that a legal hold did not keep; setup steps that ran again after a
  repository had lost its trust; a security investigation that its subject could notice; and copies
  of the author's files in a team template.
- **Found beside it.** Owners of hosted sites had never got one notice, since P1: the notices linked to a page
  the table refuses, and only the log said so (D-945). The gateway's rules cut Iglu off from its igloos
  when it is on another network ([#386](https://github.com/mchrisgm/iglu-code/issues/386)).
- **Spec against the code.** Two notices of §22 were missing, a restored igloo and What's new, and the guides
  left out 37 kinds of notice, the signed updates and the webhooks. All are there now. Each §32.6
  scenario for P2 has its test.
- **Issues.** [#386](https://github.com/mchrisgm/iglu-code/issues/386), [#397](https://github.com/mchrisgm/iglu-code/issues/397),
  [#398](https://github.com/mchrisgm/iglu-code/issues/398) and [#406](https://github.com/mchrisgm/iglu-code/issues/406) are closed with this row: Linux virtual machines mount SMB
  drives themselves now (D-943). [#305](https://github.com/mchrisgm/iglu-code/issues/305) and
  [#393](https://github.com/mchrisgm/iglu-code/issues/393) were done by rows 19 and 20.
- **What the tests on `main` showed.** Runs after a merge failed now and then, and four of the causes were faults in Iglu, not in
  the tests: the tab of a stopped igloo that said "Nothing to open here", an editor's port that stayed taken for a
  moment, a quiz that lost an answer, and a dialog that closed again by itself. They are fixed (D-947).
- **Ship checklist.** Passed for code quality, dependency audits, migrations (all 184 have a Down), secrets,
  environment variables, accessibility scans and documentation. The first script had grown from 179 to
  226 kB (gzip); it is 185 kB again (D-946).
- **Not tried for real.** Everything runs against Iglu's simulations. Some parts were also tried with the real program:
  Docker Compose and systemd upgrades, code-server, JupyterLab and the collaboration server, `guacd`
  with a Linux desktop, the Windows agent on a Windows machine, the Linux template's install in QEMU.
  A real Proxmox, graphics cards, Windows desktops, ServiceNow, Jira, GitHub, Azure DevOps and Entra have not
  been: see "Known gaps" and "Blockers".

The audit report and the ship checklist are kept with the project's files
(`audits/p2-audit.md`, `audits/p2-ship-checklist.md`).

## Full audit

The whole repository was audited after the P2 close (2026-12-24): 60 findings, reported to the owner, who asked for all of them to be fixed in
this order. The report is not in the repository, because it describes faults before they are fixed.

| # | Row | Spec | State |
|---|---|---|---|
| 1 | Findings 1 to 17, must fix | §4, §5.3, §7.5, §8.4, §12.4, §13.4, §15.2, §15.3, §19.4, §21, §24.2 | merged, [#420](https://github.com/mchrisgm/iglu-code/pull/420); D-948, migration 00916 |
| 2 | Findings 18 to 47, should fix | §4, §5, §8.4, §10.1, §12, §13, §15, §16, §19.5, §21, §24 | merged, [#421](https://github.com/mchrisgm/iglu-code/pull/421); D-949, migrations 00917 to 00921 |
| 3 | Findings 48 to 60, nice to have | §4.1, §5.9, §6, §12, §13.4, §24.2, §29 | merged, [#422](https://github.com/mchrisgm/iglu-code/pull/422); D-950 |
| 4 | What the checks on `main` found afterwards: an update's answer that was sometimes lost | §15.4 | merged, [#423](https://github.com/mchrisgm/iglu-code/pull/423) |

After it, Iglu without Entra is built from its own specification: see the next section.

## P3 order of work

Iglu with Entra optional: a firm can sign its people in with any OIDC provider, get its people, groups and
leavers by SCIM, and keep its secrets in HashiCorp Vault or OpenBao. The specification is
[docs/spec-without-entra.md](docs/spec-without-entra.md), §34 to §43. One row is one branch and one pull request,
as in P2. Rows 1 to 5 go in order. An installation that signs in with Microsoft behaves as before after every row.

| # | Row | Spec | Needs | State |
|---|---|---|---|---|
| 1 | The company sign-in: `identity.company_provider` in place of the fixed rule for Microsoft, with no change in behaviour | §35.1 | none | merged, [#425](https://github.com/mchrisgm/iglu-code/pull/425) |
| 2 | OIDC sign-in, the 15-minute check, the fresh sign-in for admin actions, Test sign-in, changing the provider; the mock provider | §34 | 1 | merged, [#426](https://github.com/mchrisgm/iglu-code/pull/426) |
| 3 | OIDC groups in links and roles, link-only providers, the guarded switch and its way back, a new installation without Entra | §35.2 to §35.5 | 2 | merged, [#428](https://github.com/mchrisgm/iglu-code/pull/428) |
| 4 | SCIM: the endpoint, tokens, people, groups, health; the mock directory | §36.1 to §36.3, §36.5, §36.8 | 3 | merged, [#430](https://github.com/mchrisgm/iglu-code/pull/430) |
| 5 | SCIM: leavers, invitations, the manager, `identity.scim_required` | §36.4, §36.6 | 4 | merged, [#431](https://github.com/mchrisgm/iglu-code/pull/431) |
| 6 | HashiCorp Vault and OpenBao as the secrets store | §37 | none | merged, [#432](https://github.com/mchrisgm/iglu-code/pull/432) |
| 7 | Iglu with no Microsoft at all, a setup guide per provider, `make test-idp` against authentik and OpenBao, the tier close | §38, §41 | 5, 6 | merged, [#433](https://github.com/mchrisgm/iglu-code/pull/433); D-966 to D-970 |

Next free numbers: migration 00928, decision D-975.

## P3 tier summary

P3 (Iglu with Entra optional) closed on 2026-12-24, one day after P2, in seven pull requests (#425, #426, #428,
#430 to #433) with migrations 00922 to 00926 and decisions D-951 to D-970. Everything §42 lists is built and
works end to end in mock mode, with Microsoft (`make demo`) and without (`make demo-oidc`):

- **Sign-in** with any OpenID Connect provider, checked every 15 minutes and freshly for admin actions, with a
  **Test sign-in** before anybody can use it (§34).
- **The company sign-in** is a setting: it says whose sessions carry admin rights and who works at the firm. Changing it is
  guarded, shows who would lose what, and can be undone from the host (§35).
- **SCIM**: people, groups, leavers, managers and invitations from the provider's directory (§36).
- **Secrets** from HashiCorp Vault or OpenBao in place of Azure Key Vault (§37).
- **No Microsoft at all**: Iglu offers nothing that would need it, and there is a setup guide for each of six providers (§38, §32).

The acceptance criteria of §41.3 and what holds them:

| # | Held by |
|---|---|
| 1 | The whole suite with Microsoft; `TestMicrosoftIsTheCompanySignInUntilTheSettingSaysOtherwise` |
| 2 | `no-microsoft.spec.ts`, which opens every admin page of a server with no such value; `make test-idp` sets up the same from nothing |
| 3 | `TestExchangeRefusesATokenThatDoesNotCheckOut`, `TestATestSignInCannotBecomeASignIn` |
| 4 | `TestRolesFollowTheCompanySignIn`, `TestOnlyASessionOfTheCompanySignInIsAnAdminSession`, `TestAnAccountThatCanOnlyBeLinkedIsNoWayIn` |
| 5 | `TestAFreshOIDCSignInNeedsAuthTime` |
| 6 | `TestOnlyInvalidGrantRevokesAnAccount`, `TestLosingTheCompanyAccountSuspendsWhateverTheProvider`, `TestAProviderOutageChangesNothingButKeepsANewToken` |
| 7 | `TestTheDirectorySuspendsALeaverAtOnce`, `TestNeitherSignalUndoesTheOther`; 0.2 seconds with a real authentik |
| 8 | `TestARenamedGroupKeepsItsRoleAndLink`, `TestGroupsCountForTheAccountOfTheRecord` |
| 9 | `TestARecordIsBoundForGood` |
| 10 | `TestSwitchingTheCompanySignInIsGuarded`, `TestSwitchingTheCompanySignIn`, `TestCompanyProviderIsTheWayBack` |
| 11 | `TestTheRequestsInOktasGuide`, `TestJumpCloudsActivationTwice` |
| 12 | `TestLoadConfigTakesOneSecretsStore`, `TestAKVStoreReadsTheFieldValue`; `make test-idp` reads one from a real OpenBao |
| 13 | `no-microsoft.spec.ts`, `TestWithoutMicrosoftNobodyGetsAnEntraToken` |
| 14 | `TestABundleFromBeforeTheCompanySignInSettingStillImports`; also tried with a bundle that the server from before P3 exported |

How it closed (row 7):

- **Real servers.** `make test-idp` starts authentik and OpenBao and goes through a firm's first days with them: sign-in with
  a role from a group, a forced sign-in, a secret, Test sign-in, the 15-minute check, SCIM and a leaver. It runs every night (D-968).
- **Audit.** Two readers read what the tier added and reported seven findings. One did not hold, and the other six are fixed with a test each
  (D-970). The largest: another client ID at the same provider would have suspended the whole firm within 15 minutes.
- **Quality bar.** golangci-lint is clean, 107 Go packages pass with `-race`, 748 Vitest and 546 Playwright tests pass
  (9 skipped by design) and 5 more on a server without Microsoft, and `govulncheck` and `npm audit` find nothing.
- **Ship checklist.** Passed for code quality, dependency audits, migrations (all five have a Down), secrets,
  environment variables, accessibility scans and documentation. The first script is 187 kB (gzip), 2 kB more than at the P2 close.
- **Not tried for real.** Okta, PingOne, JumpCloud, OneLogin and Keycloak: their guides follow their documentation. Nor
  has a move from Entra to another provider been tried at a real firm.

The audit report and the ship checklist are kept with the project's files
(`audits/p3-audit.md`, `audits/p3-ship-checklist.md`).

## P4 order of work

One person runs Iglu on a home server: no accounts, a setup wizard at the first start, switches for the features,
backup and restore. The specification is [docs/spec-home.md](docs/spec-home.md). Migrations 00928 to 00939 and
decisions D-977 to D-989 are for this tier.

| # | Row | Sections | State |
| --- | --- | --- | --- |
| 1 | Home mode, the first start, features | §44, §45, §46 | done, [#459](https://github.com/mchrisgm/iglu-code/pull/459); D-977 to D-983, migration 00928 |
| 2 | Ports for workspaces and sites, HTTPS | §47, §48 | done, [#461](https://github.com/mchrisgm/iglu-code/pull/461); D-984, D-985, migrations 00929 and 00930 |
| 3 | Backup and restore | §49 | done, [#465](https://github.com/mchrisgm/iglu-code/pull/465); D-986, migration 00931 |
| 4 | The installer, its test on a real Proxmox VE, the guide, the close of the tier | §56 | done, [#467](https://github.com/mchrisgm/iglu-code/pull/467); D-987 |

What holds the acceptance criteria of §57.5:

| # | Held by |
|---|---|
| 1 | `TestAnUnusedDatabaseIsSetUpFromTheBrowserOnce`, `home.spec.ts` |
| 2 | `TestThePasscodeStartsADevicesSession`, `home.spec.ts` |
| 3 | `TestThePasscodeOpensIgluAndWrongOnesRunOut` |
| 4 | `TestTheFirstStartIsForTheHomeNetworkAlone`, `TestAPasscodeIsTakenFromTheHomeNetworkOnly` |
| 5 | `TestSettingUpAHomeMakesItsOwner` |
| 6 | `TestASwitchedOffFeatureLeavesThePolicy`, `TestTheOwnerSwitchesFeatures`, `home.spec.ts` |
| 7 | `TestTheHomePolicyFollowsTheCatalogues` |
| 8 | `TestAPortAnswersForWhatHasIt`, `TestAnIglooAtHomeOpensOnAPort`, `home.spec.ts` |
| 9 | `TestABackupPutsEverythingBack`, `TestAHomeComesBackFromItsBackup`, `home.spec.ts` |
| 10 | `TestAnOlderBackupIsBroughtUpToDate`, `TestAFileThatIsNoBackupIsRefused`, `TestADamagedBackupChangesNothing` |
| 11 | `TestAConfiguredServerNeverServesTheFirstStart` |
| 12 | `make test-proxmox-home` |

## P4 tier summary

P4 (Iglu at home) closed on 2026-12-25, one day after P3, in five pull requests (#452, #459, #461, #465 and #467)
with migrations 00928 to 00931 and 00940 and decisions D-977 to D-987 and D-990 to D-995. Everything §57.5 lists is built and works
end to end in mock mode (`make demo-first-start`, `make demo-home`), and the way from an empty server to an igloo
is tried on a real Proxmox VE:

- **Home mode**: one person, no accounts and no sign-in. Each device enters a passcode once (§44, §45).
- **The first start** in the browser: **Set up new** or **Restore from a backup**, for a home or a company, with
  no key, domain or configuration file to prepare (§45).
- **Features**: everything one person can use is on, and has a switch (§46).
- **An address for each app and site** without a domain, and HTTPS with a certificate of Iglu's own (§47, §48).
- **Backups** as one encrypted file, daily or as a download, and the restore on an empty server (§49).
- **One command** on a Proxmox server that installs, updates and uninstalls all of it (§56).
- **AI assistants** that work with the rights of their person, and at home with the owner's (§50 to §55).

How it closed (row 4):

- **A real server.** `make test-proxmox-home` installs Proxmox VE, runs the script, goes through the assistant in a browser and
  opens an igloo in VS Code. It checks what that igloo reaches, runs the script again, and uninstalls. It runs every night. On GitHub's runner
  the link is there after 4 minutes and the template after 6.
- **Audit.** Each row was reviewed before its pull request. One reader read the installer and reported eleven findings; all held
  and are fixed. The largest: rules that somebody wrote while Proxmox's firewall was off begin to work with
  the installer, and could have shut the owner out unannounced.
- **Quality bar.** golangci-lint is clean, 90 Go packages pass with `-race`, 779 Vitest and 553 Playwright tests pass (10 skipped by design),
  5 more on a server without Microsoft and 23 on one at home, and `govulncheck` and `npm audit` find nothing.
- **Ship checklist.** Passed for code quality, dependency audits, migrations (all have a Down), secrets,
  environment variables, accessibility scans of every new page and documentation. The first script is 189 kB (gzip), 2 kB more than
  at the P3 close. The way back from an update is in the [guide](docs/admin/home.md#update).
- **Not tried for real.** The certificate on a real iPhone, Android phone, Mac and Windows computer; a restore from one real Proxmox
  server to another; the installer on a server with other guests on it, or with LVM-thin or Ceph in place of ZFS.

The ship checklist is kept with the project's files (`audits/p4-ship-checklist.md`). Next free numbers: migration 00932 and
decision D-988 for this tier, and 00941 and D-997 for assistants.

## AI assistants that work like their person (P4)

Asked for on 25 December 2026: point an assistant at Iglu over MCP, and it does what its person could.
The specification is [docs/spec-assistants.md](docs/spec-assistants.md), §50 to §55. Decisions D-990 to D-996, migration 00940.

| Row | What | Spec | State |
|---|---|---|---|
| 1 | `/mcp` with sign-in in the browser and keys, the level `full`, files and commands, every operation of the API, the pages | §50 to §55 | done, [#452](https://github.com/mchrisgm/iglu-code/pull/452) |
| 2 | Home mode starts at `full`, and the owner's own sign-in gives admin rights | §52 | done, [#459](https://github.com/mchrisgm/iglu-code/pull/459); D-983, [#451](https://github.com/mchrisgm/iglu-code/issues/451) |
| 3 | Files and commands in Windows igloos | §53 | done, [#471](https://github.com/mchrisgm/iglu-code/pull/471); D-996, [#457](https://github.com/mchrisgm/iglu-code/issues/457) |

**Tried for real:** Claude Code 2.1 connects to the mock server by its browser sign-in and with a key.
`make test-proxmox` has one write and run a file in an igloo on a real Proxmox VE.
**Not tried:** Codex, VS Code and other assistants, whose setup lines follow their documentation.

## Windows igloos (#414)

What only Linux igloos had, in rows of one pull request each ([#414](https://github.com/mchrisgm/iglu-code/issues/414), D-1010 onward,
migrations from 00960). Windows is tried for real on Windows Server 2025 in `.github/workflows/windows.yml`. The installer, Sysprep, first
starts and team templates of Windows Server 2022, Windows Server 2025 and Windows 11 were rehearsed in virtual machines (D-1022), which led to the repairs of #469 and #472 to #479.

| Row | What | Spec | State |
|---|---|---|---|
| 1 | Locked package settings are looked at again; the agent's log in the live console and in problem reports | §9.3, §19.5 | merged ([#447](https://github.com/mchrisgm/iglu-code/pull/447)); D-1010 |
| 2 | Secrets as files, and sign-in files for package registries | §12.10, §9.3 | merged ([#448](https://github.com/mchrisgm/iglu-code/pull/448)); D-1011 |
| 3 | The template: VS Code extensions, ODBC drivers for Oracle and SQLite, installer images in other languages | §12.7, §8.6 | merged ([#449](https://github.com/mchrisgm/iglu-code/pull/449)); D-1012 |
| 4 | A terminal in the browser (PowerShell), and the recording of its commands | §12.15, §12.13 | merged ([#450](https://github.com/mchrisgm/iglu-code/pull/450)); D-1013 |
| 5 | Jobs, hosted sites and tunnels | §23, §24 | merged ([#455](https://github.com/mchrisgm/iglu-code/pull/455)); D-1014 |
| 6 | An editor over SSH, settings sync and dotfiles | §26 | merged ([#456](https://github.com/mchrisgm/iglu-code/pull/456)); D-1015 |
| 7 | The catalogue of language versions, repository pins and setup steps | §12.22, §11.1 | merged ([#460](https://github.com/mchrisgm/iglu-code/pull/460)); D-1016, migration 00960 |
| 8 | Code-quality hooks and secret scanning at commit | §12.21, §12.12 | merged ([#462](https://github.com/mchrisgm/iglu-code/pull/462)); D-1018 |
| 9 | Graphics cards, and team templates made from a Windows igloo | §12.17, §12.16 | merged ([#468](https://github.com/mchrisgm/iglu-code/pull/468)); D-1019 |

## Known gaps

What finished rows leave, with the decision or issue. What Iglu does not offer at all is in the README's
"Not implemented".

**Accepted limits**

- The audit event of work outside Iglu's database (a repository at the provider, an export) and of
  the timed jobs is written right after it, so a crash between the two loses the event (D-971).
- When the database fails while a new repository is being linked to its project, the owner
  links it by hand (D-188).
- A backup that Proxmox finishes while its igloo is being deleted stays in the storage, and a
  Destroy that failed is finished with Delete (D-192). An install that upgraded without running
  `scripts/create-proxmox-role.sh` again cannot delete backups; Admin → Backups says what that
  looks like.
- An emergency stop scoped to a tag does not freeze an owner whose only igloo with that tag
  is still being built (D-193).
- An agent from before the P1 close can lose its token when the network fails during a
  rotation, and the igloo then needs a rebuild (D-192). The first traffic read after an
  upgrade only sets where counting begins.
- Searching the audit log's free text over three million events took about 8 seconds on a
  build machine. A forensic bundle reads up to 90 days of one
  igloo's connections at once.
- Paging (§3): the long lists page by keyset with `before` and `limit` rather than an
  opaque `cursor` (D-110); shorter lists are capped or searched instead, each with a
  `shortcut:` note.
- Effective permissions are read on every check and not cached per session (D-038, D-040).
- Unsaved changes: only Settings and the role editor ask before they are lost (D-621).
- Edit settings (D-148) is the owner's alone; admins change someone else's igloo
  through policies and overrides, which the reconciler applies.
- Unlinking an account deletes its tokens at Iglu and does not revoke them at the provider
  (D-034). The spec does not ask for it.
- Sign-in tests for five kinds of data source are not offered (D-611), and Sigstore
  attestations are not checked (D-612).
- In the lean mock mode, the seeded igloo is reported missing after a restart, since the mock
  Proxmox keeps nothing (D-620).

- How busy a slice of a graphics card is cannot be measured from inside an igloo, so the rule for idle
  cards finds a slice only while no program has it open ([#409](https://github.com/mchrisgm/iglu-code/issues/409)).
- Windows igloos have no part of a graphics card, only a whole one (D-1019). Linux virtual machine igloos cannot become team templates.
- A virtual machine has no NFS drives, and no drive with a shared account where its owner is or was an
  administrator (D-943).
- The `iglu` command is not signed for Windows and macOS, so both warn before it first runs
  ([#382](https://github.com/mchrisgm/iglu-code/issues/382)).

**Extras the spec does not ask for**

- A dark theme (D-021). The `impeccable`
  skill is not installed in the build environment; its published checklist was applied by hand.

**Not tried against the real service**

- Deleting backups is checked against the Proxmox API schema and the `pve-storage` source, and
  `keyctl` against the `pve-container` source.
- Reading a person's manager with only `User.Read` ([#27](https://github.com/mchrisgm/iglu-code/issues/27)): Graph documents `User.Read.All`; a
  refusal leaves people without a manager and does not stop sign-in. Step-up with
  `prompt=login` ([#38](https://github.com/mchrisgm/iglu-code/issues/38)).

- What `make test-proxmox` leaves out (D-975, D-976): several nodes, moving igloos, and of what P2 added virtual machines, graphics cards, Windows templates, which were rehearsed in virtual machines without Proxmox (D-1022,
  [#415](https://github.com/mchrisgm/iglu-code/issues/415)), live collaboration in JupyterLab, terminals and on desktops ([#417](https://github.com/mchrisgm/iglu-code/issues/417)), SMB drives inside a virtual machine, the archive,
  exports and restore drills; and ServiceNow and Jira ([#411](https://github.com/mchrisgm/iglu-code/issues/411)).
- What P3 added, with any provider but authentik (D-969). Google Workspace is left for
  later: it says when somebody signed in only when asked in its own way, and sends SCIM to few applications (§43).

## Blockers

- Microsoft sign-in has not been tried against a real Entra tenant (D-029). It needs an
  app registration from the owner: see `docs/admin/sign-in-microsoft.md`.
- GitHub sign-in has not been tried against github.com (D-030). It needs a GitHub App
  from the owner: see `docs/admin/sign-in-github.md`.
- Private vulnerability reporting must be switched on in the repository settings by the
  owner; `SECURITY.md` depends on it.
