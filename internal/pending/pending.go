// Package pending sets people up before their first sign-in (spec §4.2):
// a record keyed on their email address with the groups, roles and
// onboarding they get, matched to an account only by the strong checks in
// claim.go.
package pending

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Statuses of a record.
const (
	Pending = "pending"
	Claimed = "claimed"
	Expired = "expired"
	Revoked = "revoked"
)

// Personas a record may preset (spec §29.1).
var Personas = []string{"developer", "analyst", "other"}

// Person is one record.
type Person struct {
	ID, Email                  string
	OID, GitHubLogin           string
	DisplayName, Department    string
	Persona, WelcomeNote, Note string
	ActiveFrom                 *time.Time // a date, at midnight UTC
	ExpiresAt                  *time.Time
	InvitedBy, InvitedByName   string
	Status                     string
	ClaimedUserID              string
	ClaimedAt                  *time.Time
	MatchMethod, LookupResult  string
	LastLookupAt               *time.Time
	Version                    int
	CreatedAt                  time.Time
	Groups                     []Membership
	Roles                      []Role
}

// Membership is a group the person joins when they claim the record.
type Membership struct {
	GroupID, GroupName string
	ExpiresAt          *time.Time
}

// Role is a role the person is given when they claim the record. Scope is
// a roles.Scope as JSON.
type Role struct {
	RoleID, RoleName string
	Scope            json.RawMessage
}

// Draft is a record as someone wants it to be.
type Draft struct {
	Email, GitHubLogin, Persona, WelcomeNote, Note string
	ActiveFrom, ExpiresAt                          *time.Time
	Groups                                         []Membership
	Roles                                          []Role
}

// Problem is a refusal the caller can act on.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "pending: " + p.Code + ": " + p.Message }

func invalid(field, message string) *Problem {
	return &Problem{Code: "invalid", Message: message, Field: field}
}

// ErrNotFound means there is no record with that id.
var ErrNotFound = &Problem{Code: "not_found", Message: "There is nobody pending with that id."}

// ErrStale means the record changed or closed since it was read.
var ErrStale = &Problem{Code: "stale", Message: "Someone changed this invitation, or it was claimed or closed, since you opened it. Reload it and try again."}

var githubLogin = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,37}[a-z0-9])?$`)

// Service reads and changes records.
type Service struct {
	pool *store.DB
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Settings reads identity.allowed_email_domains and
	// identity.match_github_by_email at each claim; nil allows neither.
	Settings interface {
		Decode(key string, into any) error
	}
	// RecordOf returns the active SCIM record of somebody who signs in with
	// OpenID Connect, or "", and the addresses it has; nil knows none.
	RecordOf func(ctx context.Context, tx pgx.Tx, p identity.Profile) (id string, addresses []string, err error)
}

// New returns a Service on pool.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: store.Route(pool)} }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// NormaliseEmail is the form records are kept and matched in: a bare
// address, trimmed and lower-cased. ok is false for anything else.
func NormaliseEmail(raw string) (string, bool) {
	e := strings.ToLower(strings.TrimSpace(raw))
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e || a.Name != "" || len(e) > 254 || !strings.Contains(e, "@") {
		return "", false
	}
	return e, true
}

// Check is what Create checks before it touches the database: it
// validates d and returns it normalised.
func (s *Service) Check(d Draft) (Draft, error) { return s.check(d) }

func (s *Service) check(d Draft) (Draft, error) {
	var ok bool
	if d.Email, ok = NormaliseEmail(d.Email); !ok {
		return d, invalid("email", "Enter an email address, such as jane.doe@firm.example.")
	}
	d.GitHubLogin = strings.ToLower(strings.TrimSpace(d.GitHubLogin))
	if d.GitHubLogin != "" && !githubLogin.MatchString(d.GitHubLogin) {
		return d, invalid("github_login", "A GitHub login is letters, digits and single hyphens, at most 39 characters.")
	}
	d.Persona = strings.TrimSpace(d.Persona)
	if d.Persona != "" && !contains(Personas, d.Persona) {
		return d, invalid("persona", "The persona is developer, analyst or other.")
	}
	d.WelcomeNote, d.Note = strings.TrimSpace(d.WelcomeNote), strings.TrimSpace(d.Note)
	if utf8.RuneCountInString(d.WelcomeNote) > 1000 {
		return d, invalid("welcome_note", "Keep the welcome note to 1000 characters.")
	}
	if utf8.RuneCountInString(d.Note) > 500 {
		return d, invalid("note", "Keep the note to 500 characters.")
	}
	now := s.now()
	if d.ActiveFrom != nil {
		day := time.Date(d.ActiveFrom.Year(), d.ActiveFrom.Month(), d.ActiveFrom.Day(), 0, 0, 0, 0, time.UTC)
		d.ActiveFrom = &day
	}
	if d.ExpiresAt != nil {
		switch {
		case !d.ExpiresAt.After(now):
			return d, invalid("expires_at", "The end of access must be in the future.")
		case d.ActiveFrom != nil && !d.ExpiresAt.After(*d.ActiveFrom):
			return d, invalid("expires_at", "Access must end after it starts.")
		}
	}
	seen := map[string]bool{}
	for _, m := range d.Groups {
		if seen[m.GroupID] {
			return d, invalid("groups", "Name each group once.")
		}
		seen[m.GroupID] = true
		if m.ExpiresAt != nil && !m.ExpiresAt.After(now) {
			return d, invalid("groups", "A membership's end must be in the future.")
		}
	}
	return d, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Create stores a new record by actor.
func (s *Service) Create(ctx context.Context, actor string, d Draft) (Person, error) {
	d, err := s.check(d)
	if err != nil {
		return Person{}, err
	}
	var by pgtype.UUID
	if err := by.Scan(actor); err != nil {
		return Person{}, fmt.Errorf("pending: create: actor: %w", err)
	}
	var id pgtype.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		if id, err = q.InsertPendingUser(ctx, store.InsertPendingUserParams{
			EmailNormalised: d.Email, GithubLogin: text(d.GitHubLogin), Persona: text(d.Persona), WelcomeNote: d.WelcomeNote, Note: d.Note,
			ActiveFrom: date(d.ActiveFrom), ExpiresAt: stamp(d.ExpiresAt), InvitedBy: by,
		}); err != nil {
			return err
		}
		return writeParts(ctx, q, id, d)
	})
	if err != nil {
		return Person{}, writeError(err, "create")
	}
	return s.Get(ctx, id.String())
}

// Change rewrites an open record's details, groups and roles. The email
// stays: a different person is a different record.
func (s *Service) Change(ctx context.Context, id string, version int, d Draft) (Person, error) {
	var uid pgtype.UUID
	if uid.Scan(id) != nil {
		return Person{}, ErrNotFound
	}
	was, err := s.Get(ctx, id)
	if err != nil {
		return Person{}, err
	}
	d.Email = was.Email
	if d, err = s.check(d); err != nil {
		return Person{}, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.UpdatePendingUser(ctx, store.UpdatePendingUserParams{
			ID: uid, Version: int32(version), //nolint:gosec // G115: a version is small
			GithubLogin: text(d.GitHubLogin), Persona: text(d.Persona), WelcomeNote: d.WelcomeNote, Note: d.Note,
			ActiveFrom: date(d.ActiveFrom), ExpiresAt: stamp(d.ExpiresAt),
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrStale
			}
			return err
		}
		if err := q.ClearPendingMemberships(ctx, uid); err != nil {
			return err
		}
		if err := q.ClearPendingRoles(ctx, uid); err != nil {
			return err
		}
		return writeParts(ctx, q, uid, d)
	})
	if err != nil {
		return Person{}, writeError(err, "change")
	}
	return s.Get(ctx, id)
}

func writeParts(ctx context.Context, q *store.Queries, id pgtype.UUID, d Draft) error {
	for _, m := range d.Groups {
		var g pgtype.UUID
		if g.Scan(m.GroupID) != nil {
			return invalid("groups", "There is no group with one of those ids.")
		}
		if err := q.AddPendingMembership(ctx, store.AddPendingMembershipParams{PendingUserID: id, GroupID: g, ExpiresAt: stamp(m.ExpiresAt)}); err != nil {
			return err
		}
	}
	for _, r := range d.Roles {
		var role pgtype.UUID
		if role.Scan(r.RoleID) != nil {
			return invalid("roles", "There is no role with one of those ids.")
		}
		if err := q.AddPendingRole(ctx, store.AddPendingRoleParams{PendingUserID: id, RoleID: role, ScopeJson: r.Scope}); err != nil {
			return err
		}
	}
	return nil
}

// Revoke closes an open record; nobody can claim it afterwards.
func (s *Service) Revoke(ctx context.Context, id string) error {
	var uid pgtype.UUID
	if uid.Scan(id) != nil {
		return ErrNotFound
	}
	if _, err := store.New(s.pool).RevokePendingUser(ctx, uid); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrStale
		}
		return fmt.Errorf("pending: revoke: %w", err)
	}
	return nil
}

func writeError(err error, doing string) error {
	var p *Problem
	if errors.As(err, &p) {
		return p
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch {
		case pg.Code == "23505" && pg.ConstraintName == "pending_users_email":
			return &Problem{Code: "taken", Message: "This email already has an open invitation. Edit that one instead.", Field: "email"}
		case pg.Code == "23505" && pg.ConstraintName == "pending_users_github":
			return &Problem{Code: "taken", Message: "This GitHub login already has an open invitation.", Field: "github_login"}
		case pg.Code == "23505" && pg.ConstraintName == "pending_memberships_pkey":
			return invalid("groups", "Name each group once.")
		case pg.Code == "23503" && strings.Contains(pg.ConstraintName, "group"):
			return invalid("groups", "There is no group with one of those ids.")
		case pg.Code == "23503" && strings.Contains(pg.ConstraintName, "role"):
			return invalid("roles", "There is no role with one of those ids.")
		}
	}
	return fmt.Errorf("pending: %s: %w", doing, err)
}

// List returns every record, open ones first, newest first.
func (s *Service) List(ctx context.Context) ([]Person, error) {
	rows, err := store.New(s.pool).PendingUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("pending: list: %w", err)
	}
	out := make([]Person, len(rows))
	for i, r := range rows {
		out[i] = of(r.PendingUser, r.InvitedByName)
	}
	return out, s.parts(ctx, store.New(s.pool), out)
}

// Get returns one record.
func (s *Service) Get(ctx context.Context, id string) (Person, error) {
	return s.get(ctx, store.New(s.pool), id)
}

func (s *Service) get(ctx context.Context, q *store.Queries, id string) (Person, error) {
	var uid pgtype.UUID
	if uid.Scan(id) != nil {
		return Person{}, ErrNotFound
	}
	r, err := q.PendingUser(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Person{}, ErrNotFound
	}
	if err != nil {
		return Person{}, fmt.Errorf("pending: get: %w", err)
	}
	out := []Person{of(r.PendingUser, r.InvitedByName)}
	if err := s.parts(ctx, q, out); err != nil {
		return Person{}, err
	}
	return out[0], nil
}

// parts fills in the groups and roles of people.
func (s *Service) parts(ctx context.Context, q *store.Queries, people []Person) error {
	if len(people) == 0 {
		return nil
	}
	ids := make([]pgtype.UUID, len(people))
	at := map[string]int{}
	for i, p := range people {
		_ = ids[i].Scan(p.ID)
		at[p.ID] = i
	}
	groups, err := q.PendingMemberships(ctx, ids)
	if err != nil {
		return fmt.Errorf("pending: groups: %w", err)
	}
	for _, g := range groups {
		p := &people[at[g.PendingUserID.String()]]
		p.Groups = append(p.Groups, Membership{GroupID: g.GroupID.String(), GroupName: g.GroupName, ExpiresAt: when(g.ExpiresAt)})
	}
	roles, err := q.PendingRoles(ctx, ids)
	if err != nil {
		return fmt.Errorf("pending: roles: %w", err)
	}
	for _, r := range roles {
		p := &people[at[r.PendingUserID.String()]]
		p.Roles = append(p.Roles, Role{RoleID: r.RoleID.String(), RoleName: r.RoleName, Scope: r.ScopeJson})
	}
	return nil
}

func of(r store.PendingUser, invitedByName string) Person {
	p := Person{ID: r.ID.String(), Email: r.EmailNormalised, OID: r.ResolvedOid.String, GitHubLogin: r.GithubLogin.String,
		DisplayName: r.DisplayName, Department: r.Department, Persona: r.Persona.String, WelcomeNote: r.WelcomeNote, Note: r.Note,
		ExpiresAt: when(r.ExpiresAt), InvitedByName: invitedByName, Status: r.Status, ClaimedAt: when(r.ClaimedAt),
		MatchMethod: r.MatchMethod.String, LookupResult: r.LookupResult.String, LastLookupAt: when(r.LastLookupAt),
		Version: int(r.Version), CreatedAt: r.CreatedAt.Time}
	if r.ActiveFrom.Valid {
		p.ActiveFrom = &r.ActiveFrom.Time
	}
	if r.InvitedBy.Valid {
		p.InvitedBy = r.InvitedBy.String()
	}
	if r.ClaimedUserID.Valid {
		p.ClaimedUserID = r.ClaimedUserID.String()
	}
	return p
}

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func date(t *time.Time) pgtype.Date {
	if t == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: *t, Valid: true}
}

func stamp(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}

func when(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

// Invited is someone invited into a group who has not signed in yet.
type Invited struct {
	ID, Email, DisplayName string
	ActiveFrom, ExpiresAt  *time.Time
}

// Invitees lists the open invitations into a group (spec §4.2: shown as
// "Not signed in yet" among its members).
func (s *Service) Invitees(ctx context.Context, group string) ([]Invited, error) {
	var gid pgtype.UUID
	if gid.Scan(group) != nil {
		return nil, nil
	}
	rows, err := store.New(s.pool).PendingMembersOf(ctx, gid)
	if err != nil {
		return nil, fmt.Errorf("pending: invitees: %w", err)
	}
	out := make([]Invited, len(rows))
	for i, r := range rows {
		out[i] = Invited{ID: r.ID.String(), Email: r.EmailNormalised, DisplayName: r.DisplayName, ExpiresAt: when(r.ExpiresAt)}
		if r.ActiveFrom.Valid {
			out[i].ActiveFrom = &r.ActiveFrom.Time
		}
	}
	return out, nil
}

// InviteeCounts is how many open invitations each group has.
func (s *Service) InviteeCounts(ctx context.Context) (map[string]int, error) {
	rows, err := store.New(s.pool).PendingMemberCounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("pending: counts: %w", err)
	}
	out := map[string]int{}
	for _, r := range rows {
		out[r.GroupID.String()] = int(r.N)
	}
	return out, nil
}

// OpenFor is the open invitation for an email, if there is one.
func (s *Service) OpenFor(ctx context.Context, email string) (Person, bool, error) {
	id, err := store.New(s.pool).OpenPendingIDByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return Person{}, false, nil
	}
	if err != nil {
		return Person{}, false, fmt.Errorf("pending: open for: %w", err)
	}
	p, err := s.Get(ctx, id.String())
	return p, err == nil, err
}

// RemoveGroup takes one group off an open invitation.
func (s *Service) RemoveGroup(ctx context.Context, id, group string) error {
	var rid, gid pgtype.UUID
	if rid.Scan(id) != nil || gid.Scan(group) != nil {
		return ErrNotFound
	}
	n, err := store.New(s.pool).RemovePendingMembership(ctx, store.RemovePendingMembershipParams{PendingUserID: rid, GroupID: gid})
	if err != nil {
		return fmt.Errorf("pending: remove group: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// AddGroup puts one more group on an open invitation.
func (s *Service) AddGroup(ctx context.Context, id, group string, expires *time.Time) (Person, error) {
	var rid, gid pgtype.UUID
	if rid.Scan(id) != nil || gid.Scan(group) != nil {
		return Person{}, ErrNotFound
	}
	if expires != nil && !expires.After(s.now()) {
		return Person{}, &Problem{Code: "invalid", Message: "The membership would end in the past.", Field: "expires_at"}
	}
	if err := store.New(s.pool).AddPendingGroup(ctx, store.AddPendingGroupParams{ID: rid, GroupID: gid, ExpiresAt: stamp(expires)}); err != nil {
		return Person{}, writeError(err, "add group")
	}
	return s.Get(ctx, id)
}
