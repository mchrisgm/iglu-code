package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
)

// ListIglooBackups lists an igloo's backups (spec §15.3), for whoever may
// see its save points.
func (s *Server) ListIglooBackups(ctx context.Context, request ListIglooBackupsRequestObject) (ListIglooBackupsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListIglooBackups401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return ListIglooBackups404JSONResponse(noIgloo.body), nil
	}
	list, err := s.igloos.Backups(ctx, ig)
	if err != nil {
		return nil, err
	}
	out := ListIglooBackups200JSONResponse{Backups: make([]IglooBackup, len(list)), Schedule: ListIglooBackups200JSONResponseBodySchedule("off")}
	for i, b := range list {
		out.Backups[i] = IglooBackup{Volid: b.Volid, TakenAt: b.Time, SizeBytes: b.Size}
		if b.Verification == "ok" || b.Verification == "failed" {
			out.Backups[i].Verification = new(IglooBackupVerification(b.Verification))
		}
	}
	var storage string
	if err := s.settings.Decode("backup.storage", &storage); err != nil {
		return nil, err
	}
	if storage != "" {
		ents, err := s.entitlements.For(ctx, ig.OwnerID.String())
		if err != nil {
			return nil, err
		}
		if schedule := entitled[string](ents, "backup.schedule"); schedule == "daily" || schedule == "weekly" {
			out.Schedule = ListIglooBackups200JSONResponseBodySchedule(schedule)
		}
	}
	return out, nil
}

// RestoreIglooBackup replaces an igloo's disk with one of its backups, once
// confirmed (spec §15.3: Restore in place).
func (s *Server) RestoreIglooBackup(ctx context.Context, request RestoreIglooBackupRequestObject) (RestoreIglooBackupResponseObject, error) {
	if request.Body == nil || request.Body.Volid == "" || len(request.Body.Volid) > 300 {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Name the backup to restore."}})
	}
	volid, confirmed := request.Body.Volid, request.Body.Confirm != nil && *request.Body.Confirm
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "restore_backup", func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		ig, err := s.igloos.Get(ctx, id)
		if err != nil {
			return ig, err
		}
		if !confirmed {
			lost, err := s.igloos.BackupLosses(ctx, ig, volid)
			if err != nil {
				return ig, err
			}
			return ig, &unconfirmed{
				message: "This replaces the igloo's disk with the backup: every change since it, and every save point listed, is lost. Send confirm: true to go ahead.",
				details: map[string]any{"discards": lost},
			}
		}
		if ig.Status != "running" && !ig.WaitAction.Valid { // a restored igloo always starts
			if err := s.roomToRun(ctx, ig); err != nil {
				return ig, err
			}
		}
		return s.igloos.RestoreBackup(ctx, id, volid, by)
	})
}

// RestoreIglooBackupAsNew makes a new igloo for the owner from one of an
// igloo's backups (spec §15.3: Restore as new igloo), checked as a create.
func (s *Server) RestoreIglooBackupAsNew(ctx context.Context, request RestoreIglooBackupAsNewRequestObject) (RestoreIglooBackupAsNewResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return refusedAnswer(refused{status: http.StatusUnauthorized, body: Error(unauthenticated)})
	}
	if s.igloos == nil {
		return refusedAnswer(noIgloo)
	}
	b := request.Body
	if b == nil || b.Volid == "" || len(b.Volid) > 300 || b.Name == "" || len(b.Name) > 64 {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Send the backup and the new igloo's name."}})
	}
	id := request.Id.String()
	return s.once(ctx, session.UserID, request.Params.IdempotencyKey, "restore_as_new", id, func() (int, []byte, error) {
		ig, see, _, err := s.iglooFor(ctx, session, id, "igloos.control")
		if err != nil || !see {
			a, _ := refusedAnswer(noIgloo)
			return a.status, a.body, err
		}
		if ig.OwnerID.String() != session.UserID {
			a, _ := refusedAnswer(refused{status: http.StatusForbidden, body: Error{Error: "owner_only", Message: "Only the igloo's owner can restore it as a new igloo: the new igloo is theirs."}})
			return a.status, a.body, nil
		}
		n, err := s.igloos.RestoreAsNew(ctx, ig, b.Volid, b.Name)
		var no *igloos.Refusal
		if errors.As(err, &no) {
			a, _ := refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: no.Code, Message: no.Message}})
			return a.status, a.body, nil
		}
		if err != nil {
			return 0, nil, err
		}
		settings := map[string]any{}
		for k, v := range n.Settings {
			var value any
			if err := json.Unmarshal(v, &value); err != nil {
				return 0, nil, err
			}
			settings[k] = value
		}
		versions := map[string]string{}
		for lang, c := range n.Runtimes {
			versions[lang] = c.Version
		}
		n.Settings, n.Runtimes = nil, map[string]runtimes.Choice{}
		a, err := s.createIgloo(ctx, n, settings, versions, nil) // data sources are attached again by hand, as on any new igloo
		return a.status, a.body, err
	})
}

func (a answer) VisitRestoreIglooBackupResponse(w http.ResponseWriter) error      { return a.write(w) }
func (a answer) VisitRestoreIglooBackupAsNewResponse(w http.ResponseWriter) error { return a.write(w) }

// GetBackupCoverage is Admin → Backups (spec §15.3).
func (s *Server) GetBackupCoverage(ctx context.Context, _ GetBackupCoverageRequestObject) (GetBackupCoverageResponseObject, error) {
	out := GetBackupCoverage200JSONResponse{Igloos: []BackupCoverageIgloo{}, UnreachableNodes: []string{}, Drills: []RestoreDrill{}}
	if s.igloos == nil {
		var err error
		out.Targets, err = s.drTargets(igloos.Coverage{}, nil)
		return out, err
	}
	got, err := s.igloos.BackupCoverage(ctx)
	if err != nil {
		return nil, err
	}
	out.Storage, out.TotalBytes, out.UnreachableNodes = got.Storage, got.Size, got.Unreachable
	for _, c := range got.Igloos {
		e := BackupCoverageIgloo{IglooId: c.ID.Bytes, Name: c.Name, OwnerName: c.Owner, Schedule: c.Schedule, Backups: c.Count, SizeBytes: c.Size, Missing: c.Missing}
		if !c.Newest.IsZero() {
			e.NewestAt = &c.Newest
		}
		if c.Verification == "ok" || c.Verification == "failed" {
			e.Verification = new(BackupCoverageIglooVerification(c.Verification))
		}
		out.Igloos = append(out.Igloos, e)
	}
	if !got.Verified.IsZero() {
		out.VerifiedAt = &got.Verified
	}
	drills, err := s.igloos.Drills(ctx, drillsShown)
	if err != nil {
		return nil, err
	}
	for _, d := range drills {
		out.Drills = append(out.Drills, restoreDrill(d))
	}
	out.Targets, err = s.drTargets(got, drills)
	return out, err
}

// drillsShown is how many of the latest restore drills Admin → Backups lists.
const drillsShown = 5

func restoreDrill(d igloos.Drill) RestoreDrill {
	out := RestoreDrill{Id: d.ID.Bytes, At: d.At.Time, Scheduled: d.Scheduled, Detail: d.Detail, Result: RestoreDrillResult(d.Result), Samples: []RestoreDrillSample{}}
	if d.By != "" {
		out.RequestedByName = &d.By
	}
	if d.FinishedAt.Valid {
		out.FinishedAt = &d.FinishedAt.Time
	} else {
		out.Result = RestoreDrillRunning
	}
	for _, x := range d.Samples {
		e := RestoreDrillSample{IglooName: x.IglooName, BackupAt: x.BackupAt.Time, Detail: x.Detail, Result: RestoreDrillResult(x.Result)}
		switch {
		case x.FinishedAt.Valid:
			e.Seconds = new(int(x.FinishedAt.Time.Sub(x.StartedAt.Time).Seconds()))
		case x.Result == "":
			e.Result = RestoreDrillRunning
		}
		out.Samples = append(out.Samples, e)
	}
	return out
}

// drTargets compares the recovery targets with what is measured: since when the
// igloo longest without a new backup has gone without one, and the slowest
// restore of the last finished drill (spec §15.3).
func (s *Server) drTargets(cov igloos.Coverage, drills []igloos.Drill) (DrTargets, error) {
	var out DrTargets
	if err := errors.Join(s.settings.Decode("dr.rpo_hours", &out.RpoHours), s.settings.Decode("dr.rto_hours", &out.RtoHours)); err != nil {
		return out, err
	}
	if oldest := cov.Oldest(); !oldest.IsZero() {
		age := time.Since(oldest)
		out.BackupAgeSeconds, out.RpoMissed = new(int64(age.Seconds())), age > time.Duration(out.RpoHours)*time.Hour
	}
	i := slices.IndexFunc(drills, func(d igloos.Drill) bool { return d.FinishedAt.Valid })
	if i < 0 {
		return out, nil
	}
	if slowest := drills[i].Slowest(); slowest > 0 {
		out.RestoreSeconds, out.RtoMissed = new(int64(slowest.Seconds())), slowest > time.Duration(out.RtoHours)*time.Hour
	}
	return out, nil
}

// StartRestoreDrill asks for a restore drill now (spec §15.3).
func (s *Server) StartRestoreDrill(ctx context.Context, _ StartRestoreDrillRequestObject) (StartRestoreDrillResponseObject, error) {
	if s.igloos == nil {
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "backups_off", Message: "Iglu is not connected to Proxmox, so there is nothing to restore."}})
	}
	session, _ := currentSession(ctx)
	var by pgtype.UUID
	if err := by.Scan(session.UserID); err != nil {
		return nil, err
	}
	err := s.together(ctx, func(ctx context.Context) error {
		id, err := s.igloos.StartDrill(ctx, by)
		if err == nil {
			s.record(ctx, audit.Event{Action: "backup.drill.start", TargetType: "restore_drill", TargetID: id.String(), Outcome: audit.Success, Details: map[string]any{"scheduled": false}})
		}
		return err
	})
	var no *igloos.Refusal
	if errors.As(err, &no) {
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: no.Code, Message: no.Message}})
	}
	if err != nil {
		return nil, err
	}
	s.igloos.WakeDrills()
	return StartRestoreDrill204Response{}, nil
}

func (a answer) VisitStartRestoreDrillResponse(w http.ResponseWriter) error { return a.write(w) }

// GetDrTargets is the recovery targets and how they are met (spec §15.3).
func (s *Server) GetDrTargets(ctx context.Context, _ GetDrTargetsRequestObject) (GetDrTargetsResponseObject, error) {
	out, err := s.measuredTargets(ctx)
	return GetDrTargets200JSONResponse(out), err
}

func (s *Server) measuredTargets(ctx context.Context) (DrTargets, error) {
	if s.igloos == nil {
		return s.drTargets(igloos.Coverage{}, nil)
	}
	cov, err := s.igloos.BackupCoverage(ctx)
	if err != nil {
		return DrTargets{}, err
	}
	drills, err := s.igloos.Drills(ctx, drillsShown)
	if err != nil {
		return DrTargets{}, err
	}
	return s.drTargets(cov, drills)
}

// SetDrTargets changes the two settings behind the targets.
func (s *Server) SetDrTargets(ctx context.Context, request SetDrTargetsRequestObject) (SetDrTargetsResponseObject, error) {
	if request.Body == nil {
		return refusals["invalid"], nil
	}
	did, err := s.ChangeSettings(ctx, ChangeSettingsRequestObject{Body: &ChangeSettingsJSONRequestBody{Changes: []SettingChange{
		{Key: "dr.rpo_hours", Value: request.Body.RpoHours}, {Key: "dr.rto_hours", Value: request.Body.RtoHours}}}})
	if err != nil {
		return nil, err
	}
	if no, ok := did.(refused); ok {
		return no, nil
	}
	out, err := s.measuredTargets(ctx)
	return SetDrTargets200JSONResponse(out), err
}
