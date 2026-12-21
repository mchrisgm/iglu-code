package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/quotas"
)

// ListGroupQuotas lists every pooled team quota with its group's usage (spec §5.8).
func (s *Server) ListGroupQuotas(ctx context.Context, _ ListGroupQuotasRequestObject) (ListGroupQuotasResponseObject, error) {
	all, err := s.quotas.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]GroupQuota, len(all))
	for i, q := range all {
		u, err := s.quotas.Usage(ctx, q.Group)
		if err != nil {
			return nil, err
		}
		out[i] = groupQuota(q, q.GroupName, u)
	}
	return ListGroupQuotas200JSONResponse{Quotas: out}, nil
}

// GetGroupQuotas returns a group's pooled quotas and what it uses now.
func (s *Server) GetGroupQuotas(ctx context.Context, request GetGroupQuotasRequestObject) (GetGroupQuotasResponseObject, error) {
	g, err := s.groups.Get(ctx, request.Group.String())
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	q, err := s.quotas.Get(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	u, err := s.quotas.Usage(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	return GetGroupQuotas200JSONResponse(groupQuota(q, g.Name, u)), nil
}

// GetGroupQuotaHistory is a group's hourly use over the last 30 days.
func (s *Server) GetGroupQuotaHistory(ctx context.Context, request GetGroupQuotaHistoryRequestObject) (GetGroupQuotaHistoryResponseObject, error) {
	g, err := s.groups.Get(ctx, request.Group.String())
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	points, err := s.quotas.History(ctx, g.ID, time.Now().AddDate(0, 0, -30))
	if err != nil {
		return nil, err
	}
	out := GetGroupQuotaHistory200JSONResponse{Points: make([]QuotaUsagePoint, 0, len(points))}
	for _, p := range points {
		out.Points = append(out.Points, QuotaUsagePoint{At: p.At, Usage: usage(p.Usage)})
	}
	return out, nil
}

// PutGroupQuotas sets a group's pooled quotas at the version read.
func (s *Server) PutGroupQuotas(ctx context.Context, request PutGroupQuotasRequestObject) (PutGroupQuotasResponseObject, error) {
	session, _ := currentSession(ctx)
	g, err := s.groups.Get(ctx, request.Group.String())
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	in := request.Body
	q, err := s.quotas.Put(ctx, g.ID, in.Version, quotas.Limits{RunningCores: in.RunningCores, RunningMemoryGB: in.RunningMemoryGb,
		RunningIgloos: in.RunningIgloos, TotalDiskGB: in.TotalDiskGb, GPUs: in.Gpus, TeamTemplates: in.TeamTemplates, Sites: in.Sites}, session.UserID)
	if r, ok := quotaRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	u, err := s.quotas.Usage(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	out := groupQuota(q, g.Name, u)
	limits, _ := json.Marshal(out.limits()) // plain ints: always marshals
	var details map[string]any
	_ = json.Unmarshal(limits, &details)
	details["version"] = q.Version
	s.record(ctx, audit.Event{Action: "group.quotas_change", TargetType: "group", TargetID: g.ID, Outcome: audit.Success, Details: details})
	return PutGroupQuotas200JSONResponse(out), nil
}

func (q GroupQuota) limits() QuotaLimits {
	return QuotaLimits{RunningCores: q.RunningCores, RunningMemoryGb: q.RunningMemoryGb, RunningIgloos: q.RunningIgloos,
		TotalDiskGb: q.TotalDiskGb, Gpus: q.Gpus, TeamTemplates: q.TeamTemplates, Sites: q.Sites}
}

func usage(u quotas.Usage) QuotaUsage {
	return QuotaUsage{RunningCores: u.RunningCores, RunningMemoryGb: float32(u.RunningMemoryMB) / 1024, RunningIgloos: u.RunningIgloos,
		TotalDiskGb: u.TotalDiskGB, Gpus: u.GPUs}
}

func groupQuota(q quotas.Quota, name string, u quotas.Usage) GroupQuota {
	out := GroupQuota{Group: NamedRef{Id: mustUUID(q.Group), Name: name}, Version: q.Version,
		RunningCores: q.RunningCores, RunningMemoryGb: q.RunningMemoryGB, RunningIgloos: q.RunningIgloos, TotalDiskGb: q.TotalDiskGB,
		Gpus: q.GPUs, TeamTemplates: q.TeamTemplates, Sites: q.Sites,
		Usage: usage(u)}
	if q.Version > 0 {
		out.UpdatedAt = &q.UpdatedAt
	}
	if q.ChangeRequest != "" {
		id := mustUUID(q.ChangeRequest)
		out.ChangeRequest = &id
	}
	return out
}

// withoutUsage is a quota view without its live usage: what a version and a
// change request's before and after keep.
func withoutUsage(view []byte, _ string) json.RawMessage {
	var one map[string]json.RawMessage
	if json.Unmarshal(view, &one) != nil {
		return nil
	}
	delete(one, "usage")
	raw, _ := json.Marshal(one) // was JSON
	return raw
}

var quotaRefusals = map[string]int{"invalid": http.StatusUnprocessableEntity, "conflict": http.StatusConflict, "not_found": http.StatusNotFound}

func quotaRefusal(err error) (refused, bool) {
	var p *quotas.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	code := p.Code
	if code == "conflict" {
		code = "stale"
	}
	r := refused{status: quotaRefusals[p.Code], body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func (r refused) VisitGetGroupQuotasResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitGetGroupQuotaHistoryResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitPutGroupQuotasResponse(w http.ResponseWriter) error { return r.write(w) }
