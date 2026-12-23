// Package sharing lets people see the work folder of someone else's igloo,
// read only: a colleague its owner shares it with (spec §12.14), and support
// staff with a reason, for at most two hours (spec §20). It decides who may
// look and which names stay hidden; the igloo's agent reads the files.
package sharing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// DefaultDays is how long a share lasts when nobody says (spec §12.14),
	// and the most where no policy sets sharing.share_max_days (D-703).
	DefaultDays = 7
	// MaxShares bounds the people one igloo is shared with.
	MaxShares = 50
	// maxCandidates bounds one search's answers.
	maxCandidates = 20
)

// ErrNotFound means there is nothing here for this person: no such share or
// support session, one that ended, or one they may no longer use.
var ErrNotFound = errors.New("sharing: no such share")

// Problem is a refusal in words for the person who asked.
type Problem struct{ Field, Message string }

func (p *Problem) Error() string { return "sharing: " + p.Message }

func refuse(field, format string, args ...any) *Problem {
	return &Problem{Field: field, Message: fmt.Sprintf(format, args...)}
}

// Settings reads one of Iglu's settings.
type Settings interface {
	Decode(key string, into any) error
}

// Service keeps shares and support sessions.
type Service struct {
	pool     *pgxpool.Pool
	settings Settings
	groups   *groups.Service
	// Entitlements are what a person's policies give them.
	Entitlements func(ctx context.Context, user string) (map[string]json.RawMessage, error)
	// Barred says whether an information barrier keeps viewer from owner's
	// igloo (spec §5.9), and Blocked records an attempt it stopped. Nil knows
	// no barriers.
	Barred  func(ctx context.Context, owner, viewer, igloo string) (bool, error)
	Blocked func(ctx context.Context, actor, other, purpose string)
	// Audit records shares and sessions that end by themselves.
	Audit func(ctx context.Context, e audit.Event) error
	Now   func() time.Time
}

// New returns a Service.
func New(pool *pgxpool.Pool, settings Settings, g *groups.Service) *Service {
	return &Service{pool: pool, settings: settings, groups: g, Now: time.Now}
}

// Limits are what an owner's policies let them share.
type Limits struct {
	Allowed bool
	Scope   string // same_group or any_user
	MaxDays int
}

// Limits works out what a person may share.
func (s *Service) Limits(ctx context.Context, owner string) (Limits, error) {
	held, err := s.Entitlements(ctx, owner)
	if err != nil {
		return Limits{}, err
	}
	l := Limits{Scope: "same_group"}
	read := func(key string, into any) {
		if raw, ok := held[key]; ok {
			_ = json.Unmarshal(raw, into) // validated by the registry when stored
		}
	}
	read("sharing.share_view", &l.Allowed)
	read("sharing.share_scope", &l.Scope)
	read("sharing.share_max_days", &l.MaxDays)
	if l.MaxDays <= 0 {
		l.MaxDays = DefaultDays
	}
	return l, nil
}

// scopeGroups are the groups a same_group share must stay in: the owner's
// own, less the one everybody is in.
func (s *Service) scopeGroups(ctx context.Context, owner string) ([]string, error) {
	mine, err := s.groups.Of(ctx, owner)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, g := range mine {
		if g.Name != groups.Everyone {
			out = append(out, g.ID)
		}
	}
	return out, nil
}

// AnyUser is the scope of a person who may share with everyone at Iglu.
const AnyUser = "any_user"

// InScope says whether viewer is someone whom owner may share with under a
// scope: same_group or any_user.
func (s *Service) InScope(ctx context.Context, scope, owner, viewer string) (bool, error) {
	if scope == AnyUser {
		return true, nil
	}
	mine, err := s.scopeGroups(ctx, owner)
	if err != nil {
		return false, err
	}
	theirs, err := s.groups.Of(ctx, viewer)
	return slices.ContainsFunc(theirs, func(g groups.Ref) bool { return slices.Contains(mine, g.ID) }), err
}

func (s *Service) barred(ctx context.Context, owner, viewer, igloo string) (bool, error) {
	if s.Barred == nil {
		return false, nil
	}
	return s.Barred(ctx, owner, viewer, igloo)
}

// Person is someone an igloo may be shared with.
type Person struct{ ID, Name string }

// Candidates are the people whose names contain q that ig's owner may share
// it with. Someone across an information barrier is left out, not refused:
// finding nobody is no attempt (D-228).
func (s *Service) Candidates(ctx context.Context, ig store.Igloo, q string) ([]Person, error) {
	l, err := s.Limits(ctx, ig.OwnerID.String())
	if err != nil || !l.Allowed {
		return []Person{}, err
	}
	return s.People(ctx, ig, l.Scope, q)
}

// People are those in a scope whose names contain q, for ig's owner to pick.
func (s *Service) People(ctx context.Context, ig store.Igloo, scope, q string) ([]Person, error) {
	owner := ig.OwnerID.String()
	in, err := s.scopeGroups(ctx, owner)
	if err != nil {
		return nil, err
	}
	people, err := store.New(s.pool).ListUsers(ctx, store.ListUsersParams{Everywhere: scope == AnyUser, Groups: uuids(in), Status: "active", Query: q, MaxRows: maxCandidates})
	if err != nil {
		return nil, fmt.Errorf("sharing: people: %w", err)
	}
	out := []Person{}
	for _, p := range people {
		if p.ID == ig.OwnerID || p.BreakGlass {
			continue
		}
		if barred, err := s.barred(ctx, owner, p.ID.String(), ig.ID.String()); err != nil {
			return nil, err
		} else if !barred {
			out = append(out, Person{ID: p.ID.String(), Name: p.DisplayName})
		}
	}
	return out, nil
}

// Share is one share as its owner sees it.
type Share struct {
	ID, UserID, Name, Message string
	CreatedAt, ExpiresAt      time.Time
	LastViewed                *time.Time
}

// Of lists the shares of an igloo in force.
func (s *Service) Of(ctx context.Context, igloo pgtype.UUID) ([]Share, error) {
	rows, err := store.New(s.pool).SharesOfIgloo(ctx, store.SharesOfIglooParams{IglooID: igloo, Now: at(s.Now())})
	if err != nil {
		return nil, fmt.Errorf("sharing: list: %w", err)
	}
	out := make([]Share, len(rows))
	for i, r := range rows {
		out[i] = Share{ID: r.ID.String(), UserID: r.GranteeUserID.String(), Name: r.DisplayName, Message: r.Message, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time}
		if r.LastViewedAt.Valid {
			out[i].LastViewed = &r.LastViewedAt.Time
		}
	}
	return out, nil
}

// Create shares ig with user for days (0: the default), and starts the share
// anew if there is one.
func (s *Service) Create(ctx context.Context, ig store.Igloo, user string, days int, message string) (Share, error) {
	owner := ig.OwnerID.String()
	l, err := s.Limits(ctx, owner)
	if err != nil {
		return Share{}, err
	}
	message = strings.TrimSpace(message)
	switch {
	case !l.Allowed:
		return Share{}, refuse("", "Your policies do not let you share an igloo.")
	case ig.Status == "quarantined" || ig.Status == "deleting":
		return Share{}, refuse("", "This igloo cannot be shared now.")
	case days < 0 || days > l.MaxDays:
		return Share{}, refuse("days", "Your policies let a share last %d days at most.", l.MaxDays)
	case utf8.RuneCountInString(message) > 500 || !utf8.ValidString(message):
		return Share{}, refuse("message", "Keep the message to 500 characters.")
	}
	if days == 0 {
		days = min(DefaultDays, l.MaxDays)
	}
	var grantee pgtype.UUID
	if grantee.Scan(user) != nil || grantee == ig.OwnerID {
		return Share{}, refuse("user_id", "Choose someone else to share with.")
	}
	q := store.New(s.pool)
	cannot := refuse("user_id", "You cannot share this igloo with that person.")
	if n, err := q.CountActiveUsersIn(ctx, []pgtype.UUID{grantee}); err != nil || n != 1 {
		return Share{}, firstErr(err, cannot)
	}
	if ok, err := s.InScope(ctx, l.Scope, owner, user); err != nil || !ok {
		return Share{}, firstErr(err, cannot)
	}
	if barred, err := s.barred(ctx, owner, user, ig.ID.String()); err != nil || barred {
		if barred && s.Blocked != nil {
			s.Blocked(ctx, owner, user, barriers.Share)
		}
		return Share{}, firstErr(err, cannot) // the words do not say why
	}
	had, err := s.Of(ctx, ig.ID)
	if err != nil {
		return Share{}, err
	}
	if len(had) >= MaxShares && !slices.ContainsFunc(had, func(h Share) bool { return h.UserID == user }) {
		return Share{}, refuse("", "An igloo can be shared with %d people. Stop a share first.", MaxShares)
	}
	now := s.Now()
	row, err := q.PutShare(ctx, store.PutShareParams{IglooID: ig.ID, GranteeUserID: grantee, Message: message, CreatedBy: ig.OwnerID,
		CreatedAt: at(now), ExpiresAt: at(now.AddDate(0, 0, days))})
	if err != nil {
		return Share{}, fmt.Errorf("sharing: create: %w", err)
	}
	all, err := s.Of(ctx, ig.ID)
	if i := slices.IndexFunc(all, func(h Share) bool { return h.ID == row.ID.String() }); i >= 0 {
		return all[i], err
	}
	return Share{}, firstErr(err, ErrNotFound)
}

// Revoke ends a share of an igloo and returns with whom it was.
func (s *Service) Revoke(ctx context.Context, igloo pgtype.UUID, id string) (string, error) {
	var share pgtype.UUID
	if share.Scan(id) != nil {
		return "", ErrNotFound
	}
	row, err := store.New(s.pool).DeleteShare(ctx, store.DeleteShareParams{ID: share, IglooID: igloo})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return row.GranteeUserID.String(), err
}

// The kinds of View, and the levels of support access.
const (
	KindShare   = "share"
	KindSupport = "support"

	LevelView      = "view"
	LevelWorkspace = "workspace"
)

// View is an igloo someone other than its owner may look into: a share with
// them or a support session of theirs.
type View struct {
	ID, Kind, Level string
	Igloo           store.Igloo
	Owner           string // the owner's name
	Note            string // the owner's message, or the reason of a session
	CreatedAt       time.Time
	ExpiresAt       time.Time
}

// State is what the igloo is doing, as someone who may look into it is told.
type State string

// The states of a View's igloo.
const (
	Ready       State = "ready"
	Starting    State = "starting"
	Saved       State = "saved"
	Unavailable State = "unavailable" // in quarantine or cut off, which is not said
)

// State says whether the files can be read now.
func (v View) State() State {
	ig := v.Igloo
	switch {
	case ig.NetworkCutAt.Valid || slices.Contains([]string{"quarantined", "deleting", "error"}, ig.Status):
		return Unavailable
	case slices.Contains([]string{"running", "cloning", "saving"}, ig.Status):
		return Ready
	case slices.Contains([]string{"waiting", "queued", "creating", "starting", "configuring", "restoring", "moving"}, ig.Status) || ig.WaitAction.String == "start":
		return Starting
	}
	return Saved
}

// Views lists what user may look into now: what others share with them, then
// their support sessions.
// shortcut: a few queries a share; batch them if people hold hundreds.
func (s *Service) Views(ctx context.Context, user string) ([]View, error) {
	return s.views(ctx, user, pgtype.UUID{}, false)
}

// View is one of Views. Opening it is an attempt, which is recorded where a
// barrier stops it; a page that asks how it stands is none.
func (s *Service) View(ctx context.Context, user, id string, opening bool) (View, error) {
	var key pgtype.UUID
	if key.Scan(id) != nil {
		return View{}, ErrNotFound
	}
	all, err := s.views(ctx, user, key, opening)
	if err != nil || len(all) == 0 {
		return View{}, firstErr(err, ErrNotFound)
	}
	return all[0], nil
}

func (s *Service) views(ctx context.Context, user string, only pgtype.UUID, opening bool) ([]View, error) {
	var me pgtype.UUID
	if err := me.Scan(user); err != nil {
		return nil, fmt.Errorf("sharing: user id: %w", err)
	}
	q, now := s.queries(), at(s.Now())
	shares, err := q.SharesWith(ctx, store.SharesWithParams{Grantee: me, Now: now, ID: only})
	if err != nil {
		return nil, fmt.Errorf("sharing: with me: %w", err)
	}
	out := []View{}
	for _, r := range shares {
		may, barred, err := s.mayView(ctx, r.Igloo, user)
		if err != nil {
			return nil, err
		}
		if barred && opening && s.Blocked != nil {
			s.Blocked(ctx, user, r.Igloo.OwnerID.String(), barriers.ShareView)
		}
		if may {
			out = append(out, View{ID: r.ID.String(), Kind: KindShare, Level: LevelView, Igloo: r.Igloo, Owner: r.OwnerName, Note: r.Message, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time})
		}
	}
	sessions, err := q.SupportSessionsOf(ctx, store.SupportSessionsOfParams{UserID: me, Now: now, ID: only})
	if err != nil {
		return nil, fmt.Errorf("sharing: support sessions: %w", err)
	}
	for _, r := range sessions {
		out = append(out, View{ID: r.ID.String(), Kind: KindSupport, Level: r.Level, Igloo: r.Igloo, Owner: r.OwnerName, Note: r.Reason, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time})
	}
	return out, nil
}

// mayView holds a share to its owner's policies as they are now, and to the
// information barriers (spec §5.9).
func (s *Service) mayView(ctx context.Context, ig store.Igloo, viewer string) (may, barred bool, err error) {
	owner := ig.OwnerID.String()
	l, err := s.Limits(ctx, owner)
	if err != nil || !l.Allowed {
		return false, false, err
	}
	if in, err := s.InScope(ctx, l.Scope, owner, viewer); err != nil || !in {
		return false, false, err
	}
	barred, err = s.barred(ctx, owner, viewer, ig.ID.String())
	return !barred && err == nil, barred, err
}

// Viewed notes that a file of a share was opened, for its owner's list.
func (s *Service) Viewed(ctx context.Context, v View) error {
	var id pgtype.UUID
	if v.Kind != KindShare || id.Scan(v.ID) != nil {
		return nil
	}
	return store.New(s.pool).MarkShareViewed(ctx, store.MarkShareViewedParams{ID: id, Now: at(s.Now())})
}

// Support is a request for access to someone's igloo to help them.
type Support struct {
	Igloo    pgtype.UUID
	User     string
	Level    string
	Reason   string
	Security bool // a security investigation: the owner is not told
	For      time.Duration
}

// MaxSupport is the longest support session (spec §20).
const MaxSupport = 2 * time.Hour

// StartSupport opens a support session, or starts the person's open one of
// that level anew.
func (s *Service) StartSupport(ctx context.Context, in Support) (View, error) {
	var user pgtype.UUID
	if err := user.Scan(in.User); err != nil {
		return View{}, fmt.Errorf("sharing: user id: %w", err)
	}
	if in.For <= 0 || in.For > MaxSupport {
		return View{}, refuse("minutes", "Support access lasts at most 2 hours.")
	}
	now := s.Now()
	row, err := s.queries().PutSupportSession(ctx, store.PutSupportSessionParams{IglooID: in.Igloo, UserID: user, Level: in.Level, Reason: in.Reason,
		SecurityInvestigation: in.Security, CreatedAt: at(now), ExpiresAt: at(now.Add(in.For))})
	if err != nil {
		return View{}, fmt.Errorf("sharing: support: %w", err)
	}
	return s.View(ctx, in.User, row.ID.String(), false)
}

// queries are in the caller's transaction, when there is one: a change that
// waits for approval is tried in one that is undone.
func (s *Service) queries() *store.Queries { return store.New(store.Route(s.pool)) }

// EndSupport ends a support session of user's early and returns its igloo.
func (s *Service) EndSupport(ctx context.Context, user, id string) (igloo string, err error) {
	var key, me pgtype.UUID
	if key.Scan(id) != nil || me.Scan(user) != nil {
		return "", ErrNotFound
	}
	row, err := store.New(s.pool).EndSupportSession(ctx, store.EndSupportSessionParams{ID: key, UserID: me})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return row.IglooID.String(), err
}

// Workspace says whether user has support access to the workspace of an
// igloo that is not theirs.
func (s *Service) Workspace(ctx context.Context, user string, igloo pgtype.UUID) (bool, error) {
	var me pgtype.UUID
	if me.Scan(user) != nil {
		return false, nil
	}
	return store.New(s.pool).SupportWorkspaceOpen(ctx, store.SupportWorkspaceOpenParams{IglooID: igloo, UserID: me, Now: at(s.Now())})
}

// Sweep deletes shares and sessions that ended, and shares by or with someone
// suspended (spec §4), and audits each.
func (s *Service) Sweep(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q, now := store.New(tx), at(s.Now())
		ctx := store.WithTx(ctx, tx)
		shares, err := q.DeleteEndedShares(ctx, now)
		if err != nil {
			return err
		}
		for _, r := range shares {
			why := "expired"
			if !r.Expired {
				why = "suspended"
			}
			if err := s.Audit(ctx, audit.Event{Action: "share.revoke", TargetType: "igloo", TargetID: r.IglooID.String(), Outcome: audit.Success,
				Details: map[string]any{"share_id": r.ID.String(), "with": r.GranteeUserID.String(), "reason": why}}); err != nil {
				return err
			}
		}
		sessions, err := q.DeleteEndedSupportSessions(ctx, now)
		for _, r := range sessions {
			err = errors.Join(err, s.Audit(ctx, audit.Event{Action: "support_access.end", TargetType: "igloo", TargetID: r.IglooID.String(), Outcome: audit.Success,
				Details: map[string]any{"session_id": r.ID.String(), "user_id": r.UserID.String(), "level": r.Level, "reason": "expired"}}))
		}
		return err
	})
}

// Hidden returns a test for names that are never shown (spec §12.14): git's
// own folders, .env files, and what sharing.deny_globs matches. It takes a
// clean path below the work folder, and hides what is in a hidden folder.
// Letter case is ignored.
func (s *Service) Hidden() (func(p string) bool, error) {
	var globs []string
	if err := s.settings.Decode("sharing.deny_globs", &globs); err != nil {
		return nil, err
	}
	for i := range globs {
		globs[i] = strings.ToLower(strings.Trim(globs[i], "/"))
	}
	return func(p string) bool {
		parts := strings.Split(strings.ToLower(p), "/")
		for i, name := range parts {
			// A bare clone is a folder named x.git, with a config of its own.
			if strings.HasSuffix(name, ".git") || strings.HasPrefix(name, ".env") {
				return true
			}
			for _, g := range globs {
				against := name
				if strings.Contains(g, "/") {
					against = strings.Join(parts[:i+1], "/")
				}
				if ok, err := path.Match(g, against); ok || err != nil { // a pattern nobody can read hides everything
					return true
				}
			}
		}
		return false
	}, nil
}

// StartsIgloo says whether opening a share starts a saved igloo.
func (s *Service) StartsIgloo() (on bool, err error) {
	err = s.settings.Decode("sharing.share_starts_igloo", &on)
	return on, err
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func firstErr(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

func uuids(ids []string) []pgtype.UUID {
	out := make([]pgtype.UUID, len(ids))
	for i, id := range ids {
		_ = out[i].Scan(id) // Iglu's own ids
	}
	return out
}
