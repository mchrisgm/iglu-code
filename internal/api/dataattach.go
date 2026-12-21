package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
)

// displayZone is IGLU_DISPLAY_TZ, which hours windows are read in; UTC when
// it is unset or unknown.
func (s *Server) displayZone() *time.Location {
	var name string
	if s.settings.Decode("system.display_tz", &name) != nil {
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// dataUse is everything an attachment check needs about a person and an
// igloo: their options and grants, and the igloo's settings as conditions.
type dataUse struct {
	view  dataView
	ig    datasources.Igloo
	owner string
	igloo string // empty for an igloo still being made
}

func (s *Server) dataUseOf(ctx context.Context, owner, iglooID, template string, settings map[string]json.RawMessage) (dataUse, error) {
	v, err := s.dataViewOf(ctx, owner)
	if err != nil {
		return dataUse{}, err
	}
	ig := datasources.Igloo{Template: template, Now: time.Now().In(s.displayZone())}
	_ = json.Unmarshal(settings["network.network_mode"], &ig.NetworkMode)
	_ = json.Unmarshal(settings["features.file_download"], &ig.FileDownload)
	var cmdAudit string
	_ = json.Unmarshal(settings["audit.command_audit"], &cmdAudit)
	ig.CommandAudit = cmdAudit == "commands"
	// shortcut: no hosted sites (row 24) or tutorials (§29.3) yet, so their
	// conditions see none; read them here when those rows land.
	return dataUse{view: v, ig: ig, owner: owner, igloo: iglooID}, nil
}

// choose checks one source for the igloo, counting the owner's other igloos
// that have it for max_attached_igloos.
func (s *Server) choose(ctx context.Context, u dataUse, slug, mode string) (datasources.Source, datasources.Use, *datasources.Refusal, error) {
	i := slices.IndexFunc(u.view.sources, func(x datasources.Source) bool { return x.Slug == slug && x.Enabled })
	if i < 0 {
		return datasources.Source{}, datasources.Use{}, &datasources.Refusal{Code: "not_found"}, nil
	}
	src := u.view.sources[i]
	ig := u.ig
	var err error
	if ig.Attached, err = s.dataAccess.AttachedElsewhere(ctx, src, u.owner, cmpOr(u.igloo, "00000000-0000-0000-0000-000000000000")); err != nil {
		return src, datasources.Use{}, nil, err
	}
	var grants []datasources.Grant
	if g, ok := u.view.grants[slug]; ok {
		grants = append(grants, g)
	}
	use, no := datasources.Choose(src, mode, u.view.options[slug], grants, datasources.GuardrailsFrom(s.settings.Decode), ig)
	return src, use, no, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func dataChoiceRefused(no *datasources.Refusal) refused {
	switch no.Code {
	case "not_found":
		return dataRefused(http.StatusNotFound, "not_found", "There is no such data source.", "source")
	case "blocked":
		r := dataRefused(http.StatusConflict, "blocked", strings.Join(no.Unmet, ". ")+".", "source")
		r.details["unmet"] = no.Unmet
		return r
	}
	return dataRefused(http.StatusUnprocessableEntity, "not_entitled", "No rule or grant lets you use this source at that mode. Ask for access first.", "mode")
}

// ListIglooData lists the igloo's attachments, each checked again now.
func (s *Server) ListIglooData(ctx context.Context, request ListIglooDataRequestObject) (ListIglooDataResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListIglooData401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return dataRefused(http.StatusNotFound, "not_found", "There is no such igloo.", ""), nil
	}
	owner := ig.OwnerID.String()
	var settings map[string]json.RawMessage
	_ = json.Unmarshal(ig.SettingsJson, &settings)
	u, err := s.dataUseOf(ctx, owner, ig.ID.String(), ig.TemplateID, settings)
	if err != nil {
		return nil, err
	}
	attached, err := s.dataAccess.Attachments(ctx, ig.ID.String())
	if err != nil {
		return nil, err
	}
	out := make([]IglooDataAttachment, 0, len(attached))
	for _, at := range attached {
		src, use, no, err := s.choose(ctx, u, at.Source, at.Mode)
		if err != nil {
			return nil, err
		}
		row := attachmentRow(src, at, use, no)
		out = append(out, row)
	}
	pending, err := s.dataAccess.PendingFor(ctx, owner, ig.ID.String())
	if err != nil {
		return nil, err
	}
	reqs, err := s.dataRequests(ctx, pending)
	if err != nil {
		return nil, err
	}
	return ListIglooData200JSONResponse{Attachments: out, Pending: reqs}, nil
}

// attachmentRow is at as checked now: still standing on a rule or grant, or
// blocked, outside its hours, or expired.
func attachmentRow(src datasources.Source, at datasources.Attachment, use datasources.Use, no *datasources.Refusal) IglooDataAttachment {
	row := IglooDataAttachment{Source: at.Source, Name: cmpOr(src.Name, at.Source), Type: DataSourceType(src.Type), Environment: src.Environment,
		Mode: IglooDataAttachmentMode(at.Mode), AuthMode: DataAuthMode(at.AuthMode), Via: "rule", Status: "attached", AttachedAt: at.AttachedAt}
	switch {
	case no == nil:
		row.AuthMode = DataAuthMode(use.AuthMode)
		if use.Grant != nil {
			row.Via, row.ExpiresAt = "request", &use.Grant.ExpiresAt
			if use.Grant.Rule == nil {
				row.Via = "owner_grant"
			}
		}
	case no.Code == "blocked" && !slices.ContainsFunc(no.Unmet, func(r string) bool { return !strings.HasPrefix(r, "Only during ") }):
		row.Status, row.Reason = "outside_hours", strings.Join(no.Unmet, ". ")+"."
	case no.Code == "blocked":
		row.Status, row.Reason = "blocked", strings.Join(no.Unmet, ". ")+"."
	case no.Code == "not_found":
		row.Status, row.Reason = "expired", "This source is disabled or no longer in the catalogue."
	default:
		row.Status, row.Reason = "expired", "Your access to this source has ended. Ask for it again."
	}
	if r := cmpRule(use, at); r != nil {
		row.Rule = &DataRuleOrigin{Policy: r.Policy, Version: r.Version, PolicyId: optional(r.PolicyID), Group: optional(r.Group)}
	}
	return row
}

func cmpRule(use datasources.Use, at datasources.Attachment) *datasources.Origin {
	switch {
	case use.Rule != nil:
		return use.Rule
	case use.Grant != nil:
		return use.Grant.Rule
	}
	return at.Rule
}

// AttachIglooData attaches a source to the owner's igloo.
func (s *Server) AttachIglooData(ctx context.Context, request AttachIglooDataRequestObject) (AttachIglooDataResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return AttachIglooData401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return dataRefused(http.StatusNotFound, "not_found", "There is no such igloo.", ""), nil
	}
	if ig.OwnerID.String() != session.UserID {
		return dataRefused(http.StatusForbidden, "forbidden", "Only the igloo's owner attaches data to it.", ""), nil
	}
	var settings map[string]json.RawMessage
	_ = json.Unmarshal(ig.SettingsJson, &settings)
	u, err := s.dataUseOf(ctx, session.UserID, ig.ID.String(), ig.TemplateID, settings)
	if err != nil {
		return nil, err
	}
	at, err := s.attach(ctx, u, request.Body.Source, string(request.Body.Mode))
	var no refusedErr
	if errors.As(err, &no) {
		return no.refused, nil
	}
	if err != nil {
		return nil, err
	}
	return AttachIglooData201JSONResponse(at), nil
}

// refusedErr carries a refusal out of attach.
type refusedErr struct{ refused }

func (refusedErr) Error() string { return "refused" }

// attach checks and attaches one source, and audits it.
func (s *Server) attach(ctx context.Context, u dataUse, slug, mode string) (IglooDataAttachment, error) {
	src, use, no, err := s.choose(ctx, u, slug, mode)
	if err != nil {
		return IglooDataAttachment{}, err
	}
	if no != nil {
		return IglooDataAttachment{}, refusedErr{dataChoiceRefused(no)}
	}
	at, err := s.dataAccess.Attach(ctx, u.igloo, src, use)
	if err != nil {
		return IglooDataAttachment{}, err
	}
	details := map[string]any{"source": src.Slug, "mode": use.Mode, "auth_mode": use.AuthMode}
	if use.Grant != nil {
		details["grant_id"] = use.Grant.ID
	} else if use.Rule != nil {
		details["rule"] = use.Rule
	}
	s.record(ctx, audit.Event{Action: "data.attach", TargetType: "igloo", TargetID: u.igloo, Outcome: audit.Success, Details: details})
	return attachmentRow(src, at, use, nil), nil
}

// DetachIglooData takes a source off an igloo.
func (s *Server) DetachIglooData(ctx context.Context, request DetachIglooDataRequestObject) (DetachIglooDataResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return DetachIglooData401JSONResponse{unauthenticated}, nil
	}
	ig, see, may, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return dataRefused(http.StatusNotFound, "not_found", "There is no such igloo.", ""), nil
	}
	if !may {
		return dataRefused(http.StatusForbidden, "forbidden", "Only the igloo's owner and admins who control it detach data.", ""), nil
	}
	src, err := s.dataSources.Get(ctx, request.Source)
	if isNotFound(err) {
		return noSuchSource, nil
	}
	if err != nil {
		return nil, err
	}
	err = s.dataAccess.Detach(ctx, ig.ID.String(), src)
	if isNotFound(err) {
		return dataRefused(http.StatusNotFound, "not_found", "That source is not attached to this igloo.", ""), nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "data.detach", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success, Details: map[string]any{"source": src.Slug}})
	return DetachIglooData204Response{}, nil
}

func (r refused) VisitListIglooDataResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitAttachIglooDataResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDetachIglooDataResponse(w http.ResponseWriter) error { return r.write(w) }
