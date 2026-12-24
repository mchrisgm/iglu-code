package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/commandaudit"
	"github.com/mchrisgm/iglu-code/internal/forensics"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
)

var errNoIgloos = errors.New("igloos not configured")

func quarantinedOf(r store.QuarantinedRow) QuarantinedIgloo {
	out := QuarantinedIgloo{IglooId: r.ID.Bytes, Name: r.Name, OwnerId: r.OwnerID.Bytes, OwnerName: r.OwnerName, LegalHold: r.LegalHold, Snapshots: []string{}}
	if q := igloos.QuarantineOf(igloos.Igloo{QuarantineJson: r.QuarantineJson}); q != nil {
		out.Reason, out.At, out.Was, out.SecretsCleared, out.QuotaExcluded = q.Reason, q.At, q.Was, q.SecretsCleared, q.QuotaExcluded
		if q.Snapshots != nil {
			out.Snapshots = q.Snapshots
		}
		if q.By != "" {
			by := uuidOf(q.By)
			out.By = &by
		}
		if len(q.Problems) > 0 {
			out.Problems = &q.Problems
		}
	}
	return out
}

// quarantinedNow is the list entry of one quarantined igloo.
func (s *Server) quarantinedNow(ctx context.Context, id pgtype.UUID) (QuarantinedIgloo, error) {
	all, err := s.igloos.QuarantinedIgloos(ctx)
	if err != nil {
		return QuarantinedIgloo{}, err
	}
	for _, r := range all {
		if r.ID == id {
			return quarantinedOf(r), nil
		}
	}
	return QuarantinedIgloo{}, igloos.ErrNotFound
}

func (s *Server) adminEvent(ctx context.Context) audit.Event {
	session, _ := currentSession(ctx)
	if session.UserID == "" { // someone in a ticketing tool whom Iglu does not know (§13.5)
		return audit.Event{RequestID: RequestID(ctx)}
	}
	return audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)}
}

func badReason() ErrorJSONResponse {
	return ErrorJSONResponse{Error: "invalid", Message: "Give a reason, at most 500 characters.", Details: &map[string]any{"field": "reason"}}
}

// quarantineProblem maps the igloos package's refusals.
func quarantineProblem(err error) (status int, body Error, ok bool) {
	var busy *igloos.Busy
	var no *igloos.Refusal
	switch {
	case errors.Is(err, igloos.ErrNotFound):
		return 404, Error{Error: "not_found", Message: "There is no igloo with that id."}, true
	case errors.As(err, &busy):
		return 409, Error{Error: "busy", Message: "The igloo is " + busy.Status + " just now. Try again when it has finished."}, true
	case errors.As(err, &no):
		return 409, Error{Error: no.Code, Message: no.Message}, true
	}
	return 0, Error{}, false
}

// stopByDefault is quarantine.stop_by_default: what an omitted "stop" means,
// and how the box starts.
func (s *Server) stopByDefault() (on bool, err error) {
	err = s.settings.Decode("quarantine.stop_by_default", &on)
	return on, err
}

// ListQuarantined lists the quarantined igloos (spec §15.2).
func (s *Server) ListQuarantined(ctx context.Context, _ ListQuarantinedRequestObject) (ListQuarantinedResponseObject, error) {
	stop, err := s.stopByDefault()
	if err != nil {
		return nil, err
	}
	if s.igloos == nil {
		return ListQuarantined200JSONResponse{Igloos: []QuarantinedIgloo{}, StopByDefault: stop}, nil
	}
	all, err := s.igloos.QuarantinedIgloos(ctx)
	if err != nil {
		return nil, err
	}
	session, _ := currentSession(ctx)
	barred, err := s.barredThings(ctx, session)
	if err != nil {
		return nil, err
	}
	out := make([]QuarantinedIgloo, len(all))
	for i, r := range all {
		out[i] = quarantinedOf(r)
		if barred(r.OwnerID.String(), barriers.Igloo, r.ID.String()) {
			out[i].Name, out[i].OwnerName, out[i].Reason = barrierHidden, barrierHidden, barrierHidden
		}
	}
	return ListQuarantined200JSONResponse{Igloos: out, StopByDefault: stop}, nil
}

// QuarantineIgloo quarantines one igloo.
func (s *Server) QuarantineIgloo(ctx context.Context, request QuarantineIglooRequestObject) (QuarantineIglooResponseObject, error) {
	if s.igloos == nil {
		return nil, errNoIgloos
	}
	reason := strings.TrimSpace(request.Body.Reason)
	if reason == "" {
		return QuarantineIgloo400JSONResponse{badReason()}, nil
	}
	stop, err := s.stopByDefault()
	if err != nil {
		return nil, err
	}
	if request.Body.Stop != nil {
		stop = *request.Body.Stop
	}
	ig, err := s.igloos.Quarantine(context.WithoutCancel(ctx), request.Igloo.String(), reason, stop, s.adminEvent(ctx))
	if status, body, ok := quarantineProblem(err); ok {
		if status == 404 {
			return QuarantineIgloo404JSONResponse(body), nil
		}
		return QuarantineIgloo409JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	out, err := s.quarantinedNow(ctx, ig.ID)
	if err != nil {
		return nil, err
	}
	return QuarantineIgloo200JSONResponse(out), nil
}

// QuarantineUserIgloos quarantines each of a person's igloos, a few at once.
func (s *Server) QuarantineUserIgloos(ctx context.Context, request QuarantineUserIgloosRequestObject) (QuarantineUserIgloosResponseObject, error) {
	if s.igloos == nil {
		return nil, errNoIgloos
	}
	reason := strings.TrimSpace(request.Body.Reason)
	if reason == "" {
		return QuarantineUserIgloos400JSONResponse{badReason()}, nil
	}
	theirs, err := s.igloos.Of(ctx, request.User.String())
	if err != nil {
		return nil, err
	}
	out := QuarantineUserIgloos200JSONResponse{Quarantined: []QuarantinedIgloo{}}
	out.Failed = []struct {
		Error   string             `json:"error"`
		IglooId openapi_types.UUID `json:"igloo_id"`
		Name    string             `json:"name"`
	}{}
	stop, err := s.stopByDefault()
	if err != nil {
		return nil, err
	}
	if request.Body.Stop != nil {
		stop = *request.Body.Stop
	}
	by := s.adminEvent(ctx)
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 10)
	for _, ig := range theirs {
		if !ig.Vmid.Valid || ig.Status == "queued" || ig.Status == "deleting" || ig.Status == "archived" {
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			done, err := s.igloos.Quarantine(context.WithoutCancel(ctx), ig.ID.String(), reason, stop, by)
			var entry QuarantinedIgloo
			if err == nil {
				entry, err = s.quarantinedNow(ctx, done.ID)
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				out.Failed = append(out.Failed, struct {
					Error   string             `json:"error"`
					IglooId openapi_types.UUID `json:"igloo_id"`
					Name    string             `json:"name"`
				}{err.Error(), ig.ID.Bytes, ig.Name})
				return
			}
			out.Quarantined = append(out.Quarantined, entry)
		})
	}
	wg.Wait()
	return out, nil
}

// ReleaseIgloo ends a quarantine.
func (s *Server) ReleaseIgloo(ctx context.Context, request ReleaseIglooRequestObject) (ReleaseIglooResponseObject, error) {
	if s.igloos == nil {
		return nil, errNoIgloos
	}
	reason := strings.TrimSpace(request.Body.Reason)
	if reason == "" {
		return ReleaseIgloo400JSONResponse{badReason()}, nil
	}
	_, err := s.igloos.Release(context.WithoutCancel(ctx), request.Igloo.String(), reason, s.adminEvent(ctx))
	if status, body, ok := quarantineProblem(err); ok {
		if status == 404 {
			return ReleaseIgloo404JSONResponse(body), nil
		}
		return ReleaseIgloo409JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	return ReleaseIgloo204Response{}, nil
}

// DestroyIgloo deletes a quarantined igloo whose legal hold is gone.
func (s *Server) DestroyIgloo(ctx context.Context, request DestroyIglooRequestObject) (DestroyIglooResponseObject, error) {
	if s.igloos == nil {
		return nil, errNoIgloos
	}
	reason := strings.TrimSpace(request.Body.Reason)
	if reason == "" {
		return DestroyIgloo400JSONResponse{badReason()}, nil
	}
	ig, err := s.igloos.Get(ctx, request.Igloo.String())
	if err == nil && request.Body.Confirm != ig.Name {
		return DestroyIgloo400JSONResponse{ErrorJSONResponse{Error: "confirmation_required", Message: "Type the igloo's name to destroy it. Its files, save points and backups go.", Details: &map[string]any{"field": "confirm"}}}, nil
	}
	if err == nil {
		by := s.adminEvent(ctx)
		by.Details = map[string]any{"reason": reason}
		_, err = s.igloos.Destroy(ctx, request.Igloo.String(), by)
	}
	if status, body, ok := quarantineProblem(err); ok {
		if status == 404 {
			return DestroyIgloo404JSONResponse(body), nil
		}
		return DestroyIgloo409JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	return DestroyIgloo202Response{}, nil
}

// SetQuotaExclusion stops a quarantined igloo counting toward its owner's limit.
func (s *Server) SetQuotaExclusion(ctx context.Context, request SetQuotaExclusionRequestObject) (SetQuotaExclusionResponseObject, error) {
	if s.igloos == nil {
		return nil, errNoIgloos
	}
	err := s.igloos.ExcludeFromQuota(ctx, request.Igloo.String(), request.Body.Excluded, s.adminEvent(ctx))
	if status, body, ok := quarantineProblem(err); ok {
		if status == 404 {
			return SetQuotaExclusion404JSONResponse(body), nil
		}
		return SetQuotaExclusion409JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	return SetQuotaExclusion204Response{}, nil
}

// SetLegalHold puts an igloo on legal hold.
func (s *Server) SetLegalHold(ctx context.Context, request SetLegalHoldRequestObject) (SetLegalHoldResponseObject, error) {
	if s.igloos == nil {
		return nil, errNoIgloos
	}
	reason := strings.TrimSpace(request.Body.Reason)
	if reason == "" {
		return SetLegalHold400JSONResponse{badReason()}, nil
	}
	_, err := s.igloos.SetLegalHold(ctx, request.Igloo.String(), true, reason, s.adminEvent(ctx))
	if errors.Is(err, igloos.ErrNotFound) {
		return SetLegalHold404JSONResponse{Error: "not_found", Message: "There is no igloo with that id."}, nil
	}
	if errors.As(err, new(*igloos.Busy)) {
		return SetLegalHold409JSONResponse{Error: "busy", Message: "This igloo is being deleted, so it can't be kept."}, nil
	}
	if err != nil {
		return nil, err
	}
	return SetLegalHold204Response{}, nil
}

// RemoveLegalHold removes a legal hold; change approval holds it for a
// second admin first.
func (s *Server) RemoveLegalHold(ctx context.Context, request RemoveLegalHoldRequestObject) (RemoveLegalHoldResponseObject, error) {
	if s.igloos == nil {
		return nil, errNoIgloos
	}
	// Change approval first tries the change in a transaction it undoes;
	// the igloos service writes outside it, so the trial changes nothing.
	if rp, ok := ctx.Value(replayKey{}).(replay); ok && rp.trial {
		return RemoveLegalHold204Response{}, nil
	}
	reason := ""
	if request.Params.IgluChangeReason != nil {
		reason = *request.Params.IgluChangeReason
	}
	_, err := s.igloos.SetLegalHold(ctx, request.Igloo.String(), false, reason, s.adminEvent(ctx))
	if errors.Is(err, igloos.ErrNotFound) {
		return RemoveLegalHold404JSONResponse{Error: "not_found", Message: "There is no igloo with that id."}, nil
	}
	if err != nil {
		return nil, err
	}
	return RemoveLegalHold204Response{}, nil
}

// ExportForensicBundle writes a quarantined igloo's forensic bundle on the
// Iglu host (spec §15.2).
func (s *Server) ExportForensicBundle(ctx context.Context, request ExportForensicBundleRequestObject) (ExportForensicBundleResponseObject, error) {
	if s.forensics == nil {
		return nil, errNoIgloos
	}
	reason := strings.TrimSpace(request.Body.Reason)
	if reason == "" || len(reason) > 500 {
		return ExportForensicBundle400JSONResponse{badReason()}, nil
	}
	ig, err := s.igloos.Get(ctx, request.Igloo.String())
	if errors.Is(err, igloos.ErrNotFound) {
		return ExportForensicBundle404JSONResponse{Error: "not_found", Message: "There is no igloo with that id."}, nil
	}
	if err != nil {
		return nil, err
	}
	if ig.Status != "quarantined" {
		return ExportForensicBundle409JSONResponse{Error: "not_quarantined", Message: "Only a quarantined igloo has a forensic bundle. Quarantine it first."}, nil
	}
	session, _ := currentSession(ctx)
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return nil, err
	}
	var commands commandaudit.Held
	if s.commands != nil && s.forensics.Dir != "" && slices.Contains(held.Names(), "command_audit.read") {
		if commands, err = s.commands.Evidence(ctx, ig.ID, reason, s.adminEvent(ctx)); err != nil {
			return nil, err
		}
	}
	res, err := s.forensics.Export(context.WithoutCancel(ctx), ig, reason, s.adminEvent(ctx), commands)
	if errors.Is(err, forensics.ErrNoPath) {
		return ExportForensicBundle409JSONResponse{Error: "exports_off", Message: "Forensic exports are off: set IGLU_FORENSIC_EXPORT_PATH on the Iglu host."}, nil
	}
	if err != nil {
		return nil, err
	}
	out := ExportForensicBundle201JSONResponse{File: res.Path, Sha256: res.SHA256, Bytes: res.Bytes}
	for _, f := range res.Files {
		out.Files = append(out.Files, struct {
			Bytes  int    `json:"bytes"`
			Path   string `json:"path"`
			Sha256 string `json:"sha256"`
		}{f.Bytes, f.Path, f.SHA256})
	}
	for _, m := range res.NotIncluded {
		out.NotIncluded = append(out.NotIncluded, struct {
			What string `json:"what"`
			Why  string `json:"why"`
		}{m.What, m.Why})
	}
	return out, nil
}

// viewable is the quarantined igloo the read-only viewer may read, or the
// refusal that says why not, with its status.
func (s *Server) viewable(ctx context.Context, id string) (igloos.Igloo, *Error, int, error) {
	ig, err := s.igloos.Get(ctx, id)
	if errors.Is(err, igloos.ErrNotFound) {
		return ig, &Error{Error: "not_found", Message: "There is no igloo with that id."}, 404, nil
	}
	if err != nil {
		return ig, nil, 0, err
	}
	if ig.Status != "quarantined" {
		return ig, &Error{Error: "not_quarantined", Message: "The file viewer is for quarantined igloos."}, 409, nil
	}
	return ig, nil, 0, nil
}

// viewableDrive refuses a path on a drive unless the owner's policy allows
// files on drives to be seen (spec §8.5); drives says whether it does.
func (s *Server) viewableDrive(ctx context.Context, ig igloos.Igloo, p string) (*Error, int, bool, error) {
	drives, err := s.drivesAllowed(ctx, ig.OwnerID.String())
	if _, on := agentapi.DrivePath(p); err == nil && on && !drives {
		return &Error{Error: "invalid", Message: "The owner's policy does not allow files on network drives to be read."}, 400, false, nil
	}
	return nil, 0, drives, err
}

// viewerProblem maps an agent's refusal or silence.
func viewerProblem(err error) (*Error, int) {
	if refused, ok := errors.AsType[*agentapi.Refused](err); ok {
		if refused.Status == 404 {
			return &Error{Error: "not_found", Message: "There is no such file or folder."}, 404
		}
		return &Error{Error: "invalid", Message: "That path can't be read: " + refused.Message + "."}, 400
	}
	return &Error{Error: "unreachable", Message: "The igloo's agent did not answer, and its disk could not be read from the node (a stopped igloo needs iglu-hostd there). Its forensic save points hold its files."}, 409
}

func pathOf(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ListIglooFiles lists a folder of a quarantined igloo (spec §15.2).
func (s *Server) ListIglooFiles(ctx context.Context, request ListIglooFilesRequestObject) (ListIglooFilesResponseObject, error) {
	if s.igloos == nil {
		return nil, errNoIgloos
	}
	ig, problem, status, err := s.viewable(ctx, request.Igloo.String())
	if err != nil {
		return nil, err
	}
	var drives bool
	if problem == nil {
		if problem, status, drives, err = s.viewableDrive(ctx, ig, pathOf(request.Params.Path)); err != nil {
			return nil, err
		}
	}
	if problem == nil {
		l, err := s.igloos.ViewFiles(ctx, ig, pathOf(request.Params.Path))
		if err == nil {
			out := ListIglooFiles200JSONResponse{Path: l.Path, Truncated: l.Truncated, Entries: make([]struct {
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
		problem, status = viewerProblem(err)
	}
	switch status {
	case 404:
		return ListIglooFiles404JSONResponse(*problem), nil
	case 400:
		return ListIglooFiles400JSONResponse{ErrorJSONResponse(*problem)}, nil
	}
	return ListIglooFiles409JSONResponse(*problem), nil
}

// ReadIglooFile reads the start of one file of a quarantined igloo and
// records igloo.file_view (spec §15.2).
func (s *Server) ReadIglooFile(ctx context.Context, request ReadIglooFileRequestObject) (ReadIglooFileResponseObject, error) {
	if s.igloos == nil {
		return nil, errNoIgloos
	}
	ig, problem, status, err := s.viewable(ctx, request.Igloo.String())
	if err != nil {
		return nil, err
	}
	if problem == nil {
		if problem, status, _, err = s.viewableDrive(ctx, ig, pathOf(request.Params.Path)); err != nil {
			return nil, err
		}
	}
	if problem == nil {
		f, err := s.igloos.ViewFile(ctx, ig, pathOf(request.Params.Path), s.adminEvent(ctx))
		if err == nil {
			return ReadIglooFile200JSONResponse(IglooFile{Path: f.Path, Size: f.Size, Modified: f.Modified, Binary: f.Binary, Truncated: f.Truncated, Text: f.Text}), nil
		}
		problem, status = viewerProblem(err)
	}
	switch status {
	case 404:
		return ReadIglooFile404JSONResponse(*problem), nil
	case 400:
		return ReadIglooFile400JSONResponse{ErrorJSONResponse(*problem)}, nil
	}
	return ReadIglooFile409JSONResponse(*problem), nil
}
