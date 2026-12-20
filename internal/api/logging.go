package api

import (
	"context"
	"io"
	"log/slog"
	"regexp"
	"sync"
)

// logFields are what every log line of one request carries (spec §19.4). The
// request ID is known when the request arrives; the signed-in person and the
// igloo it is about are learnt later, so they are filled in as found.
type logFields struct {
	requestID string
	mu        sync.Mutex
	userID    string
	iglooID   string
}

type logKey struct{}

func fieldsOf(ctx context.Context) *logFields {
	f, _ := ctx.Value(logKey{}).(*logFields)
	return f
}

// RequestID returns the ID of the request ctx belongs to, or "" outside a
// request. Calls to agents pass it on, so one ID follows the work (spec §3).
func RequestID(ctx context.Context) string {
	if f := fieldsOf(ctx); f != nil {
		return f.requestID
	}
	return ""
}

// noteLogUser and noteLogIgloo add the person and the igloo to the rest of
// the request's log lines.
func noteLogUser(ctx context.Context, id string) {
	if f := fieldsOf(ctx); f != nil {
		f.mu.Lock()
		f.userID = id
		f.mu.Unlock()
	}
}

func noteLogIgloo(ctx context.Context, id string) {
	if f := fieldsOf(ctx); f != nil {
		f.mu.Lock()
		f.iglooID = id
		f.mu.Unlock()
	}
}

// iglooPath finds the igloo an /api/igloos/{id} request is about. Only a
// well-formed ID counts, so a caller cannot put other text in the log.
var iglooPath = regexp.MustCompile(`^/api/igloos/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})(?:/|$)`)

// NewLogger writes JSON lines to w with the fields of spec §19.4: ts, level,
// msg, and from a request's context request_id, user_id and igloo_id. Each
// call names its own event. A field the call gives itself is not repeated.
func NewLogger(w io.Writer) *slog.Logger {
	return slog.New(NewLogHandler(slog.NewJSONHandler(w, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.TimeKey {
				a.Key = "ts"
			}
			return a
		},
	})))
}

// NewLogHandler wraps h so that every record logged with a request's context
// carries its fields. Under a logger made with WithGroup they nest in that
// group, as slog does with every per-record attribute.
func NewLogHandler(h slog.Handler) slog.Handler { return logHandler{h} }

type logHandler struct{ slog.Handler }

func (h logHandler) Handle(ctx context.Context, rec slog.Record) error {
	f := fieldsOf(ctx)
	if f == nil {
		return h.Handler.Handle(ctx, rec)
	}
	given := map[string]bool{}
	rec.Attrs(func(a slog.Attr) bool {
		given[a.Key] = true
		return true
	})
	f.mu.Lock()
	user, igloo := f.userID, f.iglooID
	f.mu.Unlock()
	for _, a := range []slog.Attr{slog.String("request_id", f.requestID), slog.String("user_id", user), slog.String("igloo_id", igloo)} {
		if a.Value.String() != "" && !given[a.Key] {
			rec.AddAttrs(a)
		}
	}
	return h.Handler.Handle(ctx, rec)
}

func (h logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return logHandler{h.Handler.WithAttrs(attrs)}
}

func (h logHandler) WithGroup(name string) slog.Handler {
	return logHandler{h.Handler.WithGroup(name)}
}
