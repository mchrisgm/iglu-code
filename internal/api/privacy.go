package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/privacy"
)

var noPerson = ErrorJSONResponse{Error: "not_found", Message: "There is no person with that id."}

// ExportPersonalData answers a subject access request with a person's
// bundle (spec §21.1). The export is audited before it is sent.
func (s *Server) ExportPersonalData(ctx context.Context, request ExportPersonalDataRequestObject) (ExportPersonalDataResponseObject, error) {
	id := request.User.String()
	x, err := s.privacy.Collect(ctx, id, false)
	if errors.Is(err, privacy.ErrNoPerson) {
		return ExportPersonalData404JSONResponse(noPerson), nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "privacy.export", TargetType: "user", TargetID: id, Outcome: audit.Success,
		Details: map[string]any{"audit_events": len(x.AuditEvents)}})
	return zipDownload{name: "iglu-personal-data-" + id[:8] + "-" + time.Now().UTC().Format("20060102") + ".zip", export: x}, nil
}

// zipDownload writes a bundle as a zip to save.
type zipDownload struct {
	name   string
	export privacy.Export
}

func (z zipDownload) VisitExportPersonalDataResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Disposition", `attachment; filename="`+z.name+`"`)
	w.Header().Set("Content-Type", "application/zip")
	w.WriteHeader(http.StatusOK)
	return privacy.WriteZip(w, z.export)
}

func erasureOut(e privacy.Erasure) Erasure {
	out := Erasure{UserId: uuidOf(e.UserID), RequestedBy: optionalUUID(e.RequestedBy), RequestedAt: e.RequestedAt, FinishedAt: e.FinishedAt, IgloosLeft: e.IgloosLeft}
	if len(e.Certificate) > 0 {
		var cert map[string]any
		if json.Unmarshal(e.Certificate, &cert) == nil {
			out.Certificate = &cert
		}
	}
	return out
}

// CheckErasure lists what stops a person's erasure, and the erasure already
// asked for.
func (s *Server) CheckErasure(ctx context.Context, request CheckErasureRequestObject) (CheckErasureResponseObject, error) {
	id := request.User.String()
	blockers, err := s.privacy.Blockers(ctx, id)
	if err != nil {
		return nil, err
	}
	out := ErasureCheck{Blockers: blockersOut(blockers)}
	if e, found, err := s.privacy.Erasure(ctx, id); err != nil {
		return nil, err
	} else if found {
		v := erasureOut(e)
		out.Erasure = &v
	}
	return CheckErasure200JSONResponse(out), nil
}

func blockersOut(in []privacy.Blocker) []ErasureBlocker {
	out := make([]ErasureBlocker, len(in))
	for i, b := range in {
		out[i] = ErasureBlocker{Code: ErasureBlockerCode(b.Code), Message: b.Message}
		if b.Name != "" {
			out[i].Name = &b.Name
		}
	}
	return out
}

// ErasePerson erases a person's data on request (spec §21.1): it suspends
// them, then the privacy service deletes their igloos, their account and
// personal records, and writes the certificate.
func (s *Server) ErasePerson(ctx context.Context, request ErasePersonRequestObject) (ErasePersonResponseObject, error) {
	by, _ := currentSession(ctx)
	id := request.User.String()
	if e, found, err := s.privacy.Erasure(ctx, id); err != nil {
		return nil, err
	} else if found && e.FinishedAt != nil {
		return ErasePerson200JSONResponse(erasureOut(e)), nil
	}
	if by.UserID == id {
		return ErasePerson409JSONResponse{Error: "conflict", Message: "You cannot erase yourself. Ask another privacy officer."}, nil
	}
	blockers, err := s.privacy.Blockers(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(blockers) > 0 {
		return refused{status: http.StatusConflict, body: Error{Error: "blocked", Message: "Something stops this erasure. Deal with each blocker, then erase again."},
			details: map[string]any{"blockers": blockersOut(blockers)}}, nil
	}
	if err := s.roles.Suspend(ctx, by.UserID, id); err != nil {
		if r, ok := refusal(err); ok {
			return r, nil
		}
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "user.suspend", TargetType: "user", TargetID: id, Outcome: audit.Success, Details: map[string]any{"reason": "erasure"}})
	e, err := s.privacy.Erase(ctx, by.UserID, id)
	var blocked *privacy.Blocked
	if errors.As(err, &blocked) { // something appeared since the check
		return refused{status: http.StatusConflict, body: Error{Error: "blocked", Message: "Something stops this erasure. Deal with each blocker, then erase again."},
			details: map[string]any{"blockers": blockersOut(blocked.Blockers)}}, nil
	}
	if err != nil {
		return nil, err
	}
	if e.FinishedAt == nil {
		return ErasePerson202JSONResponse(erasureOut(e)), nil
	}
	return ErasePerson200JSONResponse(erasureOut(e)), nil
}

// ListErasures lists the newest erasure requests.
func (s *Server) ListErasures(ctx context.Context, _ ListErasuresRequestObject) (ListErasuresResponseObject, error) {
	list, err := s.privacy.Erasures(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Erasure, len(list))
	for i, e := range list {
		out[i] = erasureOut(e)
	}
	return ListErasures200JSONResponse{Erasures: out}, nil
}

func periodsOut(in []privacy.Period) []RetentionPeriod {
	out := make([]RetentionPeriod, len(in))
	for i, p := range in {
		out[i] = RetentionPeriod{Type: p.Type, Key: p.Key, Label: p.Label, Value: p.Value, Unit: p.Unit}
	}
	return out
}

// ListPurgeRuns shows the nightly purge job's latest reports.
func (s *Server) ListPurgeRuns(ctx context.Context, _ ListPurgeRunsRequestObject) (ListPurgeRunsResponseObject, error) {
	runs, err := s.privacy.Runs(ctx)
	if err != nil {
		return nil, err
	}
	periods, err := s.privacy.Periods()
	if err != nil {
		return nil, err
	}
	out := ListPurgeRuns200JSONResponse{Runs: make([]PurgeRun, len(runs)), Retention: periodsOut(periods)}
	for i, r := range runs {
		report := map[string]any{}
		_ = json.Unmarshal(r.Report, &report) // stored by the job as JSON
		out.Runs[i] = PurgeRun{Day: openapi_types.Date{Time: r.Day}, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Report: report}
	}
	return out, nil
}

// GetMyData is the signed-in person's My data page (spec §21.1).
func (s *Server) GetMyData(ctx context.Context, _ GetMyDataRequestObject) (GetMyDataResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetMyData401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	d, err := s.privacy.MyData(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out := MyData{Holds: d.Holds, Igloos: make([]IglooMonitoring, len(d.Igloos)), Retention: periodsOut(d.Retention),
		Locations: make([]DataLocation, len(d.Locations)), NoticeUrl: d.NoticeURL}
	for i, m := range d.Igloos {
		out.Igloos[i] = IglooMonitoring{IglooId: uuidOf(m.IglooID), Name: m.Name, CommandAudit: m.CommandAudit, SessionRecording: m.SessionRecording, LogReads: int(m.LogReads)}
	}
	for i, l := range d.Locations {
		out.Locations[i] = DataLocation{Store: l.Store, Location: l.Location}
	}
	return GetMyData200JSONResponse(out), nil
}

// ExportMyData downloads the signed-in person's own bundle, without
// command logs (spec §21.1).
func (s *Server) ExportMyData(ctx context.Context, _ ExportMyDataRequestObject) (ExportMyDataResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ExportMyData401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	x, err := s.privacy.Collect(ctx, session.UserID, true)
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "privacy.export", TargetType: "user", TargetID: session.UserID, Outcome: audit.Success,
		Details: map[string]any{"self": true, "audit_events": len(x.AuditEvents)}})
	return zipDownload{name: "iglu-my-data-" + time.Now().UTC().Format("20060102") + ".zip", export: x}, nil
}

func (z zipDownload) VisitExportMyDataResponse(w http.ResponseWriter) error {
	return z.VisitExportPersonalDataResponse(w)
}
