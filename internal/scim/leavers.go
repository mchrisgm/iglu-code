package scim

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// leavers suspends those of these people whose record says that they left, and
// ends their sessions; the passes that see them suspended do the rest (§36.4).
// It lets back in whom the directory had suspended and has again. It never
// waits for an admin: a leaver goes, however many they are.
func (s *Service) leavers(ctx context.Context, c *change, people []pgtype.UUID) error {
	ids, err := c.SCIMLeavers(ctx, people)
	if err != nil {
		return err
	}
	in := store.WithTx(ctx, c.tx)
	count := func() (have, need int, err error) {
		if s.AdminCount == nil || len(ids) == 0 {
			return 0, 0, nil
		}
		return s.AdminCount(in)
	}
	before, _, err := count()
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		if err := c.SuspendSCIMLeavers(ctx, store.SuspendSCIMLeaversParams{Now: c.now, Ids: ids}); err != nil {
			return err
		}
	}
	if err := c.EndSCIMSessions(ctx, store.EndSCIMSessionsParams{Suspended: ids, People: people}); err != nil {
		return err
	}
	after, need, err := count()
	if err != nil {
		return err
	}
	if after < before && after < need {
		c.fewAdmins = fmt.Sprintf("The identity provider says that an admin left, so Iglu suspended them. That leaves %d of at least %d. Give the admin role to somebody else.", after, need)
	}
	for _, id := range ids {
		c.did("user.suspend", "user", id, map[string]any{"reason": "directory"})
	}
	c.left = append(c.left, ids...)
	back, err := c.ReinstateSCIMPeople(ctx, people)
	if err != nil {
		return err
	}
	for _, b := range back {
		if b.Back {
			c.did("user.reinstate", "user", b.ID, map[string]any{"reason": "directory"})
		}
	}
	return nil
}

// massWithin is the time in which identity.scim_mass_alert people are too many.
const massWithin = 10 * time.Minute

// gone tells the admins when it was many people who left, or one of the last
// admins. The people are out by now, so a failure is only logged.
func (s *Service) gone(ctx context.Context, c *change) {
	var most int64
	now := c.now.Time
	err := s.settings.Decode("identity.scim_mass_alert", &most)
	if err == nil {
		var n int64
		if n, err = store.New(s.pool).SCIMSuspendedSince(ctx, at(now.Add(-massWithin))); err == nil && n > most {
			slog.WarnContext(ctx, "the SCIM directory suspended many people at once", "event", "scim.many_leavers", "people", n)
			err = s.alarm(ctx, fmt.Sprintf("scim_leavers:%d", now.Truncate(time.Hour).Unix()), "The identity provider removed many people at once",
				fmt.Sprintf("More than %d people were suspended within 10 minutes, because the provider says by SCIM that they left. "+
					"If that is a mistake, make them active again there, and Iglu lets them back in. Nothing of theirs was deleted.", most))
		}
	}
	if c.fewAdmins != "" {
		slog.WarnContext(ctx, "the SCIM directory suspended one of the last admins", "event", "scim.few_admins")
		err = errors.Join(err, s.alarm(ctx, fmt.Sprintf("scim_admins:%s:%d", c.left[0], now.Unix()), "Iglu has too few admins", c.fewAdmins))
	}
	if err != nil {
		slog.ErrorContext(ctx, "the admins were not told about leavers", "event", "scim.alarm_failed", "error", err.Error())
	}
}

// alarm tells everybody who manages the settings, once for each key.
func (s *Service) alarm(ctx context.Context, key, title, body string) error {
	if s.Notices == nil {
		return nil
	}
	admins, err := s.Admins(ctx)
	if err != nil || len(admins) == 0 {
		return err
	}
	_, err = s.Notices.SendOnce(ctx, key, admins, notify.Notice{Kind: notify.DirectoryLeavers, Title: title, Body: body, Link: "/admin/users?status=suspended"})
	return err
}

// required says whether only people with an active record may sign in.
func (s *Service) required() (required bool, err error) {
	if err := s.settings.Decode("identity.scim_required", &required); err != nil {
		return false, fmt.Errorf("scim: %w", err)
	}
	return required, nil
}

// signOut ends the sessions of everybody without an active record.
func (s *Service) signOut(ctx context.Context, c *change) error {
	n, err := c.EndSessionsWithoutSCIM(ctx, c.now)
	if err == nil && n > 0 {
		c.events = append(c.events, audit.Event{Action: "scim.sessions.end", TargetType: "sign_in_provider", TargetID: string(identity.OIDC), Outcome: audit.Success,
			Details: map[string]any{"sessions_ended": n}})
	}
	return err
}

// Has says whether the directory has somebody as active.
func (s *Service) Has(ctx context.Context, userID string) (bool, error) {
	var who pgtype.UUID
	_ = who.Scan(userID)
	says, err := store.New(s.pool).DirectorySays(ctx, who)
	if err != nil {
		return false, fmt.Errorf("scim: %w", err)
	}
	return says.Vouches, nil
}

// Watches says whether the provider would tell Iglu of a leaver: SCIM is on,
// and the provider uses a token that is still good.
func (s *Service) Watches(ctx context.Context) (bool, error) {
	on, err := s.Enabled()
	if err != nil || !on {
		return false, err
	}
	row, err := store.New(s.pool).SCIMHealth(ctx, store.SCIMHealthParams{Issuer: s.Issuer(), Now: at(s.Now())})
	if err != nil {
		return false, fmt.Errorf("scim: health: %w", err)
	}
	_, silent, err := s.silent(row)
	return row.TokenSince.Valid && row.LastRequestAt.Valid && !silent, err
}

// WithoutManagers lists the rules that nobody can act on while SCIM is off,
// because only SCIM says who somebody's manager is (extension spec §36.7).
func (s *Service) WithoutManagers(ctx context.Context) ([]string, error) {
	on, err := s.Enabled()
	if err != nil || on {
		return []string{}, err
	}
	rules, err := store.New(s.pool).RulesOfManagers(ctx)
	if err != nil {
		return nil, fmt.Errorf("scim: rules of managers: %w", err)
	}
	return append([]string{}, rules...), nil
}

// Admit refuses a sign-in that the directory does not allow, with
// identity.ErrDenied: that of somebody it says has left, and, while
// identity.scim_required is on, of everybody it does not have (§36.4, §36.6).
// userID is whose account it is, or empty at a first sign-in.
func (s *Service) Admit(ctx context.Context, tx pgx.Tx, p identity.Profile, userID string) error {
	on, err := s.Enabled()
	if err != nil || !on {
		return err
	}
	required, err := s.required()
	if err != nil {
		return err
	}
	q := store.New(tx)
	if p.Provider == identity.OIDC {
		record, found, err := s.find(ctx, q, p)
		left := !record.Active
		if err == nil && !found {
			left, err = q.SCIMAccountLeft(ctx, p.Subject)
		}
		if err != nil {
			return fmt.Errorf("scim: %w", err)
		}
		if left || required && !found {
			return identity.ErrDenied
		}
		return nil
	}
	var who pgtype.UUID
	_ = who.Scan(userID) // empty: nobody yet, whom the directory does not have
	says, err := q.DirectorySays(ctx, who)
	if err != nil {
		return fmt.Errorf("scim: %w", err)
	}
	if says.Refuses || required && !says.Vouches {
		return identity.ErrDenied
	}
	return nil
}
