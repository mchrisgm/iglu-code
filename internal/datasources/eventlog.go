package datasources

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"

	"golang.org/x/time/rate"
)

// EventLog writes the live console's Data source (spec §19.5): each
// credential the broker issued or refused, and connections to data sources.
// It never holds a credential. A nil one writes nothing.
type EventLog struct {
	l     *slog.Logger
	limit *rate.Limiter
}

// NewEventLog writes to l, a JSON logger, at most perSecond lines a second;
// the rest are not written.
func NewEventLog(l *slog.Logger, perSecond int) *EventLog {
	return &EventLog{l: l, limit: rate.NewLimiter(rate.Limit(perSecond), perSecond)}
}

func (e *EventLog) write(level slog.Level, msg string, args ...any) {
	if e != nil && e.limit.Allow() {
		e.l.Log(context.Background(), level, msg, args...) // #nosec G706 -- l writes JSON, which escapes control characters
	}
}

// answered writes what the broker answered r. The igloo chose slug and
// purpose, so only so much of each is kept.
func (e *EventLog) answered(r Requester, slug, purpose string, c Issue, err error) {
	slug, purpose = head(slug), head(purpose)
	about := []any{"igloo_id", r.IglooID, "user_id", r.Owner, "source", slug, "purpose", purpose}
	if err == nil {
		e.write(slog.LevelInfo, fmt.Sprintf("credential issued for %s (%s, %s)", slug, c.AuthMode, c.Mode),
			append(about, "event", "data.credential_issued", "type", c.Type, "auth_mode", c.AuthMode, "mode", c.Mode)...)
		return
	}
	code, reason := "error", "Iglu could not issue it."
	if p := (*Problem)(nil); errors.As(err, &p) {
		code, reason = p.Code, p.Message
	}
	e.write(slog.LevelWarn, fmt.Sprintf("credential refused for %s (%s)", slug, code),
		append(about, "event", "data.credential_refused", "code", code, "reason", reason)...)
}

// Proxied writes a connection to slug the egress proxy decided: reason is
// empty when it was allowed.
func (e *EventLog) Proxied(igloo, owner, slug, host string, port int, reason string) {
	to := net.JoinHostPort(host, strconv.Itoa(port))
	about := []any{"igloo_id", igloo, "user_id", owner, "source", slug, "host", host, "port", port}
	if reason == "" {
		e.write(slog.LevelInfo, "connect to "+slug+" at "+to, append(about, "event", "data.connect")...)
		return
	}
	e.write(slog.LevelWarn, "connect to "+slug+" at "+to+" refused ("+reason+")", append(about, "event", "data.connect_refused", "reason", reason)...)
}

// Direct writes the connections the igloo gateway counted since its last read,
// which is every minute.
func (e *EventLog) Direct(counts []Traffic) {
	for _, t := range counts {
		if t.Connections > 0 {
			e.write(slog.LevelInfo, fmt.Sprintf("%d new connection(s) to %s", t.Connections, t.Source),
				"event", "data.connections", "igloo_id", t.Igloo, "user_id", t.Owner, "source", t.Source, "connections", t.Connections, "bytes_up", t.BytesUp, "bytes_down", t.BytesDown)
		}
	}
}

func head(s string) string {
	r := []rune(s)
	return string(r[:min(len(r), 64)])
}
