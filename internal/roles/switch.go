package roles

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// CompanySwitch is what a change of the company sign-in does to roles
// (extension spec §35.4).
type CompanySwitch struct {
	// Stops are the assignments that count before it and not after.
	Stops []Assignment
	// Links are the links whose groups bring roles before it and not after.
	// Their people stay members.
	Links []CompanyLink
	// Loses are the people who hold less after it.
	Loses []RoleLoss
	// Admins is how many people hold the admin role after it, of the Needed
	// MIN_ADMINS asks for.
	Admins, Needed int
	// Without are the names of the active people with no account there.
	Without []string
	// SessionsEnded is how many admin sessions it ended.
	SessionsEnded int64
	// Tell are the people who manage roles before it or after it.
	Tell []string
}

// CompanyLink is a link of an Iglu group to a group of the company sign-in.
type CompanyLink struct{ Group, Provider, Ref, Name string }

// RoleLoss is a person and the names of the roles they no longer hold.
type RoleLoss struct {
	Name, Login string
	Roles       []string
}

// TryCompanySwitch works out what change, which stores another company
// sign-in, does, and keeps nothing of it.
func (s *Service) TryCompanySwitch(ctx context.Context, change func(context.Context) error) (CompanySwitch, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CompanySwitch{}, fmt.Errorf("roles: try company sign-in: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	return s.companySwitch(store.WithTx(ctx, tx), tx, change)
}

// SwitchCompany runs change and ends every session that carried roles before
// it, or would without a new sign-in after it. It refuses when fewer than
// MIN_ADMINS people would hold the admin role, unless force is set: the way
// back from the host has to work when nobody is left (extension spec §35.4).
func (s *Service) SwitchCompany(ctx context.Context, force bool, change func(context.Context) error) (out CompanySwitch, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// One at a time, so two changes cannot each leave "enough" admins.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", syncLock); err != nil {
			return fmt.Errorf("roles: switch company sign-in: %w", err)
		}
		if out, err = s.companySwitch(store.WithTx(ctx, tx), tx, change); err != nil {
			return err
		}
		if out.Admins < out.Needed && !force {
			return &Problem{"min_admins", tooFewAfterSwitch(out)}
		}
		return nil
	})
	return out, err
}

func tooFewAfterSwitch(c CompanySwitch) string {
	return fmt.Sprintf("Iglu needs at least %d people with the admin role (MIN_ADMINS), and with the other company sign-in %d would hold it. "+
		"Give the role to people or groups that have an account there first.", c.Needed, c.Admins)
}

func (s *Service) companySwitch(in context.Context, tx pgx.Tx, change func(context.Context) error) (CompanySwitch, error) {
	fail := func(err error) (CompanySwitch, error) {
		return CompanySwitch{}, fmt.Errorf("roles: company sign-in: %w", err)
	}
	q := store.New(tx)
	links, err := q.CompanyGroupLinks(in)
	if err != nil {
		return fail(err)
	}
	before, err := s.Assignments(in)
	if err != nil {
		return CompanySwitch{}, err
	}
	held, err := s.Admins(in)
	if err != nil {
		return CompanySwitch{}, err
	}
	tell, err := s.Holders(in, "roles.manage")
	if err != nil {
		return CompanySwitch{}, err
	}
	if err := change(in); err != nil {
		return CompanySwitch{}, err
	}
	tellToo, err := s.Holders(in, "roles.manage")
	if err != nil {
		return CompanySwitch{}, err
	}
	after, err := s.Assignments(in)
	if err != nil {
		return CompanySwitch{}, err
	}
	holds, err := s.Admins(in)
	if err != nil {
		return CompanySwitch{}, err
	}
	admins, err := s.admins(in, q, pgtype.UUID{})
	if err != nil {
		return CompanySwitch{}, err
	}
	out := CompanySwitch{Admins: len(admins), Needed: s.minAdmins(), Tell: append(tell, tellToo...)}
	slices.Sort(out.Tell)
	out.Tell = slices.Compact(out.Tell)

	counts := map[string]bool{}
	for _, a := range after {
		counts[a.ID] = a.Status == "active"
	}
	for _, a := range before {
		if a.Status == "active" && !counts[a.ID] {
			out.Stops = append(out.Stops, a)
		}
	}
	for _, l := range links {
		out.Links = append(out.Links, CompanyLink{Group: l.GroupName, Provider: l.Provider, Ref: l.GroupRef, Name: l.DisplayName})
	}
	left := map[string][]string{}
	people := map[string]bool{}
	for _, a := range holds {
		left[a.UserID], people[a.UserID] = inEffect(a), true
	}
	for _, a := range held {
		people[a.UserID] = true
		lost := slices.DeleteFunc(inEffect(a), func(role string) bool { return slices.Contains(left[a.UserID], role) })
		if len(lost) > 0 {
			out.Loses = append(out.Loses, RoleLoss{Name: a.Name, Login: a.Login, Roles: lost})
		}
	}
	if out.Without, err = q.PeopleWithoutCompanyAccount(in); err != nil {
		return fail(err)
	}
	ids := make([]pgtype.UUID, 0, len(people))
	for person := range people {
		var id pgtype.UUID
		if err := id.Scan(person); err != nil {
			return fail(err)
		}
		ids = append(ids, id)
	}
	if out.SessionsEnded, err = q.EndCompanySessions(in, ids); err != nil {
		return fail(err)
	}
	return out, nil
}

// inEffect names the roles a person holds that the account rule lets count,
// each once and in order.
func inEffect(a Admin) []string {
	var names []string
	for _, r := range a.Roles {
		if r.InEffect {
			names = append(names, r.RoleName)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
