package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

var (
	noDownload      = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such download request."}}
	notSignedIn     = refused{status: http.StatusUnauthorized, body: Error(unauthenticated)}
	agentUnanswered = refused{status: http.StatusBadGateway, body: Error{Error: "agent_unavailable", Message: "The igloo's agent did not answer. Try again in a moment."}}
	notRunning      = refused{status: http.StatusConflict, body: Error{Error: "not_running", Message: "Start the igloo to download files from it."}}
)

const noDrives = "Your policy does not allow taking files from network drives."

// drivesAllowed is data.download_from_drives for the igloo's owner: without
// it the viewer and the download panel refuse paths on drives (spec §8.5).
func (s *Server) drivesAllowed(ctx context.Context, owner string) (bool, error) {
	if s.entitlements == nil {
		return false, nil
	}
	fields, err := s.entitlements.For(ctx, owner)
	if err != nil {
		return false, err
	}
	var allowed bool
	if f, ok := fields["data.download_from_drives"]; ok {
		if err := json.Unmarshal(f.Value, &allowed); err != nil {
			return false, fmt.Errorf("data.download_from_drives: %w", err)
		}
	}
	return allowed, nil
}

// downloadIgloo is the caller's own igloo whose downloads are not off
// (spec §16.2: the owner asks, through the Downloads panel only).
func (s *Server) downloadIgloo(ctx context.Context, id string) (igloos.Igloo, *refused, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return igloos.Igloo{}, &notSignedIn, nil
	}
	if s.igloos == nil || s.downloads == nil {
		return igloos.Igloo{}, &noIgloo, nil
	}
	ig, err := s.igloos.Get(ctx, id)
	if errors.Is(err, igloos.ErrNotFound) || err == nil && ig.OwnerID.String() != session.UserID {
		return ig, &noIgloo, nil
	}
	if err != nil {
		return ig, nil, err
	}
	if downloads.LevelOf(ig.SettingsJson) == "off" {
		return ig, &refused{status: http.StatusConflict, body: Error{Error: "download_off", Message: "This igloo does not allow downloads."}}, nil
	}
	return ig, nil, nil
}

// ListDownloadFiles lists a folder of the igloo's work folder (spec §16.2).
func (s *Server) ListDownloadFiles(ctx context.Context, request ListDownloadFilesRequestObject) (ListDownloadFilesResponseObject, error) {
	ig, ref, err := s.downloadIgloo(ctx, request.Id.String())
	if err != nil {
		return nil, err
	}
	if ref != nil {
		return *ref, nil
	}
	_, drive := agentapi.DrivePath(pathOf(request.Params.Path))
	drives, err := s.drivesAllowed(ctx, ig.OwnerID.String())
	if err != nil {
		return nil, err
	}
	if drive && !drives {
		return refused{status: http.StatusForbidden, body: Error{Error: "forbidden", Message: noDrives}}, nil
	}
	l, err := s.igloos.WorkFiles(ctx, ig, pathOf(request.Params.Path))
	if r, ok := downloadAgentRefusal(ctx, err); ok {
		return r, nil
	}
	out := ListDownloadFiles200JSONResponse{Path: l.Path, Truncated: l.Truncated, Entries: make([]struct {
		Kind     string    `json:"kind"`
		Modified time.Time `json:"modified"`
		Name     string    `json:"name"`
		Size     int64     `json:"size"`
	}, len(l.Entries))}
	for i, e := range l.Entries {
		out.Entries[i].Kind, out.Entries[i].Modified, out.Entries[i].Name, out.Entries[i].Size = e.Kind, e.Modified, e.Name, e.Size
	}
	if drives && l.Path == "." {
		out.Entries = append(out.Entries, struct {
			Kind     string    `json:"kind"`
			Modified time.Time `json:"modified"`
			Name     string    `json:"name"`
			Size     int64     `json:"size"`
		}{Kind: "dir", Name: agentapi.DriveFolder})
	}
	return out, nil
}

// CreateDownloadRequest stages files and stores the request (spec §16.2).
func (s *Server) CreateDownloadRequest(ctx context.Context, request CreateDownloadRequestRequestObject) (CreateDownloadRequestResponseObject, error) {
	ig, ref, err := s.downloadIgloo(ctx, request.Id.String())
	if err != nil {
		return nil, err
	}
	if ref != nil {
		return *ref, nil
	}
	if ig.Status != "running" {
		return notRunning, nil
	}
	session, _ := currentSession(ctx)
	if slices.ContainsFunc(request.Body.Paths, func(p string) bool { _, ok := agentapi.DrivePath(p); return ok }) {
		drives, err := s.drivesAllowed(ctx, session.UserID)
		if err != nil {
			return nil, err
		}
		if !drives {
			return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: noDrives}}, nil
		}
	}
	ask := downloads.Ask{IglooID: ig.ID.String(), IglooName: ig.Name, RequesterID: session.UserID, Settings: ig.SettingsJson,
		Paths: request.Body.Paths, Justification: deref(request.Body.Justification)}
	var agentErr error
	req, err := s.downloads.Submit(ctx, ask, func(ctx context.Context, paths []string, maxBytes int64) (io.ReadCloser, error) {
		stream, err := s.igloos.StageFiles(ctx, ig, paths, maxBytes)
		if _, refusedByAgent := errors.AsType[*agentapi.Refused](err); err != nil && !refusedByAgent {
			agentErr = err
		}
		return stream, err
	})
	if agentErr != nil && errors.Is(err, agentErr) {
		r, _ := downloadAgentRefusal(ctx, agentErr)
		return r, nil
	}
	if r, ok := s.downloadRefused(ctx, err, ask.IglooID, ask.Paths); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, downloadEvent("download.request", req))
	return CreateDownloadRequest201JSONResponse(downloadRow(req)), nil
}

// ListMyDownloads lists the caller's own requests.
func (s *Server) ListMyDownloads(ctx context.Context, _ ListMyDownloadsRequestObject) (ListMyDownloadsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMyDownloads401JSONResponse{unauthenticated}, nil
	}
	out := ListMyDownloads200JSONResponse{Requests: []DownloadRequest{}}
	if s.downloads == nil {
		return out, nil
	}
	all, err := s.downloads.Mine(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		out.Requests = append(out.Requests, downloadRow(r))
	}
	return out, withTickets(ctx, s, ticketing.DownloadRequest, out.Requests, downloadTicket)
}

// ListDownloadApprovals lists the requests the caller may decide.
func (s *Server) ListDownloadApprovals(ctx context.Context, _ ListDownloadApprovalsRequestObject) (ListDownloadApprovalsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListDownloadApprovals401JSONResponse{unauthenticated}, nil
	}
	out := ListDownloadApprovals200JSONResponse{Requests: []DownloadRequest{}}
	if s.downloads == nil {
		return out, nil
	}
	by, err := s.downloadApprover(ctx, session)
	if err != nil {
		return nil, err
	}
	all, err := s.downloads.Approvals(ctx, by)
	if err != nil {
		return nil, err
	}
	for _, a := range all {
		row := downloadRow(a.Request)
		row.DecidedByMe = &a.DecidedByMe
		out.Requests = append(out.Requests, row)
	}
	return out, withTickets(ctx, s, ticketing.DownloadRequest, out.Requests, downloadTicket)
}

// GetDownloadRequest returns one request to its requester or an approver.
func (s *Server) GetDownloadRequest(ctx context.Context, request GetDownloadRequestRequestObject) (GetDownloadRequestResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetDownloadRequest401JSONResponse{unauthenticated}, nil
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
	row, err := s.withDecisions(ctx, req)
	if err != nil {
		return nil, err
	}
	if row.Site != nil && s.hosting != nil {
		// Who will read the files matters to the approver; an ended site has no one.
		if site, _, err := s.hosting.Get(ctx, req.SiteID); err == nil {
			who := row.RequesterName // the sentence speaks to the owner; an approver reads it here
			row.Site.Summary = new(strings.NewReplacer("only you, until you add people or groups", "only "+who, "only you", "only "+who,
				"you and the", who+" and the").Replace(s.siteOut(ctx, site).Summary))
		} else if !errors.Is(err, hosting.ErrNotFound) {
			return nil, err
		}
	}
	row, err = withTicket(ctx, s, ticketing.DownloadRequest, row, downloadTicket)
	return GetDownloadRequest200JSONResponse(row), err
}

// withDecisions is a request with its approvers' decisions.
func (s *Server) withDecisions(ctx context.Context, req downloads.Request) (DownloadRequest, error) {
	row := downloadRow(req)
	all, err := s.downloads.Decisions(ctx, req.ID)
	if err != nil {
		return row, err
	}
	decisions := make([]DownloadDecision, len(all))
	for i, d := range all {
		decisions[i] = DownloadDecision{ApproverName: d.ApproverName, Approve: d.Approve, Comment: d.Comment, DecidedAt: d.At}
	}
	row.Decisions = &decisions
	return row, nil
}

// DecideDownloadRequest approves or rejects a request (spec §16.2 step 6).
func (s *Server) DecideDownloadRequest(ctx context.Context, request DecideDownloadRequestRequestObject) (DecideDownloadRequestResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	if s.downloads == nil {
		return noDownload, nil
	}
	by, err := s.downloadApprover(ctx, session)
	if err != nil {
		return nil, err
	}
	if no, err := s.inTicket(ctx, ticketing.DownloadRequest, request.Download.String()); no != nil || err != nil {
		return no, err
	}
	b := request.Body
	req, err := s.decideDownload(ctx, request.Download.String(), by, b.Approve, deref(b.Comment))
	if r, ok := downloadRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	row, err := s.withDecisions(ctx, req)
	if err != nil {
		return nil, err
	}
	return DecideDownloadRequest200JSONResponse(row), nil
}

// decideDownload saves a decision with its audit event, then does what follows
// from it.
func (s *Server) decideDownload(ctx context.Context, id string, by downloads.Approver, approve bool, comment string) (downloads.Request, error) {
	var req downloads.Request
	err := s.together(ctx, func(ctx context.Context) (err error) {
		if req, err = s.downloads.Decide(ctx, id, by, approve, comment); err == nil {
			s.record(ctx, downloadDecided(req, approve, comment))
		}
		return err
	})
	if err != nil {
		return downloads.Request{}, err
	}
	return s.downloads.Decided(ctx, req, comment)
}

func downloadDecided(req downloads.Request, approve bool, comment string) audit.Event {
	actions := [2]string{"download.reject", "download.approve"}
	switch req.Kind {
	case downloads.Duplicate:
		actions = [2]string{"duplicate.reject", "duplicate.approve"}
	case downloads.Work:
		actions = [2]string{"export.reject", "export.approve"}
	}
	action := actions[0]
	if approve {
		action = actions[1]
	}
	e := downloadEvent(action, req)
	e.Details["comment"] = comment
	return e
}

// PreviewDownloadFile previews one file for the requester or an approver.
func (s *Server) PreviewDownloadFile(ctx context.Context, request PreviewDownloadFileRequestObject) (PreviewDownloadFileResponseObject, error) {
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
	p, err := s.downloads.Preview(ctx, req, request.N)
	if r, ok := downloadRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	out := PreviewDownloadFile200JSONResponse{Kind: DownloadPreviewKind(p.Kind), Truncated: p.Truncated}
	if p.Lines != nil {
		out.Lines = &p.Lines
	}
	if p.Rows != nil {
		out.Rows = &p.Rows
	}
	if p.Thumbnail != "" {
		out.Thumbnail = &p.Thumbnail
	}
	if p.Kind == "pdf" {
		out.Pages = &p.Pages
	}
	if p.Note != "" {
		out.Note = &p.Note
	}
	return out, nil
}

// downloadFile streams an approved request's files as an attachment.
type downloadFile struct {
	taken downloads.Taken
	done  func(error)
}

func (d downloadFile) VisitGetDownloadFileResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.taken.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if len(d.taken.Files) == 1 {
		w.Header().Set("Content-Length", strconv.FormatInt(d.taken.Files[0].Size, 10))
	}
	w.WriteHeader(http.StatusOK)
	_, err := d.taken.WriteTo(w)
	d.done(err)
	return err
}

// GetDownloadFile is the download link (spec §16.2 step 7).
func (s *Server) GetDownloadFile(ctx context.Context, request GetDownloadFileRequestObject) (GetDownloadFileResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	if s.downloads == nil {
		return noDownload, nil
	}
	id := request.Download.String()
	req, err := s.downloads.Get(ctx, id)
	if _, missing := downloadRefusal(err); missing || err == nil && req.RequesterID != session.UserID {
		return noDownload, nil // the link needs the requester's own session
	}
	if err != nil {
		return nil, err
	}
	taken, err := s.downloads.Take(ctx, id, session.UserID)
	if r, ok := downloadRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	return downloadFile{taken: taken, done: func(sent error) {
		action := "download.file"
		if taken.Kind == downloads.Work {
			action = "export.file"
		}
		e := downloadEvent(action, taken.Request)
		e.Details["uses_left"], e.Details["sent"] = deref(taken.UsesLeft), sent == nil
		if sent != nil {
			e.Outcome = audit.Failure
		}
		// The response is under way; record and clean up on a context that outlives it.
		bg := context.WithoutCancel(ctx)
		s.record(bg, e)
		if taken.Last {
			if err := s.downloads.Unstage(bg, id); err != nil {
				slog.ErrorContext(bg, "staged files were not deleted after the last download", "event", "downloads.unstage_failed", "error", err.Error())
			}
		}
	}}, nil
}

// readableDownload is a request its requester or one of its approvers may read.
func (s *Server) readableDownload(ctx context.Context, session identity.Session, id string) (downloads.Request, bool, error) {
	req, err := s.downloads.Get(ctx, id)
	if _, missing := downloadRefusal(err); missing {
		return req, false, nil
	}
	if err != nil || req.RequesterID == session.UserID {
		return req, err == nil, err
	}
	by, err := s.downloadApprover(ctx, session)
	if err != nil {
		return req, false, err
	}
	may, err := s.downloads.IsApprover(ctx, req, by)
	return req, may, err
}

// downloadApprover is the session as someone deciding download requests. An
// approver a policy names needs no permission; downloads.approve_any reaches
// the people in its scope and, like every permission, counts only with
// Microsoft.
func (s *Server) downloadApprover(ctx context.Context, session identity.Session) (downloads.Approver, error) {
	by := downloads.Approver{UserID: session.UserID}
	if s.roles == nil || !session.Admin() {
		return by, nil
	}
	held, err := s.roles.Effective(ctx, session.UserID, true)
	if err != nil {
		return by, err
	}
	if slices.Contains(held.Names(), "downloads.approve_any") {
		by.Any = func(ctx context.Context, requester string) (bool, error) {
			if stop, err := s.barrierBetween(ctx, session, requester); err != nil || stop != nil {
				return false, err
			}
			on, err := s.roles.ResourceOf(ctx, requester)
			return err == nil && held.Authorize("downloads.approve_any", on).Allowed, err
		}
	}
	return by, nil
}

// GetDownloadReport reports requests per group for the groups the caller's
// igloos.read_all reaches (spec §16.3).
func (s *Server) GetDownloadReport(ctx context.Context, _ GetDownloadReportRequestObject) (GetDownloadReportResponseObject, error) {
	me, _ := currentSession(ctx)
	since := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -90)
	out := GetDownloadReport200JSONResponse{Since: since, Rows: []DownloadGroupStats{}}
	if s.downloads == nil {
		return out, nil
	}
	held, err := s.roles.Effective(ctx, me.UserID, me.Admin())
	if err != nil {
		return nil, err
	}
	everywhere, _, scopes := held.Reach("igloos.read_all")
	groupIDs, err := s.roles.GroupsIn(ctx, scopes)
	if err != nil {
		return nil, err
	}
	rows, err := s.downloads.Report(ctx, since)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if !everywhere && (r.GroupID == "" || !slices.Contains(groupIDs, r.GroupID)) {
			continue
		}
		row := DownloadGroupStats{GroupName: r.GroupName, Requests: r.Requests, Approved: r.Approved, Rejected: r.Rejected, Expired: r.Expired,
			AutoApproved: r.AutoApproved, MedianApprovalSeconds: int(r.MedianApproval.Seconds())}
		if r.GroupID != "" {
			id := mustUUID(r.GroupID)
			row.GroupId = &id
		}
		if decided := r.Approved + r.Rejected; decided > 0 {
			row.ApprovalRate = float32(r.Approved) / float32(decided)
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

func downloadAgentRefusal(ctx context.Context, err error) (refused, bool) {
	switch {
	case err == nil:
		return refused{}, false
	case errors.Is(err, igloos.ErrNotRunning):
		return notRunning, true
	}
	if r, ok := errors.AsType[*agentapi.Refused](err); ok {
		if r.Status == http.StatusNotFound {
			return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such file or folder."}}, true
		}
		return refused{status: http.StatusBadRequest, body: Error{Error: "invalid", Message: "That path can't be read: " + r.Message + "."}}, true
	}
	slog.WarnContext(ctx, "an igloo's agent did not serve its work folder", "event", "downloads.agent_failed", "error", err.Error())
	return agentUnanswered, true
}

var downloadStatuses = map[string]int{"not_found": http.StatusNotFound, "download_off": http.StatusConflict, "unavailable": http.StatusConflict,
	"invalid": http.StatusUnprocessableEntity, "blocked": http.StatusUnprocessableEntity, "no_approvers": http.StatusConflict,
	"decided": http.StatusConflict, "self_approval": http.StatusConflict, "link_spent": http.StatusGone, "unstaged": http.StatusGone}

// downloadRefused is downloadRefusal for someone asking to take files (paths,
// or a site's name) out of igloo: a blocked attempt is worth an audit line.
func (s *Server) downloadRefused(ctx context.Context, err error, igloo string, files any) (refused, bool) {
	r, ok := downloadRefusal(err)
	if ok && r.body.Error == "blocked" {
		blocked, _ := r.details["blocked"].([]downloads.Blocked)
		details := map[string]any{"paths": files, "blocked": blocked[:min(len(blocked), agentapi.MaxStagedFiles)]}
		s.record(ctx, audit.Event{Action: "download.blocked", TargetType: "igloo", TargetID: igloo, Outcome: audit.Denied, Details: details})
	}
	return r, ok
}

func downloadRefusal(err error) (refused, bool) {
	p, ok := errors.AsType[*downloads.Problem](err)
	if !ok {
		return refused{}, false
	}
	r := refused{status: downloadStatuses[p.Code], body: Error{Error: p.Code, Message: p.Message}}
	if r.status == 0 {
		r.status = http.StatusConflict
	}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	if len(p.Blocked) > 0 {
		r.details["blocked"] = p.Blocked
	}
	return r, true
}

// downloadEvent records a request's metadata, never its contents (spec §16.2
// step 8). A site's thousands of files are its first 20, their count and one
// hash over the list the request keeps.
func downloadEvent(action string, r downloads.Request) audit.Event {
	files := make([]map[string]any, min(len(r.Files), agentapi.MaxStagedFiles))
	for i := range files {
		f := r.Files[i]
		files[i] = map[string]any{"path": f.Path, "size": f.Size, "sha256": f.SHA256, "mime": f.MIME}
	}
	e := audit.Event{Action: action, TargetType: "download", TargetID: r.ID, Outcome: audit.Success,
		Details: map[string]any{"igloo": r.IglooID, "igloo_name": r.IglooName, "requester": r.RequesterID, "status": r.Status}}
	if r.Kind != downloads.Files {
		e.Details["justification"] = r.Justification
	}
	if r.Kind == downloads.Duplicate {
		return e
	}
	e.Details["files"], e.Details["total_bytes"], e.Details["findings"] = files, r.TotalBytes, len(r.Checks.Findings)
	if r.SiteID != "" {
		list, _ := json.Marshal(r.Files) // plain strings and numbers
		sum := sha256.Sum256(list)
		e.Details["site"], e.Details["site_name"] = r.SiteID, r.SiteName
		e.Details["file_count"], e.Details["files_sha256"] = r.FileCount, hex.EncodeToString(sum[:])
	}
	if w := r.Checks.Work; w != nil {
		e.Details["file_count"], e.Details["unpacked_bytes"], e.Details["left_out"], e.Details["without"] = w.Files, w.Bytes, w.LeftOut, w.Without
		if w.Problem != "" {
			e.Details["problem"] = w.Problem
		}
	}
	return e
}

func downloadRow(r downloads.Request) DownloadRequest {
	out := DownloadRequest{Id: mustUUID(r.ID), Kind: DownloadRequestKind(r.Kind), IglooId: mustUUID(r.IglooID), IglooName: r.IglooName, RequesterId: mustUUID(r.RequesterID),
		RequesterName: r.RequesterName, Justification: r.Justification, Status: DownloadRequestStatus(r.Status), Files: make([]DownloadFile, len(r.Files)),
		FileCount: r.FileCount, TotalBytes: r.TotalBytes, Findings: make([]DownloadFinding, len(r.Checks.Findings)), ApprovalsNeeded: r.ApprovalsNeeded,
		AutoApproved: r.AutoApproved, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, DecidedAt: r.DecidedAt, LinkExpiresAt: r.LinkExpiresAt, UsesLeft: r.UsesLeft}
	if r.SiteID != "" {
		out.Site = &struct {
			Id      openapi_types.UUID `json:"id"`
			Name    string             `json:"name"`
			Summary *string            `json:"summary,omitempty"`
		}{Id: mustUUID(r.SiteID), Name: r.SiteName}
	}
	if w := r.Checks.Work; w != nil {
		out.Export = &DownloadExport{Files: w.Files, Bytes: w.Bytes, Without: w.Without, LeftOut: w.LeftOut, LeftOutFirst: make([]ManifestFile, len(w.LeftOutFirst))}
		for i, f := range w.LeftOutFirst {
			out.Export.LeftOutFirst[i] = ManifestFile{Path: f.File, LeftOut: &f.Reason}
		}
		if w.Problem != "" {
			out.Export.Problem = &w.Problem
		}
	}
	for i, f := range r.Files {
		out.Files[i] = DownloadFile{Path: f.Path, Size: f.Size, Sha256: f.SHA256, Mime: f.MIME}
	}
	for i, f := range r.Checks.Findings {
		out.Findings[i] = DownloadFinding{File: f.File, Rule: f.Rule, Line: f.Line, Masked: f.Masked}
	}
	return out
}

func (r refused) VisitPublishSiteResponse(w http.ResponseWriter) error           { return r.write(w) }
func (r refused) VisitListDownloadFilesResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitCreateDownloadRequestResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitGetDownloadRequestResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitDecideDownloadRequestResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitGetDownloadFileResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitPreviewDownloadFileResponse(w http.ResponseWriter) error   { return r.write(w) }
