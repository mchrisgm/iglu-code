// Package reminders sends the timed notices of spec §22: role assignments
// about to end (§4.1: 7 days and 1 day before), temporary grants about to
// end (§5.5: 24 hours before), personal secrets about to expire (§12.10: 7
// days and 1 day before) and access requests that owners left for two
// business days (§5.5). Each notice goes out once, however many instances
// run the pass.
package reminders

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/accessrequests"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Reminders runs the timed passes.
type Reminders struct {
	pool    *pgxpool.Pool
	notices *notify.Service
	roles   *roles.Service
	Now     func() time.Time
}

// New returns Reminders on the real clock.
func New(pool *pgxpool.Pool, notices *notify.Service, access *roles.Service) *Reminders {
	return &Reminders{pool: pool, notices: notices, roles: access, Now: time.Now}
}

const day = 24 * time.Hour

// Once runs every pass, and returns the errors of those that failed.
func (r *Reminders) Once(ctx context.Context) error {
	now := r.Now()
	return errors.Join(r.assignments(ctx, now), r.grants(ctx, now), r.secrets(ctx, now), r.escalated(ctx, now))
}

func when(t time.Time) string { return t.UTC().Format("2 Jan 2006 15:04") + " UTC" }

// assignments tells the holder of a user assignment, and whoever gave any
// assignment, that it ends: once within 7 days, once within 1 day.
func (r *Reminders) assignments(ctx context.Context, now time.Time) error {
	rows, err := store.New(r.pool).ExpiringAssignments(ctx, store.ExpiringAssignmentsParams{Now: ts(now), Until: ts(now.Add(7 * day))})
	if err != nil {
		return fmt.Errorf("reminders: assignments: %w", err)
	}
	var errs []error
	for _, a := range rows {
		stage := "7d"
		if a.ExpiresAt.Time.Sub(now) <= day {
			stage = "1d"
		}
		var to []string
		if a.PrincipalType == roles.PrincipalUser {
			to = append(to, a.PrincipalID)
		}
		if a.CreatedBy.Valid && !slices.Contains(to, a.CreatedBy.String()) {
			to = append(to, a.CreatedBy.String())
		}
		n := notify.Notice{Kind: notify.RoleExpiring, Link: "/profile", Severity: "warning",
			Title: fmt.Sprintf("The %s role ends soon", a.RoleName),
			Body:  fmt.Sprintf("An assignment of the %s role ends on %s. Whoever manages roles can give it again.", a.RoleName, when(a.ExpiresAt.Time))}
		if a.PrincipalType != roles.PrincipalUser {
			n.Link = "/admin/assignments"
		}
		errs = append(errs, r.once(ctx, "role_assignment:"+a.ID.String()+"/"+stage, to, n))
	}
	return errors.Join(errs...)
}

// grants tells a person a day before their temporary grant ends.
func (r *Reminders) grants(ctx context.Context, now time.Time) error {
	rows, err := store.New(r.pool).EndingGrants(ctx, store.EndingGrantsParams{Now: ts(now), Until: ts(now.Add(day))})
	if err != nil {
		return fmt.Errorf("reminders: grants: %w", err)
	}
	var errs []error
	for _, g := range rows {
		errs = append(errs, r.once(ctx, "grant:"+g.ID.String()+"/24h", []string{g.UserID.String()}, notify.Notice{
			Kind: notify.GrantExpiring, Link: "/profile", Severity: "warning",
			Title: "Your temporary access ends within a day",
			Body:  fmt.Sprintf("%s ends on %s. Ask again from Profile if you still need it.", accessrequests.Summary(g.Field, g.Value), when(g.ExpiresAt.Time)),
		}))
	}
	return errors.Join(errs...)
}

// secrets tells a person their personal secret expires: once within 7 days,
// once within 1 day. The key holds the expiry, so a new date counts down again.
func (r *Reminders) secrets(ctx context.Context, now time.Time) error {
	rows, err := store.New(r.pool).ExpiringPersonalSecrets(ctx, store.ExpiringPersonalSecretsParams{Now: ts(now), Until: ts(now.Add(7 * day))})
	if err != nil {
		return fmt.Errorf("reminders: personal secrets: %w", err)
	}
	var errs []error
	for _, s := range rows {
		stage := "7d"
		if s.ExpiresAt.Time.Sub(now) <= day {
			stage = "1d"
		}
		key := fmt.Sprintf("personal_secret:%s/%d/%s", s.ID, s.ExpiresAt.Time.Unix(), stage)
		errs = append(errs, r.once(ctx, key, []string{s.UserID.String()}, notify.Notice{
			Kind: notify.SecretExpiring, Link: "/profile", Severity: "warning",
			Title: fmt.Sprintf("Your secret %s expires soon", s.Name),
			Body:  fmt.Sprintf("%s expires on %s; after that your igloos stop getting it. Give it a new value or a later date under Profile, My secrets.", s.Name, when(s.ExpiresAt.Time)),
		}))
	}
	return errors.Join(errs...)
}

// escalated tells helpdesk about a request that group owners have left for
// two business days. A request with no owner to decide was sent to helpdesk
// when it was made.
func (r *Reminders) escalated(ctx context.Context, now time.Time) error {
	rows, err := store.New(r.pool).OpenRequestsWithOwners(ctx)
	if err != nil {
		return fmt.Errorf("reminders: requests: %w", err)
	}
	var deciders []string
	var errs []error
	for _, q := range rows {
		if accessrequests.EscalatesAt(q.CreatedAt.Time).After(now) {
			continue
		}
		if deciders == nil {
			if deciders, err = r.roles.Holders(ctx, "access_requests.decide"); err != nil {
				return fmt.Errorf("reminders: deciders: %w", err)
			}
		}
		to := slices.DeleteFunc(slices.Clone(deciders), func(id string) bool { return id == q.UserID.String() })
		errs = append(errs, r.once(ctx, "access_request:"+q.ID.String()+"/escalated", to, notify.Notice{
			Kind: notify.AccessRequestPending, Link: "/requests", Asks: "access_request",
			Title: q.UserName + "’s request is waiting for helpdesk",
			Body:  fmt.Sprintf("%s, for %d days. Their group owners have not decided it in two business days.", accessrequests.Summary(q.Field, q.Value), q.Days),
		}))
	}
	return errors.Join(errs...)
}

// once sends n to the people listed under key, unless it went out before.
// With nobody to tell, the key is not claimed, so a later holder still hears.
func (r *Reminders) once(ctx context.Context, key string, to []string, n notify.Notice) error {
	if len(to) == 0 {
		return nil
	}
	_, err := r.notices.SendOnce(ctx, key, to, n)
	return err
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
