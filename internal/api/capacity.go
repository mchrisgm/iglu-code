package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/capacity"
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
	if stop, err := s.barrierStop(ctx, session, ig.OwnerID.String(), barriers.Inspect, barriers.Resource{Kind: barriers.Igloo, ID: ig.ID.String()}); err != nil || stop != nil {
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

// limits are the admission limits from the settings.
func (s *Server) limits() capacity.Limits {
	if s.settings == nil {
		return capacity.LimitsFrom(nil)
	}
	return capacity.LimitsFrom(s.settings)
}

// GetCapacityEstimate says whether a new igloo of this size would start now
// for the signed-in person (spec §12.9).
func (s *Server) GetCapacityEstimate(ctx context.Context, request GetCapacityEstimateRequestObject) (GetCapacityEstimateResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetCapacityEstimate401JSONResponse{unauthenticated}, nil
	}
	out := GetCapacityEstimate200JSONResponse{Admits: true}
	if s.igloos == nil {
		return out, nil
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	group, no, err := s.pickBilling(ctx, session.UserID, ents, text(request.Params.BillingGroup))
	if err != nil {
		return nil, err
	} else if no != nil {
		return GetCapacityEstimate422JSONResponse(no.body), nil
	}
	reason, err := s.igloos.Estimate(ctx, session.UserID, group, request.Params.Cores, request.Params.MemoryMb, request.Params.DiskGb)
	if err != nil {
		return nil, err
	}
	at, err := s.igloos.Positions(ctx)
	if err != nil {
		return nil, err
	}
	out.Waiting = len(at)
	if reason != "" {
		out.Admits, out.Reason = false, &reason
	}
	return out, nil
}

// GetCapacity is the admin capacity page's data (spec §12.9). People and
// igloos show only where the session's ops.live.view reaches their owner and
// no information barrier stands between;
// groups only with an unscoped role.
func (s *Server) GetCapacity(ctx context.Context, request GetCapacityRequestObject) (GetCapacityResponseObject, error) {
	session, _ := currentSession(ctx)
	span := "24h"
	if request.Params.Range != nil {
		span = string(*request.Params.Range)
	}
	l := s.limits()
	out := GetCapacity200JSONResponse{Range: CapacityReportRange(span), MaxRunning: l.MaxRunning, History: []CapacityPoint{}, Queue: []CapacityQueueItem{},
		TopPeople: []CapacityConsumer{}, TopGroups: []CapacityConsumer{}, Idle: []CapacityIdleIgloo{}}
	out.Limits.CpuOvercommit, out.Limits.MemOvercommit, out.Limits.DiskCeilingPct = l.CPUOvercommit, l.MemOvercommit, l.DiskCeilingPct
	out.Forecasts = []struct {
		Days     int                             `json:"days"`
		Resource CapacityReportForecastsResource `json:"resource"`
	}{}
	if s.capacity == nil {
		return out, nil
	}
	now := time.Now()
	snap, err := s.capacity.Now(ctx, l)
	if err != nil {
		return nil, err
	}
	gauge := func(g capacity.Gauge) CapacityGauge {
		return CapacityGauge{Size: g.Size, Limit: g.Limit, Committed: g.Committed, Used: g.Used}
	}
	out.Cores, out.MemoryMb, out.DiskGb, out.Running = gauge(snap.Cores), gauge(snap.MemoryMB), gauge(snap.DiskGB), snap.Running
	if !snap.Sampled.IsZero() {
		out.SampledAt = &snap.Sampled
	}
	points, err := s.capacity.History(ctx, span, now)
	if err != nil {
		return nil, err
	}
	for _, p := range points {
		out.History = append(out.History, CapacityPoint{At: p.At.Time, Cores: int(p.Cores), CoresCommitted: int(p.CoresCommitted), CoresUsed: float32(p.CoresUsed),
			MemoryMb: p.MemoryMb, MemoryCommittedMb: p.MemoryCommittedMb, MemoryUsedMb: p.MemoryUsedMb,
			DiskGb: p.DiskGb, DiskCommittedGb: p.DiskCommittedGb, DiskUsedGb: p.DiskUsedGb, RunningIgloos: int(p.RunningIgloos)})
	}
	forecasts, err := s.capacity.Forecasts(ctx, l, now)
	if err != nil {
		return nil, err
	}
	for _, f := range forecasts {
		out.Forecasts = append(out.Forecasts, struct {
			Days     int                             `json:"days"`
			Resource CapacityReportForecastsResource `json:"resource"`
		}{Days: f.Days, Resource: CapacityReportForecastsResource(f.Resource)})
	}

	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return nil, err
	}
	everywhere, _, _ := held.Reach("ops.live.view")
	barred, err := s.barred(ctx, session)
	if err != nil {
		return nil, err
	}
	may := map[string][2]bool{} // owner -> may see, may manage the queue
	allowed := func(owner string) (bool, bool, error) {
		if barred[owner] { // admin inspection needs a crossing (spec §5.9)
			return false, false, nil
		}
		if m, ok := may[owner]; ok {
			return m[0], m[1], nil
		}
		on, err := s.roles.ResourceOf(ctx, owner)
		if err != nil {
			return false, false, err
		}
		m := [2]bool{held.Authorize("ops.live.view", on).Allowed, held.Authorize("ops.queue.manage", on).Allowed}
		may[owner] = m
		return m[0], m[1], nil
	}
	report, err := s.capacity.Lists(ctx, now)
	if err != nil {
		return nil, err
	}
	for i, w := range report.Queue {
		see, manage, err := allowed(w.Owner)
		if err != nil {
			return nil, err
		} else if !see {
			continue
		}
		item := CapacityQueueItem{Igloo: NamedRef{Id: mustUUID(w.ID), Name: w.Name}, Owner: NamedRef{Id: mustUUID(w.Owner), Name: w.OwnerName},
			Action: CapacityQueueItemAction(w.Action), Reason: w.Reason, Since: w.Since, Until: w.Until, Position: i + 1,
			Priority: CapacityQueueItemPriority(w.Priority), Cores: w.Cores, MemoryMb: w.MemoryMB, CanManage: manage}
		if w.Group != "" {
			item.Group = &w.Group
		}
		out.Queue = append(out.Queue, item)
	}
	for _, c := range report.People {
		if see, _, err := allowed(c.ID); err != nil {
			return nil, err
		} else if see {
			out.TopPeople = append(out.TopPeople, CapacityConsumer{Id: mustUUID(c.ID), Name: c.Name, Cores: c.Cores, MemoryMb: c.MemoryMB, Igloos: c.Igloos})
		}
	}
	if everywhere {
		for _, c := range report.Groups {
			out.TopGroups = append(out.TopGroups, CapacityConsumer{Id: mustUUID(c.ID), Name: c.Name, Cores: c.Cores, MemoryMb: c.MemoryMB, Igloos: c.Igloos})
		}
	}
	for _, ig := range report.Idle {
		if see, _, err := allowed(ig.Owner); err != nil {
			return nil, err
		} else if see {
			out.Idle = append(out.Idle, CapacityIdleIgloo{Igloo: NamedRef{Id: mustUUID(ig.ID), Name: ig.Name}, Owner: NamedRef{Id: mustUUID(ig.Owner), Name: ig.OwnerName},
				Cores: ig.Cores, MemoryMb: ig.MemoryMB, IdleMinutes: int(now.Sub(ig.ActiveAt).Minutes())})
		}
	}
	return out, nil
}
