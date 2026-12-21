package igloos

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// DataCredential hands the igloo the credential of an attached source,
// through the data broker, and audits it: source, mode, auth mode, igloo and
// purpose, never the value (spec §8.6).
func (s *Service) DataCredential(ctx context.Context, iglooID, source, purpose string) (datasources.Issue, error) {
	if s.Data == nil {
		return datasources.Issue{}, &datasources.Problem{Code: "not_available", Message: "Data sources are not set up in this Iglu."}
	}
	ig, err := s.Get(ctx, iglooID)
	if err != nil {
		return datasources.Issue{}, err
	}
	status, err := store.New(s.pool).UserStatus(ctx, ig.OwnerID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return datasources.Issue{}, err
	}
	upn, err := store.New(s.pool).UserPrincipalName(ctx, ig.OwnerID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return datasources.Issue{}, err
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(ig.SettingsJson, &settings); err != nil {
		return datasources.Issue{}, err
	}
	r := datasources.Requester{IglooID: iglooID, Owner: ig.OwnerID.String(), OwnerUPN: upn, Template: ig.TemplateID, Status: ig.Status,
		OwnerActive: status == "active", Settings: settings}
	got, err := s.Data.Issue(ctx, r, source, purpose)
	event := audit.Event{Actor: audit.Actor{UserID: r.Owner}, Action: "data_credential.issue", TargetType: "igloo", TargetID: iglooID,
		Outcome: audit.Success, Details: map[string]any{"source": source, "purpose": purpose}}
	var p *datasources.Problem
	switch {
	case errors.As(err, &p):
		event.Outcome, event.Details["reason"] = audit.Denied, p.Code
	case err != nil:
		return datasources.Issue{}, err
	default:
		event.Details["mode"], event.Details["auth_mode"] = got.Mode, got.AuthMode
	}
	if werr := s.audit.Write(ctx, event); werr != nil {
		return datasources.Issue{}, werr
	}
	return got, err
}
