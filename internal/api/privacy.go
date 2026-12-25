package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/privacy"
)

var noPerson = ErrorJSONResponse{Error: "not_found", Message: "There is no person with that id."}

var noStaging = ErrorJSONResponse{Error: "unavailable", Message: "Iglu has no download staging store set up. Ask an admin to set the download staging folder in Settings."}

// ExportPersonalData answers a subject access request with a person's
// bundle, for the officer to download from the staging store (spec §21.1).
func (s *Server) ExportPersonalData(ctx context.Context, request ExportPersonalDataRequestObject) (ExportPersonalDataResponseObject, error) {
	by, _ := currentSession(ctx)
	id := request.User.String()
	out, err := s.stageExport(ctx, id, by.UserID, "iglu-personal-data-"+id[:8])
	switch {
	case errors.Is(err, privacy.ErrNoPerson):
		return ExportPersonalData404JSONResponse(noPerson), nil
	case errors.Is(err, privacy.ErrNoStaging):
		return ExportPersonalData503JSONResponse(noStaging), nil
	case err != nil:
		return nil, err
	}
	return ExportPersonalData201JSONResponse(out), nil
}

// stageExport collects person's bundle for by and audits it.
func (s *Server) stageExport(ctx context.Context, person, by, name string) (PersonalDataExport, error) {
	x, err := s.privacy.Collect(ctx, person, person == by)
	if err != nil {
		return PersonalDataExport{}, err
	}
	var spend func(context.Context) error
	if person != by && s.commands != nil {
		session, _ := currentSession(ctx)
		reader := audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)}
		held, use, err := s.commands.ForExport(ctx, person, by, reader)
		if err != nil {
			return PersonalDataExport{}, err
		}
		if spend = use; use != nil {
			x.IncludeCommands(held.Commands, held.LeftOut)
			if s.desktops != nil { // one yes covers both (spec §21.1)
				seen, err := s.desktops.ForExport(ctx, person, held.Why, reader)
				if err != nil {
					return PersonalDataExport{}, err
				}
				x.IncludeRecordings(seen.Sessions, seen.Files, seen.LeftOut)
			}
		}
	}
	e, err := s.privacy.Stage(ctx, x, by, name+"-"+time.Now().UTC().Format("20060102")+".zip")
	if err != nil {
		return PersonalDataExport{}, err
	}
	if spend != nil {
		// Without it the export stays unreachable: its link is never told.
		if err := spend(ctx); err != nil {
			return PersonalDataExport{}, err
		}
	}
	details := map[string]any{"export": e.ID, "audit_events": len(x.AuditEvents), "commands": spend != nil}
	if person == by {
		details["self"] = true
	}
	s.record(ctx, audit.Event{Action: "privacy.export", TargetType: "user", TargetID: person, Outcome: audit.Success, Details: details})
	return PersonalDataExport{Id: uuidOf(e.ID), File: "/api/privacy-exports/" + e.ID + "/file", FileName: e.Name, ExpiresAt: e.ExpiresAt}, nil
}

// GetPersonalDataExport is an export's link: once, for who asked for it. An
// officer who has lost privacy.manage since loses the file with it.
func (s *Server) GetPersonalDataExport(ctx context.Context, request GetPersonalDataExportRequestObject) (GetPersonalDataExportResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetPersonalDataExport401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	gone := GetPersonalDataExport404JSONResponse{Error: "not_found", Message: "This export has been downloaded or has expired. Ask for it again."}
	e, err := s.privacy.Export(ctx, request.Export.String(), session.UserID)
	if errors.Is(err, privacy.ErrNoExport) {
		return gone, nil
	}
	if err != nil {
		return nil, err
	}
	if e.SubjectID != session.UserID {
		held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
		if err != nil {
			return nil, err
		}
		if !slices.Contains(held.Names(), "privacy.manage") {
			return gone, nil
		}
	}
	f, err := s.privacy.TakeExport(ctx, e)
	if errors.Is(err, privacy.ErrNoExport) {
		return gone, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "privacy.export.download", TargetType: "user", TargetID: e.SubjectID, Outcome: audit.Success, Details: map[string]any{"export": e.ID}})
	return zipDownload{name: e.Name, file: f}, nil
}

// zipDownload sends a staged bundle as a zip to save.
type zipDownload struct {
	name string
	file *os.File
}

func (z zipDownload) VisitGetPersonalDataExportResponse(w http.ResponseWriter) error {
	defer func() { _ = z.file.Close() }()
	w.Header().Set("Content-Disposition", `attachment; filename="`+z.name+`"`)
	w.Header().Set("Content-Type", "application/zip")
	w.WriteHeader(http.StatusOK)
	_, err := io.Copy(w, z.file)
	return err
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
	err = s.recording(ctx, audit.Event{Action: "user.suspend", TargetType: "user", TargetID: id, Outcome: audit.Success, Details: map[string]any{"reason": "erasure"}},
		func(ctx context.Context) error { return s.roles.Suspend(ctx, by.UserID, id) })
	if err != nil {
		if r, ok := refusal(err); ok {
			return r, nil
		}
		return nil, err
	}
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

// ExportMyData stages the signed-in person's own bundle, without command
// logs, for them to download (spec §21.1).
func (s *Server) ExportMyData(ctx context.Context, _ ExportMyDataRequestObject) (ExportMyDataResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ExportMyData401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	out, err := s.stageExport(ctx, session.UserID, session.UserID, "iglu-my-data")
	if errors.Is(err, privacy.ErrNoStaging) {
		return ExportMyData503JSONResponse(noStaging), nil
	}
	if err != nil {
		return nil, err
	}
	return ExportMyData201JSONResponse(out), nil
}
