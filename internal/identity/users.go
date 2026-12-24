package identity

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// UserFilter narrows the admin list of people.
type UserFilter struct {
	// Query is part of a name or of an account's sign-in name; empty is everyone.
	Query string
	// Status is "active", "suspended" or empty for both.
	Status string
	// Everywhere lists the whole organisation; otherwise only the people in
	// CostCentres or directly in the Groups (by id).
	Everywhere  bool
	CostCentres []string
	Groups      []string
}

// ListedUser is a person as the admin area lists them.
type ListedUser struct {
	ID, Name, Status string
	// SuspendedBy is "manual", "provider" or "merged" for someone suspended.
	SuspendedBy string
	// MergedInto is the name of the person someone merged was merged into.
	MergedInto                       string
	Department, JobTitle, CostCentre string
	LastLoginAt                      *time.Time
	Accounts                         []Identity
	BreakGlass                       bool
}

// PeopleLeftOut returns the ids and the names of the active people who can sign
// in now, and could not with only providers on the sign-in page (extension
// spec §35.4).
func (s *Service) PeopleLeftOut(ctx context.Context, providers []Provider) (ids, names []string, err error) {
	left := make([]string, len(providers))
	for i, p := range providers {
		left[i] = string(p)
	}
	rows, err := store.New(store.Route(s.pool)).PeopleLeftOut(ctx, left)
	if err != nil {
		return nil, nil, fmt.Errorf("identity: people left out: %w", err)
	}
	for _, r := range rows {
		ids, names = append(ids, r.ID.String()), append(names, r.DisplayName)
	}
	return ids, names, nil
}

// SuspendLeftOut suspends them and ends their sessions, in the transaction ctx
// carries if it has one. Whoever has an account at a provider that comes back
// to the sign-in page is let in again by signing in there.
func (s *Service) SuspendLeftOut(ctx context.Context, ids []string) error {
	if err := store.New(store.Route(s.pool)).SuspendLeftOut(ctx, groupIDs(ids)); err != nil {
		return fmt.Errorf("identity: suspend people left out: %w", err)
	}
	return nil
}

// usersPage is how many people one request lists.
const usersPage = 50

// Users lists up to 50 people by name, and says whether there are more.
func (s *Service) Users(ctx context.Context, f UserFilter) ([]ListedUser, bool, error) {
	q := store.New(s.pool)
	centres := f.CostCentres
	if centres == nil {
		centres = []string{}
	}
	rows, err := q.ListUsers(ctx, store.ListUsersParams{
		Everywhere: f.Everywhere, CostCentres: centres, Groups: groupIDs(f.Groups), Status: f.Status,
		Query: strings.TrimSpace(f.Query), MaxRows: usersPage + 1, // one more, to know there are more
	})
	if err != nil {
		return nil, false, fmt.Errorf("identity: list users: %w", err)
	}
	more := len(rows) > usersPage
	rows = rows[:min(len(rows), usersPage)]
	out := make([]ListedUser, len(rows))
	at := map[pgtype.UUID]int{}
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		out[i] = ListedUser{
			ID: r.ID.String(), Name: r.DisplayName, Status: r.Status, SuspendedBy: r.SuspendedReason, MergedInto: r.MergedInto,
			Department: r.Department, JobTitle: r.JobTitle, CostCentre: r.CostCentre, BreakGlass: r.BreakGlass,
		}
		if r.LastLoginAt.Valid {
			out[i].LastLoginAt = &r.LastLoginAt.Time
		}
		at[r.ID], ids[i] = i, r.ID
	}
	accounts, err := q.ListIdentitiesOfUsers(ctx, ids)
	if err != nil {
		return nil, false, fmt.Errorf("identity: list users: %w", err)
	}
	for _, a := range accounts {
		u := &out[at[a.UserID]]
		u.Accounts = append(u.Accounts, Identity{Provider: Provider(a.Provider), Login: a.Login, LinkedAt: a.LinkedAt.Time, Active: a.Status == "active"})
	}
	return out, more, nil
}

// groupIDs parses ids, leaving out what is not one.
func groupIDs(ids []string) []pgtype.UUID {
	out := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		var key pgtype.UUID
		if key.Scan(id) == nil {
			out = append(out, key)
		}
	}
	return out
}
