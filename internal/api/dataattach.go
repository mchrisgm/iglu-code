package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/igloos"
)

// dataUse is everything an attachment check needs about a person and an
// igloo: their options and grants, and the igloo's settings as conditions.
type dataUse = datasources.Check

func (s *Server) dataUseOf(ctx context.Context, owner, iglooID, template string, settings map[string]json.RawMessage) (dataUse, error) {
	return s.dataCheck.For(ctx, owner, iglooID, template, settings)
}

func (s *Server) choose(ctx context.Context, u dataUse, slug, mode string) (datasources.Source, datasources.Use, *datasources.Refusal, error) {
	return s.dataCheck.Choose(ctx, u, slug, mode)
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
	case "barred":
		return dataRefused(http.StatusForbidden, "barred", datasources.BarredReason, "source")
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
	var free map[string]uint64
	for _, at := range attached {
		src, use, no, err := s.choose(ctx, u, at.Source, at.Mode)
		if err != nil {
			return nil, err
		}
		row := attachmentRow(u.Igloo.Kind, src, at, use, no)
		if (src.Type == "smb" || src.Type == "nfs") && row.Status == "attached" {
			if free == nil {
				free = s.igloos.DriveFree(ctx, ig)
			}
			if n, ok := free[at.Source]; ok {
				row.FreeBytes = new(int64(min(n, math.MaxInt64))) //nolint:gosec // G115: clamped
			}
		}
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
// blocked, outside its hours, or expired. The ways to use it on a command line
// are for the shell of a Linux igloo (kind); Windows has its own in the igloo's
// data/README.md.
func attachmentRow(kind string, src datasources.Source, at datasources.Attachment, use datasources.Use, no *datasources.Refusal) IglooDataAttachment {
	row := IglooDataAttachment{Source: at.Source, Name: cmpOr(src.Name, at.Source), Type: DataSourceType(src.Type), Environment: src.Environment,
		Mode: IglooDataAttachmentMode(at.Mode), AuthMode: DataAuthMode(at.AuthMode), Via: "rule", Status: "attached", AttachedAt: at.AttachedAt}
	if no == nil {
		row.AuthMode = DataAuthMode(use.AuthMode)
		if use.Grant != nil {
			row.Via, row.ExpiresAt = "request", &use.Grant.ExpiresAt
			if use.Grant.Rule == nil {
				row.Via = "owner_grant"
			}
		}
	}
	status, reason := datasources.StatusOf(no)
	if no == nil && at.Status == "error" { // the reconcile loop could not deliver it
		status, reason = at.Status, at.StatusReason
	}
	row.Status, row.Reason = IglooDataAttachmentStatus(status), reason
	row.Snippets = []IglooDataSnippet{}
	for _, x := range datasources.Snippets(src.Type, at.Source, string(row.AuthMode)) {
		if kind == igloos.KindWindowsVM && (x.Lang == "cli" || x.Lang == "sql") {
			continue
		}
		row.Snippets = append(row.Snippets, IglooDataSnippet{Label: x.Label, Code: x.Code})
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
	details := map[string]any{"source": src.Slug, "mode": use.Mode, "auth_mode": use.AuthMode}
	if use.Grant != nil {
		details["grant_id"] = use.Grant.ID
	} else if use.Rule != nil {
		details["rule"] = use.Rule
	}
	var row IglooDataAttachment
	err = s.recording(ctx, audit.Event{Action: "data.attach", TargetType: "igloo", TargetID: u.IglooID, Outcome: audit.Success, Details: details},
		func(ctx context.Context) error {
			at, err := s.dataAccess.Attach(ctx, u.IglooID, src, use)
			if err == nil {
				row = attachmentRow(u.Igloo.Kind, src, at, use, nil)
			}
			return err
		})
	return row, err
}

// TestIglooData tries an attached source from inside the running igloo
// (spec §8.4). The owner alone: the agent asks for the owner's credential.
func (s *Server) TestIglooData(ctx context.Context, request TestIglooDataRequestObject) (TestIglooDataResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return TestIglooData401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return dataRefused(http.StatusNotFound, "not_found", "There is no such igloo.", ""), nil
	}
	if ig.OwnerID.String() != session.UserID {
		return dataRefused(http.StatusForbidden, "forbidden", "Only the igloo's owner tests its data.", ""), nil
	}
	if ig.Status != "running" {
		return dataRefused(http.StatusConflict, "not_running", "Start the igloo to test from it.", ""), nil
	}
	var settings map[string]json.RawMessage
	_ = json.Unmarshal(ig.SettingsJson, &settings)
	u, err := s.dataUseOf(ctx, session.UserID, ig.ID.String(), ig.TemplateID, settings)
	if err != nil {
		return nil, err
	}
	attached, err := s.dataAccess.Attachments(ctx, ig.ID.String())
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(attached, func(a datasources.Attachment) bool { return a.Source == request.Source })
	if i < 0 {
		return dataRefused(http.StatusNotFound, "not_found", "That source is not attached to this igloo.", ""), nil
	}
	src, use, no, err := s.choose(ctx, u, request.Source, attached[i].Mode)
	if err != nil {
		return nil, err
	}
	if row := attachmentRow(u.Igloo.Kind, src, attached[i], use, no); row.Status != "attached" {
		return dataRefused(http.StatusConflict, "not_attached", cmpOr(row.Reason, "That source is not attached now."), ""), nil
	}
	res, err := s.igloos.TestData(ctx, ig, request.Source)
	if err != nil {
		slog.WarnContext(ctx, "a data source was not tested", "event", "data.test_failed", "igloo", ig.ID.String(), "source", request.Source, "error", err)
		res = agentapi.DataTest{Detail: "The igloo's agent did not answer. An igloo from an older template cannot test sources."}
	}
	outcome := audit.Success
	if !res.OK {
		outcome = audit.Failure
	}
	s.record(ctx, audit.Event{Action: "data.test", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: outcome,
		Details: map[string]any{"source": request.Source, "check": res.Check}})
	return TestIglooData200JSONResponse{Ok: res.OK, Check: res.Check, Detail: res.Detail, LatencyMs: res.LatencyMS}, nil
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
func (r refused) VisitTestIglooDataResponse(w http.ResponseWriter) error   { return r.write(w) }
