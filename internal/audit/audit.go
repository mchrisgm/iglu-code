// Package audit writes the audit log (spec §21): append-only rows in one
// SHA-256 hash chain, with personal fields sealed by each person's own data
// key so that erasing the key hides them without breaking the chain (§21.1).
package audit

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Outcomes of an audited action.
const (
	Success = "success"
	Failure = "failure"
	Denied  = "denied"
)

// chainKey names the advisory lock that guards the chain: "iglu audit".
const chainKey int64 = 0x69676c7561756474

var action = regexp.MustCompile(`^[a-z][a-z_]*(\.[a-z][a-z_]*)+$`)

// Actor is who did something. A zero Actor is Iglu itself.
type Actor struct {
	UserID    string
	Display   string
	UPN       string
	Roles     []string
	Provider  string
	SessionID string
	IP        string
	UserAgent string
}

// Event is one audited action. Details must hold no personal data, tokens or
// secret values (spec §21): name people by user ID.
type Event struct {
	Actor      Actor
	Action     string
	TargetType string
	TargetID   string
	Outcome    string
	RequestID  string
	Details    map[string]any
}

// Log writes and verifies the audit chain.
type Log struct {
	pool *store.DB
	keys *keyring.Keyring
	Now  func() time.Time
	// Broken, when set, raises the alert after the nightly check finds the
	// chain broken at the given row (spec §21).
	Broken func(ctx context.Context, brokenAt int64)
}

// New returns a Log that seals personal fields under keys.
func New(pool *pgxpool.Pool, keys *keyring.Keyring) *Log {
	return &Log{pool: store.Route(pool), keys: keys, Now: time.Now}
}

// Write records events in a transaction of their own.
func (l *Log) Write(ctx context.Context, events ...Event) error {
	if kept, ok := ctx.Value(keptKey{}).(*[]Event); ok && store.InTx(ctx) {
		for _, e := range events {
			*kept = append(*kept, tagged(ctx, e))
		}
		return nil
	}
	return pgx.BeginFunc(ctx, l.pool, func(tx pgx.Tx) error { return l.Record(ctx, tx, events...) })
}

// InTx runs change in one transaction with the events that Write is given
// under its context: all of it stays, or nothing does. A caller who hangs up
// once the change is made does not undo it.
func (l *Log) InTx(ctx context.Context, change func(ctx context.Context) error) error {
	tx, err := l.pool.Begin(ctx)
	if err != nil {
		return err
	}
	done := context.WithoutCancel(ctx)
	defer func() { _ = tx.Rollback(done) }() // a no-op after Commit
	in, write := l.Keep(ctx, tx)
	if err := change(in); err != nil {
		return err
	}
	if err := write(); err != nil {
		return err
	}
	return tx.Commit(done)
}

type keptKey struct{}

// Keep returns a context for a change in tx (store.WithTx) under which Write
// keeps its events, and write, which records them. That comes last in tx: the
// chain lock is then held only until the commit, and nobody who waits for it
// has rows locked that the rest of the change needs.
func (l *Log) Keep(ctx context.Context, tx pgx.Tx) (in context.Context, write func() error) {
	var kept []Event
	return context.WithValue(store.WithTx(ctx, tx), keptKey{}, &kept), func() error { return l.Record(context.WithoutCancel(ctx), tx, kept...) }
}

// Record appends events inside tx, so that they are written, or not, with the
// change they describe. It holds the chain lock until tx ends.
func (l *Log) Record(ctx context.Context, tx pgx.Tx, events ...Event) error {
	if len(events) == 0 {
		return nil
	}
	for _, e := range events {
		if !action.MatchString(e.Action) {
			return fmt.Errorf("audit: malformed action %q", e.Action)
		}
		if e.Outcome != Success && e.Outcome != Failure && e.Outcome != Denied {
			return fmt.Errorf("audit: unknown outcome %q", e.Outcome)
		}
	}
	q := store.New(tx)
	if err := q.LockAuditChain(ctx, chainKey); err != nil {
		return fmt.Errorf("audit: lock the chain: %w", err)
	}
	prev, err := q.LastAuditHash(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		prev = make([]byte, sha256.Size)
	} else if err != nil {
		return fmt.Errorf("audit: read the last hash: %w", err)
	}
	for _, e := range events {
		row, err := l.row(ctx, q, tagged(ctx, e))
		if err != nil {
			return err
		}
		row.PrevHash = prev
		if row.Hash, err = hash(prev, row); err != nil {
			return err
		}
		if _, err := q.InsertAuditEvent(ctx, row); err != nil {
			return fmt.Errorf("audit: insert %s: %w", e.Action, err)
		}
		prev = row.Hash
	}
	return nil
}

func (l *Log) row(ctx context.Context, q *store.Queries, e Event) (store.InsertAuditEventParams, error) {
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return store.InsertAuditEventParams{}, fmt.Errorf("audit: details of %s: %w", e.Action, err)
	}
	// The hash covers what Postgres stores, which writes some numbers its own
	// way (1e-07 as 0.0000001): a difference would read as tampering.
	if raw, err = q.AsStoredJSON(ctx, store.Storable(raw)); err != nil {
		return store.InsertAuditEventParams{}, fmt.Errorf("audit: details of %s: %w", e.Action, err)
	}
	row := store.InsertAuditEventParams{
		Ts:           pgtype.Timestamptz{Time: l.Now().UTC().Truncate(time.Microsecond), Valid: true},
		ActorRoles:   e.Actor.Roles,
		AuthProvider: e.Actor.Provider,
		SessionID:    e.Actor.SessionID,
		Action:       e.Action,
		TargetType:   e.TargetType,
		TargetID:     e.TargetID,
		Outcome:      e.Outcome,
		RequestID:    e.RequestID,
		DetailsJson:  raw,
	}
	// Some of these come from an address or a header, and an event Postgres
	// refuses would be lost.
	for _, f := range []*string{&row.AuthProvider, &row.SessionID, &row.TargetType, &row.TargetID, &row.RequestID} {
		*f = string(store.Storable([]byte(*f)))
	}
	if row.ActorRoles == nil {
		row.ActorRoles = []string{}
	}
	if e.Actor.UserID == "" {
		return row, nil
	}
	if err := row.ActorUserID.Scan(e.Actor.UserID); err != nil {
		return row, fmt.Errorf("audit: malformed actor ID: %w", err)
	}
	key, err := l.userKey(ctx, q, row.ActorUserID)
	if unreadable(err) {
		// The keyring lost the key that sealed this person's. The event counts
		// more than the name: it keeps their id and reads as "Unreadable".
		slog.ErrorContext(ctx, "audit event written without the person's name and address: their key cannot be opened with IGLU_ENC_KEYS",
			"event", "audit.key_unreadable", "action", e.Action, "user_id", e.Actor.UserID)
		return row, nil
	}
	if err != nil {
		return row, err
	}
	for _, f := range []struct {
		dst   *[]byte
		value string
		name  string
	}{
		{&row.ActorDisplayEnc, e.Actor.Display, "actor_display"},
		{&row.IpEnc, e.Actor.IP, "ip"},
		{&row.UserAgentEnc, e.Actor.UserAgent, "user_agent"},
	} {
		if f.value == "" {
			continue
		}
		if *f.dst, err = key.Seal([]byte(f.value), []byte("audit_events."+f.name)); err != nil {
			return row, fmt.Errorf("audit: seal %s: %w", f.name, err)
		}
	}
	if e.Actor.UPN != "" {
		row.ActorUpnHmac, err = l.UPNIndex(ctx, q, e.Actor.UPN)
		if unreadable(err) {
			slog.ErrorContext(ctx, "audit event written without its sign-in name index: the key cannot be opened with IGLU_ENC_KEYS",
				"event", "audit.key_unreadable", "action", e.Action, "user_id", e.Actor.UserID)
			return row, nil
		}
		if err != nil {
			return row, err
		}
	}
	return row, nil
}

// unreadable reports a stored key sealed with one IGLU_ENC_KEYS no longer has.
func unreadable(err error) bool {
	return errors.Is(err, keyring.ErrOpen) || errors.Is(err, keyring.ErrUnknownKey)
}

// userKey returns the person's data key, making one on first use.
func (l *Log) userKey(ctx context.Context, q *store.Queries, user pgtype.UUID) (*keyring.Keyring, error) {
	raw, err := l.serverOrUserKey(ctx, "user_data_keys.key:"+user.String(),
		func() ([]byte, error) { return q.UserDataKey(ctx, user) },
		func(sealed []byte) error {
			return q.InsertUserDataKey(ctx, store.InsertUserDataKeyParams{UserID: user, KeyEnc: sealed})
		})
	if err != nil {
		return nil, err
	}
	return keyring.Parse("u:" + base64.StdEncoding.EncodeToString(raw))
}

// ServerKey is 32 random bytes that only this Iglu knows, kept sealed under
// name and made on first use.
func (l *Log) ServerKey(ctx context.Context, name string) ([]byte, error) {
	q := store.New(l.pool)
	return l.serverOrUserKey(ctx, "server_keys.key:"+name,
		func() ([]byte, error) { return q.ServerKey(ctx, name) },
		func(sealed []byte) error {
			return q.InsertServerKey(ctx, store.InsertServerKeyParams{Name: name, KeyEnc: sealed})
		})
}

// UPNIndex is the HMAC under which a UPN is looked up without storing it
// (spec §21.1). Case does not matter.
func (l *Log) UPNIndex(ctx context.Context, q *store.Queries, upn string) ([]byte, error) {
	return l.mac(ctx, q, "audit.upn_hmac", strings.ToLower(upn))
}

// mac is the HMAC-SHA256 of text under the named server key.
func (l *Log) mac(ctx context.Context, q *store.Queries, name, text string) ([]byte, error) {
	key, err := l.serverOrUserKey(ctx, "server_keys.key:"+name,
		func() ([]byte, error) { return q.ServerKey(ctx, name) },
		func(sealed []byte) error {
			return q.InsertServerKey(ctx, store.InsertServerKeyParams{Name: name, KeyEnc: sealed})
		})
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(text))
	return mac.Sum(nil), nil
}

// serverOrUserKey reads a sealed 32-byte key, or makes and stores one. When
// two writers race, the insert keeps the first and both read it back.
func (l *Log) serverOrUserKey(ctx context.Context, binding string, read func() ([]byte, error), insert func([]byte) error) ([]byte, error) {
	sealed, err := read()
	if errors.Is(err, pgx.ErrNoRows) {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		if sealed, err = l.keys.Seal(raw, []byte(binding)); err != nil {
			return nil, fmt.Errorf("audit: seal a key: %w", err)
		}
		if err := insert(sealed); err != nil {
			return nil, fmt.Errorf("audit: store a key: %w", err)
		}
		sealed, err = read()
	}
	if err != nil {
		return nil, fmt.Errorf("audit: read a key: %w", err)
	}
	raw, err := l.keys.Open(sealed, []byte(binding))
	if err != nil {
		return nil, fmt.Errorf("audit: open a key: %w", err)
	}
	return raw, nil
}

// Shred deletes a person's data key, so the personal fields of their audit
// events can no longer be read (spec §21.1). The chain still verifies.
func (l *Log) Shred(ctx context.Context, userID string) error {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return fmt.Errorf("audit: malformed user ID: %w", err)
	}
	_, err := store.New(l.pool).DeleteUserDataKey(ctx, id)
	return err
}

// chained is the canonical form of a row that the hash covers: every stored
// column but id, prev_hash and hash, with fixed field order and sorted
// detail keys, so it reads the same before insert and after a round trip.
type chained struct {
	TS              string          `json:"ts"`
	ActorUserID     string          `json:"actor_user_id"`
	ActorDisplayEnc []byte          `json:"actor_display_enc"`
	ActorUPNHMAC    []byte          `json:"actor_upn_hmac"`
	ActorRoles      []string        `json:"actor_roles"`
	AuthProvider    string          `json:"auth_provider"`
	SessionID       string          `json:"session_id"`
	Action          string          `json:"action"`
	TargetType      string          `json:"target_type"`
	TargetID        string          `json:"target_id"`
	Outcome         string          `json:"outcome"`
	IPEnc           []byte          `json:"ip_enc"`
	UserAgentEnc    []byte          `json:"user_agent_enc"`
	RequestID       string          `json:"request_id"`
	Details         json.RawMessage `json:"details"`
}

// rowHash recomputes a stored event's hash.
func rowHash(r store.AuditEvent) ([]byte, error) {
	return hash(r.PrevHash, store.InsertAuditEventParams{
		Ts: r.Ts, ActorUserID: r.ActorUserID, ActorDisplayEnc: r.ActorDisplayEnc, ActorUpnHmac: r.ActorUpnHmac,
		ActorRoles: r.ActorRoles, AuthProvider: r.AuthProvider, SessionID: r.SessionID, Action: r.Action,
		TargetType: r.TargetType, TargetID: r.TargetID, Outcome: r.Outcome, IpEnc: r.IpEnc,
		UserAgentEnc: r.UserAgentEnc, RequestID: r.RequestID, DetailsJson: r.DetailsJson,
	})
}

func hash(prev []byte, r store.InsertAuditEventParams) ([]byte, error) {
	details, err := canonicalJSON(r.DetailsJson)
	if err != nil {
		return nil, err
	}
	actor := ""
	if r.ActorUserID.Valid {
		actor = r.ActorUserID.String()
	}
	roles := r.ActorRoles
	if roles == nil {
		roles = []string{}
	}
	body, err := json.Marshal(chained{
		TS: r.Ts.Time.UTC().Format(time.RFC3339Nano), ActorUserID: actor,
		ActorDisplayEnc: orNil(r.ActorDisplayEnc), ActorUPNHMAC: orNil(r.ActorUpnHmac), ActorRoles: roles,
		AuthProvider: r.AuthProvider, SessionID: r.SessionID, Action: r.Action,
		TargetType: r.TargetType, TargetID: r.TargetID, Outcome: r.Outcome,
		IPEnc: orNil(r.IpEnc), UserAgentEnc: orNil(r.UserAgentEnc), RequestID: r.RequestID, Details: details,
	})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(append(append([]byte{}, prev...), body...))
	return sum[:], nil
}

func orNil(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return b
}

// canonicalJSON re-encodes JSON with sorted keys and Go's escaping, keeping
// numbers as written, because Postgres jsonb reorders keys and whitespace.
func canonicalJSON(raw []byte) (json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("audit: details: %w", err)
	}
	return json.Marshal(v)
}

// Verification is the result of checking the chain.
type Verification struct {
	Checked int64 `json:"checked"`
	// BrokenAt is the ID of the first row whose hash or link is wrong; 0 when
	// the chain is whole.
	BrokenAt int64 `json:"broken_at"`
}

// Verify walks the chain in order and recomputes every hash. Once old events
// are purged, it starts from the newest checkpoint, which must be signed and
// name the hash the first remaining event links to (§21).
func (l *Log) Verify(ctx context.Context) (Verification, error) {
	const page = 1000
	q := store.New(l.pool)
	var v Verification
	var after int64
	prev := make([]byte, sha256.Size)
	for {
		rows, err := q.AuditChainPage(ctx, store.AuditChainPageParams{AfterID: after, PageSize: page})
		if err != nil {
			return v, fmt.Errorf("audit: read the chain: %w", err)
		}
		for _, r := range rows {
			if after == 0 && !bytes.Equal(r.PrevHash, prev) {
				ok, err := l.checkpointed(ctx, q, r)
				if err != nil {
					return v, err
				}
				if ok {
					prev = r.PrevHash
				}
			}
			want, err := rowHash(r)
			if err != nil || !bytes.Equal(r.PrevHash, prev) || !bytes.Equal(r.Hash, want) {
				v.BrokenAt = r.ID
				return v, nil
			}
			v.Checked++
			prev, after = r.Hash, r.ID
		}
		if len(rows) < page {
			return v, nil
		}
	}
}
