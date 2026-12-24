// Package scim takes the people and groups that the firm's identity provider
// pushes to Iglu over SCIM 2.0 (extension spec §36; RFC 7643 and RFC 7644).
// Iglu only receives. What arrives is a directory: a person in it becomes a
// user at their first sign-in, and a group does nothing until an admin gives
// it a role or links it.
package scim

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Prefix is where the provider finds the service on Iglu's main address.
const Prefix = "/scim/v2"

// PerMinute is how many requests one address may send here in a minute. A
// provider pushes a whole firm one person at a time.
const PerMinute = 1200

const (
	maxBody     = 1 << 20
	contentType = "application/scim+json; charset=utf-8"
	// lockKey is the advisory lock under which the directory changes: "scim".
	lockKey int64 = 0x7363696d
)

// Settings reads a setting as it is now.
type Settings interface {
	Decode(key string, into any) error
}

// Service is the SCIM directory. It serves Prefix.
type Service struct {
	pool     *store.DB
	log      *audit.Log
	settings Settings
	// Issuer is the OIDC provider that is set, whose directory this is; empty
	// while there is none.
	Issuer func() string
	// Base is Iglu's main address, for the address of each record.
	Base string
	// ClientIP returns the address a request came from.
	ClientIP func(context.Context) netip.Addr
	// Notices and Admins send warnings to the people who manage the settings;
	// nil sends none.
	Notices *notify.Service
	Admins  func(context.Context) ([]string, error)
	// AdminCount says how many admins there are and how many there should be,
	// in the transaction of ctx.
	AdminCount func(context.Context) (have, need int, err error)
	Now        func() time.Time

	mux    *http.ServeMux
	routes []string

	mu sync.Mutex
	// refused is when a request without a good token was last noted as an
	// error: anybody can send those.
	refused time.Time
}

// New returns a Service on pool that audits to log.
func New(pool *pgxpool.Pool, log *audit.Log, settings Settings) *Service {
	s := &Service{pool: store.Route(pool), log: log, settings: settings, Issuer: func() string { return "" },
		ClientIP: func(context.Context) netip.Addr { return netip.Addr{} }, Now: time.Now, mux: http.NewServeMux()}
	for pattern, h := range map[string]handler{
		"GET /ServiceProviderConfig": s.fixed(serviceProviderConfig),
		"GET /ResourceTypes":         s.fixed(resourceTypes),
		"GET /Schemas":               s.fixed(schemas),
		"GET /Users":                 s.listPeople,
		"POST /Users":                s.addPerson,
		"GET /Users/{id}":            s.getPerson,
		"PUT /Users/{id}":            s.putPerson,
		"PATCH /Users/{id}":          s.patchPerson,
		"DELETE /Users/{id}":         s.deletePerson,
		"GET /Groups":                s.listGroups,
		"POST /Groups":               s.addGroup,
		"GET /Groups/{id}":           s.getGroup,
		"PUT /Groups/{id}":           s.putGroup,
		"PATCH /Groups/{id}":         s.patchGroup,
		"DELETE /Groups/{id}":        s.deleteGroup,
	} {
		method, path, _ := strings.Cut(pattern, " ")
		pattern = method + " " + Prefix + path
		s.routes = append(s.routes, pattern)
		s.mux.HandleFunc(pattern, s.serve(method+" "+strings.TrimSuffix(path, "/{id}"), h))
	}
	s.mux.HandleFunc(Prefix+"/", s.serve("", func(context.Context, *request) (reply, error) {
		return reply{}, &Refusal{Status: http.StatusNotFound, Detail: "There is nothing at this address."}
	}))
	return s
}

// ServeHTTP implements http.Handler.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// Refusal is a request that Iglu does not do, as the provider reads it. Detail
// never repeats what was sent, so it can be shown to admins.
type Refusal struct {
	Status int
	// Type is a scimType of RFC 7644 §3.12, where one fits.
	Type   string
	Detail string
}

func (r *Refusal) Error() string { return fmt.Sprintf("scim: %d %s", r.Status, r.Detail) }

func invalid(format string, args ...any) error {
	return &Refusal{Status: http.StatusBadRequest, Type: "invalidValue", Detail: fmt.Sprintf(format, args...)}
}

var (
	errNoRecord = &Refusal{Status: http.StatusNotFound, Detail: "No such record."}
	errOff      = &Refusal{Status: http.StatusNotFound, Detail: "SCIM is off."}
)

type (
	request struct {
		*http.Request
		token token
		body  map[string]any
	}
	reply struct {
		status int
		body   any
		// at is the address of a record that was made.
		at string
	}
	handler func(context.Context, *request) (reply, error)
)

// token is the bearer token a request came with.
type token struct {
	id    pgtype.UUID
	label string
	from  string
}

// serve answers a request once its token is known to be good. what names the
// route in the list of errors.
func (s *Service) serve(what string, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, start, status := r.Context(), time.Now(), 0
		defer func() {
			if what != "" {
				metrics.Answered(metrics.SCIM, r.Method, status, time.Since(start))
			}
		}()
		w.Header().Set("Cache-Control", "no-store")
		out, err := s.answer(ctx, r, h)
		if err == nil {
			if out.at != "" {
				w.Header().Set("Location", out.at)
			}
			status = out.status
			write(w, status, out.body)
			return
		}
		no, ok := errors.AsType[*Refusal](err)
		if !ok {
			slog.ErrorContext(ctx, "SCIM request failed", "event", "scim.failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
			no = &Refusal{Status: http.StatusInternalServerError, Detail: "Something went wrong on Iglu's side. Send it again."}
		}
		s.note(ctx, r, what, no)
		if no.Status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Bearer realm="scim"`)
		}
		body := map[string]any{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:Error"}, "status": fmt.Sprint(no.Status)}
		if no.Type != "" {
			body["scimType"] = no.Type
		}
		if no.Detail != "" {
			body["detail"] = no.Detail
		}
		status = no.Status
		write(w, status, body)
	}
}

func write(w http.ResponseWriter, status int, body any) {
	if body == nil {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) // the client has gone; nothing to do
}

func (s *Service) answer(ctx context.Context, r *http.Request, h handler) (reply, error) {
	on, err := s.Enabled()
	if err != nil {
		return reply{}, err
	}
	if !on {
		return reply{}, errOff
	}
	in := &request{Request: r}
	if in.token, err = s.authenticate(ctx, r); err != nil {
		return reply{}, err
	}
	if r.Method != http.MethodGet && r.Method != http.MethodDelete {
		if in.body, err = read(r); err != nil {
			return reply{}, err
		}
	}
	return h(ctx, in)
}

// Enabled says whether Iglu takes SCIM requests.
func (s *Service) Enabled() (bool, error) {
	var on bool
	if err := s.settings.Decode("identity.scim_enabled", &on); err != nil {
		return false, fmt.Errorf("scim: %w", err)
	}
	return on && s.Issuer() != "", nil
}

func read(r *http.Request) (map[string]any, error) {
	var body map[string]any
	err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBody)).Decode(&body)
	if _, large := errors.AsType[*http.MaxBytesError](err); large {
		return nil, &Refusal{Status: http.StatusRequestEntityTooLarge, Detail: "A request may hold 1 MB at most. Send fewer members at a time."}
	}
	if err != nil || body == nil {
		return nil, &Refusal{Status: http.StatusBadRequest, Type: "invalidSyntax", Detail: "The body is not a JSON object."}
	}
	return body, nil
}

// note keeps a refusal for the page where admins look for trouble. Asking for
// a record that is not there is how a provider looks for one, and no trouble.
// While SCIM is off no token was looked at, so anybody may have sent this.
func (s *Service) note(ctx context.Context, r *http.Request, what string, no *Refusal) {
	if r.Method == http.MethodGet && no.Status == http.StatusNotFound || what == "" || no == errOff {
		return
	}
	now := s.Now()
	if no.Status == http.StatusUnauthorized {
		what = ""
		s.mu.Lock()
		again := now.Sub(s.refused) < time.Minute
		if !again {
			s.refused = now
		}
		s.mu.Unlock()
		if again {
			return
		}
	}
	line := "A request came without a token that is good here."
	if what != "" {
		line = what + ": " + no.Detail
	}
	q := store.New(s.pool)
	err := q.AddSCIMError(ctx, store.AddSCIMErrorParams{What: line, Now: at(now)})
	if err == nil {
		err = q.TrimSCIMErrors(ctx)
	}
	if err != nil {
		slog.ErrorContext(ctx, "a SCIM error could not be kept for the admins", "event", "scim.note_failed", "error", err.Error())
	}
}

// change is one request that writes: a transaction in which nobody else
// changes the directory, and what it did for the audit log.
type change struct {
	*store.Queries
	tx     pgx.Tx
	now    pgtype.Timestamptz
	by     token
	events []audit.Event
	// left are the people it suspended, and fewAdmins what to tell when that
	// left too few admins.
	left      []pgtype.UUID
	fewAdmins string
}

// did notes something for the audit log. Details name records by their ID,
// never people by name (spec §21).
func (c *change) did(action, kind string, id pgtype.UUID, details map[string]any) {
	if c.by.id.Valid {
		details["token"], details["token_label"], details["from"] = c.by.id.String(), c.by.label, c.by.from
	}
	c.events = append(c.events, audit.Event{Action: action, TargetType: kind, TargetID: id.String(), Outcome: audit.Success, Details: details})
}

// write runs do as a change of the directory, by the token of a request or by
// Iglu itself.
func (s *Service) write(ctx context.Context, by token, do func(*change) error) error {
	c := &change{now: at(s.Now()), by: by}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		c.Queries, c.tx = store.New(tx), tx
		if err := c.LockSCIM(ctx, lockKey); err != nil {
			return err
		}
		if by.id.Valid {
			// It may have been revoked, or the provider changed, while this waited.
			if holds, err := c.SCIMTokenHolds(ctx, store.SCIMTokenHoldsParams{ID: by.id, Now: c.now, Issuer: s.Issuer()}); err != nil {
				return err
			} else if !holds {
				return errNoToken
			}
		}
		if err := do(c); err != nil {
			return err
		}
		return s.log.Record(ctx, tx, c.events...)
	})
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.Code == "23505" { // unique_violation
		return &Refusal{Status: http.StatusConflict, Type: "uniqueness", Detail: "Another person here has that userName or externalId."}
	}
	if _, refused := errors.AsType[*Refusal](err); err != nil && !refused {
		return fmt.Errorf("scim: %w", err)
	}
	if err == nil && len(c.left) > 0 {
		s.gone(ctx, c)
	}
	return err
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// id reads a record's ID out of an address. One that is none matches no record.
func (r *request) id() (id pgtype.UUID) {
	_ = id.Scan(r.PathValue("id"))
	return id
}
