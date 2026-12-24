package scim

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The values of identity.scim_match.
const matchUserName = "user_name"

func (s *Service) match() (string, error) {
	var rule string
	err := s.settings.Decode("identity.scim_match", &rule)
	return rule, err
}

// settle brings the accounts of these people in line with their records.
func (s *Service) settle(ctx context.Context, c *change, people []pgtype.UUID) error {
	if len(people) == 0 {
		return nil
	}
	return s.align(ctx, c, people)
}

// align binds records to the accounts they are of, suspends or lets back in
// their people, and gives those accounts what the records say: the place in the
// firm, and the groups while they come from here. It does so for these people, or for everybody when people is nil,
// and writes only what differs.
func (s *Service) align(ctx context.Context, c *change, people []pgtype.UUID) error {
	rule, err := s.match()
	if err != nil {
		return err
	}
	// A sign-in name says who somebody is only at the moment the provider says
	// it, so by that rule only a sign-in binds (SignedIn).
	if rule != matchUserName {
		bound, err := c.BindSCIMPeople(ctx, store.BindSCIMPeopleParams{Issuer: s.Issuer(), People: people})
		if err != nil {
			return err
		}
		for _, b := range bound {
			c.did("scim.person.bind", "scim_person", b.ID, map[string]any{"user_id": b.UserID.String()})
		}
	}
	if err := s.leavers(ctx, c, people); err != nil {
		return err
	}
	if err := c.ApplySCIMAttributes(ctx, people); err != nil {
		return err
	}
	source, err := c.OIDCGroupsSource(ctx)
	if err != nil || source != "scim" {
		return err
	}
	var accounts []string
	if people != nil {
		if accounts, err = c.SCIMAccounts(ctx, people); err != nil || len(accounts) == 0 {
			return err
		}
	}
	return groupsOf(ctx, c.Queries, accounts)
}

// groupsOf writes the groups of these accounts, or of all when there are none
// given. Every write makes all servers check what is open again, so nothing is
// written that is there already.
func groupsOf(ctx context.Context, q *store.Queries, accounts []string) error {
	stale, err := q.SCIMGroupsStale(ctx, accounts)
	if err != nil || !stale {
		return err
	}
	if err := q.DropStaleSCIMGroups(ctx, accounts); err != nil {
		return err
	}
	return q.PutSCIMGroups(ctx, accounts)
}

// find returns the record of the person whose account the provider has just
// verified: the one bound to it, or else the one that the match rule names.
func (s *Service) find(ctx context.Context, q *store.Queries, p identity.Profile) (store.ScimPerson, bool, error) {
	rule, err := s.match()
	if err != nil {
		return store.ScimPerson{}, false, err
	}
	issuer, sub := identity.SplitOIDCSubject(p.Subject)
	if issuer != s.Issuer() {
		return store.ScimPerson{}, false, nil
	}
	r, err := q.SCIMPersonOfAccount(ctx, store.SCIMPersonOfAccountParams{Subject: p.Subject, Match: rule, Login: p.Login, ExternalID: sub})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ScimPerson{}, false, nil
	}
	return r, err == nil, err
}

// SignedIn finds the record of somebody who has just signed in with their OIDC
// account, or linked it, and binds the two for good (§36.3). An account whose
// record the provider deleted gets the new one: the provider has just said
// that the account is in use.
func (s *Service) SignedIn(ctx context.Context, p identity.Profile) error {
	if on, err := s.Enabled(); err != nil || !on {
		return err
	}
	q := store.New(s.pool)
	source, err := q.OIDCGroupsSource(ctx)
	if err != nil {
		return fmt.Errorf("scim: %w", err)
	}
	record, found, err := s.find(ctx, q, p)
	if err != nil {
		return fmt.Errorf("scim: %w", err)
	}
	if !found && source != "scim" {
		return nil
	}
	return s.write(ctx, token{}, func(c *change) error {
		if found && !record.Subject.Valid {
			if record, found, err = s.find(ctx, c.Queries, p); err != nil { // again, now that nobody else changes it
				return err
			}
		}
		if found && !record.Subject.Valid {
			if err := c.ReleaseSCIMAccount(ctx, p.Subject); err != nil {
				return err
			}
			user, err := c.BindSCIMPerson(ctx, store.BindSCIMPersonParams{ID: record.ID, Subject: p.Subject})
			if err != nil {
				return err
			}
			c.did("scim.person.bind", "scim_person", record.ID, map[string]any{"user_id": user.String()})
		}
		if found {
			return s.settle(ctx, c, []pgtype.UUID{record.ID})
		}
		if source != "scim" {
			return nil
		}
		return groupsOf(ctx, c.Queries, []string{p.Subject}) // none: nobody sent this person
	})
}

// Claims returns the active record of somebody who signs in, for the invitation
// it claims, and the addresses it has; "" when there is none (§36.6). It
// implements pending.Service.RecordOf.
func (s *Service) Claims(ctx context.Context, tx pgx.Tx, p identity.Profile) (string, []string, error) {
	if on, err := s.Enabled(); err != nil || !on {
		return "", nil, err
	}
	r, found, err := s.find(ctx, store.New(tx), p)
	if err != nil {
		return "", nil, fmt.Errorf("scim: %w", err)
	}
	if !found || !r.Active {
		return "", nil, nil
	}
	return r.ID.String(), []string{r.UserName, r.Email}, nil
}

// Find looks somebody up by email for an invitation (§36.6): an active person
// whose user name or mailbox it is, in one of the firm's domains. It implements
// pending.Directory; who asks makes no difference.
func (s *Service) Find(ctx context.Context, _, email string) (pending.Found, bool, error) {
	var domains []string
	if err := s.settings.Decode("identity.allowed_email_domains", &domains); err != nil {
		return pending.Found{}, false, fmt.Errorf("scim: %w", err)
	}
	email = strings.ToLower(email)
	if _, domain, _ := strings.Cut(email, "@"); !slices.Contains(domains, domain) {
		return pending.Found{}, false, nil
	}
	r, err := store.New(s.pool).SCIMRecordByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return pending.Found{}, false, nil
	}
	if err != nil {
		return pending.Found{}, false, fmt.Errorf("scim: %w", err)
	}
	return pending.Found{OID: pending.SCIMRecord(r.ID.String()), Name: r.Name, Department: r.Department, Known: r.Known}, true, nil
}

// Record is what the directory says of somebody, for a test sign-in.
type Record struct {
	UserName string
	Active   bool
	Groups   []identity.ExternalGroup
}

// RecordOf returns the record that would be bound to an account, or nil. It
// binds nothing.
func (s *Service) RecordOf(ctx context.Context, p identity.Profile) (*Record, error) {
	q := store.New(s.pool)
	r, found, err := s.find(ctx, q, p)
	if err != nil || !found {
		return nil, err
	}
	groups, err := q.SCIMMemberships(ctx, []pgtype.UUID{r.ID})
	if err != nil {
		return nil, err
	}
	out := &Record{UserName: r.UserName, Active: r.Active}
	for _, g := range groups {
		out.Groups = append(out.Groups, identity.ExternalGroup{ID: g.GroupID.String(), Name: g.DisplayName})
	}
	return out, nil
}

// Group is a group of the directory, for the pickers.
type Group struct {
	ID, Name string
	Members  int64
}

// Groups returns the groups with text in their name, in order, and whether
// Iglu takes people's groups from here.
func (s *Service) Groups(ctx context.Context, text string, most int) ([]Group, bool, error) {
	q := store.New(s.pool)
	source, err := q.OIDCGroupsSource(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("scim: %w", err)
	}
	rows, err := q.SearchSCIMGroups(ctx, store.SearchSCIMGroupsParams{Text: strings.TrimSpace(text), Count: int32(most)}) //nolint:gosec // G115: a small constant
	if err != nil {
		return nil, false, fmt.Errorf("scim: %w", err)
	}
	out := make([]Group, len(rows))
	for i, r := range rows {
		out[i] = Group{ID: r.ID.String(), Name: r.DisplayName, Members: r.Members}
	}
	return out, source == "scim", nil
}

// Health is how the directory does (§36.8).
type Health struct {
	// LastRequest is when the provider last sent anything; nil for never.
	LastRequest *time.Time
	// Silent is whether that is longer ago than identity.scim_silent_hours,
	// while a token is good.
	Silent bool
	// People are the active ones, Inactive the others; Bound is how many of
	// both are known by their account in Iglu, and WithoutRecord how many
	// people can sign in who have no active record.
	People, Inactive, Bound, WithoutRecord, Groups int64
	Errors                                         []Trouble
}

// Trouble is something the provider was refused.
type Trouble struct {
	What   string
	Times  int64
	LastAt time.Time
}

// Health reads how the directory does.
func (s *Service) Health(ctx context.Context) (Health, error) {
	q := store.New(s.pool)
	row, err := q.SCIMHealth(ctx, store.SCIMHealthParams{Issuer: s.Issuer(), Now: at(s.Now())})
	if err != nil {
		return Health{}, fmt.Errorf("scim: health: %w", err)
	}
	h := Health{People: row.People, Inactive: row.Inactive, Bound: row.Bound, Groups: row.Groups, Errors: []Trouble{}}
	if row.LastRequestAt.Valid {
		h.LastRequest = &row.LastRequestAt.Time
	}
	if _, h.Silent, err = s.silent(row); err != nil {
		return Health{}, err
	}
	if h.WithoutRecord, err = q.PeopleWithoutSCIM(ctx); err != nil {
		return Health{}, fmt.Errorf("scim: health: %w", err)
	}
	rows, err := q.ListSCIMErrors(ctx)
	if err != nil {
		return Health{}, fmt.Errorf("scim: health: %w", err)
	}
	for _, r := range rows {
		h.Errors = append(h.Errors, Trouble{What: r.What, Times: r.Times, LastAt: r.LastAt.Time})
	}
	return h, nil
}

// silent says since when the provider has sent nothing, counted from the first
// token that is still good, and whether that is too long.
func (s *Service) silent(row store.SCIMHealthRow) (since time.Time, too bool, err error) {
	on, err := s.Enabled()
	if err != nil || !on || !row.TokenSince.Valid {
		return time.Time{}, false, err
	}
	var hours int
	if err := s.settings.Decode("identity.scim_silent_hours", &hours); err != nil {
		return time.Time{}, false, fmt.Errorf("scim: %w", err)
	}
	since = row.TokenSince.Time
	if row.LastRequestAt.Time.After(since) {
		since = row.LastRequestAt.Time
	}
	return since, s.Now().Sub(since) >= time.Duration(hours)*time.Hour, nil
}

// settingsPage is where the admins look after the directory.
const settingsPage = "/admin/settings/identity_sessions"

// Tend does what no request does; run it every minute. It
// brings accounts in line after a setting changed or an account came, signs out
// people without a record while one is needed, forgets the records the provider deleted long ago, and warns the admins.
func (s *Service) Tend(ctx context.Context) error {
	var days int
	if err := s.settings.Decode("identity.scim_deleted_record_days", &days); err != nil {
		return fmt.Errorf("scim: %w", err)
	}
	on, err := s.Enabled()
	if err != nil {
		return err
	}
	required, err := s.required()
	if err != nil {
		return err
	}
	now := s.Now()
	err = s.write(ctx, token{}, func(c *change) error {
		if on {
			if err := s.align(ctx, c, nil); err != nil {
				return err
			}
		}
		if on && required {
			if err := s.signOut(ctx, c); err != nil {
				return err
			}
		}
		_, err := c.PurgeSCIMPeople(ctx, at(now.AddDate(0, 0, -days)))
		return err
	})
	if on && s.Notices != nil {
		err = errors.Join(err, s.warn(ctx, now))
	}
	return err
}

// warn tells the admins, once each, of a silent provider and of a token about
// to expire.
func (s *Service) warn(ctx context.Context, now time.Time) error {
	row, err := store.New(s.pool).SCIMHealth(ctx, store.SCIMHealthParams{Issuer: s.Issuer(), Now: at(now)})
	if err != nil {
		return fmt.Errorf("scim: health: %w", err)
	}
	since, silent, err := s.silent(row)
	if err != nil {
		return err
	}
	tokens, err := s.Tokens(ctx)
	if err != nil {
		return err
	}
	notices := map[string]notify.Notice{}
	if silent {
		notices[fmt.Sprintf("scim_silent:%d", since.Unix())] = notify.Notice{Kind: notify.DirectoryTrouble, Severity: "warning", Link: settingsPage,
			Title: "The identity provider sends nothing by SCIM",
			Body: fmt.Sprintf("Nothing has arrived since %s. New people, group changes and leavers may be missing. Check the provisioning log at the provider and the token.",
				since.UTC().Format("2 Jan 2006 15:04")+" UTC")}
	}
	for _, t := range tokens {
		if left := t.ExpiresAt.Sub(now); left > 0 && left <= 30*24*time.Hour {
			notices["scim_token:"+t.ID+"/30d"] = notify.Notice{Kind: notify.DirectoryTrouble, Severity: "warning", Link: settingsPage,
				Title: "A SCIM token expires soon",
				Body: fmt.Sprintf("The token %s expires on %s. After that the provider can push nothing to Iglu. Make another one, set it at the provider, and then revoke this one.",
					t.Label, t.ExpiresAt.UTC().Format("2 Jan 2006 15:04")+" UTC")}
		}
	}
	if len(notices) == 0 {
		return nil
	}
	admins, err := s.Admins(ctx)
	if err != nil || len(admins) == 0 {
		return err
	}
	var errs []error
	for key, n := range notices {
		_, err := s.Notices.SendOnce(ctx, key, admins, n)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Lock keeps every other writer of the directory out until the caller's
// transaction ends (store.WithTx). One that does more than Regroup or Forget
// takes it first, as everything else that writes the directory does.
func (s *Service) Lock(ctx context.Context) error {
	if err := store.New(s.pool).LockSCIM(ctx, lockKey); err != nil {
		return fmt.Errorf("scim: %w", err)
	}
	return nil
}

// Regroup gives every account the groups that source says, in the caller's
// transaction (store.WithTx), when where groups come from changes: what the
// next tokens will say is not known, so those count as none.
func (s *Service) Regroup(ctx context.Context, source string) error {
	q := store.New(s.pool)
	err := q.LockSCIM(ctx, lockKey)
	switch {
	case err != nil:
	case source == "scim":
		err = groupsOf(ctx, q, nil)
	default:
		err = q.DropOIDCGroups(ctx)
	}
	if err != nil {
		return fmt.Errorf("scim: %w", err)
	}
	return nil
}

// Elsewhere says whether the directory is that of another provider than issuer,
// and how many records it has.
func (s *Service) Elsewhere(ctx context.Context, issuer string) (other bool, records int64, err error) {
	row, err := store.New(s.pool).SCIMElsewhere(ctx, issuer)
	if err != nil {
		return false, 0, fmt.Errorf("scim: %w", err)
	}
	if row.Tokens == 0 {
		return false, 0, nil
	}
	return true, row.Records, nil
}

// Forget empties the directory for another provider, which uses the same IDs
// for other people (§34.6), and ends the tokens. Call it in the transaction
// that sets the issuer (store.WithTx).
func (s *Service) Forget(ctx context.Context) error {
	q := store.New(s.pool)
	err := q.LockSCIM(ctx, lockKey)
	for _, drop := range []func(context.Context) error{q.DeleteSCIMPeople, q.DeleteSCIMGroups, q.DeleteSCIMTokens, q.DeleteSCIMErrors} {
		if err == nil {
			err = drop(ctx)
		}
	}
	if err != nil {
		return fmt.Errorf("scim: %w", err)
	}
	return nil
}
