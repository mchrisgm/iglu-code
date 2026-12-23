package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
)

// EditIglooSettings stores the owner's edited settings for their igloo,
// checked again against their entitlements as at create (spec §5.4).
func (s *Server) EditIglooSettings(ctx context.Context, request EditIglooSettingsRequestObject) (EditIglooSettingsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return refusedAnswer(refused{status: http.StatusUnauthorized, body: Error(unauthenticated)})
	}
	b := request.Body
	if b == nil || b.Settings == nil || len(b.Settings) > 200 {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Send the settings as an object of at most 200 entries."}})
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	switch {
	case err != nil:
		return nil, err
	case !see:
		return refusedAnswer(noIgloo)
	case ig.OwnerID.String() != session.UserID:
		return refusedAnswer(refused{status: http.StatusForbidden, body: Error{Error: "owner_only", Message: "Only the igloo's owner can edit its settings."}})
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	ents = entitlements.ForKind(ents, ig.WorkspaceKind)
	if ig.Practice {
		ents = igloos.PracticeEntitlements(ents)
	}
	// A setting the dialog does not draw keeps its stored value, not the
	// default, cut back to today's rights: only what was sent can be tampering.
	asked, err := withinRights(ents, igloo(ig).Settings)
	if err != nil {
		return nil, err
	}
	maps.Copy(asked, b.Settings)
	settings, refusal, err := s.checkSettings(ctx, session.UserID, ents, asked, func(field string) bool {
		_, sent := b.Settings[field]
		return sent
	})
	if refusal != nil || err != nil {
		return *refusal, err
	}
	billTo := ""
	if b.BillingGroup != nil && b.BillingGroup.String() != ig.BillingGroupID.String() {
		var no *refused
		if billTo, no, err = s.pickBilling(ctx, session.UserID, ents, b.BillingGroup.String()); err != nil {
			return nil, err
		} else if no != nil {
			return refusedAnswer(*no)
		}
	}
	ig, restart, err := s.igloos.EditSettings(ctx, request.Id.String(), audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)}, settings, billTo)
	var busy *igloos.Busy
	var no *igloos.Refusal
	switch {
	case errors.Is(err, igloos.ErrNotFound):
		return refusedAnswer(noIgloo)
	case errors.As(err, &busy):
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "busy",
			Message: "The igloo is " + busy.Status + " just now. Edit its settings when it is running, stopped or saved."}})
	case errors.As(err, &no):
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: no.Code, Message: no.Message}})
	case err != nil:
		return nil, err
	}
	body, err := json.Marshal(EditIglooSettings200JSONResponse{Igloo: igloo(ig), Restart: restart})
	return answer{http.StatusOK, body}, err
}

func (a answer) VisitEditIglooSettingsResponse(w http.ResponseWriter) error { return a.write(w) }
