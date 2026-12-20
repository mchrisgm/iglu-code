package api

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

// SendIglooMessage gives an igloo's owner an in-app notice from an admin, a
// row action of the live console (spec §19.5). Needs igloos.control for the
// owner; no fresh sign-in, as it changes nothing of theirs.
func (s *Server) SendIglooMessage(ctx context.Context, request SendIglooMessageRequestObject) (SendIglooMessageResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return SendIglooMessage401JSONResponse(unauthenticated), nil
	}
	text := ""
	if request.Body != nil {
		text = strings.TrimSpace(request.Body.Text)
	}
	if text == "" || utf8.RuneCountInString(text) > 1000 || !utf8.ValidString(text) {
		return SendIglooMessage400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: "Write a message of up to 1,000 characters."}}, nil
	}
	ig, see, may, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	switch {
	case err != nil:
		return nil, err
	case !see:
		return SendIglooMessage404JSONResponse(noIgloo.body), nil
	case !may:
		return SendIglooMessage403JSONResponse{Error: "forbidden", Message: "Denied: messaging the owner needs igloos.control for them."}, nil
	}
	delivered := false
	if s.notify != nil {
		n, err := s.notify.Send(ctx, []string{ig.OwnerID.String()}, notify.Notice{
			Kind: notify.IglooAdminMessage, Severity: "warning", Link: "/igloos/" + ig.ID.String(),
			Title: session.DisplayName + " wrote about " + ig.Name, Body: text,
		})
		if err != nil {
			return nil, err
		}
		delivered = n > 0
	}
	s.record(ctx, audit.Event{Action: "igloo.message", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
		Details: map[string]any{"owner": ig.OwnerID.String(), "text": text, "delivered": delivered}})
	return SendIglooMessage200JSONResponse{Delivered: delivered}, nil
}
