package privacy

//go:generate go run ./gen ../../docs/privacy.md

// Table is the personal data inventory entry for one database table (spec
// §21.1): what it holds about people, why, where it comes from and what
// decides how long it is kept.
type Table struct {
	Holds     string
	Purpose   string
	Source    string
	Retention string
}

// Retention texts shared by many tables.
const (
	withAccount = "Until the person is deleted (inactive viewers, suspended people, erasure)"
	withIgloo   = "Until the igloo is deleted"
	withObject  = "Until the object is deleted; the id stays a bare id once the person is gone"
	ticketLife  = "Minutes; expired rows are dropped"
	actorOnly   = "a user id: who made or changed it"
)

// Tables is every table that holds personal data. A test holds it, with
// Impersonal, against the database, so a new table can't be missed.
var Tables = map[string]Table{
	"access_requests":          {"user ids, justification text", "Requests for more than policy gives", "The person; the decider", withAccount},
	"access_review_campaigns":  {actorOnly + "; reviewer ids", "Access review campaigns", "Admins", "Until deleted by an admin"},
	"access_review_items":      {"user ids, decisions, reasons", "Access review decisions", "Reviewers", withAccount},
	"ado_push_links":           {"user id, Azure DevOps subject, refresh token (encrypted)", "Pushing to Azure DevOps as the person", "The person's consent", withAccount},
	"ai_policy_acks":           {"user id, the text acknowledged", "Proof a person accepted the AI usage policy", "The person", withAccount},
	"active_hours":             {"user id, the hours an igloo was used in", "Telling work at unusual hours, only while that anomaly rule is on", "Iglu", "30 days"},
	"agent_rollout_igloos":     {"linked to an igloo, so its owner", "How each igloo took a new agent", "Iglu", withIgloo},
	"agent_rollouts":           {actorOnly, "Rollouts of new agents", "Admins", withObject},
	"alerts":                   {"user id, igloo id and name, what was measured and what was seen (hosts, folders, never a command line); who handled it and their note", "Anomaly alerts", "Iglu's anomaly rules; security", "privacy.retention_alerts_days once closed"},
	"audit_events":             {"user ids, name, IP and user agent (encrypted with the person's data key), UPN HMAC, roles", "The audit log", "Every action", "privacy.retention_audit_days; personal fields shredded with the data key"},
	"barrier_crossings":        {"user ids, reasons", "Approved crossings of information barriers", "The person; approvers", withAccount},
	"barrier_events":           {"user ids of both sides", "Crossings and blocked attempts", "Iglu", withAccount},
	"barrier_suspensions":      {"user ids of owners and those kept out", "What a barrier cuts off that was shared before", "Iglu", "Until it no longer crosses the barrier"},
	"barriers":                 {actorOnly + " (owner)", "Information barriers", "Compliance", withObject},
	"baselines":                {"user ids and site ids, with what is usual for each (bytes or requests an hour)", "Telling an unusual amount from a usual one", "Iglu, from egress, data and site totals", "Worked out again each day; gone when there is nothing to work it out from"},
	"break_glass":              {"user id, TOTP secret (encrypted), password hash", "The emergency account", "Admins", "Until break-glass is removed"},
	"budget_topups":            {"asking and deciding ids, reasons", "Asks for more budget", "Group owners, budget managers", withObject},
	"change_requests":          {"author and decider ids, reasons, before and after", "Change approval", "Admins", withObject},
	"cli_tokens":               {"user id, machine name, operating system, IP", "Machines signed in with the iglu command", "The person's iglu command", "30 days after the sign-in, or until it ends"},
	"code_quality_blocks":      {"igloo and owner ids, daily counts", "Code-quality hook blocks", "Igloos", withIgloo},
	"command_events":           {"user id, igloo id, command lines (redacted), folder, terminal, exit code", "Command audit, where a policy or the igloo's owner turned it on; read only by command auditors, each read audited", "The igloo's agent", "privacy.retention_command_events_days"},
	"command_export_requests":  {"ids of the person, the officer and the command auditor, reason, comment", "Requests to include typed commands in an export of a person's data", "The privacy officer; the command auditor", withAccount},
	"config_exports":           {actorOnly, "Configuration exports", "Admins", "configio.backup_retention_days for backups; otherwise until deleted"},
	"config_git":               {"file paths, which may hold a person's sign-in name", "The state of the configuration repository", "Iglu", "Replaced at each look at the repository"},
	"config_imports":           {actorOnly + "; bundles may name people by UPN", "Configuration imports", "Admins", "30 days, unless it was applied or waits for approval"},
	"console_lines":            {"log lines can hold user and igloo ids", "The newest lines of every server's logs, for the live console, only while two or more servers run", "Iglu's servers", "The newest 50,000 of Iglu's own lines and 10,000 of each other source; emptied when one server is left. Never in the WAL, a backup or a replica"},
	"data_access_grants":       {"user ids, approver ids", "Data access grants", "Approvers", withAccount},
	"data_access_requests":     {"user ids, justification, manager and decider ids", "Data access requests", "The person; approvers", withAccount},
	"data_attachments":         {"linked to an igloo, so its owner", "Data sources attached to igloos", "The igloo's owner", withIgloo},
	"data_credential_issues":   {"user id, igloo id", "Data credentials issued", "Iglu", "privacy.retention_usage_months"},
	"data_credentials":         {"user id, user name, secret (encrypted)", "A person's own data source sign-in", "The person", withAccount},
	"data_session_credentials": {"user id, user name, secret (encrypted)", "A data source sign-in kept for one session only", "The person", "Until the session ends; never in the WAL, a backup or a replica"},
	"data_flow_reads":          {"linked to an igloo's address, so its owner", "Counting data traffic once: the gateway counters as last read", "The igloo gateway", "Replaced at each read of the node's gateway; dropped once the node has no igloo"},
	"desktop_sessions":         {"ids of the igloo's owner and of who used the desktop, the igloo's name, times; the recording itself is a file in the recordings folder", "Session recording of Windows desktops, where a policy or the igloo's owner turned it on; seen only by command auditors, each viewing audited", "Iglu", "privacy.retention_recordings_days"},
	"data_sources":             {"owner user ids", "The data source catalogue", "Admins", withObject},
	"data_usage":               {"user id, igloo id, hourly counts", "Data source usage", "The egress proxy", "privacy.retention_usage_months"},
	"device_codes":             {"IP, machine name, operating system; the user id once decided", "Sign-ins of the iglu command waiting for a person", "The iglu command", "10 minutes"},
	"download_approvers":       {"user ids", "Who may decide a download request", "Iglu, from the requester's policies", "privacy.retention_downloads_days"},
	"download_decisions":       {"approver id, comment", "Download decisions", "Approvers", "privacy.retention_downloads_days; deleted with the approver"},
	"download_requests":        {"requester id, justification, file names and hashes, masked findings", "Download requests", "The person", "privacy.retention_downloads_days once the files are gone"},
	"egress_decisions":         {"user id, igloo id, host and port, allowed or refused, per-minute counts", "The connection log for security investigations", "The egress proxy", "privacy.retention_edge_logs_days"},
	"egress_sets":              {actorOnly + " (owner)", "Egress allow lists", "Admins", withObject},
	"egress_usage":             {"user id, igloo id, host, per-minute counts", "Metering and AI usage", "The egress proxy", "privacy.retention_edge_logs_days, then summed into egress_usage_hours"},
	"egress_usage_hours":       {"user id, igloo id, hourly counts; the host only for AI services", "Metering and AI usage", "egress_usage", "privacy.retention_usage_months"},
	"feature_flags":            {actorOnly, "Which features are on for each release channel", "Admins", withObject},
	"git_credential_issues":    {"linked to an igloo, so its owner", "Git credentials issued", "Iglu", withIgloo},
	"gpu_allocations":          {"linked to an igloo, so its owner", "Which igloo has which GPU", "Iglu", withIgloo},
	"grants":                   {"user ids", "Granted access requests", "Deciders", withAccount},
	"group_budgets":            {actorOnly, "Monthly budgets", "Admins", withObject},
	"group_members":            {"user ids", "Group membership", "Admins, owners, directory sync", withAccount},
	"group_owners":             {"user ids", "Group ownership", "Admins", withAccount},
	"group_quotas":             {actorOnly, "Pooled team quotas", "Admins", withObject},
	"groups":                   {"welcome messages may name people", "Groups and onboarding", "Admins", withObject},
	"idempotency_keys":         {"user id, request body", "Safe retries", "The person's client", "A day"},
	"identities":               {"user id, provider login, provider tokens (encrypted)", "Sign-in accounts", "Entra ID, GitHub", withAccount},
	"igloo_definitions":        {"owner id, settings, jobs", "Saved igloo configurations", "The person", withAccount},
	"igloo_events":             {"linked to an igloo, so its owner", "Igloo lifecycle history", "Iglu", withIgloo},
	"igloo_personal":           {"linked to an igloo, so its owner", "What an igloo has of its owner's editor settings and dotfiles", "Iglu", withIgloo},
	"igloo_presets":            {"user id, settings", "New-igloo presets", "The person", withAccount},
	"igloo_runtimes":           {"linked to an igloo, so its owner", "Installed runtimes", "Iglu", withIgloo},
	"igloos":                   {"owner id, name, description, IP", "Igloos", "The person", "Until deleted; suspended people's after identity.suspended_delete_days"},
	"igloo_setup":              {"linked to an igloo, so its owner; repository, how its setup steps went", "The setup steps an igloo's repository declares", "The repository, the igloo's agent", withIgloo},
	"job_runs":                 {"owner id, times, results, output file names", "Job history", "Iglu, the igloo's agent", "jobs.log_retention_days"},
	"jobs":                     {"owner id, name, command, notebook, parameters, variables", "Jobs a person's igloo runs", "The person", withIgloo},
	"ip_allocations":           {"linked to an igloo, so its owner", "Igloo addresses", "Iglu", withIgloo},
	"notification_mutes":       {"user id, muted kinds", "Notification preferences", "The person", withAccount},
	"notification_reminders":   {"reminder keys hold ids of a person's grants and secrets", "Reminders already sent", "Iglu", "privacy.retention_notifications_days"},
	"notifications":            {"user id, title, body", "Notifications", "Iglu", "privacy.retention_notifications_days"},
	"object_versions":          {actorOnly + "; objects may name people", "Version history of governed objects", "Admins", withObject},
	"ops_freezes":              {actorOnly, "Freezes", "Admins", withObject},
	"ops_stop_items":           {"linked to an igloo, so its owner", "Emergency stop results", "Iglu", withObject},
	"ops_stops":                {actorOnly, "Emergency stops", "Admins", withObject},
	"pending_memberships":      {"linked to an invitation", "Invited people's groups", "Admins, owners", "identity.pending_expiry_days"},
	"pending_role_assignments": {"linked to an invitation", "Invited people's roles", "Admins", "identity.pending_expiry_days"},
	"pending_users":            {"email, directory id, name, department, notes", "Invitations before first sign-in", "Admins, owners, Entra ID", "identity.pending_expiry_days"},
	"personal_secrets":         {"user id, secret (encrypted)", "A person's own secrets", "The person", withAccount},
	"project_members":          {"user ids", "Project collaborators", "Project owners", withAccount},
	"project_repos":            {actorOnly + " (who added it)", "Repositories linked to projects", "Project owners", withObject},
	"project_setups":           {"linked to a project, so its owner", "New-project setup steps", "Iglu", "Kept with the project"},
	"projects":                 {"owner id, name, description", "Projects", "The person", "Kept with the project, archived or not"},
	"policies":                 {"values of settings listed below can name people", "Policies", "Admins", withObject},
	"live_relay":               {"the igloos and owners the live console shows", "The live console on servers other than the one that measures", "Iglu's leading server", "Replaced every 5 seconds while a console is open there. Never in the WAL, a backup or a replica"},
	"platform_logs":            {"log lines can hold user and igloo ids", "Iglu's own logs for the live console", "Iglu", "privacy.retention_platform_logs_days"},
	"privacy_exports":          {"user ids of the person and of who asked", "Personal data exports waiting to be downloaded", "Privacy officers, the person", "24 hours, or until downloaded"},
	"privacy_erasures":         {"user ids, certificate", "Erasure requests and certificates", "Privacy officers", "Kept as the record of erasure"},
	"repo_template_archives":   {actorOnly + " (uploader)", "Uploaded repository starters", "Admins", withObject},
	"rate_limits":              {"IP addresses and user ids", "Limits on sign-ins, downloads, decisions and AI tool calls, counted by all servers together", "Iglu's servers", "Two minutes. Never in the WAL, a backup or a replica"},
	"restore_drills":           {actorOnly + " (who asked for one)", "Restore drills, which show that backups work", "Admins, Iglu", "400 days"},
	"restore_drill_samples":    {"igloo ids and names", "What each restore drill restored and what was wrong with it", "Iglu", "400 days"},
	"role_activations":         {"user id, reason", "Eligible role activations", "The person", withAccount},
	"role_assignments":         {"user ids", "Roles", "Admins", withAccount},
	"runtime_rollout_igloos":   {"linked to an igloo, so its owner", "Runtime rollout results", "Iglu", withIgloo},
	"runtimes":                 {actorOnly, "The runtime catalogue", "Admins", withObject},
	"secret_scan_events":       {"linked to an igloo, so its owner", "Secret-scan finding ids (never the secret)", "Igloos", withIgloo},
	"secrets_catalog":          {"owner user id", "The secrets catalogue (names only)", "Admins", withObject},
	"server_instances":         {"the igloos whose workspace is open and who has it open, while it is", "The Iglu servers that share the database, for each other", "Iglu's servers", "Replaced every 5 seconds; gone when the server stops, or a day after it went silent. Never in the WAL, a backup or a replica"},
	"sessions":                 {"user id, IP, user agent", "Signed-in sessions", "The person's browser", "identity.session_lifetime"},
	"setting_ceilings":         {actorOnly, "Setting ceilings", "Admins", withObject},
	"settings":                 {actorOnly + "; values listed below can name people", "Settings", "Admins", withObject},
	"sign_in_events":           {"user id of who signed in (none for a failure), provider, address range (/16 or /32), country", "Telling failed sign-ins and new places", "Sign-ins", "90 days"},
	"sign_in_tests":            {"user id of the admin who tested, with the subject, sign-in name, e-mail and groups that the provider sent", "The last test of the OpenID Connect sign-in", "The provider", "Until the next test"},
	"site_blobs":               {"linked to a site, so its owner", "Published snapshot files", "The site's owner", "Until the site is deleted"},
	"site_names":               {actorOnly, "Web names", "Owners, admins", "hosting.name_cooldown_days after release"},
	"site_request_hours":       {"linked to a site, so its owner", "Hourly request counts", "The hosting edge", "privacy.retention_edge_logs_days"},
	"site_sessions":            {"user id", "Signed-in site visits", "The hosting edge", ticketLife},
	"site_tickets":             {"user id", "Site sign-in tickets", "The hosting edge", ticketLife},
	"site_versions":            {actorOnly, "Published snapshot versions", "The site's owner", "Until the site is deleted"},
	"site_viewers":             {"user id, first and last visit", "Who visited a site", "The hosting edge", "privacy.retention_edge_logs_days"},
	"sites":                    {"owner id, audience", "Hosted sites", "The person", withAccount},
	"collab_sessions":          {"linked to an igloo, so its owner", "Igloos that others work or watch in now", "The igloo's owner", "Until the session ends; the audit log keeps what happened"},
	"collab_participants":      {"user id, role, when they joined and were last there", "Who works or watches in whose igloo now", "The igloo's owner; the guest", "Until the session ends"},
	"collab_requests":          {"user ids, the owner's reason", "Invitations to someone outside the owner's groups, which can need approval", "The igloo's owner", withIgloo},
	"shares":                   {"owner and viewer ids, the owner's message, when they last looked", "Igloos shared read only", "The igloo's owner", "Until the share ends"},
	"support_sessions":         {"user id, reason", "Support access to an igloo", "Support staff", "2 hours at most; the audit log keeps what happened"},
	"problem_reports":          {"user id, what they wrote, the igloo's name and diagnostics (its settings, events, log lines and refused connections, the browser), who closed it and their note", "Report a problem", "The person, Iglu", "A draft 1 day; the diagnostics privacy.retention_platform_logs_days; the rest privacy.retention_downloads_days once closed"},
	"onboarding_progress":      {"user id, welcome, checklist and What's new state, nudge choices", "First-run onboarding", "The person", withAccount},
	"search_index":             {"people's names, emails and departments, owner ids of igloos and other objects", "Global search", "Iglu, from the objects themselves", "Until the object or person is deleted"},
	"search_pins":              {"user id, pinned results", "Pinned search results", "The person", withAccount},
	"search_recent":            {"user id, recently opened results", "Recent search results", "The person", withAccount},
	"ssh_keys":                 {"user id, label, public key", "SSH keys for the person's own editor", "The person", "Until the person removes it"},
	"training_due":             {"user id, tutorials due and when", "Required training", "Policies", withAccount},
	"ticket_links":             {"the approver's user id, or their name in the ticketing tool; linked to a request, so its requester", "The tickets of requests in ServiceNow or Jira", "Iglu, the ticketing tool", "privacy.retention_downloads_days once closed, or until the request is gone"},
	"tunnels":                  {"user id, igloo id, port, bytes, a hash that names the browser sign-in of an open desktop", "Connections into igloos from the person's computer: the iglu command's tunnels, SSH and Windows desktops", "The iglu command, the person's SSH client and browser", "privacy.retention_usage_months"},
	"vm_credentials":           {"linked to an igloo, so its owner; the password of its Windows user (encrypted), which nobody is shown", "Signing in to a Windows igloo's desktop", "Iglu", withIgloo},
	"igloo_exports":            {"user ids of the owner and the admin, the admin's reason, the igloo's name and settings", "Full exports of igloos on the export storage", "Admins", "Until an admin deletes the export; it stops the owner's erasure"},
	"templates":                {"for a team template: who published it, the groups they were in, their note", "What igloos are made from", "Admins, the person", "The row stays for the igloos made from it; erasing the person empties their name"},
	"template_publishes":       {"user id, the igloo's name, their note, counts of what was cleaned", "Team templates being made from an igloo", "The person", "90 days if it was not published; else " + withAccount},
	"template_publish_groups":  {"user id of who answered, their reason", "The group owners' answers", "Group owners", "With the request"},
	"transfer_offers":          {"user ids of the owner, the recipient and who offered it, message", "Offers to hand an igloo to someone else", "The person, admins", "30 days after the answer"},
	"tutorial_progress":        {"user id, tutorial steps, quiz answers and scores", "Tutorial progress and training records", "The person", withAccount},
	"status_incident_updates":  {actorOnly, "Status page updates", "Admins", withObject},
	"status_incidents":         {actorOnly, "Status page incidents", "Admins", withObject},
	"status_overrides":         {actorOnly, "Status overrides", "Admins", "Until they expire"},
	"user_dotfiles":            {"user id, repository, script path", "Dotfiles for new igloos", "The person", "Until the person removes them"},
	"user_settings_sync":       {"user id, editor settings, keyboard shortcuts and snippets (encrypted), extension names", "The person's editor settings for new igloos", "The person's igloos", "The 5 newest versions, until the person clears them"},
	"user_data_keys":           {"user id, data key (encrypted)", "Encrypts the person's audit fields", "Iglu", "Destroyed with the person (crypto-shredding)"},
	"user_overrides":           {"user id, reason", "Per-person setting overrides", "Admins", withAccount},
	"usage_hourly":             {"user id, igloo id and name, hourly totals", "Metering, chargeback and budgets", "usage_samples, the egress proxy, job runs", "privacy.retention_usage_months"},
	"usage_rates":              {actorOnly, "What usage costs, by date", "Admins", withObject},
	"usage_samples":            {"user id, igloo id and name, per-minute size and use", "Metering", "Iglu, Proxmox", "7 days, then only usage_hourly"},
	"users":                    {"name, email, department, job title, cost centre, manager, persona, status", "People", "Entra ID, GitHub, invitations", "privacy.retention_inactive_viewers_days; suspended people after privacy.pseudonymise_delay_days"},
	"workspace_sessions":       {"user id, IP address, browser", "Open workspace sessions", "The person's browser", "8 hours"},
	"workspace_session_ends":   {"user id, IP address, browser", "Ended workspace sessions on their way to the audit log", "The person's browser", "A minute"},
	"workspace_tickets":        {"user id", "Workspace sign-in tickets", "Iglu", ticketLife},
}

// Impersonal are the tables that hold nothing about people.
var Impersonal = []string{
	"ai_providers", "anomaly_rules", "barrier_sides", "budget_events", "ca_bundles", "capacity_nodes", "capacity_samples", "change_approval_state",
	"code_quality_profiles", "config_signing_keys", "custom_tutorials", "desktop_files_gone", "dlp_patterns", "external_groups", "first_start_imports", "group_external_links",
	"gpus", "group_parents", "group_policies", "group_quota_samples", "group_spend", "igloo_orphans", "internal_ca", "naming_rules", "package_profiles",
	"package_registries", "privacy_purge_runs", "branch_protection_profiles", "repo_locations", "repo_templates", "role_parents", "roles", "runtime_rollouts", "server_keys",
	"setup_progress", "site_health_checks", "status_days", "storage_checks", "team_template_groups", "ticket_integrations", "ticket_mappings", "tutorial_images", "upgrade_checks", "upgrades",
}

// Log is a log outside the database that holds personal data.
type Log struct{ Name, Holds, Retention string }

// Logs lists them.
var Logs = []Log{
	{"Audit JSONL file (AUDIT_LOG_FILE)", "Every audit event with user ids, not names or addresses", "Renamed daily; the SIEM's retention applies"},
	{"Audit archive files (AUDIT_ARCHIVE_DIR)", "Purged audit events, personal fields still encrypted with data keys", "The firm's archive policy; shredded keys make them pseudonymous"},
	{"Server log (stdout)", "User and igloo ids, request paths, client IPs", "The log collector's retention"},
	{"Desktop recordings folder", "What was on the screen in recorded Windows desktop sessions, with mouse movements but no key presses", "privacy.retention_recordings_days"},
	{"Download staging folder", "Files people asked to download, and personal data exports", "Until the download expires or its last use"},
}
