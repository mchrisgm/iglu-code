package audit

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Filter narrows a search of the log; empty fields match everything.
type Filter struct {
	Actor        string // user ID
	ActorUPN     string
	ActionPrefix string
	TargetType   string
	TargetID     string
	Outcome      string
	From, To     *time.Time
	Text         string // found in the details, any case
}

// Entry is an event as an auditor reads it, personal fields opened.
type Entry struct {
	ID          int64
	TS          time.Time
	ActorUserID string
	// ActorName is the person's name, "Former user #…" once their key is
	// shredded, "Iglu" when Iglu acted, or "Unknown" for a failed sign-in.
	ActorName  string
	Roles      []string
	Provider   string
	SessionID  string
	IP         string
	UserAgent  string
	Action     string
	TargetType string
	TargetID   string
	Outcome    string
	RequestID  string
	Details    json.RawMessage
}

// Find returns up to limit events matching f, newest first, older than the
// event before (0 for the newest).
func (l *Log) Find(ctx context.Context, f Filter, before int64, limit int) ([]Entry, error) {
	p, err := l.params(ctx, f)
	if err != nil {
		return nil, err
	}
	rows, err := store.New(l.pool).FindAuditEventsNewest(ctx, store.FindAuditEventsNewestParams{
		Actor: p.Actor, UpnHmac: p.UpnHmac, ActionPrefix: p.ActionPrefix, TargetType: p.TargetType, TargetID: p.TargetID,
		Outcome: p.Outcome, FromTs: p.FromTs, ToTs: p.ToTs, Text: p.Text,
		BeforeID: pgtype.Int8{Int64: before, Valid: before > 0}, MaxRows: int32(min(limit, 1000)), // #nosec G115 -- capped just above
	})
	if err != nil {
		return nil, fmt.Errorf("audit: find: %w", err)
	}
	return newOpener(l).entries(ctx, rows)
}

// After returns up to limit events matching f after the event after, oldest
// first, for the live console's Audit source (spec §19.5).
func (l *Log) After(ctx context.Context, f Filter, after int64, limit int) ([]Entry, error) {
	p, err := l.params(ctx, f)
	if err != nil {
		return nil, err
	}
	p.AfterID = pgtype.Int8{Int64: after, Valid: after > 0}
	p.MaxRows = int32(min(limit, 1000)) // #nosec G115 -- capped just here
	rows, err := store.New(l.pool).FindAuditEventsOldest(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("audit: after: %w", err)
	}
	return newOpener(l).entries(ctx, rows)
}

// Each calls fn with every event matching f, oldest first, a page at a time.
func (l *Log) Each(ctx context.Context, f Filter, fn func(Entry) error) error {
	p, err := l.params(ctx, f)
	if err != nil {
		return err
	}
	o := newOpener(l)
	const page = 500
	var after int64
	for {
		p.AfterID = pgtype.Int8{Int64: after, Valid: after > 0}
		p.MaxRows = page
		rows, err := store.New(l.pool).FindAuditEventsOldest(ctx, p)
		if err != nil {
			return fmt.Errorf("audit: export: %w", err)
		}
		entries, err := o.entries(ctx, rows)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := fn(e); err != nil {
				return err
			}
			after = e.ID
		}
		if len(rows) < page {
			return nil
		}
	}
}

func (l *Log) params(ctx context.Context, f Filter) (store.FindAuditEventsOldestParams, error) {
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }
	at := func(t *time.Time) pgtype.Timestamptz {
		if t == nil {
			return pgtype.Timestamptz{}
		}
		return pgtype.Timestamptz{Time: *t, Valid: true}
	}
	p := store.FindAuditEventsOldestParams{
		ActionPrefix: text(likeEscape(f.ActionPrefix)), TargetType: text(f.TargetType), TargetID: text(f.TargetID),
		Outcome: text(f.Outcome), FromTs: at(f.From), ToTs: at(f.To), Text: text(likeEscape(f.Text)),
	}
	if f.Actor != "" {
		if err := p.Actor.Scan(f.Actor); err != nil {
			return p, fmt.Errorf("audit: malformed actor ID: %w", err)
		}
	}
	if f.ActorUPN != "" {
		var err error
		if p.UpnHmac, err = l.UPNIndex(ctx, store.New(l.pool), f.ActorUPN); err != nil {
			return p, err
		}
	}
	return p, nil
}

// likeEscape makes s match only itself in a LIKE pattern.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// opener opens personal fields, reading each person's key once.
type opener struct {
	l    *Log
	keys map[string]*keyring.Keyring // nil value: shredded
}

func newOpener(l *Log) *opener { return &opener{l: l, keys: map[string]*keyring.Keyring{}} }

func (o *opener) entries(ctx context.Context, rows []store.AuditEvent) ([]Entry, error) {
	out := make([]Entry, 0, len(rows))
	for _, r := range rows {
		e := Entry{
			ID: r.ID, TS: r.Ts.Time, Roles: r.ActorRoles, Provider: r.AuthProvider, SessionID: r.SessionID,
			Action: r.Action, TargetType: r.TargetType, TargetID: r.TargetID, Outcome: r.Outcome,
			RequestID: r.RequestID, Details: r.DetailsJson, ActorName: "Iglu",
		}
		if !r.ActorUserID.Valid {
			if r.Action == "auth.login" {
				e.ActorName = "Unknown"
			}
			out = append(out, e)
			continue
		}
		e.ActorUserID = r.ActorUserID.String()
		key, err := o.key(ctx, r.ActorUserID)
		if errors.Is(err, keyring.ErrOpen) || errors.Is(err, keyring.ErrUnknownKey) {
			// The keyring lost the key that sealed this person's: the event still counts.
			e.ActorName = "Unreadable #" + e.ActorUserID[:8]
			out = append(out, e)
			continue
		}
		if err != nil {
			return nil, err
		}
		if key == nil {
			e.ActorName = "Former user #" + e.ActorUserID[:8]
			out = append(out, e)
			continue
		}
		for _, f := range []struct {
			dst    *string
			sealed []byte
			name   string
		}{{&e.ActorName, r.ActorDisplayEnc, "actor_display"}, {&e.IP, r.IpEnc, "ip"}, {&e.UserAgent, r.UserAgentEnc, "user_agent"}} {
			if len(f.sealed) == 0 {
				continue
			}
			plain, err := key.Open(f.sealed, []byte("audit_events."+f.name))
			if errors.Is(err, keyring.ErrOpen) {
				// Sealed with a key since shredded: the person came back and has a new one.
				e.ActorName, e.IP, e.UserAgent = "Former user #"+e.ActorUserID[:8], "", ""
				break
			}
			if err != nil {
				return nil, fmt.Errorf("audit: open %s of event %d: %w", f.name, r.ID, err)
			}
			*f.dst = string(plain)
		}
		out = append(out, e)
	}
	return out, nil
}

// key returns a person's data key, or nil once it has been shredded.
func (o *opener) key(ctx context.Context, user pgtype.UUID) (*keyring.Keyring, error) {
	id := user.String()
	if k, seen := o.keys[id]; seen {
		return k, nil
	}
	enc, err := store.New(o.l.pool).UserDataKey(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		o.keys[id] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := o.l.keys.Open(enc, []byte("user_data_keys.key:"+id))
	if err != nil {
		return nil, fmt.Errorf("audit: open a data key: %w", err)
	}
	k, err := keyring.Parse("u:" + base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		return nil, err
	}
	o.keys[id] = k
	return k, nil
}
