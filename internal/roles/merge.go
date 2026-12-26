package roles

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Rename is an igloo of the merged-away user that took a new name, because
// the user kept already had one by its name.
type Rename struct{ From, To string }

// mergedColumns is every column that points at a user, and what Merge does
// with it. A test checks the list against the database.
var mergedColumns = map[string]string{
	"identities.user_id":                      "moved",
	"ado_push_links.user_id":                  "moved with the Microsoft account; the kept user's own link wins",
	"sessions.user_id":                        "deleted: the merged user is signed out",
	"cli_tokens.user_id":                      "deleted: the merged user's computers and AI assistants sign in again",
	"device_codes.user_id":                    "deleted with the CLI tokens",
	"assistant_codes.user_id":                 "deleted with the CLI tokens",
	"tunnels.user_id":                         "moved",
	"desktop_sessions.owner_id":               "moved",
	"desktop_sessions.user_id":                "moved",
	"ssh_keys.user_id":                        "deleted: the merged user registers them again",
	"user_settings_sync.user_id":              "moved, unless the user kept has editor settings of their own",
	"user_dotfiles.user_id":                   "moved, unless the user kept has a repository of their own",
	"workspace_sessions.user_id":              "deleted with the sessions",
	"workspace_tickets.user_id":               "deleted with the sessions",
	"idempotency_keys.user_id":                "deleted: they only replay that user's own requests",
	"igloos.owner_id":                         "moved, renamed on a clash",
	"sites.owner_id":                          "moved with their igloos",
	"jobs.owner_id":                           "moved with their igloos",
	"job_runs.owner_id":                       "moved with their igloos",
	"command_events.user_id":                  "moved",
	"alerts.user_id":                          "moved",
	"alerts.status_by":                        "kept",
	"alerts.assignee_id":                      "moved, except to an alert about the user kept",
	"sign_in_events.user_id":                  "moved",
	"sign_in_tests.tested_by":                 "kept",
	"active_hours.user_id":                    "moved; an hour both have is kept once",
	"command_export_requests.subject_id":      "deleted: a yes covers the commands of one of the two; the officer asks again",
	"command_export_requests.requested_by":    "deleted: the user kept asks again",
	"command_export_requests.decided_by":      "kept",
	"site_viewers.user_id":                    "moved; dropped where the user kept viewed the same site",
	"site_sessions.user_id":                   "deleted with the sessions",
	"site_tickets.user_id":                    "deleted with the sessions",
	"shares.grantee_user_id":                  "moved; dropped where the user kept owns the igloo or has a share of it",
	"shares.created_by":                       "moved",
	"support_sessions.user_id":                "deleted: the user kept asks again",
	"collab_participants.user_id":             "deleted: the user kept is invited anew",
	"collab_requests.requester_id":            "moved",
	"collab_requests.user_id":                 "deleted: the owner invites the user kept anew",
	"collab_requests.decided_by":              "kept",
	"command_events.session_user_id":          "moved",
	"site_names.created_by":                   "kept",
	"site_versions.created_by":                "kept",
	"igloo_presets.user_id":                   "moved, except names the user kept already has",
	"personal_secrets.user_id":                "moved, except names the user kept already has",
	"data_credentials.user_id":                "deleted: the password is sealed to its person; they set it again",
	"data_session_credentials.user_id":        "deleted with the sessions",
	"data_credential_issues.user_id":          "moved",
	"privacy_exports.subject_id":              "deleted: the bundle is half of the merged person",
	"privacy_exports.requested_by":            "deleted: the user kept asks again",
	"role_activations.user_id":                "moved",
	"group_members.user_id":                   "moved; a group both are in keeps the later end",
	"group_owners.user_id":                    "moved",
	"egress_sets.owner_id":                    "moved",
	"projects.owner_id":                       "moved",
	"project_repos.added_by":                  "kept",
	"project_members.user_id":                 "moved, once per project; dropped from projects the kept user owns",
	"project_members.added_by":                "kept",
	"barriers.owner_id":                       "moved",
	"code_quality_blocks.owner_id":            "moved",
	"pending_users.claimed_user_id":           "moved",
	"pending_users.invited_by":                "kept",
	"ai_policy_acks.user_id":                  "moved, except providers the user kept already acknowledged",
	"barrier_crossings.user_id":               "moved",
	"barrier_crossings.approved_by":           "kept",
	"barrier_events.actor_id":                 "moved",
	"barrier_events.other_id":                 "moved",
	"secrets_catalog.owner_user_id":           "moved",
	"user_overrides.user_id":                  "moved; refused when both have one",
	"access_requests.user_id":                 "moved; a pending one both have for a field is withdrawn",
	"grants.user_id":                          "moved",
	"data_access_requests.user_id":            "moved; a pending one both have for a source is withdrawn",
	"data_access_requests.manager_id":         "moved; a pending one that would be decided by its own requester is withdrawn",
	"data_access_grants.user_id":              "moved",
	"notifications.user_id":                   "moved",
	"notification_mutes.user_id":              "moved",
	"users.manager_user_id":                   "moved",
	"users.merged_into":                       "moved, so earlier merges point at the user kept",
	"user_data_keys.user_id":                  "kept: it reads the merged user's audit records",
	"break_glass.user_id":                     "refused",
	"installation.owner_id":                   "kept: a home has one person, so nobody to merge with",
	"settings.updated_by":                     "kept: who did it stays in the history",
	"setting_ceilings.updated_by":             "kept",
	"user_overrides.updated_by":               "kept",
	"group_quotas.updated_by":                 "kept",
	"scim_tokens.created_by":                  "kept",
	"usage_rates.created_by":                  "kept",
	"group_budgets.updated_by":                "kept",
	"role_assignments.created_by":             "kept",
	"group_members.added_by":                  "kept",
	"access_requests.decided_by":              "kept",
	"grants.granted_by":                       "kept",
	"data_access_requests.owner_decided_by":   "kept",
	"data_access_requests.manager_decided_by": "kept",
	"data_access_grants.revoked_by":           "kept",
	"runtimes.published_by":                   "kept",
	"status_overrides.set_by":                 "kept",
	"status_incidents.created_by":             "kept",
	"status_incident_updates.created_by":      "kept",
	"ops_freezes.created_by":                  "kept",
	"ops_freezes.lifted_by":                   "kept",
	"ops_stops.created_by":                    "kept",
	// The same person's changes, so they stay theirs: approving one of them
	// is still refused to the kept account.
	"change_requests.author_id":   "moved",
	"budget_topups.requested_by":  "moved",
	"budget_topups.decided_by":    "kept",
	"change_requests.decided_by":  "kept",
	"change_requests.reviewed_by": "kept",
	"object_versions.applied_by":  "kept: versions are immutable",
	// Access reviews follow the access to the user kept; one they would now
	// review themselves goes to the helpdesk.
	"access_review_items.user_id":        "moved; dropped where the kept user has the same item",
	"access_review_items.reviewer_id":    "moved; the helpdesk's where it would be the user's own",
	"access_review_items.decided_by":     "kept",
	"access_review_campaigns.created_by": "kept",
	"config_exports.created_by":          "kept: who made a bundle stays in the record",
	"config_imports.created_by":          "kept: who uploaded a bundle stays in the record",
	"repo_template_archives.uploaded_by": "kept: who uploaded a starter stays in the record",
	"igloo_definitions.owner_id":         "moved, except names the user kept already has",
	"igloo_definitions.created_by":       "kept",
	"restore_drills.requested_by":        "kept: who asked for a drill stays in the record",
	"agent_rollouts.started_by":          "kept",
	"feature_flags.updated_by":           "kept",
	// Learning and search (spec §29): a pass is never lost to a merge.
	"tutorial_progress.user_id":          "moved; where both have a tutorial, the one passed is kept, else the kept user's",
	"onboarding_progress.user_id":        "deleted: the kept user's own onboarding stands",
	"search_index.owner_id":              "kept current by the search triggers as igloos and sites move",
	"search_recent.user_id":              "deleted: recent results refill with use",
	"search_pins.user_id":                "deleted: pins point at what the merged user could see",
	"training_due.user_id":               "deleted: retake dates are set again from the passes kept",
	"transfer_offers.from_user_id":       "moved; an offer between the two is deleted",
	"transfer_offers.to_user_id":         "moved; an offer between the two is deleted",
	"transfer_offers.offered_by":         "moved",
	"igloo_exports.owner_id":             "moved",
	"igloo_exports.exported_by":          "moved",
	"download_requests.requester_id":     "moved",
	"templates.author_id":                "moved",
	"template_publishes.requested_by":    "moved",
	"template_publish_groups.decided_by": "kept",
	"download_approvers.user_id":         "moved; dropped where the user kept already approves, or asked",
	"ticket_links.decider_id":            "moved",
	"problem_reports.user_id":            "moved, except a draft",
	"problem_reports.closed_by":          "kept",
	"download_decisions.approver_id":     "moved; dropped where the user kept already decided",
}

// mergeMoves runs in order with $1 the merged-away user and $2 the one kept.
// Role assignments name a user as text, so they have no foreign key.
var mergeMoves = []string{
	"DELETE FROM sessions WHERE user_id = $1",
	"DELETE FROM cli_tokens WHERE user_id = $1",
	"DELETE FROM device_codes WHERE user_id = $1",
	"DELETE FROM assistant_codes WHERE user_id = $1",
	"DELETE FROM ssh_keys WHERE user_id = $1",
	"UPDATE tunnels SET user_id = $2 WHERE user_id = $1",
	"UPDATE desktop_sessions SET owner_id = $2 WHERE owner_id = $1",
	"UPDATE desktop_sessions SET user_id = $2 WHERE user_id = $1",
	"UPDATE user_settings_sync SET user_id = $2 WHERE user_id = $1 AND NOT EXISTS (SELECT 1 FROM user_settings_sync k WHERE k.user_id = $2)",
	"DELETE FROM user_settings_sync WHERE user_id = $1",
	"UPDATE user_dotfiles SET user_id = $2 WHERE user_id = $1 AND NOT EXISTS (SELECT 1 FROM user_dotfiles k WHERE k.user_id = $2)",
	"DELETE FROM user_dotfiles WHERE user_id = $1",
	"DELETE FROM privacy_exports WHERE $1 IN (subject_id, requested_by)",
	"DELETE FROM command_export_requests WHERE $1 IN (subject_id, requested_by)",
	"DELETE FROM idempotency_keys WHERE user_id = $1",
	"UPDATE identities SET user_id = $2 WHERE user_id = $1",
	"INSERT INTO ado_push_links (user_id, subject, refresh_token, linked_at, manage) SELECT $2, subject, refresh_token, linked_at, manage FROM ado_push_links WHERE user_id = $1 ON CONFLICT DO NOTHING",
	"DELETE FROM ado_push_links WHERE user_id = $1",
	"DELETE FROM shares s USING igloos i WHERE i.id = s.igloo_id AND i.owner_id = $1 AND s.grantee_user_id = $2",
	"DELETE FROM collab_participants p USING collab_sessions c, igloos i WHERE c.id = p.session_id AND i.id = c.igloo_id AND i.owner_id = $1 AND p.user_id = $2",
	"UPDATE igloos SET owner_id = $2 WHERE owner_id = $1",
	"DELETE FROM transfer_offers WHERE from_user_id IN ($1, $2) AND to_user_id IN ($1, $2)",
	"UPDATE transfer_offers SET from_user_id = $2 WHERE from_user_id = $1",
	"UPDATE transfer_offers SET to_user_id = $2 WHERE to_user_id = $1",
	"UPDATE transfer_offers SET offered_by = $2 WHERE offered_by = $1",
	"UPDATE igloo_exports SET owner_id = $2 WHERE owner_id = $1",
	"UPDATE igloo_exports SET exported_by = $2 WHERE exported_by = $1",
	"UPDATE templates SET author_id = $2 WHERE author_id = $1",
	"UPDATE template_publishes SET requested_by = $2 WHERE requested_by = $1",
	"UPDATE ticket_links SET decider_id = $2 WHERE decider_id = $1",
	"DELETE FROM problem_reports WHERE user_id = $1 AND status = 'draft'",
	"UPDATE problem_reports SET user_id = $2 WHERE user_id = $1",
	"UPDATE jobs SET owner_id = $2 WHERE owner_id = $1",
	"UPDATE job_runs SET owner_id = $2 WHERE owner_id = $1",
	"UPDATE command_events SET user_id = $2 WHERE user_id = $1",
	"UPDATE alerts SET user_id = $2 WHERE user_id = $1",
	"UPDATE alerts SET assignee_id = CASE WHEN user_id = $2 THEN NULL ELSE $2 END WHERE assignee_id IN ($1, $2)",
	"UPDATE sign_in_events SET user_id = $2 WHERE user_id = $1",
	"INSERT INTO active_hours (user_id, hour) SELECT $2, hour FROM active_hours WHERE user_id = $1 ON CONFLICT DO NOTHING",
	"DELETE FROM active_hours WHERE user_id = $1",
	"UPDATE sites SET owner_id = $2 WHERE owner_id = $1",
	// Connection counts and metering name a user with no foreign key: they
	// outlive one.
	"UPDATE egress_usage SET user_id = $2 WHERE user_id = $1",
	"UPDATE egress_decisions SET user_id = $2 WHERE user_id = $1",
	"UPDATE data_usage SET user_id = $2 WHERE user_id = $1",
	"UPDATE usage_samples SET user_id = $2 WHERE user_id = $1",
	"UPDATE usage_hourly SET user_id = $2 WHERE user_id = $1",
	`INSERT INTO egress_usage_hours AS u (igloo_id, user_id, host, hour, connections, bytes_up, bytes_down)
	 SELECT igloo_id, $2, host, hour, connections, bytes_up, bytes_down FROM egress_usage_hours WHERE user_id = $1
	 ON CONFLICT (igloo_id, user_id, host, hour) DO UPDATE SET connections = u.connections + excluded.connections,
	     bytes_up = u.bytes_up + excluded.bytes_up, bytes_down = u.bytes_down + excluded.bytes_down`,
	"DELETE FROM egress_usage_hours WHERE user_id = $1",
	"UPDATE download_requests SET requester_id = $2 WHERE requester_id = $1",
	`UPDATE download_approvers a SET user_id = $2 WHERE user_id = $1
	 AND NOT EXISTS (SELECT 1 FROM download_approvers k WHERE k.request_id = a.request_id AND k.user_id = $2)
	 AND NOT EXISTS (SELECT 1 FROM download_requests r WHERE r.id = a.request_id AND r.requester_id = $2)`,
	"DELETE FROM download_approvers WHERE user_id = $1",
	`UPDATE download_decisions d SET approver_id = $2 WHERE approver_id = $1
	 AND NOT EXISTS (SELECT 1 FROM download_decisions k WHERE k.request_id = d.request_id AND k.approver_id = $2)`,
	"DELETE FROM download_decisions WHERE approver_id = $1",
	`UPDATE site_viewers v SET user_id = $2 WHERE user_id = $1
	 AND NOT EXISTS (SELECT 1 FROM site_viewers k WHERE k.site_id = v.site_id AND k.user_id = $2)`,
	"DELETE FROM site_viewers WHERE user_id = $1",
	`UPDATE shares s SET grantee_user_id = $2 WHERE grantee_user_id = $1
	 AND NOT EXISTS (SELECT 1 FROM shares k WHERE k.igloo_id = s.igloo_id AND k.grantee_user_id = $2)
	 AND NOT EXISTS (SELECT 1 FROM igloos i WHERE i.id = s.igloo_id AND i.owner_id = $2)`,
	"DELETE FROM shares WHERE grantee_user_id = $1",
	"UPDATE shares SET created_by = $2 WHERE created_by = $1",
	"DELETE FROM support_sessions WHERE user_id = $1",
	"DELETE FROM collab_participants WHERE user_id = $1",
	"DELETE FROM collab_requests WHERE user_id = $1 OR requester_id = $1 AND user_id = $2",
	"UPDATE collab_requests SET requester_id = $2 WHERE requester_id = $1",
	"UPDATE command_events SET session_user_id = $2 WHERE session_user_id = $1",
	"DELETE FROM igloo_presets p WHERE p.user_id = $1 AND EXISTS (SELECT 1 FROM igloo_presets k WHERE k.user_id = $2 AND k.name = p.name)",
	"UPDATE igloo_presets SET user_id = $2 WHERE user_id = $1",
	"DELETE FROM igloo_definitions d WHERE d.owner_id = $1 AND EXISTS (SELECT 1 FROM igloo_definitions k WHERE k.owner_id = $2 AND k.name = d.name)",
	"UPDATE igloo_definitions SET owner_id = $2 WHERE owner_id = $1",
	`DELETE FROM tutorial_progress k WHERE k.user_id = $2 AND k.passed_at IS NULL
	   AND EXISTS (SELECT 1 FROM tutorial_progress p WHERE p.user_id = $1 AND p.tutorial_id = k.tutorial_id AND p.passed_at IS NOT NULL)`,
	"DELETE FROM tutorial_progress p WHERE p.user_id = $1 AND EXISTS (SELECT 1 FROM tutorial_progress k WHERE k.user_id = $2 AND k.tutorial_id = p.tutorial_id)",
	"UPDATE tutorial_progress SET user_id = $2 WHERE user_id = $1",
	"DELETE FROM onboarding_progress WHERE user_id = $1",
	"DELETE FROM training_due WHERE user_id = $1",
	"DELETE FROM search_recent WHERE user_id = $1",
	"DELETE FROM search_pins WHERE user_id = $1",
	"DELETE FROM personal_secrets p WHERE p.user_id = $1 AND EXISTS (SELECT 1 FROM personal_secrets k WHERE k.user_id = $2 AND k.name = p.name)",
	"UPDATE personal_secrets SET user_id = $2 WHERE user_id = $1",
	"DELETE FROM data_credentials WHERE user_id = $1",
	"UPDATE data_credential_issues SET user_id = $2 WHERE user_id = $1",
	"UPDATE role_assignments SET principal_id = $2::text WHERE principal_type = 'user' AND principal_id = $1::text",
	// Data source owners are an array of user ids, so no foreign key lists them.
	"UPDATE data_sources SET owner_user_ids = ARRAY(SELECT DISTINCT unnest(array_replace(owner_user_ids, $1::uuid, $2::uuid))) WHERE $1::uuid = ANY(owner_user_ids)",
	"UPDATE role_activations SET user_id = $2 WHERE user_id = $1",
	"UPDATE change_requests SET author_id = $2 WHERE author_id = $1",
	"UPDATE budget_topups SET requested_by = $2 WHERE requested_by = $1",
	"UPDATE access_review_items SET subject_id = $2::text WHERE subject_type = 'override' AND subject_id = $1::text",
	`DELETE FROM access_review_items i WHERE i.user_id = $1 AND EXISTS (SELECT 1 FROM access_review_items k
	 WHERE k.user_id = $2 AND k.campaign_id = i.campaign_id AND k.subject_type = i.subject_type AND k.subject_id = i.subject_id)`,
	"UPDATE access_review_items SET user_id = $2 WHERE user_id = $1",
	`UPDATE access_review_items SET reviewer_id = CASE WHEN user_id = $2 THEN NULL ELSE $2 END,
	     reviewer_pool = CASE WHEN user_id = $2 THEN 'access_requests.decide' ELSE reviewer_pool END
	 WHERE reviewer_id = $1 OR reviewer_id = $2 AND user_id = $2`,
	`INSERT INTO group_members (group_id, user_id, expires_at, added_by, added_at)
	 SELECT group_id, $2, expires_at, added_by, added_at FROM group_members WHERE user_id = $1
	 ON CONFLICT (group_id, user_id) DO UPDATE SET expires_at = CASE
	     WHEN group_members.expires_at IS NULL OR EXCLUDED.expires_at IS NULL THEN NULL
	     ELSE greatest(group_members.expires_at, EXCLUDED.expires_at) END`,
	"DELETE FROM group_members WHERE user_id = $1",
	"INSERT INTO group_owners (group_id, user_id) SELECT group_id, $2 FROM group_owners WHERE user_id = $1 ON CONFLICT DO NOTHING",
	"DELETE FROM group_owners WHERE user_id = $1",
	"UPDATE egress_sets SET owner_id = $2 WHERE owner_id = $1",
	"UPDATE projects SET owner_id = $2 WHERE owner_id = $1",
	`UPDATE project_members m SET user_id = $2 WHERE m.user_id = $1
	 AND NOT EXISTS (SELECT 1 FROM project_members k WHERE k.project_id = m.project_id AND k.user_id = $2)`,
	"DELETE FROM project_members WHERE user_id = $1",
	"DELETE FROM project_members m USING projects p WHERE p.id = m.project_id AND m.user_id = p.owner_id AND p.owner_id IN ($1, $2)",
	"UPDATE barriers SET owner_id = $2 WHERE owner_id = $1",
	"UPDATE code_quality_blocks SET owner_id = $2 WHERE owner_id = $1",
	"UPDATE pending_users SET claimed_user_id = $2 WHERE claimed_user_id = $1",
	"INSERT INTO ai_policy_acks (user_id, provider_id, text, acknowledged_at) SELECT $2, provider_id, text, acknowledged_at FROM ai_policy_acks WHERE user_id = $1 ON CONFLICT DO NOTHING",
	"DELETE FROM ai_policy_acks WHERE user_id = $1",
	"UPDATE barrier_crossings SET user_id = $2 WHERE user_id = $1",
	"UPDATE barrier_events SET actor_id = $2 WHERE actor_id = $1",
	"UPDATE barrier_events SET other_id = $2 WHERE other_id = $1",
	"UPDATE secrets_catalog SET owner_user_id = $2 WHERE owner_user_id = $1",
	"UPDATE user_overrides SET user_id = $2 WHERE user_id = $1",
	`UPDATE access_requests r SET status = 'withdrawn', decided_at = now()
	 WHERE r.user_id = $1 AND r.status = 'pending'
	   AND EXISTS (SELECT 1 FROM access_requests k WHERE k.user_id = $2 AND k.status = 'pending' AND k.field = r.field)`,
	"UPDATE access_requests SET user_id = $2 WHERE user_id = $1",
	"UPDATE grants SET user_id = $2 WHERE user_id = $1",
	`UPDATE data_access_requests r SET status = 'withdrawn', decided_at = now()
	 WHERE r.user_id = $1 AND r.status = 'pending'
	   AND EXISTS (SELECT 1 FROM data_access_requests k WHERE k.user_id = $2 AND k.status = 'pending' AND k.source_id = r.source_id)`,
	"UPDATE data_access_requests SET user_id = $2 WHERE user_id = $1",
	"UPDATE data_access_requests SET status = 'withdrawn', decided_at = now() WHERE manager_id = $1 AND user_id = $2 AND status = 'pending'",
	"UPDATE data_access_requests SET manager_id = $2 WHERE manager_id = $1",
	"UPDATE data_access_grants SET user_id = $2 WHERE user_id = $1",
	"UPDATE notifications SET user_id = $2 WHERE user_id = $1",
	"INSERT INTO notification_mutes (user_id, kind) SELECT $2, kind FROM notification_mutes WHERE user_id = $1 ON CONFLICT DO NOTHING",
	"DELETE FROM notification_mutes WHERE user_id = $1",
	"UPDATE users SET manager_user_id = $2 WHERE manager_user_id = $1 AND id <> $2",
	"UPDATE users SET manager_user_id = NULL WHERE id = $2 AND manager_user_id = $1",
	"UPDATE users SET merged_into = $2 WHERE merged_into = $1",
	"UPDATE users SET status = 'suspended', suspended_reason = 'merged', suspended_at = now(), merged_into = $2 WHERE id = $1",
}

// Merge moves everything of the user from into the user into, on behalf of
// actorID, and leaves from suspended and pointing at into (spec §4). It
// refuses a merge that would lose something: two accounts of one provider,
// an override on each, the break-glass account.
//
// The admin minimum needs no check here: roles come with an account
// at the company sign-in, and two users who both have one cannot be merged.
func (s *Service) Merge(ctx context.Context, actorID, from, into string) ([]Rename, error) {
	var fromID, intoID pgtype.UUID
	if fromID.Scan(from) != nil || intoID.Scan(into) != nil {
		return nil, errNoPerson
	}
	if from == into {
		return nil, &Problem{"conflict", "Choose two different people."}
	}
	if actorID == from {
		return nil, &Problem{"conflict", "You cannot merge yourself into someone else. Ask another admin."}
	}
	if actorID == into {
		return nil, &Problem{"conflict", "You cannot merge someone into yourself. Ask another admin."}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("roles: merge: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	if err := mergeable(ctx, tx, fromID, intoID); err != nil {
		return nil, err
	}
	renamed, err := renameClashes(ctx, tx, fromID, intoID)
	if err != nil {
		return nil, err
	}
	for _, sql := range mergeMoves {
		args := []any{fromID, intoID}
		if !strings.Contains(sql, "$2") {
			args = args[:1]
		}
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			return nil, fmt.Errorf("roles: merge: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("roles: merge: %w", err)
	}
	return renamed, nil
}

// mergeable locks both users and refuses what Merge must not do.
func mergeable(ctx context.Context, tx pgx.Tx, from, into pgtype.UUID) error {
	rows, err := tx.Query(ctx, "SELECT id, coalesce(suspended_reason, '') FROM users WHERE id IN ($1, $2) ORDER BY id FOR UPDATE", from, into)
	if err != nil {
		return fmt.Errorf("roles: merge: %w", err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		ID     pgtype.UUID
		Reason string
	}])
	if err != nil {
		return fmt.Errorf("roles: merge: %w", err)
	}
	if len(found) != 2 {
		return errNoPerson
	}
	for _, u := range found {
		if u.Reason == "merged" {
			return &Problem{"conflict", "One of them was already merged into someone else. Merge with that person instead."}
		}
	}
	q := store.New(tx)
	for _, id := range []pgtype.UUID{from, into} {
		glass, err := q.IsBreakGlassUser(ctx, id)
		if err != nil {
			return fmt.Errorf("roles: merge: %w", err)
		}
		if glass {
			return &Problem{"conflict", "The break-glass account cannot be merged."}
		}
	}
	var provider string
	err = tx.QueryRow(ctx, `SELECT a.provider FROM identities a JOIN identities b ON a.provider = b.provider
		WHERE a.user_id = $1 AND b.user_id = $2 LIMIT 1`, from, into).Scan(&provider)
	switch {
	case err == nil:
		return &Problem{"conflict", "Both have a " + providerName(provider) + " account, and a person has one of each at most. Unlink one first."}
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("roles: merge: %w", err)
	}
	var overrides int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM user_overrides WHERE user_id IN ($1, $2)", from, into).Scan(&overrides); err != nil {
		return fmt.Errorf("roles: merge: %w", err)
	}
	if overrides == 2 {
		return &Problem{"conflict", "Both have a user override. Remove one first, so nothing is dropped without anyone deciding."}
	}
	return nil
}

func providerName(p string) string {
	if p == "github" {
		return "GitHub"
	}
	return "Microsoft"
}

// renameClashes gives each igloo of from whose name into already uses the
// first free name with a -2, -3, … ending, as igloo names are unique per owner.
func renameClashes(ctx context.Context, tx pgx.Tx, from, into pgtype.UUID) ([]Rename, error) {
	rows, err := tx.Query(ctx, "SELECT owner_id = $1, id, name FROM igloos WHERE owner_id IN ($1, $2) ORDER BY name FOR UPDATE", from, into)
	if err != nil {
		return nil, fmt.Errorf("roles: merge: %w", err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		Moving bool
		ID     pgtype.UUID
		Name   string
	}])
	if err != nil {
		return nil, fmt.Errorf("roles: merge: %w", err)
	}
	taken := map[string]bool{}
	for _, ig := range all {
		taken[ig.Name] = true // both owners' names, so a new name clashes with neither
	}
	kept := map[string]bool{}
	for _, ig := range all {
		if !ig.Moving {
			kept[ig.Name] = true
		}
	}
	var renamed []Rename
	for _, ig := range all {
		if !ig.Moving || !kept[ig.Name] {
			continue
		}
		name := ig.Name
		for n := 2; taken[name]; n++ {
			suffix := "-" + strconv.Itoa(n)
			name = ig.Name[:min(len(ig.Name), 64-len(suffix))] + suffix
		}
		taken[name] = true
		if _, err := tx.Exec(ctx, "UPDATE igloos SET name = $2 WHERE id = $1", ig.ID, name); err != nil {
			return nil, fmt.Errorf("roles: merge: %w", err)
		}
		renamed = append(renamed, Rename{From: ig.Name, To: name})
	}
	return renamed, nil
}
