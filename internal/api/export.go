package api

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

// exporting is what a session may do about exporting an igloo's work (spec
// §25.3), as the owner's policies and the igloo say now.
type exporting struct {
	level string
	// staff: someone exports for the organisation. Their reason is the
	// approval, and the owner hears of it.
	staff bool
	// no is why they may not; nil when they may.
	no *refused
}

var exportOff = refused{status: http.StatusForbidden, body: Error{Error: "export_off",
	Message: "Exporting is off for this igloo: its settings or its owner's policies don't let whole folders leave it."}}

// exportLevel is off, admin_only or approval, for the work folder and for the
// whole igloo alike.
func (s *Server) exportLevel(ctx context.Context, ig igloos.Igloo) (string, error) {
	ents, err := s.entitlements.For(ctx, ig.OwnerID.String()) // features.export is off there unless plain downloads are on (§5.3)
	if err != nil {
		return "", err
	}
	level := entitled[string](ents, "features.export")
	if level != "admin_only" && level != "approval" || downloads.LevelOf(ig.SettingsJson) != "on" {
		level = "off"
	}
	return level, nil
}

// exportRights says who may export an igloo's work: people with
// igloos.support_access unless it is off, and its owner under approval.
func (s *Server) exportRights(ctx context.Context, session identity.Session, ig igloos.Igloo) (exporting, error) {
	level, err := s.exportLevel(ctx, ig)
	if err != nil {
		return exporting{}, err
	}
	e, mine := exporting{level: level}, ig.OwnerID.String() == session.UserID
	if level == "off" {
		e.no = &exportOff
		return e, nil
	}
	if !mine || e.level != "approval" {
		var may bool
		if _, may, err = s.asAdmin(ctx, session, ig, "igloos.support_access"); err != nil {
			return e, err
		}
		if e.staff = true; !may {
			e.no = &refused{status: http.StatusForbidden, body: Error{Error: "export_admin_only", Message: "Only an admin with igloos.support_access can export this igloo's work."}}
			return e, nil
		}
	}
	if ig.NetworkCutAt.Valid { // the first step of a quarantine
		e.no = &refused{status: http.StatusConflict, body: Error{Error: "kept", Message: "This igloo is under review by IT."}}
	} else if ig.Status != "running" {
		e.no = &refused{status: http.StatusConflict, body: Error{Error: "not_running", Message: "The igloo is " + ig.Status + ". Its files can be exported while it runs."}}
	}
	return e, nil
}

// GetExportChoices gives the Export dialog what it starts from.
func (s *Server) GetExportChoices(ctx context.Context, request GetExportChoicesRequestObject) (GetExportChoicesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.support_access")
	if err == nil && !see {
		ig, see, _, err = s.iglooFor(ctx, session, request.Id.String(), "igloos.export_any")
	}
	if err != nil {
		return nil, err
	}
	if !see || s.downloads == nil {
		return noIgloo, nil
	}
	e, err := s.exportRights(ctx, session, ig)
	if err != nil {
		return nil, err
	}
	if e.no == nil {
		err := s.downloads.NoExport(ctx, ig.ID.String(), session.UserID, e.staff)
		if r, ok := downloadRefusal(err); ok {
			e.no = &r
		} else if err != nil {
			return nil, err
		}
	}
	out := GetExportChoices200JSONResponse{Level: ExportChoicesLevel(e.level), May: e.no == nil, AsAdmin: e.staff}
	if e.no != nil {
		out.Code, out.Why = new(ExportChoicesCode(e.no.body.Error)), &e.no.body.Message
	}
	if _, may, err := s.asAdmin(ctx, session, ig, "igloos.export_any"); err != nil {
		return nil, err
	} else if may {
		no, err := s.fullExport(ctx, ig)
		if err != nil {
			return nil, err
		}
		out.Full = &FullExportChoice{May: no == nil, Stops: ig.Status == "running"}
		if no != nil {
			out.Full.Why = &no.body.Message
		}
	}
	return out, nil
}

// ExportIgloo exports the work folder of the caller's own igloo.
func (s *Server) ExportIgloo(ctx context.Context, request ExportIglooRequestObject) (ExportIglooResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.support_access")
	if err != nil {
		return nil, err
	}
	if !see || s.downloads == nil {
		return noIgloo, nil
	}
	e, err := s.exportRights(ctx, session, ig)
	switch {
	case err != nil:
		return nil, err
	case e.no != nil:
		return *e.no, nil
	case e.staff:
		return refused{status: http.StatusForbidden, body: Error{Error: "export_admin_only", Message: "Export this igloo's work as an admin."}}, nil
	}
	req, no, err := s.exportWork(ctx, session, ig, false, *request.Body)
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	return ExportIgloo202JSONResponse(downloadRow(req)), nil
}

// ExportIglooAsAdmin exports the work folder of someone's igloo. The guard
// checked igloos.support_access, the sign-in and the barrier to its owner.
func (s *Server) ExportIglooAsAdmin(ctx context.Context, request ExportIglooAsAdminRequestObject) (ExportIglooAsAdminResponseObject, error) {
	if s.igloos == nil || s.downloads == nil {
		return noIgloo, nil
	}
	session, _ := currentSession(ctx) // the guard admitted it, so there is one
	ig, err := s.igloos.Get(ctx, request.Igloo.String())
	if errors.Is(err, igloos.ErrNotFound) {
		return noIgloo, nil
	}
	if err != nil {
		return nil, err
	}
	e, err := s.exportRights(ctx, session, ig)
	switch {
	case err != nil:
		return nil, err
	case e.no != nil:
		return *e.no, nil
	case !e.staff: // it is theirs, and someone else approves
		return refused{status: http.StatusForbidden, body: Error{Error: "own_igloo", Message: "This is your own igloo. Export its work from its page, and someone else approves it."}}, nil
	}
	req, no, err := s.exportWork(ctx, session, ig, true, *request.Body)
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	if owner := ig.OwnerID.String(); owner != session.UserID {
		s.tell(ctx, []string{owner}, notify.Notice{Kind: notify.IglooExported, Severity: "warning", Link: "/igloos/" + ig.ID.String(),
			Title: cmp.Or(session.DisplayName, "An admin") + " exported the work of your igloo " + ig.Name, Body: "The reason given: " + req.Justification})
	}
	return ExportIglooAsAdmin202JSONResponse(downloadRow(req)), nil
}

// exportWork starts an export and records how it goes.
func (s *Server) exportWork(ctx context.Context, session identity.Session, ig igloos.Igloo, staff bool, b ExportWork) (downloads.Request, *refused, error) {
	ask := downloads.WorkAsk{IglooID: ig.ID.String(), IglooName: ig.Name, OwnerID: ig.OwnerID.String(), RequesterID: session.UserID, Reason: b.Reason, Without: []string{}, Staff: staff}
	for _, name := range deref(b.Without) {
		ask.Without = append(ask.Without, string(name))
	}
	event := func(action string, req downloads.Request) audit.Event {
		e := downloadEvent(action, req)
		e.Details["owner"], e.Details["staff"] = ask.OwnerID, staff
		return e
	}
	ask.Ended = func(ctx context.Context, req downloads.Request) {
		e := event("export.ready", req)
		if req.Status == "failed" {
			e.Action, e.Outcome = "export.failed", audit.Failure
		}
		s.record(ctx, e)
	}
	req, err := s.downloads.Export(ctx, ask, func(ctx context.Context) (io.ReadCloser, int64, error) {
		return s.igloos.WorkArchive(ctx, ig, ask.Without...)
	})
	if r, ok := downloadRefusal(err); ok {
		return req, &r, nil
	}
	if err == nil {
		s.record(ctx, event("export.request", req))
	}
	return req, nil, err
}

// ListDownloadManifest lists the files of an export for its requester and
// approvers (spec §25.3).
func (s *Server) ListDownloadManifest(ctx context.Context, request ListDownloadManifestRequestObject) (ListDownloadManifestResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	if s.downloads == nil {
		return noDownload, nil
	}
	req, may, err := s.readableDownload(ctx, session, request.Download.String())
	if err != nil {
		return nil, err
	}
	if !may {
		return noDownload, nil
	}
	page, next, err := s.downloads.Manifest(ctx, req, deref(request.Params.After), 200, deref(request.Params.LeftOut))
	if r, ok := downloadRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	out := ListDownloadManifest200JSONResponse{Files: make([]ManifestFile, len(page))}
	for i, f := range page {
		out.Files[i] = ManifestFile{Path: f.Path, Size: f.Size}
		out.Files[i].LeftOut, out.Files[i].Link, out.Files[i].Sha256 = optional(f.LeftOut), optional(f.Link), optional(f.SHA256)
	}
	if next > 0 {
		out.Next = &next
	}
	return out, nil
}

func (r refused) VisitGetExportChoicesResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitExportIglooResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r refused) VisitExportIglooAsAdminResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitListDownloadManifestResponse(w http.ResponseWriter) error { return r.write(w) }
