package api

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/accessreviews"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ListAccessReviews returns every access review (spec §13.3).
func (s *Server) ListAccessReviews(ctx context.Context, _ ListAccessReviewsRequestObject) (ListAccessReviewsResponseObject, error) {
	all, err := s.reviews.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AccessReview, len(all))
	for i, c := range all {
		out[i] = accessReview(c)
	}
	return ListAccessReviews200JSONResponse{Reviews: out}, nil
}

// CreateAccessReview schedules an access review, and starts it when its
// start has come.
func (s *Server) CreateAccessReview(ctx context.Context, request CreateAccessReviewRequestObject) (CreateAccessReviewResponseObject, error) {
	session, _ := currentSession(ctx)
	b := request.Body
	d := accessreviews.Draft{Name: b.Name, ReviewerRule: string(b.ReviewerRule), Cadence: string(b.Cadence),
		StartAt: b.StartAt, DueAt: b.DueAt, AutoAction: string(b.AutoActionOnNoResponse)}
	if b.GroupIds != nil {
		d.GroupIDs = uuidStrings(*b.GroupIds)
	}
	if b.ReviewerIds != nil {
		d.ReviewerIDs = uuidStrings(*b.ReviewerIds)
	}
	c, err := s.reviews.Create(ctx, d, session.UserID)
	if r, ok := reviewRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "access_review.create", TargetType: "access_review", TargetID: c.ID, Outcome: audit.Success,
		Details: map[string]any{"group_ids": d.GroupIDs, "reviewer_rule": d.ReviewerRule, "cadence": d.Cadence, "due_at": d.DueAt}})
	return CreateAccessReview201JSONResponse(accessReview(c)), nil
}

// GetAccessReview returns one access review with its items.
func (s *Server) GetAccessReview(ctx context.Context, request GetAccessReviewRequestObject) (GetAccessReviewResponseObject, error) {
	c, err := s.reviews.Get(ctx, request.Id.String())
	if r, ok := reviewRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	items, err := s.reviews.Items(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	out := reviewItems(items)
	if err := s.trainingInItems(ctx, out); err != nil {
		return nil, err
	}
	if err := s.costsInItems(ctx, out); err != nil {
		return nil, err
	}
	return GetAccessReview200JSONResponse{Review: accessReview(c), Items: out}, nil
}

// reviewer is the session as an access reviewer: the pools of items left to
// a permission it holds everywhere. Roles count only with Microsoft.
func (s *Server) reviewer(ctx context.Context, session identity.Session) (accessreviews.Reviewer, error) {
	r := accessreviews.Reviewer{UserID: session.UserID}
	if !session.Admin() || s.roles == nil {
		return r, nil
	}
	held, err := s.roles.Effective(ctx, session.UserID, true)
	if err != nil {
		return r, err
	}
	for _, p := range accessreviews.Pools {
		if held.Authorize(roles.Permission(p), roles.Resource{}).Allowed {
			r.Pools = append(r.Pools, p)
		}
	}
	return r, nil
}

// ListMyReviews returns the items the signed-in person may decide.
func (s *Server) ListMyReviews(ctx context.Context, _ ListMyReviewsRequestObject) (ListMyReviewsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMyReviews401JSONResponse{unauthenticated}, nil
	}
	r, err := s.reviewer(ctx, session)
	if err != nil {
		return nil, err
	}
	items, err := s.reviews.Mine(ctx, r)
	if err != nil {
		return nil, err
	}
	out := reviewItems(items)
	if err := s.trainingInItems(ctx, out); err != nil {
		return nil, err
	}
	if err := s.costsInItems(ctx, out); err != nil {
		return nil, err
	}
	if err := s.entitlementsInItems(ctx, out); err != nil {
		return nil, err
	}
	atOnce := s.reviews.RemoveNow != nil && s.reviews.RemoveNow(ctx)
	return ListMyReviews200JSONResponse{Items: out, RemovesAtOnce: atOnce}, nil
}

// entitlementsInItems puts, on each item listed under a group, the settings
// the group changes from what everyone has anyway (spec §13.3).
func (s *Server) entitlementsInItems(ctx context.Context, items []AccessReviewItem) error {
	var everyone map[string]entitlements.Field
	gives := map[openapi_types.UUID][]GroupEntitlement{}
	for i, it := range items {
		if it.GroupId == nil {
			continue
		}
		list, done := gives[*it.GroupId]
		if !done {
			var err error
			if everyone == nil {
				if everyone, err = s.entitlements.ForGroups(ctx, []string{}); err != nil {
					return err
				}
			}
			got, err := s.entitlements.ForGroup(ctx, it.GroupId.String())
			if err != nil {
				return err
			}
			list = []GroupEntitlement{}
			for _, key := range slices.Sorted(maps.Keys(got)) {
				def, ok := registry.Lookup(key)
				if !ok || bytes.Equal(got[key].Value, everyone[key].Value) {
					continue
				}
				e := GroupEntitlement{Key: key, Label: def.Label, Value: got[key].Value}
				if def.Sensitive {
					e.Value = "Hidden"
				} else if def.Unit != "" {
					e.Unit = &def.Unit
				}
				list = append(list, e)
			}
			gives[*it.GroupId] = list
		}
		items[i].GroupEntitlements = &list
	}
	return nil
}

// costsInItems puts what each person's igloos cost this quarter beside them
// (spec §13.3), once usage has a price.
func (s *Server) costsInItems(ctx context.Context, items []AccessReviewItem) error {
	if s.metering == nil {
		return nil
	}
	var users []string
	for _, it := range items {
		if it.UserId != nil {
			users = append(users, it.UserId.String())
		}
	}
	if len(users) == 0 {
		return nil
	}
	slices.Sort(users)
	costs, err := s.metering.QuarterCosts(ctx, slices.Compact(users))
	if err != nil || costs == nil {
		return err
	}
	for i, it := range items {
		if it.UserId == nil {
			continue
		}
		list := []Money{}
		for _, c := range costs[it.UserId.String()] {
			list = append(list, Money{Amount: c.Total, Currency: c.Currency})
		}
		items[i].CostThisQuarter = &list
	}
	return nil
}

// trainingInItems puts each person's required training beside them (spec
// §29.3, §13.3), for those whose policies require any.
func (s *Server) trainingInItems(ctx context.Context, items []AccessReviewItem) error {
	if s.learning == nil {
		return nil
	}
	var users []pgtype.UUID
	seen := map[pgtype.UUID]bool{}
	for _, it := range items {
		if it.UserId == nil || it.SubjectType == AccessReviewItemSubjectTypePendingMember {
			continue
		}
		u := pgtype.UUID{Bytes: *it.UserId, Valid: true}
		if !seen[u] {
			seen[u] = true
			users = append(users, u)
		}
	}
	if len(users) == 0 {
		return nil
	}
	cat, err := s.learning.Catalogue(ctx)
	if err != nil {
		return err
	}
	standings, err := s.learning.StandingsOf(ctx, s.entitlements, cat, users, time.Now())
	if err != nil {
		return err
	}
	for i, it := range items {
		if it.UserId == nil {
			continue
		}
		ps, ok := standings[pgtype.UUID{Bytes: *it.UserId, Valid: true}]
		if !ok || len(ps.Required) == 0 {
			continue
		}
		sum := TrainingSummary{Required: len(ps.Required)}
		for _, st := range ps.Required {
			switch st.Status {
			case learning.TrainingPassed:
				sum.Passed++
			case learning.TrainingOverdue:
				sum.Overdue++
			}
		}
		items[i].Training = &sum
	}
	return nil
}

// DecideReviewItem keeps, removes or delegates one item.
func (s *Server) DecideReviewItem(ctx context.Context, request DecideReviewItemRequestObject) (DecideReviewItemResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return DecideReviewItem401JSONResponse{unauthenticated}, nil
	}
	r, err := s.reviewer(ctx, session)
	if err != nil {
		return nil, err
	}
	a := accessreviews.Action{Decision: string(request.Body.Decision)}
	if request.Body.Reason != nil {
		a.Reason = *request.Body.Reason
	}
	if request.Body.DelegateTo != nil {
		a.DelegateTo = request.Body.DelegateTo.String()
	}
	item, err := s.reviews.Decide(ctx, request.Id.String(), r, a)
	if rf, ok := reviewRefusal(err); ok {
		return rf, nil
	}
	if err != nil {
		return nil, err
	}
	details := map[string]any{"review_id": item.CampaignID, "decision": a.Decision, "subject_type": item.SubjectType,
		"subject_id": item.SubjectID, "user_id": item.UserID}
	if a.Decision == "delegate" {
		details["delegated_to"] = a.DelegateTo
	}
	s.record(ctx, audit.Event{Action: "access_review.decide", TargetType: "access_review_item", TargetID: item.ID, Outcome: audit.Success, Details: details})
	return DecideReviewItem200JSONResponse(reviewItem(item)), nil
}

var reviewRefusals = map[string]int{
	"not_found":       http.StatusNotFound,
	"own_access":      http.StatusForbidden,
	"not_yours":       http.StatusForbidden,
	"closed":          http.StatusConflict,
	"applied":         http.StatusConflict,
	"informational":   http.StatusConflict,
	"invalid":         http.StatusUnprocessableEntity,
	"reason_required": http.StatusUnprocessableEntity,
	"not_owner":       http.StatusUnprocessableEntity,
}

func reviewRefusal(err error) (refused, bool) {
	var p *accessreviews.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	status, ok := reviewRefusals[p.Code]
	return refused{status: status, body: Error{Error: p.Code, Message: p.Message}}, ok
}

func (r refused) VisitCreateAccessReviewResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitGetAccessReviewResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitDecideReviewItemResponse(w http.ResponseWriter) error   { return r.write(w) }

func uuidStrings(ids []openapi_types.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

// optionalUUID is nil for an empty id.
func optionalUUID(id string) *openapi_types.UUID {
	var u openapi_types.UUID
	if id == "" || u.UnmarshalText([]byte(id)) != nil {
		return nil
	}
	return &u
}

func mustUUID(id string) openapi_types.UUID {
	var u openapi_types.UUID
	_ = u.UnmarshalText([]byte(id)) // ids come from the database
	return u
}

func accessReview(c accessreviews.Campaign) AccessReview {
	out := AccessReview{Id: mustUUID(c.ID), Name: c.Name, ReviewerRule: AccessReviewReviewerRule(c.ReviewerRule),
		Cadence: AccessReviewCadence(c.Cadence), Status: AccessReviewStatus(c.Status), StartAt: c.StartAt, DueAt: c.DueAt,
		AutoActionOnNoResponse: AccessReviewAutoActionOnNoResponse(c.AutoAction), CreatedBy: optionalUUID(c.CreatedBy),
		CreatedAt: c.CreatedAt, StartedAt: c.StartedAt, ClosedAt: c.ClosedAt, PreviousId: optionalUUID(c.PreviousID),
		Items: c.Items, Decided: c.Decided, Removed: c.Removed, ReviewerIds: []openapi_types.UUID{}}
	for _, id := range c.ReviewerIDs {
		out.ReviewerIds = append(out.ReviewerIds, mustUUID(id))
	}
	if c.GroupIDs != nil {
		groups := make([]openapi_types.UUID, len(c.GroupIDs))
		for i, id := range c.GroupIDs {
			groups[i] = mustUUID(id)
		}
		out.GroupIds = &groups
	}
	return out
}

func reviewItem(i accessreviews.Item) AccessReviewItem {
	out := AccessReviewItem{Id: mustUUID(i.ID), ReviewId: mustUUID(i.CampaignID), ReviewName: i.CampaignName, DueAt: i.DueAt,
		SubjectType: AccessReviewItemSubjectType(i.SubjectType), SubjectId: i.SubjectID, GroupId: optionalUUID(i.GroupID),
		GroupName: optional(i.GroupName), UserId: optionalUUID(i.UserID), UserName: optional(i.UserName), LastLoginAt: i.LastLoginAt,
		ReviewerId: optionalUUID(i.ReviewerID), ReviewerName: optional(i.ReviewerName), ReviewerPool: optional(i.ReviewerPool), CrossingDetail: optional(i.CrossingDetail), DataDetail: optional(i.DataDetail), SiteDetail: optional(i.SiteDetail), TemplateDetail: optional(i.TemplateDetail),
		Reason: optional(i.Reason), DecidedBy: optionalUUID(i.DecidedBy), DeciderName: optional(i.DeciderName),
		DecidedAt: i.DecidedAt, AppliedAt: i.AppliedAt, ApplyError: optional(i.ApplyError), LastIglooActivityAt: i.LastIglooActivityAt}
	if len(i.GroupPolicies) > 0 {
		policies := make([]PolicyVersionRef, len(i.GroupPolicies))
		for n, p := range i.GroupPolicies {
			policies[n] = PolicyVersionRef{Id: mustUUID(p.ID), Name: p.Name, Version: p.Version}
		}
		out.GroupPolicies = &policies
	}
	if i.Decision != "" {
		d := AccessReviewItemDecision(i.Decision)
		out.Decision = &d
	}
	return out
}

func reviewItems(items []accessreviews.Item) []AccessReviewItem {
	out := make([]AccessReviewItem, len(items))
	for i, item := range items {
		out[i] = reviewItem(item)
	}
	return out
}
