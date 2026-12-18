package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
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
	for _, ig := range got {
		out.Igloos = append(out.Igloos, igloo(ig))
	}
	return out, nil
}

// GetIgloo returns one igloo to its owner, or to whoever may see every
// igloo in the owner's part of the organisation.
func (s *Server) GetIgloo(ctx context.Context, request GetIglooRequestObject) (GetIglooResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetIgloo401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String())
	if err != nil {
		return nil, err
	}
	if !see {
		return GetIgloo404JSONResponse(noIgloo.body), nil
	}
	return GetIgloo200JSONResponse(igloo(ig)), nil
}

// StartIgloo starts a stopped igloo (spec §12.6).
func (s *Server) StartIgloo(ctx context.Context, request StartIglooRequestObject) (StartIglooResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "start", s.startIgloo)
}

// StopIgloo stops a running igloo (spec §12.6).
func (s *Server) StopIgloo(ctx context.Context, request StopIglooRequestObject) (StopIglooResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "stop", s.stopIgloo)
}

func (s *Server) startIgloo(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
	return s.igloos.Start(ctx, id, by)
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
	do := func() (int, []byte, error) {
		a, err := s.iglooActOn(ctx, session, id, name, act)
		return a.status, a.body, err
	}
	if key == nil {
		status, body, err := do()
		return answer{status, body}, err
	}
	if !idempotencyKey.MatchString(*key) {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_idempotency_key",
			Message: "Send an Idempotency-Key of 1 to 255 printable ASCII characters."}})
	}
	status, body, err := s.igloos.Once(ctx, session.UserID, *key, name, id, do)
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
	ig, see, control, err := s.iglooFor(ctx, session, id)
	if err != nil {
		return answer{}, err
	}
	switch {
	case !see && !control:
		return refusedAnswer(noIgloo)
	case !control:
		return refusedAnswer(refused{status: http.StatusForbidden, body: Error{Error: "forbidden",
			Message: "Denied: only the owner, or an admin with igloos.control, can do this."}})
	case ig.OwnerID.String() != session.UserID && time.Since(session.AuthenticatedAt) > s.stepUpWindow():
		// Acting on someone else's igloo is an admin action (spec §4).
		return refusedAnswer(stepUpRequired)
	}
	by := audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)}
	ig, err = act(ctx, id, by)
	var busy *igloos.Busy
	switch {
	case errors.Is(err, igloos.ErrNotFound):
		return refusedAnswer(noIgloo)
	case errors.As(err, &busy):
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "busy",
			Message: "The igloo is " + busy.Status + " just now, so it can't " + name + ". Try again when it has finished."}})
	case err != nil:
		return answer{}, err
	}
	body, err := json.Marshal(igloo(ig))
	return answer{http.StatusAccepted, body}, err
}

// iglooFor returns the igloo and whether the session may see it and control
// it: its owner may do both; an admin role (Microsoft sessions only) may
// with igloos.read_all and igloos.control for the owner's part of the
// organisation. An igloo that does not exist is seen by no one.
func (s *Server) iglooFor(ctx context.Context, session identity.Session, id string) (ig igloos.Igloo, see, control bool, err error) {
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
	if s.roles == nil || session.AuthProvider != identity.Microsoft {
		return ig, false, false, nil
	}
	held, err := s.roles.Effective(ctx, session.UserID, true)
	if err != nil {
		return ig, false, false, err
	}
	on, err := s.roles.ResourceOf(ctx, ig.OwnerID.String())
	if err != nil {
		return ig, false, false, err
	}
	control = held.Authorize("igloos.control", on).Allowed
	return ig, control || held.Authorize("igloos.read_all", on).Allowed, control, nil
}

func igloo(ig igloos.Igloo) Igloo {
	return Igloo{
		Id: ig.ID.Bytes, OwnerId: ig.OwnerID.Bytes, Name: ig.Name, Description: ig.Description,
		Status: IglooStatus(ig.Status), StatusDetail: ig.StatusDetail, Error: ig.Error,
		TemplateId: ig.TemplateID, TemplateVersion: ig.TemplateVersion,
		CreatedAt: ig.CreatedAt.Time, StatusAt: ig.StatusAt.Time,
	}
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

func (a answer) VisitStartIglooResponse(w http.ResponseWriter) error { return a.write(w) }
func (a answer) VisitStopIglooResponse(w http.ResponseWriter) error  { return a.write(w) }
