package audit

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// adminActions matches the actions that are done as an admin. Signing in,
// switching a role on and work on one's own igloos and projects are not.
// A new admin action belongs here.
const adminActions = `^(user|group|policy|override|settings|setup|status|ops|cluster|runtime|template|naming_rule|branch_protection_profile|repo_location|repo_template|` +
	`ca_bundle|egress_set|package_registry|package_profile|secret_catalog|code_quality_profile|dlp_pattern|anomaly_rule|ai_provider|ticket_integration|ticket_mapping|data_source|data_grant|` +
	`pending_user|break_glass|change_request|access_review|config|audit|alert\.(acknowledge|assign|resolve|false_positive)|tutorial\.(create|change|delete|image_upload)|role\.(create|change|delete|assignment)|barrier\.(create|change|override|crossing_approve|crossing_reject|crossing_revoke|crossings_export)|` +
	`access_request\.decide|problem_report\.(view|close)|data_request\.decide|privacy\.erase\.request|data\.report|learning\.report|project\.import|` +
	`live\.open|workspace_logs\.open|support_access|site\.suspend|igloo_definition\.provision|` +
	`igloo\.(quarantine|release|legal_hold|quota_exclusion|message|file_view|forensic_export))(\.|$)`

// LastAdminActions returns, for each of people who has one, when they last
// did something as an admin.
func (l *Log) LastAdminActions(ctx context.Context, people []string) (map[string]time.Time, error) {
	ids := make([]pgtype.UUID, 0, len(people))
	for _, p := range people {
		var id pgtype.UUID
		if err := id.Scan(p); err != nil {
			return nil, fmt.Errorf("audit: last admin actions: %w", err)
		}
		ids = append(ids, id)
	}
	rows, err := store.New(l.pool).LastAdminActions(ctx, store.LastAdminActionsParams{Actors: ids, Pattern: adminActions})
	if err != nil {
		return nil, fmt.Errorf("audit: last admin actions: %w", err)
	}
	out := make(map[string]time.Time, len(rows))
	for _, r := range rows {
		out[r.ActorID.String()] = r.Ts.Time
	}
	return out, nil
}
