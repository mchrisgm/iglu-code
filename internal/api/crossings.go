package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

// ListBarrierCrossings is the crossings register (spec §5.9).
func (s *Server) ListBarrierCrossings(ctx context.Context, _ ListBarrierCrossingsRequestObject) (ListBarrierCrossingsResponseObject, error) {
	all, err := s.barriers.Crossings(ctx, "")
	if err != nil {
		return nil, err
	}
	return ListBarrierCrossings200JSONResponse{Crossings: crossingRows(all)}, nil
}

// ListMyBarrierCrossings lists the crossings the caller is part of.
func (s *Server) ListMyBarrierCrossings(ctx context.Context, _ ListMyBarrierCrossingsRequestObject) (ListMyBarrierCrossingsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMyBarrierCrossings401JSONResponse{unauthenticated}, nil
	}
	mine, err := s.barriers.Crossings(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	return ListMyBarrierCrossings200JSONResponse{Crossings: crossingRows(mine)}, nil
}

// RequestBarrierCrossing asks for the caller to cross a barrier.
func (s *Server) RequestBarrierCrossing(ctx context.Context, request RequestBarrierCrossingRequestObject) (RequestBarrierCrossingResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return RequestBarrierCrossing401JSONResponse{unauthenticated}, nil
	}
	b := request.Body
	other, err := s.barriers.FindPerson(ctx, b.Counterpart)
	if err != nil {
		return nil, err
	}
	if other == "" {
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "Nobody in Iglu has that email address or sign-in name."},
			details: map[string]any{"field": "counterpart"}}, nil
	}
	c, no, err := s.requestCrossing(ctx, session.UserID, other, b.Reason, b.Days)
	switch {
	case err != nil:
		return nil, err
	case no != nil:
		return *no, nil
	}
	return RequestBarrierCrossing201JSONResponse(c), nil
}

// CreateBarrierCrossing asks for a crossing on someone's behalf.
func (s *Server) CreateBarrierCrossing(ctx context.Context, request CreateBarrierCrossingRequestObject) (CreateBarrierCrossingResponseObject, error) {
	b := request.Body
	c, no, err := s.requestCrossing(ctx, b.User.String(), b.Counterpart.String(), b.Reason, b.Days)
	switch {
	case err != nil:
		return nil, err
	case no != nil:
		return *no, nil
	}
	return CreateBarrierCrossing201JSONResponse(c), nil
}

// requestCrossing stores the request, audits it and tells the approvers;
// it answers the refusal to send instead, if any.
func (s *Server) requestCrossing(ctx context.Context, user, other, reason string, days int) (BarrierCrossing, *refused, error) {
	c, err := s.barriers.Request(ctx, user, other, reason, days)
	if r, no := crossingRefusal(err); no {
		return BarrierCrossing{}, &r, nil
	}
	if err != nil {
		return BarrierCrossing{}, nil, err
	}
	s.record(ctx, crossingEvent("barrier.crossing_request", c))
	s.tell(ctx, s.holders(ctx, "barriers.cross_approve", c.User), notify.Notice{Kind: notify.CrossingPending, Link: "/admin/barriers",
		Title: c.UserName + " asks to cross " + c.Barrier, Body: "With " + c.CounterpartName + " for " + strconv.Itoa(c.Days) + " days: " + c.Reason})
	return crossingRow(c), nil, nil
}

// DecideBarrierCrossing approves, rejects or revokes a crossing.
func (s *Server) DecideBarrierCrossing(ctx context.Context, request DecideBarrierCrossingRequestObject) (DecideBarrierCrossingResponseObject, error) {
	session, _ := currentSession(ctx)
	note := ""
	if request.Body != nil {
		note = deref(request.Body.Note)
	}
	var c barriers.Crossing
	var err error
	switch request.Decision {
	case DecideBarrierCrossingParamsDecisionApprove, DecideBarrierCrossingParamsDecisionReject:
		c, err = s.barriers.Decide(ctx, request.Id.String(), session.UserID, request.Decision == DecideBarrierCrossingParamsDecisionApprove, note)
	default:
		c, err = s.barriers.Revoke(ctx, request.Id.String(), note)
	}
	if r, no := crossingRefusal(err); no {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, crossingEvent("barrier.crossing_"+string(request.Decision), c))
	n := notify.Notice{Kind: notify.CrossingDecided, Link: "/profile", Title: "Your crossing of " + c.Barrier + " was " + crossingWords[request.Decision],
		Body: "With " + c.CounterpartName + "."}
	if request.Decision != DecideBarrierCrossingParamsDecisionApprove {
		n.Severity = "warning"
	}
	if note != "" {
		n.Body += " " + session.DisplayName + " wrote: " + note
	}
	s.tell(ctx, []string{c.User}, n)
	return DecideBarrierCrossing200JSONResponse(crossingRow(c)), nil
}

var crossingWords = map[DecideBarrierCrossingParamsDecision]string{DecideBarrierCrossingParamsDecisionApprove: "approved", DecideBarrierCrossingParamsDecisionReject: "rejected", DecideBarrierCrossingParamsDecisionRevoke: "revoked"}

// ExportBarrierCrossings downloads the register as CSV.
func (s *Server) ExportBarrierCrossings(ctx context.Context, _ ExportBarrierCrossingsRequestObject) (ExportBarrierCrossingsResponseObject, error) {
	all, err := s.barriers.Crossings(ctx, "")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"id", "barrier", "user", "counterpart", "reason", "status", "days", "created_at", "decided_by", "decided_at", "expires_at", "note"})
	when := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	for _, c := range all {
		_ = w.Write([]string{c.ID, csvSafe(c.Barrier), csvSafe(c.UserName), csvSafe(c.CounterpartName), csvSafe(c.Reason), c.Status, strconv.Itoa(c.Days),
			c.CreatedAt.UTC().Format(time.RFC3339), csvSafe(c.DecidedByName), when(c.DecidedAt), when(c.ExpiresAt), csvSafe(c.Note)})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "barrier.crossings_export", TargetType: "barrier", Outcome: audit.Success, Details: map[string]any{"rows": len(all)}})
	name := `attachment; filename="barrier-crossings-` + time.Now().UTC().Format("20060102") + `.csv"`
	return ExportBarrierCrossings200TextcsvResponse{Body: &buf, Headers: ExportBarrierCrossings200ResponseHeaders{ContentDisposition: &name},
		ContentLength: int64(buf.Len())}, nil
}

func crossingRows(in []barriers.Crossing) []BarrierCrossing {
	out := make([]BarrierCrossing, len(in))
	for i, c := range in {
		out[i] = crossingRow(c)
	}
	return out
}

func crossingRow(c barriers.Crossing) BarrierCrossing {
	out := BarrierCrossing{Id: mustUUID(c.ID), Barrier: NamedRef{Id: mustUUID(c.BarrierID), Name: c.Barrier},
		User: NamedRef{Id: mustUUID(c.User), Name: c.UserName}, Counterpart: NamedRef{Id: mustUUID(c.Counterpart), Name: c.CounterpartName},
		Reason: c.Reason, Status: BarrierCrossingStatus(c.Status), Days: c.Days, CreatedAt: c.CreatedAt, DecidedAt: c.DecidedAt,
		Note: c.Note, ExpiresAt: c.ExpiresAt}
	if id, err := uuid.Parse(c.DecidedBy); err == nil {
		out.DecidedBy = &NamedRef{Id: id, Name: c.DecidedByName}
	}
	return out
}

// crossingEvent records a crossing as it now stands, people by id.
func crossingEvent(action string, c barriers.Crossing) audit.Event {
	return audit.Event{Action: action, TargetType: "barrier_crossing", TargetID: c.ID, Outcome: audit.Success,
		Details: map[string]any{"barrier": c.BarrierID, "user": c.User, "counterpart": c.Counterpart, "reason": c.Reason, "days": c.Days,
			"status": c.Status, "note": c.Note}}
}

var crossingRefusals = map[string]int{
	"not_found": http.StatusNotFound, "invalid": http.StatusUnprocessableEntity, "not_needed": http.StatusConflict,
	"not_crossable": http.StatusConflict, "duplicate": http.StatusConflict, "decided": http.StatusConflict, "own_crossing": http.StatusForbidden,
}

func crossingRefusal(err error) (refused, bool) {
	r, ok := barrierRefusal(err)
	if ok {
		r.status = crossingRefusals[r.body.Error]
	}
	return r, ok
}

func (r refused) VisitRequestBarrierCrossingResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitCreateBarrierCrossingResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r refused) VisitDecideBarrierCrossingResponse(w http.ResponseWriter) error  { return r.write(w) }
