package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/quotas"
)

// teamStop is when group owners may save and stop an idle team igloo
// (spec §5.8): whether they may at all, and after how many idle minutes.
func (s *Server) teamStop() (allowed bool, after int) {
	after = 120
	_ = s.settings.Decode("quotas.group_owner_can_stop_idle", &allowed) // registry defaults on a miss
	_ = s.settings.Decode("quotas.group_owner_stop_after_minutes", &after)
	return allowed, after
}

func idleMinutes(t quotas.TeamIgloo) int { return int(time.Since(t.ActiveAt).Minutes()) }

// teamRunning is a group's running igloos, less those of owners a barrier
// keeps the caller from (spec §5.9).
func (s *Server) teamRunning(ctx context.Context, group string) ([]quotas.TeamIgloo, error) {
	session, _ := currentSession(ctx)
	barred, err := s.barredThings(ctx, session)
	if err != nil {
		return nil, err
	}
	running, err := s.quotas.Running(ctx, group)
	return slices.DeleteFunc(running, func(t quotas.TeamIgloo) bool { return barred(t.Owner, barriers.Igloo, t.ID) }), err
}

// ListGroupIgloos is the group owners' view of a team's running igloos.
func (s *Server) ListGroupIgloos(ctx context.Context, request ListGroupIgloosRequestObject) (ListGroupIgloosResponseObject, error) {
	g, err := s.groups.Get(ctx, request.Group.String())
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	running, err := s.teamRunning(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	allowed, after := s.teamStop()
	may, err := s.managesQuotas(ctx, g)
	if err != nil {
		return nil, err
	}
	out := TeamIgloos{Igloos: make([]TeamIgloo, 0, len(running)), CanStopIdle: allowed, StopAfterMinutes: after, CanManage: may}
	for _, t := range running {
		idle := idleMinutes(t)
		out.Igloos = append(out.Igloos, TeamIgloo{Id: mustUUID(t.ID), Name: t.Name, Owner: NamedRef{Id: mustUUID(t.Owner), Name: t.OwnerName},
			Cores: t.Cores, MemoryMb: t.MemoryMB, ActiveAt: t.ActiveAt, IdleMinutes: idle, CanSaveStop: may && allowed && idle >= after})
	}
	return ListGroupIgloos200JSONResponse(out), nil
}

// teamIgloo finds one of the group's running igloos, or the refusal.
func (s *Server) teamIgloo(ctx context.Context, group, id string) (quotas.TeamIgloo, string, *refused, error) {
	g, err := s.groups.Get(ctx, group)
	if r, ok := groupRefusal(err); ok {
		return quotas.TeamIgloo{}, "", &r, nil
	}
	if err != nil {
		return quotas.TeamIgloo{}, "", nil, err
	}
	running, err := s.teamRunning(ctx, g.ID)
	if err != nil {
		return quotas.TeamIgloo{}, "", nil, err
	}
	if i := slices.IndexFunc(running, func(t quotas.TeamIgloo) bool { return t.ID == id }); i >= 0 {
		return running[i], g.Name, nil, nil
	}
	return quotas.TeamIgloo{}, "", &refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "That igloo is not one of the team's running igloos."}}, nil
}

// AskToFinishGroupIgloo sends a team igloo's owner an in-app message.
func (s *Server) AskToFinishGroupIgloo(ctx context.Context, request AskToFinishGroupIglooRequestObject) (AskToFinishGroupIglooResponseObject, error) {
	session, _ := currentSession(ctx)
	note := ""
	if request.Body != nil && request.Body.Note != nil {
		note = strings.TrimSpace(*request.Body.Note)
	}
	if utf8.RuneCountInString(note) > 500 || !utf8.ValidString(note) {
		return refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Keep the note to 500 characters."}}, nil
	}
	t, group, no, err := s.teamIgloo(ctx, request.Group.String(), request.Id.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	body := fmt.Sprintf("%s, who looks after %s, asks you to finish your work in %s and save it, so the team has room for others.", session.DisplayName, group, t.Name)
	if note != "" {
		body += " " + session.DisplayName + " adds: " + note
	}
	delivered := false
	if s.notify != nil {
		n, err := s.notify.Send(ctx, []string{t.Owner}, notify.Notice{
			Kind: notify.IglooFinishAsked, Severity: "info", Link: "/?igloo=" + t.ID,
			Title: session.DisplayName + " asks you to finish in " + t.Name, Body: body,
		})
		if err != nil {
			return nil, err
		}
		delivered = n > 0
	}
	s.record(ctx, audit.Event{Action: "igloo.ask_to_finish", TargetType: "igloo", TargetID: t.ID, Outcome: audit.Success,
		Details: map[string]any{"owner": t.Owner, "group": request.Group.String(), "note": note, "delivered": delivered}})
	return AskToFinishGroupIgloo200JSONResponse{Delivered: delivered}, nil
}

// SaveStopGroupIgloo saves and stops a team igloo idle for too long.
func (s *Server) SaveStopGroupIgloo(ctx context.Context, request SaveStopGroupIglooRequestObject) (SaveStopGroupIglooResponseObject, error) {
	session, _ := currentSession(ctx)
	allowed, after := s.teamStop()
	if !allowed {
		return refused{status: http.StatusConflict, body: Error{Error: "not_allowed", Message: "Group owners may not stop team igloos here: an admin can switch it on in Settings → Igloos & resources → Team quotas."}}, nil
	}
	t, group, no, err := s.teamIgloo(ctx, request.Group.String(), request.Id.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	idle := idleMinutes(t)
	if idle < after {
		return refused{status: http.StatusConflict, body: Error{Error: "not_idle", Message: fmt.Sprintf("%s was used %d minutes ago; it may be stopped once idle for %d.", t.Name, idle, after)}}, nil
	}
	by := audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx), Details: map[string]any{"group": request.Group.String()}}
	ig, err := s.igloos.ParkAs(ctx, t.ID, fmt.Sprintf("idle for %d minutes, stopped by an owner of %s", idle, group), by)
	var busy *igloos.Busy
	if errors.As(err, &busy) {
		return refused{status: http.StatusConflict, body: Error{Error: "busy", Message: "The igloo is " + busy.Status + " just now. Try again when it has finished."}}, nil
	}
	if err != nil {
		return nil, err
	}
	if s.notify != nil {
		if _, err := s.notify.Send(ctx, []string{t.Owner}, notify.Notice{
			Kind: notify.IglooIdleStopped, Severity: "info", Link: "/?igloo=" + t.ID,
			Title: t.Name + " was saved and stopped",
			Body:  fmt.Sprintf("Nobody used it for %d minutes, so %s, who looks after %s, saved and stopped it. Its files are kept: Resume starts it again where it was.", idle, session.DisplayName, group),
		}); err != nil {
			return nil, err
		}
	}
	return SaveStopGroupIgloo202JSONResponse(igloo(ig)), nil
}

func (r refused) VisitListGroupIgloosResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitAskToFinishGroupIglooResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitSaveStopGroupIglooResponse(w http.ResponseWriter) error    { return r.write(w) }
