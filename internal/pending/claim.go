package pending

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ClaimHook is identity.Service.Claim for these invitations: it claims the
// one a new user's first sign-in matches, and audits it in the same
// transaction (spec §4.2).
func (s *Service) ClaimHook(log *audit.Log) func(ctx context.Context, tx pgx.Tx, userID string, p identity.Profile) error {
	return func(ctx context.Context, tx pgx.Tx, userID string, p identity.Profile) error {
		id, method, err := s.match(ctx, tx, p)
		if err != nil || id == "" {
			return err
		}
		person, applied, err := s.claim(ctx, tx, id, userID, method)
		if errors.Is(err, ErrStale) {
			return nil // another sign-in claimed it first: this one is a normal first sign-in
		}
		if err != nil {
			return err
		}
		e := pendingClaimEvent(person, method, applied)
		e.Actor = audit.Actor{UserID: userID, Display: p.DisplayName, Provider: string(p.Provider)}
		if log == nil {
			return nil
		}
		return log.Record(ctx, tx, e)
	}
}

// match finds the open invitation a first sign-in claims, never by a raw
// email alone: the directory account the lookup found; or, for a member
// account (not a guest) of the firm's tenant, a sign-in name or primary
// mail in the firm's domains on an email-only invitation; or the GitHub
// login the admin entered (the organisation check already passed); or,
// only when allowed, a verified GitHub email in the firm's domains. With
// OpenID Connect it is the SCIM record the lookup found, or an address in the
// firm's domains: of the person's record, or without one the address that the
// token marks as verified (extension spec §36.6).
func (s *Service) match(ctx context.Context, tx pgx.Tx, p identity.Profile) (id, method string, err error) {
	q := store.New(tx)
	var domains []string
	var githubEmail bool
	if s.Settings != nil {
		if err := errors.Join(s.Settings.Decode("identity.allowed_email_domains", &domains),
			s.Settings.Decode("identity.match_github_by_email", &githubEmail)); err != nil {
			return "", "", fmt.Errorf("pending: claim: %w", err)
		}
	}
	try := func(how string, find func() (pgtype.UUID, error)) (bool, error) {
		got, err := find()
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return false, nil
		case err != nil:
			return false, fmt.Errorf("pending: claim: %w", err)
		}
		id, method = got.String(), how
		return true, nil
	}
	var ok bool
	switch p.Provider {
	case identity.Microsoft:
		if ok, err = try(MatchOID, func() (pgtype.UUID, error) { return q.OpenPendingByOID(ctx, text(p.Subject)) }); ok || err != nil {
			return id, method, err
		}
		if d := p.Directory; d != nil && d.UserType == "Member" {
			if emails := inDomains(domains, d.PrincipalName, d.Mail); len(emails) > 0 {
				_, err = try(MatchEmail, func() (pgtype.UUID, error) { return q.OpenPendingByEmail(ctx, emails) })
			}
		}
	case identity.OIDC:
		addresses := []string{p.Email} // empty unless verified
		if s.RecordOf != nil {
			record, of, err := s.RecordOf(ctx, tx, p)
			if err != nil {
				return "", "", fmt.Errorf("pending: claim: %w", err)
			}
			if record != "" {
				if ok, err = try(MatchOID, func() (pgtype.UUID, error) { return q.OpenPendingByOID(ctx, text(SCIMRecord(record))) }); ok || err != nil {
					return id, method, err
				}
				addresses = of
			}
		}
		if emails := inDomains(domains, addresses...); len(emails) > 0 {
			_, err = try(MatchEmail, func() (pgtype.UUID, error) { return q.OpenPendingByEmail(ctx, emails) })
		}
	case identity.GitHub:
		if ok, err = try(MatchGitHubLogin, func() (pgtype.UUID, error) { return q.OpenPendingByGitHub(ctx, text(strings.ToLower(p.Login))) }); ok || err != nil {
			return id, method, err
		}
		if emails := inDomains(domains, p.VerifiedEmails...); githubEmail && len(emails) > 0 {
			_, err = try(MatchGitHubEmail, func() (pgtype.UUID, error) { return q.OpenPendingByEmail(ctx, emails) })
		}
	}
	return id, method, err
}

// How an invitation was claimed, as audited.
const (
	MatchOID         = "oid"
	MatchEmail       = "email"
	MatchGitHubLogin = "github_login"
	MatchGitHubEmail = "github_email"
)

// inDomains is the normalised addresses whose domain is one of domains.
func inDomains(domains []string, addresses ...string) []string {
	var out []string
	for _, a := range addresses {
		e, ok := NormaliseEmail(a)
		if !ok {
			continue
		}
		if _, domain, _ := strings.Cut(e, "@"); slices.Contains(domains, domain) && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

// claim marks the invitation the user's and, unless their start date is
// still to come, makes its groups and roles theirs.
func (s *Service) claim(ctx context.Context, tx pgx.Tx, id, userID, method string) (Person, bool, error) {
	q := store.New(tx)
	var rid, uid pgtype.UUID
	if rid.Scan(id) != nil || uid.Scan(userID) != nil {
		return Person{}, false, ErrNotFound
	}
	now := s.now()
	row, err := q.ClaimPendingUser(ctx, store.ClaimPendingUserParams{UserID: uid, Now: pgtype.Timestamptz{Time: now, Valid: true},
		Method: text(method), Today: today(now), ID: rid})
	if errors.Is(err, pgx.ErrNoRows) {
		return Person{}, false, ErrStale // claimed a moment ago by another sign-in
	}
	if err != nil {
		return Person{}, false, fmt.Errorf("pending: claim: %w", err)
	}
	// The persona is theirs from the start, so the welcome flow skips asking.
	if err := q.SetPersonaFromInvitation(ctx, rid); err != nil {
		return Person{}, false, fmt.Errorf("pending: claim: %w", err)
	}
	if row.Applied {
		if err := apply(ctx, q, rid); err != nil {
			return Person{}, false, err
		}
	}
	person, err := s.get(ctx, q, id)
	return person, row.Applied, err
}

func apply(ctx context.Context, q *store.Queries, id pgtype.UUID) error {
	if err := q.ApplyPendingMemberships(ctx, id); err != nil {
		return fmt.Errorf("pending: apply: %w", err)
	}
	if err := q.ApplyPendingRoles(ctx, id); err != nil {
		return fmt.Errorf("pending: apply: %w", err)
	}
	return nil
}

// ApplyDue gives the groups and roles of people who signed in before their
// start date, once it comes, and audits each.
func (s *Service) ApplyDue(ctx context.Context, log *audit.Log) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		now := s.now()
		ids, err := q.PendingDueToApply(ctx, today(now))
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := apply(ctx, q, id); err != nil {
				return err
			}
			if err := q.MarkPendingApplied(ctx, store.MarkPendingAppliedParams{Now: pgtype.Timestamptz{Time: now, Valid: true}, ID: id}); err != nil {
				return err
			}
			p, err := s.get(ctx, q, id.String())
			if err != nil {
				return err
			}
			if log != nil {
				e := pendingClaimEvent(p, p.MatchMethod, true)
				e.Action = "pending_user.start"
				if err := log.Record(ctx, tx, e); err != nil {
					return err
				}
			}
			n++
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("pending: apply due: %w", err)
	}
	return n, nil
}

// StartsOn is the start date and welcome note of a person who signed in
// before their access starts; ok is false for everyone else.
func (s *Service) StartsOn(ctx context.Context, userID string) (day time.Time, note string, ok bool, err error) {
	var uid pgtype.UUID
	if uid.Scan(userID) != nil {
		return day, "", false, nil
	}
	row, err := store.New(s.pool).StartsOn(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return day, "", false, nil
	}
	if err != nil {
		return day, "", false, fmt.Errorf("pending: starts on: %w", err)
	}
	return row.ActiveFrom.Time, row.WelcomeNote, row.ActiveFrom.Valid, nil
}

func today(now time.Time) pgtype.Date {
	y, m, d := now.UTC().Date()
	return pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}
}

func pendingClaimEvent(p Person, method string, applied bool) audit.Event {
	groups := make([]string, len(p.Groups))
	for i, m := range p.Groups {
		groups[i] = m.GroupID
	}
	roles := make([]string, len(p.Roles))
	for i, r := range p.Roles {
		roles[i] = r.RoleID
	}
	return audit.Event{Action: "pending_user.claim", TargetType: "pending_user", TargetID: p.ID, Outcome: audit.Success,
		Details: map[string]any{"match_method": method, "user": p.ClaimedUserID, "invited_by": p.InvitedBy,
			"groups": groups, "roles": roles, "applied": applied, "active_from": p.ActiveFrom}}
}
