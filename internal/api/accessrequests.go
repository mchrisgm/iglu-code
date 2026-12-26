package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/accessrequests"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// ListMyAccessRequests lists the signed-in person's requests (spec §5.5).
func (s *Server) ListMyAccessRequests(ctx context.Context, _ ListMyAccessRequestsRequestObject) (ListMyAccessRequestsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMyAccessRequests401JSONResponse{unauthenticated}, nil
	}
	mine, err := s.accessRequests.Mine(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out := make([]AccessRequest, len(mine)) // never null in JSON
	for i, r := range mine {
		if out[i], err = accessRequest(r); err != nil {
			return nil, err
		}
	}
	err = withTickets(ctx, s, ticketing.AccessRequest, out, func(r *AccessRequest) (openapi_types.UUID, **RequestTicket) { return r.Id, &r.Ticket })
	return ListMyAccessRequests200JSONResponse{Requests: out}, err
}

// CreateAccessRequest asks for a locked feature for some days.
func (s *Server) CreateAccessRequest(ctx context.Context, request CreateAccessRequestRequestObject) (CreateAccessRequestResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return CreateAccessRequest401JSONResponse{unauthenticated}, nil
	}
	b := request.Body
	value, err := json.Marshal(b.Value)
	if err != nil {
		return nil, err
	}
	r, err := s.accessRequests.Create(ctx, session.UserID, accessrequests.Draft{Field: b.Field, Value: value, Justification: b.Justification, Days: b.Days})
	if refused, ok := accessRefusal(err); ok {
		return refused, nil
	}
	if err != nil {
		return nil, err
	}
	s.tellDeciders(ctx, session, r)
	s.record(ctx, audit.Event{Action: "access_request.create", TargetType: "access_request", TargetID: r.ID, Outcome: audit.Success,
		Details: map[string]any{"field": r.Field, "value": r.Value, "days": r.Days, "justification": r.Justification}})
	out, err := accessRequest(r)
	return CreateAccessRequest201JSONResponse(out), err
}

// ListRequestableFields lists what a person can request access to: nothing at
// home, where nobody else decides and the features have switches (home spec
// §44.3).
func (s *Server) ListRequestableFields(ctx context.Context, _ ListRequestableFieldsRequestObject) (ListRequestableFieldsResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return ListRequestableFields401JSONResponse{unauthenticated}, nil
	}
	defs := definitions(func(f registry.Definition) bool { return s.home == nil && accessrequests.Requestable(f) })
	return ListRequestableFields200JSONResponse{MaxDays: s.accessRequests.MaxDays(), Fields: defs.Settings, Categories: defs.Categories}, nil
}

// WithdrawAccessRequest closes one's own open request.
func (s *Server) WithdrawAccessRequest(ctx context.Context, request WithdrawAccessRequestRequestObject) (WithdrawAccessRequestResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return WithdrawAccessRequest401JSONResponse{unauthenticated}, nil
	}
	err := s.accessRequests.Withdraw(ctx, session.UserID, request.Id.String())
	if refused, ok := accessRefusal(err); ok {
		return refused, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "access_request.withdraw", TargetType: "access_request", TargetID: request.Id.String(), Outcome: audit.Success})
	return WithdrawAccessRequest204Response{}, nil
}

// ListAccessRequestsToDecide lists the open requests the caller may decide.
func (s *Server) ListAccessRequestsToDecide(ctx context.Context, _ ListAccessRequestsToDecideRequestObject) (ListAccessRequestsToDecideResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListAccessRequestsToDecide401JSONResponse{unauthenticated}, nil
	}
	open, err := s.accessRequests.Pending(ctx, s.decider(session))
	if err != nil {
		return nil, err
	}
	out := make([]PendingAccessRequest, len(open))
	for i, p := range open {
		out[i] = PendingAccessRequest{User: p.User, Field: p.Field, Justification: p.Justification, Days: p.Days, CreatedAt: p.CreatedAt, Escalated: p.Escalated}
		if err := json.Unmarshal(p.Value, &out[i].Value); err != nil {
			return nil, err
		}
		if err := out[i].Id.UnmarshalText([]byte(p.ID)); err != nil {
			return nil, err
		}
		if err := out[i].UserId.UnmarshalText([]byte(p.UserID)); err != nil {
			return nil, err
		}
	}
	err = withTickets(ctx, s, ticketing.AccessRequest, out, func(r *PendingAccessRequest) (openapi_types.UUID, **RequestTicket) { return r.Id, &r.Ticket })
	return ListAccessRequestsToDecide200JSONResponse{Requests: out}, err
}

// DecideAccessRequest approves or denies an open request.
func (s *Server) DecideAccessRequest(ctx context.Context, request DecideAccessRequestRequestObject) (DecideAccessRequestResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return DecideAccessRequest401JSONResponse{unauthenticated}, nil
	}
	// A decision changes what someone may do, so it is a change like an
	// admin's (spec §4, step-up). Only a company session can decide at
	// all, so any other is told why instead of being sent to sign in again.
	if session.Company && time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return stepUpRequired, nil
	}
	if no, err := s.inTicket(ctx, ticketing.AccessRequest, request.Id.String()); no != nil || err != nil {
		return no, err
	}
	r, err := s.accessRequests.Decide(ctx, request.Id.String(), s.decider(session), request.Body.Approve, deref(request.Body.Note))
	if refused, ok := accessRefusal(err); ok {
		return refused, nil
	}
	if err != nil {
		return nil, err
	}
	s.accessDecided(ctx, r)
	out, err := accessRequest(r)
	return DecideAccessRequest200JSONResponse(out), err
}

// accessDecided is what follows a decision. Storing the grant wakes the
// reconcile loop, through the triggers on overrides (migration 00019).
func (s *Server) accessDecided(ctx context.Context, r accessrequests.Request) {
	s.tellRequester(ctx, r)
	s.record(ctx, audit.Event{Action: "access_request.decide", TargetType: "access_request", TargetID: r.ID, Outcome: audit.Success,
		Details: map[string]any{"status": r.Status, "field": r.Field, "value": r.Value, "days": r.Days, "note": r.Note, "grant_expires_at": r.GrantExpiresAt}})
}

// decider is the session as someone deciding access requests: owning groups
// and holding access_requests.decide both count only with the company sign-in.
func (s *Server) decider(session identity.Session) accessrequests.Decider {
	admin := session.Admin()
	return accessrequests.Decider{UserID: session.UserID, Owner: admin, Holds: func(ctx context.Context, requester string) (bool, error) {
		if !admin || s.roles == nil {
			return false, nil
		}
		held, err := s.roles.Effective(ctx, session.UserID, true)
		if err != nil {
			return false, err
		}
		on, err := s.roles.ResourceOf(ctx, requester)
		if err != nil {
			return false, err
		}
		return held.Authorize("access_requests.decide", on).Allowed, nil
	}, Across: func(ctx context.Context, requester string) (bool, error) {
		// A request is never routed across an information barrier (§5.9).
		stop, err := s.barrierBetween(ctx, session, requester)
		return stop != nil, err
	}}
}

func accessRequest(r accessrequests.Request) (AccessRequest, error) {
	out := AccessRequest{Field: r.Field, Justification: r.Justification, Days: r.Days, Status: AccessRequestStatus(r.Status), Note: r.Note,
		CreatedAt: r.CreatedAt, DecidedAt: r.DecidedAt, DecidedBy: r.DecidedBy, GrantExpiresAt: r.GrantExpiresAt}
	if err := json.Unmarshal(r.Value, &out.Value); err != nil {
		return out, err
	}
	return out, out.Id.UnmarshalText([]byte(r.ID))
}

// accessRefusals are the answers to what the accessrequests package refuses.
var accessRefusals = map[string]int{
	"not_found":     http.StatusNotFound,
	"duplicate":     http.StatusConflict,
	"decided":       http.StatusConflict,
	"own_request":   http.StatusForbidden,
	"not_routed":    http.StatusForbidden,
	"forbidden":     http.StatusForbidden,
	"invalid":       http.StatusUnprocessableEntity,
	"invalid_field": http.StatusUnprocessableEntity,
}

func accessRefusal(err error) (refused, bool) {
	var p *accessrequests.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	status, ok := accessRefusals[p.Code]
	r := refused{status: status, body: Error{Error: p.Code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, ok
}

func (r refused) VisitCreateAccessRequestResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitWithdrawAccessRequestResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDecideAccessRequestResponse(w http.ResponseWriter) error   { return r.write(w) }

// tellDeciders tells who decides a new request first: the owners of the
// requester's groups, or, when they have none, everyone who may decide any
// request (spec §5.5, §22). Helpdesk hears about a request the owners left
// for two business days from internal/reminders.
func (s *Server) tellDeciders(ctx context.Context, session identity.Session, r accessrequests.Request) {
	if s.notify == nil {
		return
	}
	deciders, err := s.notify.OwnersOfGroupsOf(ctx, session.UserID)
	if err != nil {
		slog.ErrorContext(ctx, "cannot list who to tell", "event", "notify.recipients_failed", "error", err.Error())
	}
	if len(deciders) == 0 {
		deciders = s.holders(ctx, "access_requests.decide", session.UserID)
	}
	s.tell(ctx, deciders, notify.Notice{
		Kind:  notify.AccessRequestPending,
		Asks:  ticketing.AccessRequest,
		Title: session.DisplayName + " asked for access",
		Body:  requestSummary(r) + " " + r.Justification,
		Link:  "/requests",
	})
}

// tellRequester tells the requester how their request was decided.
func (s *Server) tellRequester(ctx context.Context, r accessrequests.Request) {
	n := notify.Notice{Kind: notify.AccessRequestDecided, Link: "/profile",
		Body: requestSummary(r)}
	if r.Status == "approved" {
		n.Title = "Your access request was approved"
	} else {
		n.Title, n.Severity = "Your access request was denied", "warning"
	}
	if r.Note != "" {
		n.Body += " " + r.DecidedBy + " wrote: " + r.Note
	}
	s.tell(ctx, []string{r.UserID}, n)
}

// requestSummary says what was asked for in words: "Docker: On, for 1 day."
func requestSummary(r accessrequests.Request) string {
	days := fmt.Sprintf("%d days", r.Days)
	if r.Days == 1 {
		days = "1 day"
	}
	return fmt.Sprintf("%s, for %s.", accessrequests.Summary(r.Field, r.Value), days)
}
