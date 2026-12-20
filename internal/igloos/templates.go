package igloos

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// TemplateVersion is one built version of a template with the igloos on it.
type TemplateVersion = store.TemplateVersionsRow

// TemplateVersions lists every version of every template, newest build first
// within a template (spec §12.7).
func (s *Service) TemplateVersions(ctx context.Context) ([]TemplateVersion, error) {
	rows, err := store.New(s.pool).TemplateVersions(ctx)
	if err != nil {
		return nil, fmt.Errorf("igloos: template versions: %w", err)
	}
	return rows, nil
}

// SetTemplateStatus marks a version current, deprecated or blocked and says
// what it was. The reconcile loop warns the owners of igloos on a blocked
// version and stops them after the grace period (D-130).
func (s *Service) SetTemplateStatus(ctx context.Context, id, version, status string) (was string, err error) {
	if !slices.Contains([]string{"current", "deprecated", "blocked"}, status) {
		return "", &Refusal{Code: "invalid", Message: "A template version is current, deprecated or blocked."}
	}
	was, err = store.New(s.pool).SetTemplateStatus(ctx, store.SetTemplateStatusParams{ID: id, Version: version, Status: status})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", &Refusal{Code: "not_found", Message: "There is no version " + version + " of template " + id + "."}
	}
	if err != nil {
		return "", fmt.Errorf("igloos: set template status: %w", err)
	}
	return was, nil
}
