package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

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
	out := GetBackupCoverage200JSONResponse{Igloos: []BackupCoverageIgloo{}, UnreachableNodes: []string{}}
	if s.igloos == nil {
		return out, nil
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
	return out, nil
}
