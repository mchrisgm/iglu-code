package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/commandaudit"
)

// ListCommandEvents reads the commands typed in igloos' terminals for a
// command auditor (spec §12.13). The read is audited before it is answered.
func (s *Server) ListCommandEvents(ctx context.Context, request ListCommandEventsRequestObject) (ListCommandEventsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListCommandEvents401JSONResponse{Error: "unauthenticated", Message: "Sign in first."}, nil
	}
	p := request.Params
	reason, err := url.PathUnescape(p.IgluReadReason)
	if err != nil {
		return invalidFilter("The reason is not percent-encoded."), nil
	}
	q := commandaudit.Query{From: p.From, To: time.Now(), Limit: 100, Reason: reason}
	for id, into := range map[*openapi_types.UUID]*string{p.User: &q.User, p.Igloo: &q.Igloo, p.Before: &q.Before} {
		if id != nil {
			*into = id.String()
		}
	}
	if p.To != nil {
		q.To = *p.To
	}
	if p.Limit != nil {
		q.Limit = *p.Limit
	}
	rows, err := s.commands.Read(ctx, q, audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)})
	var why commandaudit.Invalid
	switch {
	case errors.As(err, &why):
		return invalidFilter(why.Error()), nil
	case err != nil:
		return nil, err
	}
	out := ListCommandEvents200JSONResponse{Events: make([]CommandEvent, len(rows))}
	for i, r := range rows {
		out.Events[i] = CommandEvent{Id: r.ID.Bytes, At: r.At.Time, IglooId: r.IglooID.Bytes, IglooName: r.IglooName, UserId: r.UserID.Bytes, UserName: r.UserName,
			Tty: r.Tty, Cwd: r.Cwd, ExitCode: int(r.ExitCode), Command: r.Command}
	}
	if len(rows) == q.Limit {
		out.NextBefore = &out.Events[len(rows)-1].Id
	}
	return out, nil
}

func (r refused) VisitListCommandEventsResponse(w http.ResponseWriter) error { return r.write(w) }
