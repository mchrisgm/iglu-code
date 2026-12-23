package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// TemplateVersion is one built version of a template with the igloos on it.
type TemplateVersion = store.TemplateVersionsRow

// TemplateVersions lists every version of every template, newest build first
// within a template (spec §12.7).
func (s *Service) TemplateVersions(ctx context.Context) ([]TemplateVersion, error) {
	rows, err := store.New(store.Route(s.pool)).TemplateVersions(ctx) // inside a change request's transaction too
	if err != nil {
		return nil, fmt.Errorf("igloos: template versions: %w", err)
	}
	return rows, nil
}

// SetTemplateStatus marks a version current, deprecated or blocked and says
// what it was. The reconcile loop warns the owners of igloos on a blocked
// version and stops them after the grace period (D-130). The team templates made
// of a blocked version become deprecated (spec §12.16).
func (s *Service) SetTemplateStatus(ctx context.Context, id, version, status string) (was string, err error) {
	if !slices.Contains([]string{"current", "deprecated", "blocked"}, status) {
		return "", &Refusal{Code: "invalid", Message: "A template version is current, deprecated or blocked."}
	}
	if status == "current" {
		base, err := store.New(store.Route(s.pool)).TemplateBase(ctx, store.TemplateBaseParams{ID: id, Version: version})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("igloos: set template status: %w", err)
		}
		if err == nil && base.ID != id && base.Status == "blocked" { // a team template's (spec §12.16)
			return "", &Refusal{Code: "template_blocked", Message: "It came from " + base.Name + " " + base.Version + ", which is blocked. Publish a new version from a current one instead."}
		}
	}
	was, err = store.New(store.Route(s.pool)).SetTemplateStatus(ctx, store.SetTemplateStatusParams{ID: id, Version: version, Status: status})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", &Refusal{Code: "not_found", Message: "There is no version " + version + " of template " + id + "."}
	}
	if err != nil {
		return "", fmt.Errorf("igloos: set template status: %w", err)
	}
	if status == "blocked" {
		if err := s.deprecateDerived(ctx, id, version); err != nil {
			return "", fmt.Errorf("igloos: deprecate team templates: %w", err)
		}
	}
	return was, nil
}

// TemplateNote is what the Dashboard says about the template version an
// igloo was built from (spec §12.7): the newer current version it could
// move to, and, when its version is blocked, when it will be stopped.
type TemplateNote struct {
	Update       string
	Deprecated   bool
	BlockedUntil time.Time
	// Scan is the newest scan of the version; zero when never scanned.
	Scan *ScanSummary
}

// TemplateNotes reads every template version once and answers for any
// igloo's template and version.
func (s *Service) TemplateNotes(ctx context.Context) (func(template, version string) TemplateNote, error) {
	versions, err := s.TemplateVersions(ctx)
	if err != nil {
		return nil, err
	}
	notes := map[[2]string]TemplateNote{}
	newest := map[string]string{} // the newest current version of each template seen so far
	// Newest build first, so a current version seen before v was built after it.
	for _, v := range versions {
		n := TemplateNote{Update: newest[v.ID], Deprecated: v.Status == "deprecated"}
		var scan ScanSummary
		// A summary that cannot be read is shown as no scan; the import wrote it.
		if v.ScannedAt.Valid && json.Unmarshal(v.VulnSummaryJson, &scan) == nil {
			n.Scan = &scan
		}
		if v.Status == "blocked" && v.BlockedAt.Valid {
			n.BlockedUntil = s.graceEnd(v.BlockedAt.Time)
		}
		notes[[2]string{v.ID, v.Version}] = n
		if v.Status == "current" && newest[v.ID] == "" {
			newest[v.ID] = v.Version
		}
	}
	return func(template, version string) TemplateNote { return notes[[2]string{template, version}] }, nil
}
