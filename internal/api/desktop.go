package api

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/coder/websocket"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/desktop"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// desktopMessage is more than guacamole-common-js puts into one message.
	desktopMessage = 128 << 10
	// desktopPatience is how long a browser may take nothing before Iglu hangs up.
	desktopPatience = 15 * time.Second
)

// OpenDesktop is the WebSocket that shows a Windows igloo's desktop (spec
// §12.18).
func (s *Server) OpenDesktop(ctx context.Context, request OpenDesktopRequestObject) (OpenDesktopResponseObject, error) {
	x := ctx.Value(exchangeKey{}).(exchange)
	session, ok := currentSession(ctx)
	if !ok {
		return OpenDesktop401JSONResponse{ErrorJSONResponse(unauthenticated)}, nil
	}
	if s.desktops == nil {
		return OpenDesktop503JSONResponse(noDesktops), nil
	}
	ig, err := s.desktops.Find(ctx, session, request.Igloo.String())
	if errors.Is(err, desktop.ErrNotFound) {
		return OpenDesktop404JSONResponse{Error: "not_found", Message: "You have no such Windows igloo."}, nil
	}
	if err != nil {
		return nil, err
	}
	// As in GetLiveSocket, but last: a page whose socket did not open cannot see
	// why, and reads the answers above with a plain GET.
	if !sameOrigin(x.r) {
		return OpenDesktop403JSONResponse{Error: "bad_origin", Message: "This request did not come from Iglu's own pages."}, nil
	}
	conn, err := websocket.Accept(x.w, x.r, &websocket.AcceptOptions{Subprotocols: []string{"guacamole"}})
	if err != nil {
		return nil, nil // Accept has answered the request
	}
	defer func() { _ = conn.CloseNow() }() // after Close this does nothing
	conn.SetReadLimit(desktopMessage)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		select {
		case <-s.liveDone:
			stop()
		case <-ctx.Done():
		}
	}()
	p := request.Params
	s.desktops.Serve(ctx, desktop.Visitor{Session: session, Audit: s.record,
		Screen: desktop.Screen{Width: deref(p.Width), Height: deref(p.Height), DPI: deref(p.Dpi), Timezone: deref(p.Timezone)},
	}, ig, desktopSocket{context.WithoutCancel(ctx), conn})
	return nil, nil
}

var noDesktops = ErrorJSONResponse{Error: "desktops_unavailable", Message: "This server does not show desktops."}

// desktopSocket is a browser's end of a desktop. The relay ends it by Close.
type desktopSocket struct {
	ctx  context.Context //nolint:containedctx // the request's values, for calls that take a context
	conn *websocket.Conn
}

func (d desktopSocket) Read() ([]byte, error) {
	kind, b, err := d.conn.Read(d.ctx)
	if err == nil && kind != websocket.MessageText {
		err = errors.New("a desktop's page sent bytes, not text")
	}
	return b, err
}

func (d desktopSocket) Write(message []byte) error {
	ctx, cancel := context.WithTimeout(d.ctx, desktopPatience)
	defer cancel()
	return d.conn.Write(ctx, websocket.MessageText, message)
}

func (d desktopSocket) Close() { _ = d.conn.Close(websocket.StatusNormalClosure, "") }

// ListDesktopRecordings lists the recorded desktops for a command auditor (spec
// §12.18). The read is audited before it is answered.
func (s *Server) ListDesktopRecordings(ctx context.Context, request ListDesktopRecordingsRequestObject) (ListDesktopRecordingsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListDesktopRecordings401JSONResponse{ErrorJSONResponse(unauthenticated)}, nil
	}
	if s.desktops == nil {
		return ListDesktopRecordings503JSONResponse(noDesktops), nil
	}
	p := request.Params
	reason, err := url.PathUnescape(p.IgluReadReason)
	if err != nil {
		return ListDesktopRecordings422JSONResponse{Error: "invalid", Message: "The reason is not percent-encoded."}, nil
	}
	q := desktop.Query{From: p.From, To: time.Now(), Limit: 50, Reason: reason}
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
	rows, err := s.desktops.List(ctx, q, audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)})
	if why, ok := errors.AsType[desktop.Invalid](err); ok {
		return ListDesktopRecordings422JSONResponse{Error: "invalid", Message: why.Error()}, nil
	}
	if err != nil {
		return nil, err
	}
	out := ListDesktopRecordings200JSONResponse{Recordings: make([]DesktopRecording, len(rows))}
	for i, r := range rows {
		out.Recordings[i] = desktopRecording(r)
	}
	if len(rows) == q.Limit {
		out.NextBefore = &out.Recordings[len(rows)-1].Id
	}
	return out, nil
}

func desktopRecording(r store.DesktopSessionsRow) DesktopRecording {
	out := DesktopRecording{Id: r.ID.Bytes, IglooId: r.IglooID.Bytes, IglooName: r.IglooName, OwnerId: r.OwnerID.Bytes, OwnerName: r.OwnerName,
		UserId: r.UserID.Bytes, UserName: r.UserName, StartedAt: r.StartedAt.Time, Bytes: r.Bytes}
	if r.EndedAt.Valid {
		out.EndedAt = &r.EndedAt.Time
	}
	return out
}

// PlayDesktopRecording sends one recording to a command auditor's browser.
func (s *Server) PlayDesktopRecording(ctx context.Context, request PlayDesktopRecordingRequestObject) (PlayDesktopRecordingResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return PlayDesktopRecording401JSONResponse{ErrorJSONResponse(unauthenticated)}, nil
	}
	if s.desktops == nil {
		return PlayDesktopRecording503JSONResponse(noDesktops), nil
	}
	reason, err := url.PathUnescape(request.Params.IgluReadReason)
	if err != nil {
		return PlayDesktopRecording422JSONResponse{Error: "invalid", Message: "The reason is not percent-encoded."}, nil
	}
	r, err := s.desktops.Play(ctx, request.Id.String(), reason, audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)})
	if why, ok := errors.AsType[desktop.Invalid](err); ok {
		return PlayDesktopRecording422JSONResponse{Error: "invalid", Message: why.Error()}, nil
	}
	switch {
	case errors.Is(err, desktop.ErrNotFound):
		return PlayDesktopRecording404JSONResponse{Error: "not_found", Message: "There is no such recording."}, nil
	case errors.Is(err, desktop.ErrNoFile):
		return PlayDesktopRecording404JSONResponse{Error: "no_file", Message: "The recording's file is not in its folder any more. Tell your administrator."}, nil
	case err != nil:
		return nil, err
	}
	return PlayDesktopRecording200ApplicationoctetStreamResponse{Body: r.Body, ContentLength: r.Size}, nil // which closes it
}
