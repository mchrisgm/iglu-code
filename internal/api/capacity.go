package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// queued finds a waiting request an admin may manage: ops.queue.manage for
// its owner, their own igloos included, and no information barrier between
// them (spec §12.9, §5.9). Anything else answers 404.
func (s *Server) queued(ctx context.Context, id string) (igloos.Igloo, audit.Event, *refused, error) {
	session, _ := currentSession(ctx)
	if s.igloos == nil || s.roles == nil {
		return igloos.Igloo{}, audit.Event{}, &noIgloo, nil
	}
	ig, err := s.igloos.Get(ctx, id)
	if errors.Is(err, igloos.ErrNotFound) {
		return ig, audit.Event{}, &noIgloo, nil
	} else if err != nil {
		return ig, audit.Event{}, nil, err
	}
	held, err := s.roles.Effective(ctx, session.UserID, true)
	if err != nil {
		return ig, audit.Event{}, nil, err
	}
	on, err := s.roles.ResourceOf(ctx, ig.OwnerID.String())
	if err != nil {
		return ig, audit.Event{}, nil, err
	}
	if !held.Authorize(roles.Permission("ops.queue.manage"), on).Allowed {
		return ig, audit.Event{}, &noIgloo, nil
	}
	if stop, err := s.barrierStop(ctx, session, ig.OwnerID.String(), barriers.Inspect); err != nil || stop != nil {
		return ig, audit.Event{}, &noIgloo, err
	}
	if time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return ig, audit.Event{}, &stepUpRequired, nil
	}
	return ig, audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx), Details: map[string]any{"by_admin": true}}, nil, nil
}

// notWaiting answers a queue action on a request that does not wait.
func notWaiting(err error) *refused {
	var no *igloos.Refusal
	if errors.As(err, &no) {
		return &refused{status: http.StatusConflict, body: Error{Error: no.Code, Message: no.Message}}
	}
	return nil
}

// CancelQueuedIgloo takes a request out of the capacity queue for its owner,
// and tells them (spec §12.9).
func (s *Server) CancelQueuedIgloo(ctx context.Context, request CancelQueuedIglooRequestObject) (CancelQueuedIglooResponseObject, error) {
	ig, by, no, err := s.queued(ctx, request.Id.String())
	if err != nil || no != nil {
		return no, err
	}
	out, err := s.igloos.CancelWait(ctx, request.Id.String(), by)
	if r := notWaiting(err); r != nil {
		return r, nil
	} else if err != nil {
		return nil, err
	}
	if s.notify != nil {
		session, _ := currentSession(ctx)
		if _, err := s.notify.Send(ctx, []string{ig.OwnerID.String()}, notify.Notice{
			Kind: notify.IglooAdmission, Severity: "warning", Link: "/?igloo=" + ig.ID.String(),
			Title: ig.Name + " was taken out of the queue",
			Body:  session.DisplayName + " took it out of the queue for capacity, so it was not done. Ask them why, or try again later.",
		}); err != nil {
			return nil, err
		}
	}
	return CancelQueuedIgloo202JSONResponse(igloo(out)), nil
}

// PromoteQueuedIgloo moves a request to the front of the capacity queue (spec §12.9).
func (s *Server) PromoteQueuedIgloo(ctx context.Context, request PromoteQueuedIglooRequestObject) (PromoteQueuedIglooResponseObject, error) {
	_, by, no, err := s.queued(ctx, request.Id.String())
	if err != nil || no != nil {
		return no, err
	}
	out, err := s.igloos.Promote(ctx, request.Id.String(), by)
	if r := notWaiting(err); r != nil {
		return r, nil
	} else if err != nil {
		return nil, err
	}
	return PromoteQueuedIgloo200JSONResponse(igloo(out)), nil
}

func (r *refused) VisitCancelQueuedIglooResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r *refused) VisitPromoteQueuedIglooResponse(w http.ResponseWriter) error { return r.write(w) }
