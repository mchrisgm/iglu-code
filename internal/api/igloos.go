package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

// ListIglooOrphans lists containers tagged iglu that no igloo owns (spec §12.1).
func (s *Server) ListIglooOrphans(ctx context.Context, _ ListIglooOrphansRequestObject) (ListIglooOrphansResponseObject, error) {
	out := ListIglooOrphans200JSONResponse{Orphans: []IglooOrphan{}}
	if s.igloos == nil {
		return out, nil
	}
	got, err := s.igloos.Orphans(ctx)
	if err != nil {
		return nil, err
	}
	for _, o := range got {
		out.Orphans = append(out.Orphans, IglooOrphan{Vmid: o.VMID, Node: o.Node, Name: o.Name, Tags: o.Tags, FirstSeen: o.FirstSeen, LastSeen: o.LastSeen})
	}
	return out, nil
}

// ListIgloos lists the signed-in person's igloos (spec §28).
func (s *Server) ListIgloos(ctx context.Context, _ ListIgloosRequestObject) (ListIgloosResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListIgloos401JSONResponse{unauthenticated}, nil
	}
	out := ListIgloos200JSONResponse{Igloos: []Igloo{}}
	if s.igloos == nil {
		return out, nil
	}
	got, err := s.igloos.Of(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	note, err := s.igloos.TemplateNotes(ctx)
	if err != nil {
		return nil, err
	}
	down, err := s.hostsDown(ctx)
	if err != nil {
		return nil, err
	}
	for _, ig := range got {
		o := noted(igloo(ig), note)
		if err := s.onCard(ctx, ig, note(ig.TemplateID, ig.TemplateVersion), &o); err != nil {
			return nil, err
		}
		if down[ig.Node] && ig.Status != "archived" {
			o.HostUnavailable = new(true)
		}
		out.Igloos = append(out.Igloos, o)
	}
	return out, errors.Join(s.placeInQueue(ctx, out.Igloos), s.countJobs(ctx, out.Igloos), s.addSetups(ctx, out.Igloos))
}

// countJobs fills in how many jobs each igloo has going (spec §29).
func (s *Server) countJobs(ctx context.Context, igs []Igloo) error {
	if s.jobs == nil || len(igs) == 0 {
		return nil
	}
	ids := make([]pgtype.UUID, len(igs))
	for i := range igs {
		ids[i] = pgtype.UUID{Bytes: igs[i].Id, Valid: true}
	}
	running, err := s.jobs.Running(ctx, ids)
	for i := range igs {
		if n := running[ids[i]]; n > 0 {
			igs[i].JobsRunning, igs[i].IdleStopAt = &n, nil // jobs count as use
		}
	}
	return err
}

// addArchive fills in an archived igloo's archive (spec §12.8).
func (s *Server) addArchive(ctx context.Context, ig igloos.Igloo, out *Igloo) error {
	if ig.Status != "archived" {
		return nil
	}
	ends, ok, err := s.igloos.ArchiveEnds(ctx, ig)
	if err != nil {
		return err
	}
	out.Archive = &struct {
		ArchivedAt time.Time  `json:"archived_at"`
		DeletesAt  *time.Time `json:"deletes_at,omitempty"`
		SizeBytes  int64      `json:"size_bytes"`
	}{ArchivedAt: ig.ArchivedAt.Time, SizeBytes: ig.ArchiveBytes}
	if ok {
		out.Archive.DeletesAt = &ends
	}
	return nil
}

// AgeMockIgloo lets days pass for one of the caller's igloos (spec §30).
func (s *Server) AgeMockIgloo(ctx context.Context, request AgeMockIglooRequestObject) (AgeMockIglooResponseObject, error) {
	if s.mockPulls == nil || request.Body == nil {
		return AgeMockIgloo404JSONResponse{Error: "not_found", Message: "There is nothing at this address."}, nil
	}
	session, ok := currentSession(ctx)
	if !ok {
		return AgeMockIgloo401JSONResponse{unauthenticated}, nil
	}
	ig, err := s.igloos.Get(ctx, request.Body.Igloo.String())
	if err != nil || ig.OwnerID.String() != session.UserID {
		return AgeMockIgloo404JSONResponse(noIgloo.body), nil
	}
	return AgeMockIgloo204Response{}, s.igloos.Age(ctx, ig, request.Body.Days)
}

// hostsDown are the nodes not seen online for 2 minutes, whose igloos show
// "Host unavailable" (spec §15.3).
func (s *Server) hostsDown(ctx context.Context) (map[string]bool, error) {
	down := map[string]bool{}
	if s.capacity == nil {
		return down, nil
	}
	rows, err := s.capacity.Nodes(ctx, time.Now())
	for _, r := range rows {
		down[r.Node] = r.State == "offline"
	}
	return down, err
}

// placeInQueue fills in each waiting igloo's position in the admission queue.
func (s *Server) placeInQueue(ctx context.Context, igs []Igloo) error {
	if !slices.ContainsFunc(igs, func(i Igloo) bool { return i.Waiting != nil }) {
		return nil
	}
	at, err := s.igloos.Positions(ctx)
	if err != nil {
		return err
	}
	for i := range igs {
		if igs[i].Waiting != nil {
			igs[i].Waiting.Position = at[igs[i].Id.String()]
		}
	}
	return nil
}

// GetIgloo returns one igloo to its owner, or to whoever may see every
// igloo in the owner's part of the organisation.
func (s *Server) GetIgloo(ctx context.Context, request GetIglooRequestObject) (GetIglooResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetIgloo401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return GetIgloo404JSONResponse(noIgloo.body), nil
	}
	note, err := s.igloos.TemplateNotes(ctx)
	if err != nil {
		return nil, err
	}
	out := noted(igloo(ig), note)
	s.prEnds(ig, &out)
	if err := s.addArchive(ctx, ig, &out); err != nil {
		return nil, err
	}
	down, err := s.hostsDown(ctx)
	if err != nil {
		return nil, err
	}
	if down[ig.Node] && ig.Status != "archived" {
		out.HostUnavailable = new(true)
	}
	one := []Igloo{out}
	if err := errors.Join(s.placeInQueue(ctx, one), s.countJobs(ctx, one), s.addSetups(ctx, one)); err != nil {
		return nil, err
	}
	out = one[0]
	recorded, err := s.igloos.CommandAudit(ctx, ig)
	if err != nil {
		return nil, err
	}
	if recorded {
		if err := s.settings.Decode("privacy.retention_command_events_days", &out.CommandsKeptDays); err != nil {
			return nil, err
		}
	}
	if ig.WorkspaceKind == igloos.KindWindowsVM {
		recorded, err := s.igloos.SessionRecording(ctx, ig)
		if err != nil {
			return nil, err
		}
		if recorded {
			if err := s.settings.Decode("privacy.retention_recordings_days", &out.RecordingsKeptDays); err != nil {
				return nil, err
			}
		}
	}
	if s.barriers != nil && ig.OwnerID.String() != session.UserID {
		c, err := s.barriers.Between(ctx, session.UserID, ig.OwnerID.String(), barriers.Resource{Kind: barriers.Igloo, ID: ig.ID.String()})
		if err != nil {
			return nil, err
		}
		if c != nil {
			row := crossingRow(*c)
			out.Crossing = &row
		}
	}
	return GetIgloo200JSONResponse(out), nil
}

// noted adds what the Dashboard says about the igloo's template version.
func noted(out Igloo, note func(template, version string) igloos.TemplateNote) Igloo {
	n := note(out.TemplateId, out.TemplateVersion)
	if n.Update != "" {
		out.TemplateUpdate = &n.Update
	}
	if n.Deprecated {
		out.TemplateDeprecated = &n.Deprecated
	}
	if !n.BlockedUntil.IsZero() {
		out.TemplateBlockedUntil = &n.BlockedUntil
	}
	return out
}

// StartIgloo starts a stopped igloo (spec §12.6).
func (s *Server) StartIgloo(ctx context.Context, request StartIglooRequestObject) (StartIglooResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "start", s.startIgloo)
}

// CancelIglooWait takes an igloo out of the admission queue (spec §5.8).
func (s *Server) CancelIglooWait(ctx context.Context, request CancelIglooWaitRequestObject) (CancelIglooWaitResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "cancel_wait", s.igloos.CancelWait)
}

// StopIgloo stops a running igloo (spec §12.6).
func (s *Server) StopIgloo(ctx context.Context, request StopIglooRequestObject) (StopIglooResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "stop", s.stopIgloo)
}

// RestartIgloo restarts a running igloo, so that settings waiting for a
// restart apply (spec §12.5).
func (s *Server) RestartIgloo(ctx context.Context, request RestartIglooRequestObject) (RestartIglooResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "restart", s.igloos.Restart)
}

// PatchIgloo installs a running igloo's security updates (spec §12.7).
func (s *Server) PatchIgloo(ctx context.Context, request PatchIglooRequestObject) (PatchIglooResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "patch", func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		return s.igloos.Patch(ctx, id, by)
	})
}

// MoveIgloo makes a new igloo from the newer version of an igloo's
// template, which copies the old one's work folder once it is configured
// (spec §12.7 "Move to new template"). Only the owner may.
func (s *Server) MoveIgloo(ctx context.Context, request MoveIglooRequestObject) (MoveIglooResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return refusedAnswer(refused{status: http.StatusUnauthorized, body: Error(unauthenticated)})
	}
	if s.igloos == nil {
		return refusedAnswer(noIgloo)
	}
	if request.Body == nil || request.Body.Name == "" || len(request.Body.Name) > 64 {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Send the new igloo's name."}})
	}
	id, name := request.Id.String(), request.Body.Name
	return s.once(ctx, session.UserID, request.Params.IdempotencyKey, "move", id, func() (int, []byte, error) {
		a, err := s.moveIgloo(ctx, session, id, name)
		return a.status, a.body, err
	})
}

func (s *Server) moveIgloo(ctx context.Context, session identity.Session, id, name string) (answer, error) {
	if _, see, _, err := s.iglooFor(ctx, session, id, "igloos.control"); err != nil || !see {
		if err != nil {
			return answer{}, err
		}
		return refusedAnswer(noIgloo)
	}
	old, err := s.igloos.MoveCheck(ctx, id, session.UserID)
	var busy *igloos.Busy
	var no *igloos.Refusal
	switch {
	case errors.Is(err, igloos.ErrNotFound):
		return refusedAnswer(noIgloo)
	case errors.As(err, &busy):
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "busy",
			Message: "The igloo is " + busy.Status + ", so it cannot move now. An igloo moves while running, stopped or saved."}})
	case errors.As(err, &no):
		status := http.StatusConflict
		if no.Code == "owner_only" {
			status = http.StatusForbidden
		}
		return refusedAnswer(refused{status: status, body: Error{Error: no.Code, Message: no.Message}})
	case err != nil:
		return answer{}, err
	}
	n := igloos.NewIgloo{Owner: session.UserID, Name: name, Description: old.Description, Template: old.TemplateID, MovedFrom: id, SetupFrom: id, Providers: old.ScmProviders}
	if old.BillingGroupID.Valid {
		n.BillingGroup = old.BillingGroupID.String() // the owner may have picked it
	}
	// Both columns are written by Iglu as JSON of these shapes.
	_ = json.Unmarshal(old.RepoRefsJson, &n.Repos)
	settings := map[string]any{}
	_ = json.Unmarshal(old.SettingsJson, &settings)
	// The new igloo keeps the old one's language versions, checked again.
	// shortcut: one no longer allowed refuses the move; fall back to the nearest allowed version with the blocked-version switch (STATUS 20g).
	var chosen map[string]runtimes.Choice
	_ = json.Unmarshal(old.RuntimesJson, &chosen)
	versions := map[string]string{}
	for lang, c := range chosen {
		versions[lang] = c.Version
	}
	// Data attachments are re-attached, not copied (spec §12.7), each checked again.
	attached, err := s.dataAccess.Attachments(ctx, id)
	if err != nil {
		return answer{}, err
	}
	data := make([]IglooDataChoice, len(attached))
	for i, at := range attached {
		data[i] = IglooDataChoice{Source: at.Source, Mode: IglooDataChoiceMode(at.Mode)}
	}
	return s.createIgloo(ctx, n, settings, versions, data)
}

func (a answer) VisitMoveIglooResponse(w http.ResponseWriter) error { return a.write(w) }

// RefreshIglooSecrets fetches a running igloo's secrets again, so a value
// rotated in the vault takes effect (spec §12.10).
func (s *Server) RefreshIglooSecrets(ctx context.Context, request RefreshIglooSecretsRequestObject) (RefreshIglooSecretsResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "refresh_secrets", s.igloos.RefreshSecrets)
}

// CloneIntoIgloo clones a repository into the owner's running igloo with
// the owner's own provider access (spec §10).
func (s *Server) CloneIntoIgloo(ctx context.Context, request CloneIntoIglooRequestObject) (CloneIntoIglooResponseObject, error) {
	b := request.Body
	if b == nil || !b.Provider.Valid() || b.Repo == "" || len(b.Repo) > 400 || (b.Branch != nil && len(*b.Branch) > 250) || (b.Ref != nil && len(*b.Ref) > 250) {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request",
			Message: "Send the provider and the repository's full name, as the repository list gives them."}})
	}
	ref := igloos.RepoRef{Provider: string(b.Provider), Repo: b.Repo}
	if b.Branch != nil {
		ref.Branch = *b.Branch
	}
	if b.Shallow != nil {
		ref.Shallow = *b.Shallow
	}
	if b.Ref != nil {
		ref.Ref = *b.Ref
	}
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "clone", func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		// Iglu clones as the owner, so no one else may ask it to.
		if ig, err := s.igloos.Get(ctx, id); err != nil || ig.OwnerID.String() != by.Actor.UserID {
			if err != nil {
				return ig, err
			}
			return igloos.Igloo{}, &igloos.Refusal{Code: "owner_only", Message: "Only the igloo's owner can clone into it: Iglu clones with their own access."}
		}
		return s.igloos.Clone(ctx, id, by, ref)
	})
}

// unconfirmed stops a destructive action that was not confirmed, saying
// what it would discard.
type unconfirmed struct {
	message string
	details map[string]any
}

func (u *unconfirmed) Error() string { return "not confirmed" }

// ListSavePoints lists an igloo's save points to whoever may see it.
func (s *Server) ListSavePoints(ctx context.Context, request ListSavePointsRequestObject) (ListSavePointsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListSavePoints401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return ListSavePoints404JSONResponse(noIgloo.body), nil
	}
	points, err := s.igloos.SavePoints(ctx, ig)
	if err != nil {
		return nil, err
	}
	out := ListSavePoints200JSONResponse{SavePoints: make([]SavePoint, len(points))}
	if out.MayRestore, err = s.switchedOn(ctx, ig, snapshotsField); err == nil {
		out.MayReset, err = s.switchedOn(ctx, ig, resetField)
	}
	if err != nil {
		return nil, err
	}
	for i, p := range points {
		out.SavePoints[i] = SavePoint{Name: p.Name, Note: p.Note, Kind: SavePointKind(p.Kind)}
		if p.Programs {
			out.SavePoints[i].Programs = new(true)
		}
		if !p.Taken.IsZero() {
			out.SavePoints[i].TakenAt = &p.Taken
		}
	}
	return out, nil
}

// SnapshotIgloo takes a named save point (spec §12.6, §12.8).
func (s *Server) SnapshotIgloo(ctx context.Context, request SnapshotIglooRequestObject) (SnapshotIglooResponseObject, error) {
	note := ""
	if request.Body != nil && request.Body.Note != nil {
		note = *request.Body.Note
	}
	if len([]rune(note)) > 200 || strings.ContainsFunc(note, unicode.IsControl) {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Write a note of at most 200 characters, on one line."}})
	}
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "snapshot", func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		ig, err := s.igloos.Get(ctx, id)
		if err != nil {
			return ig, err
		}
		if err := s.needsOn(ctx, ig, snapshotsField); err != nil {
			return ig, err
		}
		keep, err := s.savePointsMax(ctx, ig)
		if err != nil {
			return ig, err
		}
		return s.igloos.Snapshot(ctx, id, note, keep, by)
	})
}

// GetUnsavedWork lists a running igloo's repositories holding work on no
// remote, to whoever may see it (spec §12.8).
func (s *Server) GetUnsavedWork(ctx context.Context, request GetUnsavedWorkRequestObject) (GetUnsavedWorkResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetUnsavedWork401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return GetUnsavedWork404JSONResponse(noIgloo.body), nil
	}
	repos, checked := s.igloos.UnsavedWork(ctx, ig)
	return GetUnsavedWork200JSONResponse{Checked: checked, Repos: unsavedRepos(repos)}, nil
}

func unsavedRepos(repos []agentapi.RepoStatus) []UnsavedRepo {
	out := make([]UnsavedRepo, len(repos))
	for i, r := range repos {
		out[i] = UnsavedRepo{Dir: r.Dir, Branch: r.Branch, Changed: r.Changed, Unpushed: r.Unpushed, Elsewhere: r.Elsewhere, Files: append([]string{}, r.Files...)}
	}
	return out
}

// FinishIgloo saves a running igloo and stops it (spec §12.8).
func (s *Server) FinishIgloo(ctx context.Context, request FinishIglooRequestObject) (FinishIglooResponseObject, error) {
	var fin igloos.Finish
	if b := request.Body; b != nil {
		if b.Note != nil {
			fin.Note = *b.Note
		}
		if b.Replace != nil {
			fin.Replace = *b.Replace
		}
		fin.Anyway = b.SaveAnyway != nil && *b.SaveAnyway
	}
	if len([]rune(fin.Note)) > 200 || strings.ContainsFunc(fin.Note, unicode.IsControl) {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Write a note of at most 200 characters, on one line."}})
	}
	if fin.Replace != "" && !savePointName.MatchString(fin.Replace) {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Name a save point to replace, as the list of save points gives it."}})
	}
	then := ""
	if request.Body != nil && request.Body.Jobs != nil {
		then = string(*request.Body.Jobs)
	}
	if then != "" && then != "wait" && then != "cancel" {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "jobs is wait or cancel."}})
	}
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "finish", func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		ig, err := s.igloos.Get(ctx, id)
		if err != nil {
			return ig, err
		}
		if fin.Keep, err = s.savePointsMax(ctx, ig); err != nil {
			return ig, err
		}
		if then == "cancel" && s.jobs != nil {
			fin.CancelJobs = func(ctx context.Context) error {
				return s.jobs.CancelAll(ctx, by.Actor, ig.ID, "Cancelled to finish the igloo.")
			}
		}
		done, err := s.igloos.Finish(ctx, id, fin, by)
		var running *igloos.RunningJobs
		if then == "wait" && errors.As(err, &running) {
			return s.igloos.FinishAfterJobs(ctx, id, igloos.LaterFinish{Note: fin.Note, Keep: fin.Keep, Replace: fin.Replace, By: by.Actor.UserID}, by)
		}
		return done, err
	})
}

// KeepIglooRunning forgets a Finish that waits for the igloo's jobs.
func (s *Server) KeepIglooRunning(ctx context.Context, request KeepIglooRunningRequestObject) (KeepIglooRunningResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), nil, "keep_running", s.igloos.KeepRunning)
}

// runningJobs is what a refused Finish lists of the jobs in its way.
func runningJobs(runs []store.OpenRunsOfIglooRow) []map[string]any {
	out := make([]map[string]any, 0, len(runs))
	for _, r := range runs {
		one := map[string]any{"job_id": r.JobID.String(), "run_id": r.ID.String(), "name": r.Name, "status": r.Status}
		if r.StartedAt.Valid {
			one["started_at"] = r.StartedAt.Time
		}
		out = append(out, one)
	}
	return out
}

// The switches for going back in time (spec §5.4).
const snapshotsField, resetField = "features.snapshots", "features.reset"

// switchedOn says whether the policies of an igloo's owner allow what key
// switches, and the igloo's own settings do not turn it off.
func (s *Server) switchedOn(ctx context.Context, ig igloos.Igloo, key string) (bool, error) {
	if s.entitlements == nil {
		return true, nil
	}
	fields, err := s.entitlements.For(ctx, ig.OwnerID.String())
	if err != nil {
		return false, err
	}
	var own map[string]json.RawMessage
	if err := json.Unmarshal(ig.SettingsJson, &own); err != nil {
		return false, err
	}
	return entitled[bool](fields, key) && string(own[key]) != "false", nil
}

// needsOn refuses what key switches off for an igloo.
func (s *Server) needsOn(ctx context.Context, ig igloos.Igloo, key string) error {
	on, err := s.switchedOn(ctx, ig, key)
	switch {
	case err != nil || on:
		return err
	case key == resetField:
		return &igloos.Refusal{Code: "reset_off", Message: "Reset is off for this igloo, in its settings or by its owner's policies."}
	}
	return &igloos.Refusal{Code: "save_points_off", Message: "Save points are off for this igloo, in its settings or by its owner's policies."}
}

// savePointsMax is how many named save points an igloo may keep.
func (s *Server) savePointsMax(ctx context.Context, ig igloos.Igloo) (int, error) {
	if on, err := s.switchedOn(ctx, ig, snapshotsField); err != nil || !on || s.entitlements == nil {
		return 0, err
	}
	fields, err := s.entitlements.For(ctx, ig.OwnerID.String())
	if err != nil {
		return 0, err
	}
	var keep int
	if f, ok := fields["saving.save_points_max"]; ok {
		err = json.Unmarshal(f.Value, &keep)
	}
	return keep, err
}

// DeleteSavePoint deletes a named save point or an autosave.
func (s *Server) DeleteSavePoint(ctx context.Context, request DeleteSavePointRequestObject) (DeleteSavePointResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), nil, "save_point.delete", func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		return s.igloos.DeleteSavePoint(ctx, id, request.Name, by)
	})
}

// RestoreIgloo returns an igloo to a save point, once confirmed.
func (s *Server) RestoreIgloo(ctx context.Context, request RestoreIglooRequestObject) (RestoreIglooResponseObject, error) {
	if request.Body == nil || !savePointName.MatchString(request.Body.Name) {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Name the save point to restore."}})
	}
	confirmed := request.Body.Confirm != nil && *request.Body.Confirm
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "restore", s.rollback(request.Body.Name, confirmed, s.igloos.Restore))
}

// ResetIgloo returns an igloo to its base snapshot, once confirmed.
func (s *Server) ResetIgloo(ctx context.Context, request ResetIglooRequestObject) (ResetIglooResponseObject, error) {
	confirmed := request.Body != nil && request.Body.Confirm != nil && *request.Body.Confirm
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "reset", s.rollback(igloos.BaseSnapshot, confirmed,
		func(ctx context.Context, id, _ string, by audit.Event) (igloos.Igloo, error) {
			return s.igloos.Reset(ctx, id, by)
		}))
}

// savePointName is a Proxmox snapshot name.
var savePointName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{1,39}$`)

// rollback asks for confirmation, naming what would be lost, before it
// restores.
func (s *Server) rollback(name string, confirmed bool, restore func(context.Context, string, string, audit.Event) (igloos.Igloo, error)) func(context.Context, string, audit.Event) (igloos.Igloo, error) {
	key := snapshotsField
	if name == igloos.BaseSnapshot {
		key = resetField
	}
	return func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		ig, err := s.igloos.Get(ctx, id)
		if err == nil {
			err = s.needsOn(ctx, ig, key)
		}
		if err != nil {
			return ig, err
		}
		if !confirmed {
			later, err := s.igloos.Later(ctx, ig, name)
			if err != nil {
				return ig, err
			}
			return ig, &unconfirmed{
				message: "This loses every change since the save point, and the save points listed. Send confirm: true to go ahead.",
				details: map[string]any{"discards": append([]string{}, later...)},
			}
		}
		if ig.Status == "saved" && !ig.WaitAction.Valid { // restoring a saved igloo resumes it
			if err := s.roomToRun(ctx, ig); err != nil {
				return ig, err
			}
		}
		return restore(ctx, id, name, by)
	}
}

// DeleteIgloo deletes an igloo, its container and its save points, once the
// caller has typed its name (spec §12.6).
func (s *Server) DeleteIgloo(ctx context.Context, request DeleteIglooRequestObject) (DeleteIglooResponseObject, error) {
	typed := ""
	if request.Params.Confirm != nil {
		typed = *request.Params.Confirm
	}
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "delete", func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		ig, err := s.igloos.Get(ctx, id)
		if err != nil {
			return ig, err
		}
		if typed != ig.Name {
			return ig, &unconfirmed{message: "Type the igloo's name to delete it. Its files, save points and backups go, and can't be brought back."}
		}
		return s.igloos.Delete(ctx, id, by)
	})
}

// startIgloo starts an igloo within its owner's running limit
// (igloos.max_running_igloos); one already on its way changes nothing.
func (s *Server) startIgloo(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
	ig, err := s.igloos.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	if slices.Contains([]string{"stopped", "saved", "archived"}, ig.Status) && !ig.WaitAction.Valid { // a waiting start was counted already
		if err := s.roomToRun(ctx, ig); err != nil {
			return ig, err
		}
	}
	return s.igloos.Start(ctx, id, by)
}

// roomToRun refuses to start or resume an igloo when its owner already runs
// as many as igloos.max_running_igloos allows. Admission checks it again
// under the owner's lock, for two requests at once.
func (s *Server) roomToRun(ctx context.Context, ig igloos.Igloo) error {
	if ig.Practice { // never counts (§29.3)
		return nil
	}
	owner := ig.OwnerID.String()
	ents, err := s.entitlements.For(ctx, owner)
	if err != nil {
		return err
	}
	count, err := s.igloos.Count(ctx, owner)
	if err != nil {
		return err
	}
	if count.Running >= int64(entitled[int](ents, "igloos.max_running_igloos")) {
		return &igloos.Refusal{Code: "running_limit", Message: "The owner has as many running igloos as they may. Stop one first."}
	}
	return nil
}

func (s *Server) stopIgloo(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
	return s.igloos.Stop(ctx, id, by)
}

var noIgloo = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such igloo."}}

// idempotencyKey is what an Idempotency-Key may hold: printable ASCII.
var idempotencyKey = regexp.MustCompile(`^[!-~]{1,255}$`)

// iglooAction checks who may act and runs the action once per
// Idempotency-Key. Every answer, refusals included, goes through answer so
// a repeat of the key gets the same bytes back.
func (s *Server) iglooAction(ctx context.Context, id string, key *string, name string,
	act func(context.Context, string, audit.Event) (igloos.Igloo, error)) (answer, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return refusedAnswer(refused{status: http.StatusUnauthorized, body: Error(unauthenticated)})
	}
	if s.igloos == nil {
		return refusedAnswer(noIgloo)
	}
	return s.once(ctx, session.UserID, key, name, id, func() (int, []byte, error) {
		a, err := s.iglooActOn(ctx, session, id, name, act)
		return a.status, a.body, err
	})
}

// once runs do once per Idempotency-Key, for the operation on target.
func (s *Server) once(ctx context.Context, user string, key *string, name, target string, do func() (int, []byte, error)) (answer, error) {
	if key == nil {
		status, body, err := do()
		return answer{status, body}, err
	}
	if !idempotencyKey.MatchString(*key) {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_idempotency_key",
			Message: "Send an Idempotency-Key of 1 to 255 printable ASCII characters."}})
	}
	status, body, err := s.igloos.Once(ctx, user, *key, name, target, do)
	switch {
	case errors.Is(err, igloos.ErrKeyReused):
		return refusedAnswer(refused{status: http.StatusUnprocessableEntity, body: Error{Error: "idempotency_key_reused",
			Message: "This Idempotency-Key was already used for another request. Send a new key."}})
	case errors.Is(err, igloos.ErrKeyInFlight):
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "in_progress",
			Message: "The first request with this Idempotency-Key is still running. Try again in a moment."}})
	}
	return answer{status, body}, err
}

func (s *Server) iglooActOn(ctx context.Context, session identity.Session, id, name string,
	act func(context.Context, string, audit.Event) (igloos.Igloo, error)) (answer, error) {
	permission := "igloos.control"
	if name == "delete" {
		permission = "igloos.delete_any"
	}
	ig, see, may, err := s.iglooFor(ctx, session, id, permission)
	if err != nil {
		return answer{}, err
	}
	switch {
	case !see:
		return refusedAnswer(noIgloo)
	case !may:
		return refusedAnswer(refused{status: http.StatusForbidden, body: Error{Error: "forbidden",
			Message: "Denied: only the owner, or an admin with " + permission + ", can do this."}})
	case ig.OwnerID.String() != session.UserID && time.Since(session.AuthenticatedAt) > s.stepUpWindow():
		// Acting on someone else's igloo is an admin action (spec §4).
		return refusedAnswer(stepUpRequired)
	}
	by := audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)}
	ig, err = act(ctx, id, by)
	var busy *igloos.Busy
	var no *igloos.Refusal
	var confirm *unconfirmed
	var unsaved *igloos.UnsavedWork
	var running *igloos.RunningJobs
	switch {
	case errors.Is(err, igloos.ErrNotFound):
		return refusedAnswer(noIgloo)
	case errors.As(err, &busy):
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "busy",
			Message: "The igloo is " + busy.Status + " just now. Try again when it has finished."}})
	case errors.As(err, &no):
		status := map[string]int{"no_save_point": http.StatusNotFound, "no_repo": http.StatusNotFound,
			"bad_clone": http.StatusBadRequest, "owner_only": http.StatusForbidden, "save_points_off": http.StatusForbidden, "reset_off": http.StatusForbidden}[no.Code]
		if status == 0 {
			status = http.StatusConflict
		}
		return refusedAnswer(refused{status: status, body: Error{Error: no.Code, Message: no.Message}})
	case errors.As(err, &unsaved):
		message := "Some repositories hold work that is not pushed. A save point lives only on this server and is not a backup: push it first, or save anyway."
		if strings.HasPrefix(name, "pr_update") {
			message = "The pull request's folder holds work that is not pushed. Push it first, or update anyway and lose it."
		}
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "unsaved_work", Message: message},
			details: map[string]any{"repos": unsavedRepos(unsaved.Repos)}})
	case errors.As(err, &running):
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "jobs_running",
			Message: "Finishing now would end the jobs that are running. Keep the igloo running until they finish, or cancel them."},
			details: map[string]any{"jobs": runningJobs(running.Runs)}})
	case errors.As(err, &confirm):
		return refusedAnswer(refused{status: http.StatusBadRequest,
			body: Error{Error: "confirmation_required", Message: confirm.message}, details: confirm.details})
	case err != nil:
		return answer{}, err
	}
	body, err := json.Marshal(igloo(ig))
	return answer{http.StatusAccepted, body}, err
}

// iglooFor returns the igloo, whether the session may see it, and whether it
// may act on it with permission: its owner may do both; an admin role
// (Microsoft sessions only) may with the permission for the owner's part of
// the organisation, and sees it with igloos.read_all or igloos.control too.
// An igloo that does not exist is seen by no one.
func (s *Server) iglooFor(ctx context.Context, session identity.Session, id, permission string) (ig igloos.Igloo, see, may bool, err error) {
	if s.igloos == nil {
		return ig, false, false, nil
	}
	ig, err = s.igloos.Get(ctx, id)
	if errors.Is(err, igloos.ErrNotFound) {
		return ig, false, false, nil
	}
	if err != nil {
		return ig, false, false, err
	}
	if ig.OwnerID.String() == session.UserID {
		return ig, true, true, nil
	}
	see, may, err = s.asAdmin(ctx, session, ig, permission)
	return ig, see, may, err
}

// asAdmin is iglooFor for what an admin role gives alone, which leaves out
// what someone may do as the igloo's owner.
func (s *Server) asAdmin(ctx context.Context, session identity.Session, ig igloos.Igloo, permission string) (see, may bool, err error) {
	if s.roles == nil || !session.Admin() {
		return false, false, nil
	}
	held, err := s.roles.Effective(ctx, session.UserID, true)
	if err != nil {
		return false, false, err
	}
	on, err := s.roles.ResourceOf(ctx, ig.OwnerID.String())
	if err != nil {
		return false, false, err
	}
	may = held.Authorize(roles.Permission(permission), on).Allowed
	see = may || held.Authorize("igloos.control", on).Allowed || held.Authorize("igloos.read_all", on).Allowed
	if see {
		// Admin inspection across an information barrier needs a crossing
		// (spec §5.9); the igloo is then not there for them.
		stop, err := s.barrierStop(ctx, session, ig.OwnerID.String(), barriers.Inspect, barriers.Resource{Kind: barriers.Igloo, ID: ig.ID.String()})
		if err != nil {
			return false, false, err
		}
		if stop != nil {
			return false, false, nil
		}
	}
	return see, may, nil
}

func igloo(ig igloos.Igloo) Igloo {
	// Both columns are written by Iglu as JSON of these shapes.
	repos, settings, policies := []CloneRequest{}, map[string]any{}, []PolicyVersionRef{}
	_ = json.Unmarshal(ig.RepoRefsJson, &repos)
	_ = json.Unmarshal(ig.SettingsJson, &settings)
	_ = json.Unmarshal(ig.PolicyVersionsJson, &policies)
	out := Igloo{
		Repos: repos, Settings: settings, PolicyVersions: policies,
		Id: ig.ID.Bytes, OwnerId: ig.OwnerID.Bytes, Name: ig.Name, Description: ig.Description,
		Status: IglooStatus(ig.Status), StatusDetail: ig.StatusDetail, Error: ig.Error,
		TemplateId: ig.TemplateID, TemplateVersion: ig.TemplateVersion, WorkspaceKind: WorkspaceKind(ig.WorkspaceKind),
		CreatedAt: ig.CreatedAt.Time, StatusAt: ig.StatusAt.Time, Apps: iglooApps(ig),
	}
	if ig.ProjectID.Valid {
		out.ProjectId = (*openapi_types.UUID)(&ig.ProjectID.Bytes)
	}
	if ig.BillingGroupID.Valid {
		out.BillingGroup = (*openapi_types.UUID)(&ig.BillingGroupID.Bytes)
	}
	if ig.WaitAction.Valid && ig.Status != "deleting" { // a cancelled create is gone
		out.Waiting = &IglooWait{Action: IglooWaitAction(ig.WaitAction.String), Reason: ig.WaitReason, Since: ig.WaitSince.Time, Until: ig.WaitUntil.Time}
	}
	if ig.ProgramsPoint.Valid && ig.Status == "saved" {
		out.ProgramsSaved = new(true)
	}
	if ig.FinishAfterJobs != nil {
		out.FinishAfterJobs = new(true)
	}
	if ig.Practice {
		out.Practice = &struct {
			DeletesAt  time.Time `json:"deletes_at"`
			TutorialId string    `json:"tutorial_id"`
		}{ig.CreatedAt.Time.Add(24 * time.Hour), ig.PracticeTutorial.String}
	}
	// Until its first configure is over the copy has not happened.
	if ig.MovedFrom.Valid && !slices.Contains([]string{"queued", "creating", "starting", "configuring", "error"}, ig.Status) {
		out.MovedFrom = (*openapi_types.UUID)(&ig.MovedFrom.Bytes)
	}
	out.Pr = iglooPR(ig)
	return out
}

// answer is a response written as stored bytes, so an action repeated with
// its Idempotency-Key is answered exactly as the first time.
type answer struct {
	status int
	body   []byte
}

func refusedAnswer(r refused) (answer, error) {
	body := r.body
	if r.details != nil {
		body.Details = &r.details
	}
	raw, err := json.Marshal(body)
	return answer{r.status, raw}, err
}

func (a answer) write(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(a.status)
	_, err := w.Write(a.body)
	return err
}

func (a answer) VisitCancelIglooWaitResponse(w http.ResponseWriter) error     { return a.write(w) }
func (a answer) VisitStartIglooResponse(w http.ResponseWriter) error          { return a.write(w) }
func (a answer) VisitCloneIntoIglooResponse(w http.ResponseWriter) error      { return a.write(w) }
func (a answer) VisitStopIglooResponse(w http.ResponseWriter) error           { return a.write(w) }
func (a answer) VisitRestartIglooResponse(w http.ResponseWriter) error        { return a.write(w) }
func (a answer) VisitRefreshIglooSecretsResponse(w http.ResponseWriter) error { return a.write(w) }
func (a answer) VisitSnapshotIglooResponse(w http.ResponseWriter) error       { return a.write(w) }
func (a answer) VisitFinishIglooResponse(w http.ResponseWriter) error         { return a.write(w) }
func (a answer) VisitKeepIglooRunningResponse(w http.ResponseWriter) error    { return a.write(w) }
func (a answer) VisitDeleteSavePointResponse(w http.ResponseWriter) error     { return a.write(w) }
func (a answer) VisitRestoreIglooResponse(w http.ResponseWriter) error        { return a.write(w) }
func (a answer) VisitResetIglooResponse(w http.ResponseWriter) error          { return a.write(w) }
func (a answer) VisitDeleteIglooResponse(w http.ResponseWriter) error         { return a.write(w) }
func (a answer) VisitPatchIglooResponse(w http.ResponseWriter) error          { return a.write(w) }

// iglooApps are the apps the igloo runs with their last reported health
// (spec §12.15).
func iglooApps(ig igloos.Igloo) []IglooApp {
	var rec struct {
		States []agentapi.AppState `json:"states"`
	}
	_ = json.Unmarshal(ig.AppsJson, &rec) // '[]' before the first push
	out := []IglooApp{}
	for _, app := range workspace.AppsOf(ig) {
		a := IglooApp{App: IglooAppApp(app), State: IglooAppStateNotReported}
		for _, st := range rec.States {
			if st.App == app {
				a.State = map[bool]IglooAppState{true: IglooAppStateRunning, false: IglooAppStateDown}[st.Active]
				if st.Error != "" {
					a.Error = &st.Error
				}
			}
		}
		out = append(out, a)
	}
	return out
}

// onCard fills in what only the Dashboard's cards show (spec §29).
// shortcut: a few queries an igloo; a person has a handful.
func (s *Server) onCard(ctx context.Context, ig igloos.Igloo, note igloos.TemplateNote, out *Igloo) error {
	if end, ok := igloos.IdleStopAt(ig); ok {
		out.IdleStopAt = &end
	}
	s.prEnds(ig, out)
	if err := s.addArchive(ctx, ig, out); err != nil {
		return err
	}
	if note.Scan != nil {
		if c := severityCounts(note.Scan.Counts); c.Critical+c.High > 0 {
			out.TemplateVulnerabilities = &c
		}
	}
	if s.dataAccess != nil {
		attached, err := s.dataAccess.Attachments(ctx, ig.ID.String())
		if err != nil {
			return err
		}
		if len(attached) > 0 {
			slugs := make([]string, len(attached))
			for i, at := range attached {
				slugs[i] = at.Source
			}
			out.Data = &slugs
		}
	}
	if s.hosting == nil {
		return nil
	}
	sites, _, err := s.hosting.Of(ctx, ig.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // deleted since the list was read
	}
	if err != nil {
		return err
	}
	if len(sites) == 0 {
		return nil
	}
	chips := make([]IglooSiteChip, len(sites))
	for i, v := range sites {
		chips[i] = IglooSiteChip{Id: v.ID.Bytes, Name: v.Name, Address: v.Address, Exposure: v.Effective, IncludeCollaborators: v.IncludeCollaborators, State: v.State}
	}
	out.Sites = &chips
	return nil
}
