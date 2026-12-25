// Package collab lets people work or watch in someone else's running igloo for
// a while (spec §12.19). It decides who may be invited, in which role and for
// how long, and what each guest may do now: every check reads the owner's
// policies and the information barriers again. What a guest opens is served by
// the workspace, the desktop and the file viewer, which ask Guest.
package collab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/sharing"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The roles of a guest, and the policy that allows none.
const (
	Off   = "off"
	Watch = "watch"
	Pair  = "pair"
)

const (
	// MaxGuests bounds the people in one session: each can have an editor and a
	// terminal of their own in the igloo.
	MaxGuests = 10
	// approvedFor is how long an invitation approved in a ticket can be used.
	approvedFor = 7 * 24 * time.Hour
	// awayAfter is how long a guest may have nothing of the igloo open before
	// they count as gone.
	awayAfter = 10 * time.Minute
	// seenEvery is how often it is written down that a guest is here.
	seenEvery = 30 * time.Second
	maxReason = 500
)

// ErrNotFound means there is nothing here for this person: no such session, one
// that is over, or one they may not join now.
var ErrNotFound = errors.New("collab: no such session")

// Problem is a refusal in words for the person who asked.
type Problem struct{ Field, Message string }

func (p *Problem) Error() string { return "collab: " + p.Message }

func refuse(field, format string, args ...any) *Problem {
	return &Problem{Field: field, Message: fmt.Sprintf(format, args...)}
}

// rank orders what a role lets someone do.
func rank(role string) int { return slices.Index([]string{Off, Watch, Pair}, role) }

// Service keeps the sessions.
type Service struct {
	pool *store.DB
	// Entitlements are what a person's policies give them.
	Entitlements func(ctx context.Context, user string) (map[string]json.RawMessage, error)
	// InScope says whether owner may invite someone under a scope, and People
	// lists those whose names contain q.
	InScope func(ctx context.Context, scope, owner, viewer string) (bool, error)
	People  func(ctx context.Context, ig store.Igloo, scope, q string) ([]sharing.Person, error)
	// Barred says whether an information barrier keeps guest from someone's
	// igloo, or from someone in it (spec §5.9), and Blocked records an attempt
	// it stopped.
	Barred  func(ctx context.Context, other, guest, igloo string) (bool, error)
	Blocked func(ctx context.Context, actor, other, purpose string)
	// Tickets says whether invitations outside the owner's groups become
	// tickets, and whether the ticket decides them (spec §13.5).
	Tickets func(ctx context.Context) (made, decides bool, err error)
	// Host is the collaboration server, and Hidden the files nobody but the
	// owner sees (sharing.deny_globs).
	Host   func() (Host, error)
	Hidden func() ([]string, error)
	// Audit records what ends by itself.
	Audit func(ctx context.Context, e audit.Event) error
	Now   func() time.Time
}

// New returns a Service. The caller sets the other fields.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: store.Route(pool), Now: time.Now} }

// Limits are what the owner's policies let guests do in an igloo.
type Limits struct {
	Mode       string // Off, Watch or Pair
	Audience   string // same_group or any_user
	Terminals  bool   // guests who pair may open terminals
	MaxMinutes int
	// Tutorials are what the owner must have passed to invite anyone.
	Tutorials []string
	// Why says why nobody can be invited, when that is so.
	Why string
}

// Limits works out what guests may do in ig now: what its owner's policies
// give, narrowed by the igloo's own setting.
func (s *Service) Limits(ctx context.Context, ig store.Igloo) (Limits, error) {
	held, err := s.Entitlements(ctx, ig.OwnerID.String())
	if err != nil {
		return Limits{}, err
	}
	l := Limits{Mode: Off, Audience: "same_group"}
	read := func(key string, into any) {
		if raw, ok := held[key]; ok {
			_ = json.Unmarshal(raw, into) // validated by the registry when stored
		}
	}
	read("collab.collaboration", &l.Mode)
	read("collab.audience", &l.Audience)
	read("collab.pair_terminal", &l.Terminals)
	read("collab.max_minutes", &l.MaxMinutes)
	read("collab.require_tutorials", &l.Tutorials)
	if rank(l.Mode) < rank(Watch) {
		l.Mode, l.Why = Off, "Your policies do not let you invite others into an igloo."
	}
	// The igloo's own setting narrows its owner's policies. One made before the
	// setting existed has none, and follows them.
	var own struct {
		Mode *string `json:"collab.collaboration"`
	}
	_ = json.Unmarshal(ig.SettingsJson, &own) // an igloo without settings has none of its own
	if own.Mode != nil && rank(*own.Mode) < rank(l.Mode) {
		if l.Mode = *own.Mode; rank(l.Mode) < rank(Watch) {
			l.Mode, l.Why = Off, "Live collaboration is off in this igloo's settings."
		}
	}
	if l.Mode != Off && l.MaxMinutes < 1 {
		l.Mode, l.Why = Off, "Your policies allow live collaboration, but for no time. Ask your administrator to raise Longest session."
	}
	return l, nil
}

// Guest is someone invited into a session.
type Guest struct {
	UserID, Name string
	// Role is what they may do now: the role they were invited in, held to the
	// owner's policies.
	Role string
	// Invited is the role they were invited in.
	Invited   string
	InvitedAt time.Time
	EndsAt    time.Time
	JoinedAt  *time.Time
	// Blocked: the owner's policies or an information barrier keep them out now.
	Blocked bool
}

// Here says whether the guest is in the session.
func (g Guest) Here() bool { return g.JoinedAt != nil && !g.Blocked }

// Session is an igloo others are invited into.
type Session struct {
	ID        string
	Igloo     store.Igloo
	Owner     string // their name
	StartedAt time.Time
	EndsAt    time.Time
	Limits    Limits
	Guests    []Guest
}

// Guest is one of the session's guests.
func (s Session) Guest(user string) (Guest, bool) {
	i := slices.IndexFunc(s.Guests, func(g Guest) bool { return g.UserID == user })
	if i < 0 {
		return Guest{}, false
	}
	return s.Guests[i], true
}

// Terminal says whether a guest may open terminals.
func (s Session) Terminal(g Guest) bool { return g.Role == Pair && s.Limits.Terminals }

// Of is the igloo's open session, or nil.
func (s *Service) Of(ctx context.Context, igloo pgtype.UUID) (*Session, error) {
	all, err := s.sessions(ctx, store.CollabSessionsParams{IglooID: igloo}, "")
	if err != nil || len(all) == 0 {
		return nil, err
	}
	return &all[0], nil
}

// With lists the sessions a person is invited into and may join now.
func (s *Service) With(ctx context.Context, user string) ([]Session, error) {
	var me pgtype.UUID
	if me.Scan(user) != nil {
		return nil, nil
	}
	all, err := s.sessions(ctx, store.CollabSessionsParams{Guest: me}, user)
	return slices.DeleteFunc(all, func(x Session) bool { g, ok := x.Guest(user); return !ok || g.Blocked }), err
}

// Get is a session for its owner or one of its guests. Opening it is an
// attempt, which is recorded where a barrier stops it.
func (s *Service) Get(ctx context.Context, user, id string, opening bool) (Session, error) {
	x, err := s.ByID(ctx, id)
	if err != nil || x.Igloo.OwnerID.String() == user {
		return x, err
	}
	if g, ok := x.Guest(user); !ok || g.Blocked {
		if ok && opening {
			s.stopped(ctx, x, user)
		}
		return Session{}, ErrNotFound
	}
	return x, nil
}

// ByID is an open session, whoever asks.
func (s *Service) ByID(ctx context.Context, id string) (Session, error) {
	var key pgtype.UUID
	if key.Scan(id) != nil {
		return Session{}, ErrNotFound
	}
	all, err := s.sessions(ctx, store.CollabSessionsParams{ID: key}, "")
	if err != nil {
		return Session{}, err
	}
	if len(all) == 0 {
		return Session{}, ErrNotFound
	}
	return all[0], nil
}

// stopped records an attempt to join that an information barrier stopped.
func (s *Service) stopped(ctx context.Context, x Session, user string) {
	owner := x.Igloo.OwnerID.String()
	if barred, err := s.Barred(ctx, owner, user, x.Igloo.ID.String()); err == nil && barred {
		s.Blocked(ctx, user, owner, barriers.Collaborate)
	}
}

// All lists every open session.
func (s *Service) All(ctx context.Context) ([]Session, error) {
	return s.sessions(ctx, store.CollabSessionsParams{}, "")
}

// sessions reads open sessions. With only, just that guest is worked out.
// shortcut: a few queries a guest; batch them if sessions come in hundreds.
func (s *Service) sessions(ctx context.Context, of store.CollabSessionsParams, only string) ([]Session, error) {
	q := store.New(s.pool)
	of.Now = at(s.Now())
	rows, err := q.CollabSessions(ctx, of)
	if err != nil {
		return nil, fmt.Errorf("collab: sessions: %w", err)
	}
	out, keys := []Session{}, []pgtype.UUID{}
	for _, r := range rows {
		if !r.OwnerActive {
			continue
		}
		l, err := s.Limits(ctx, r.Igloo)
		if err != nil {
			return nil, err
		}
		keys = append(keys, r.ID)
		out = append(out, Session{ID: r.ID.String(), Igloo: r.Igloo, Owner: r.OwnerName, StartedAt: r.StartedAt.Time, EndsAt: r.EndsAt.Time, Limits: l})
	}
	guests, err := q.CollabParticipants(ctx, store.CollabParticipantsParams{Sessions: keys, Now: of.Now})
	if err != nil {
		return nil, fmt.Errorf("collab: guests: %w", err)
	}
	before := map[string][]string{} // each session's guests who were invited earlier
	for _, r := range guests {
		earlier := before[r.SessionID.String()]
		before[r.SessionID.String()] = append(earlier, r.UserID.String())
		if only != "" && r.UserID.String() != only {
			continue
		}
		x := &out[slices.IndexFunc(out, func(x Session) bool { return x.ID == r.SessionID.String() })]
		g := Guest{UserID: r.UserID.String(), Name: r.DisplayName, Role: r.Role, Invited: r.Role, InvitedAt: r.InvitedAt.Time, EndsAt: r.EndsAt.Time}
		if r.JoinedAt.Valid {
			g.JoinedAt = &r.JoinedAt.Time
		}
		if rank(x.Limits.Mode) < rank(g.Role) {
			g.Role = x.Limits.Mode
		}
		may, err := s.mayJoin(ctx, x.Limits, x.Igloo, g.UserID, earlier)
		if err != nil {
			return nil, err
		}
		g.Blocked = g.Role == Off || !may
		x.Guests = append(x.Guests, g)
	}
	for _, x := range out {
		slices.SortStableFunc(x.Guests, func(a, b Guest) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	}
	return out, nil
}

// mayJoin holds a guest to the owner's audience and to the information barriers
// between them and everyone who was there first.
func (s *Service) mayJoin(ctx context.Context, l Limits, ig store.Igloo, guest string, earlier []string) (bool, error) {
	owner := ig.OwnerID.String()
	if in, err := s.InScope(ctx, l.Audience, owner, guest); err != nil || !in {
		return false, err
	}
	barred, err := s.barredFrom(ctx, append([]string{owner}, earlier...), guest, ig)
	return !barred && err == nil, err
}

// barredFrom says whether a barrier stands between guest and any of others.
func (s *Service) barredFrom(ctx context.Context, others []string, guest string, ig store.Igloo) (bool, error) {
	for _, other := range others {
		if barred, err := s.Barred(ctx, other, guest, ig.ID.String()); err != nil || barred {
			return barred, err
		}
	}
	return false, nil
}

// Access is what a guest who joined may do in an igloo now.
type Access struct {
	Session string // its id
	Role    string // Watch or Pair
	Runs    bool   // may run code: open terminals, run a notebook's cells
	Apps    []string
	EndsAt  time.Time
}

// Guest says what a person who joined igloo's session may do there now. Asking
// counts as being there.
func (s *Service) Guest(ctx context.Context, user string, igloo pgtype.UUID) (Access, bool, error) {
	var me pgtype.UUID
	if me.Scan(user) != nil {
		return Access{}, false, nil
	}
	all, err := s.sessions(ctx, store.CollabSessionsParams{IglooID: igloo, Guest: me}, user)
	if err != nil || len(all) == 0 {
		return Access{}, false, err
	}
	x := all[0]
	g, ok := x.Guest(user)
	if !ok || !g.Here() {
		return Access{}, false, nil
	}
	apps, err := s.Apps(x, g)
	if err != nil {
		return Access{}, false, err
	}
	return Access{Session: x.ID, Role: g.Role, Runs: x.Terminal(g), Apps: apps, EndsAt: g.EndsAt}, true, s.seen(ctx, x.ID, me)
}

func (s *Service) seen(ctx context.Context, session string, user pgtype.UUID) error {
	now := s.Now()
	if err := store.New(s.pool).CollabGuestSeen(ctx, store.CollabGuestSeenParams{Now: at(now), Before: at(now.Add(-seenEvery)), SessionID: uuid(session), UserID: user}); err != nil {
		return fmt.Errorf("collab: seen: %w", err)
	}
	return nil
}

// Invitation asks people into an igloo.
type Invitation struct {
	People  []string // user ids
	Role    string
	Minutes int
	// Reason is for whoever decides an invitation outside the owner's groups.
	Reason string
}

// Invited is what became of an invitation: those who can join now, and those
// whose invitation waits for its ticket.
type Invited struct {
	Session string
	Owner   string // their name
	Guests  []Guest
	Waiting []Request
}

// Request is an invitation to someone outside the owner's groups.
type Request struct {
	ID, UserID, Name string
	Igloo            pgtype.UUID
	Owner            string // the user id of who asked
	Role             string
	Minutes          int
	Reason, Status   string
	CreatedAt        time.Time
}

// Requests lists an igloo's invitations that wait for a ticket, and those one
// approved that can still be used.
func (s *Service) Requests(ctx context.Context, igloo pgtype.UUID) ([]Request, error) {
	rows, err := store.New(s.pool).CollabRequestsOf(ctx, store.CollabRequestsOfParams{IglooID: igloo, Since: at(s.Now().Add(-approvedFor))})
	if err != nil {
		return nil, fmt.Errorf("collab: requests: %w", err)
	}
	out := make([]Request, len(rows))
	for i, r := range rows {
		out[i] = request(r)
	}
	return out, nil
}

func request(r store.CollabRequestsOfRow) Request {
	return Request{ID: r.ID.String(), UserID: r.UserID.String(), Name: r.DisplayName, Igloo: r.IglooID, Owner: r.RequesterID.String(), Role: r.Role, Minutes: int(r.Minutes),
		Reason: r.Reason, Status: r.Status, CreatedAt: r.CreatedAt.Time}
}

// Outside says whether someone is in none of the owner's groups.
func (s *Service) Outside(ctx context.Context, owner, user string) (bool, error) {
	in, err := s.InScope(ctx, "same_group", owner, user)
	return !in, err
}

// Candidate is someone an igloo's owner may invite.
type Candidate struct {
	ID, Name string
	Outside  bool // in none of the owner's groups
}

// Candidates are the people whose names contain q that ig's owner may invite.
func (s *Service) Candidates(ctx context.Context, ig store.Igloo, q string) ([]Candidate, error) {
	l, err := s.Limits(ctx, ig)
	if err != nil || l.Mode == Off {
		return nil, err
	}
	people, err := s.People(ctx, ig, l.Audience, q)
	if err != nil {
		return nil, err
	}
	in, err := s.in(ctx, ig)
	if err != nil {
		return nil, err
	}
	out := []Candidate{}
	for _, p := range people {
		if barred, err := s.barredFrom(ctx, without(in, p.ID), p.ID, ig); err != nil {
			return nil, err
		} else if barred {
			continue
		}
		c := Candidate{ID: p.ID, Name: p.Name}
		if l.Audience == sharing.AnyUser {
			if c.Outside, err = s.Outside(ctx, ig.OwnerID.String(), p.ID); err != nil {
				return nil, err
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// in lists the guests of an igloo's session.
func (s *Service) in(ctx context.Context, ig store.Igloo) (ids []string, err error) {
	x, err := s.Of(ctx, ig.ID)
	if err != nil || x == nil {
		return nil, err
	}
	for _, g := range x.Guests {
		ids = append(ids, g.UserID)
	}
	return ids, nil
}

func without(all []string, one string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(id string) bool { return id == one })
}

// Invite asks people into ig, which opens a session unless one is open.
// Inviting someone again gives them the new role and time.
func (s *Service) Invite(ctx context.Context, ig store.Igloo, in Invitation) (Invited, error) {
	l, err := s.Limits(ctx, ig)
	if err != nil {
		return Invited{}, err
	}
	in.Reason = strings.TrimSpace(in.Reason)
	slices.Sort(in.People)
	in.People = slices.Compact(in.People)
	switch {
	case l.Mode == Off:
		return Invited{}, refuse("", "%s", l.Why)
	case ig.Status != "running" || ig.NetworkCutAt.Valid:
		return Invited{}, refuse("", "Others can join a running igloo only. Start it first.")
	case in.Role != Watch && in.Role != Pair:
		return Invited{}, refuse("role", "Choose whether they watch or work with you.")
	case rank(in.Role) > rank(l.Mode):
		return Invited{}, refuse("role", "Your policies let others watch, but not work with you.")
	case in.Minutes < 1 || in.Minutes > l.MaxMinutes:
		return Invited{}, refuse("minutes", "Your policies let a session last %d minutes at most.", l.MaxMinutes)
	case len(in.People) == 0:
		return Invited{}, refuse("user_ids", "Choose who to invite.")
	case utf8.RuneCountInString(in.Reason) > maxReason || !utf8.ValidString(in.Reason):
		return Invited{}, refuse("reason", "Keep the reason to %d characters.", maxReason)
	}
	made, decides, err := s.Tickets(ctx)
	if err != nil {
		return Invited{}, err
	}
	with, err := s.in(ctx, ig)
	if err != nil {
		return Invited{}, err
	}
	var waits, sent []string
	for _, p := range in.People {
		with = append(without(with, p), p)
		outside, err := s.checkGuest(ctx, l, ig, p, with[:len(with)-1])
		if err != nil {
			return Invited{}, err
		}
		if !outside || !made {
			continue
		}
		approved := false
		if decides {
			if approved, err = s.approved(ctx, ig, p, in); err != nil {
				return Invited{}, err
			}
		}
		switch {
		case approved:
		case !decides:
			sent = append(sent, p)
		case in.Reason == "":
			return Invited{}, refuse("reason", "Say why you invite someone who is in none of your groups. Whoever approves it reads this.")
		default:
			waits = append(waits, p)
		}
	}
	out, now := Invited{}, s.Now()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		for _, p := range append(slices.Clone(waits), sent...) {
			row := store.PutCollabRequestParams{IglooID: ig.ID, RequesterID: ig.OwnerID, UserID: uuid(p), Role: in.Role, Minutes: int32(in.Minutes), Reason: in.Reason, Status: "pending", CreatedAt: at(now)} //nolint:gosec // G115: at most collab.max_minutes
			if slices.Contains(sent, p) {
				row.Status, row.DecidedAt = "sent", at(now)
			}
			if _, err := q.PutCollabRequest(ctx, row); err != nil {
				return fmt.Errorf("collab: request: %w", err)
			}
		}
		if len(waits) == len(in.People) {
			return nil
		}
		// The row stays locked, so that invitations take turns.
		x, err := q.OpenCollabSession(ctx, store.OpenCollabSessionParams{IglooID: ig.ID, Now: at(now), EndsAt: at(now.Add(time.Duration(l.MaxMinutes) * time.Minute))})
		if err != nil {
			return fmt.Errorf("collab: open: %w", err)
		}
		if !x.EndsAt.Time.After(now) {
			return refuse("", "The last session is just ending. Try again in a minute.")
		}
		ends := now.Add(time.Duration(in.Minutes) * time.Minute)
		if x.EndsAt.Time.Before(ends) {
			ends = x.EndsAt.Time
		}
		for _, p := range in.People {
			if slices.Contains(waits, p) {
				continue
			}
			if err := q.PutCollabParticipant(ctx, store.PutCollabParticipantParams{SessionID: x.ID, UserID: uuid(p), Role: in.Role, Now: at(now), EndsAt: at(ends)}); err != nil {
				return fmt.Errorf("collab: invite: %w", err)
			}
		}
		all, err := q.CollabParticipants(ctx, store.CollabParticipantsParams{Sessions: []pgtype.UUID{x.ID}, Now: at(now)})
		if err == nil && len(all) > MaxGuests {
			err = refuse("user_ids", "A session has room for %d guests. Remove someone first.", MaxGuests)
		}
		out.Session = x.ID.String()
		return err
	})
	if err != nil {
		return Invited{}, err
	}
	if out.Session != "" {
		x, err := s.Of(ctx, ig.ID)
		if err != nil || x == nil {
			return Invited{}, errors.Join(err, ErrNotFound)
		}
		out.Owner = x.Owner
		for _, g := range x.Guests {
			if slices.Contains(in.People, g.UserID) && !slices.Contains(waits, g.UserID) {
				out.Guests = append(out.Guests, g)
			}
		}
	}
	if len(waits) == 0 {
		return out, nil
	}
	all, err := s.Requests(ctx, ig.ID)
	out.Waiting = slices.DeleteFunc(all, func(r Request) bool { return r.Status != "pending" || !slices.Contains(waits, r.UserID) })
	return out, err
}

// checkGuest refuses someone who may not be invited, without saying why, and
// says whether they are in none of the owner's groups. A barrier between two
// guests stops the second, and is no attempt of either's to record.
func (s *Service) checkGuest(ctx context.Context, l Limits, ig store.Igloo, user string, with []string) (outside bool, err error) {
	var key pgtype.UUID
	owner, cannot := ig.OwnerID.String(), refuse("user_ids", "You cannot invite one of these people. Choose someone from the list.")
	if key.Scan(user) != nil || key == ig.OwnerID {
		return false, cannot
	}
	if n, err := store.New(s.pool).CountActiveUsersIn(ctx, []pgtype.UUID{key}); err != nil {
		return false, err
	} else if n != 1 {
		return false, cannot
	}
	if in, err := s.InScope(ctx, l.Audience, owner, user); err != nil {
		return false, err
	} else if !in {
		return false, cannot
	}
	if barred, err := s.Barred(ctx, owner, user, ig.ID.String()); err != nil {
		return false, err
	} else if barred {
		s.Blocked(ctx, owner, user, barriers.Collaborate)
		return false, cannot
	}
	if barred, err := s.barredFrom(ctx, with, user, ig); err != nil {
		return false, err
	} else if barred {
		return false, cannot
	}
	if l.Audience != sharing.AnyUser {
		return false, nil
	}
	return s.Outside(ctx, owner, user)
}

// approved says whether a ticket approved as much as in asks for.
func (s *Service) approved(ctx context.Context, ig store.Igloo, user string, in Invitation) (bool, error) {
	all, err := s.Requests(ctx, ig.ID)
	return slices.ContainsFunc(all, func(r Request) bool {
		return r.Status == "approved" && r.UserID == user && rank(r.Role) >= rank(in.Role) && r.Minutes >= in.Minutes
	}), err
}

// Decide settles an invitation that waits for its ticket.
func (s *Service) Decide(ctx context.Context, id, by string, approve bool) (Request, error) {
	status := "rejected"
	if approve {
		status = "approved"
	}
	return s.settle(ctx, id, by, status)
}

// Withdraw takes back an invitation of ig that waits for its ticket.
func (s *Service) Withdraw(ctx context.Context, ig store.Igloo, id string) (Request, error) {
	r, err := store.New(s.pool).CollabRequest(ctx, uuid(id))
	if errors.Is(err, pgx.ErrNoRows) || err == nil && r.IglooID != ig.ID {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, fmt.Errorf("collab: request: %w", err)
	}
	return s.settle(ctx, id, ig.OwnerID.String(), "withdrawn")
}

func (s *Service) settle(ctx context.Context, id, by, status string) (Request, error) {
	r, err := store.New(s.pool).DecideCollabRequest(ctx, store.DecideCollabRequestParams{ID: uuid(id), Status: status, Now: at(s.Now()), DecidedBy: uuid(by)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, fmt.Errorf("collab: decide: %w", err)
	}
	return request(store.CollabRequestsOfRow(r)), nil
}

// Join brings a guest in. fresh is false for one who is in already.
func (s *Service) Join(ctx context.Context, user, id string) (x Session, fresh bool, err error) {
	x, err = s.Get(ctx, user, id, true)
	if err != nil {
		return x, false, err
	}
	g, ok := x.Guest(user)
	if !ok { // the owner is in it as it is
		return x, false, ErrNotFound
	}
	if g.JoinedAt != nil {
		return x, false, s.seen(ctx, id, uuid(user))
	}
	_, err = store.New(s.pool).JoinCollabSession(ctx, store.JoinCollabSessionParams{SessionID: uuid(id), UserID: uuid(user), Now: at(s.Now())})
	if errors.Is(err, pgx.ErrNoRows) {
		return x, false, ErrNotFound
	}
	if err != nil {
		return x, false, fmt.Errorf("collab: join: %w", err)
	}
	x, err = s.Get(ctx, user, id, false)
	return x, true, err
}

// Leave takes a guest out. One who had not joined turns the invitation down;
// one who had may come back until their time is over.
func (s *Service) Leave(ctx context.Context, user, id string) (x Session, was Guest, err error) {
	x, err = s.Get(ctx, user, id, false)
	if err != nil {
		return x, was, err
	}
	was, ok := x.Guest(user)
	if !ok {
		return x, was, ErrNotFound
	}
	q := store.New(s.pool)
	if was.JoinedAt == nil {
		_, err = q.DeleteCollabParticipant(ctx, store.DeleteCollabParticipantParams{SessionID: uuid(id), UserID: uuid(user)})
	} else {
		_, err = q.LeaveCollabSession(ctx, store.LeaveCollabSessionParams{SessionID: uuid(id), UserID: uuid(user)})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return x, was, ErrNotFound
	}
	return x, was, err
}

// Remove takes a guest out of the session of x's owner for good.
func (s *Service) Remove(ctx context.Context, x Session, user string) (Guest, error) {
	was, ok := x.Guest(user)
	if !ok {
		return was, ErrNotFound
	}
	_, err := store.New(s.pool).DeleteCollabParticipant(ctx, store.DeleteCollabParticipantParams{SessionID: uuid(x.ID), UserID: uuid(user)})
	if errors.Is(err, pgx.ErrNoRows) {
		return was, ErrNotFound
	}
	return was, err
}

// SetRole changes what a guest may do.
func (s *Service) SetRole(ctx context.Context, x Session, user, role string) (was Guest, err error) {
	was, ok := x.Guest(user)
	switch {
	case !ok:
		return was, ErrNotFound
	case role != Watch && role != Pair:
		return was, refuse("role", "Choose whether they watch or work with you.")
	case rank(role) > rank(x.Limits.Mode):
		return was, refuse("role", "Your policies let others watch, but not work with you.")
	}
	if rank(role) > rank(was.Invited) { // more than its ticket allowed
		if err := s.withinTicket(ctx, x, was, role); err != nil {
			return was, err
		}
	}
	_, err = store.New(s.pool).SetCollabParticipant(ctx, store.SetCollabParticipantParams{SessionID: uuid(x.ID), UserID: uuid(user), Role: role, EndsAt: at(was.EndsAt), Now: at(s.Now())})
	if errors.Is(err, pgx.ErrNoRows) {
		return was, ErrNotFound
	}
	return was, err
}

// withinTicket refuses to give someone outside the owner's groups a role that
// needs a ticket which nobody approved.
func (s *Service) withinTicket(ctx context.Context, x Session, g Guest, role string) error {
	_, decides, err := s.Tickets(ctx)
	if err != nil || !decides {
		return err
	}
	if outside, err := s.Outside(ctx, x.Igloo.OwnerID.String(), g.UserID); err != nil || !outside {
		return err
	}
	ok, err := s.approved(ctx, x.Igloo, g.UserID, Invitation{Role: role, Minutes: 1})
	if err == nil && !ok {
		err = refuse("role", "%s is in none of your groups, so this needs approval. Invite them again to ask for it.", g.Name)
	}
	return err
}

// End ends a session.
func (s *Service) End(ctx context.Context, x Session) error {
	_, err := store.New(s.pool).DeleteCollabSession(ctx, uuid(x.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("collab: end: %w", err)
	}
	return nil
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// uuid is one of Iglu's own ids. Anything else is none, which finds nothing.
func uuid(id string) (out pgtype.UUID) {
	_ = out.Scan(id)
	return out
}
