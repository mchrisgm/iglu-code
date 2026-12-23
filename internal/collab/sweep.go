package collab

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Sweep ends what is over: guests whose time is up, who are suspended, who have
// had nothing open for a while or who may not be here any more, and sessions
// whose igloo stopped, whose time is up or that nobody is left in. It audits
// each.
func (s *Service) Sweep(ctx context.Context) error {
	return errors.Join(s.sweepOver(ctx), s.sweepBarred(ctx))
}

func (s *Service) sweepOver(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q, now := store.New(tx), s.Now()
		ctx := store.WithTx(ctx, tx)
		over, err := q.OverCollabGuests(ctx, at(now))
		if err != nil {
			return fmt.Errorf("collab: sweep guests: %w", err)
		}
		for _, g := range over {
			why := "expired"
			if !g.Expired {
				why = "suspended"
			}
			if g.JoinedAt.Valid {
				err = errors.Join(err, s.left(ctx, g.IglooID, g.SessionID, g.UserID, g.Role, why))
			}
		}
		away, errAway := q.StaleCollabGuests(ctx, at(now.Add(-awayAfter)))
		err = errors.Join(err, errAway)
		for _, g := range away {
			err = errors.Join(err, s.left(ctx, g.IglooID, g.SessionID, g.UserID, g.Role, "away"))
		}
		if err != nil {
			return err
		}
		ended, err := q.OverCollabSessions(ctx, at(now))
		for _, x := range ended {
			why := "empty"
			switch {
			case !x.Running:
				why = "stopped"
			case x.Expired:
				why = "expired"
			}
			err = errors.Join(err, s.ended(ctx, x.ID, x.IglooID, why))
		}
		return err
	})
}

// sweepBarred takes out those who joined while they might and may not be here
// now: the owner's policies changed, or an information barrier came between.
func (s *Service) sweepBarred(ctx context.Context) error {
	all, err := s.All(ctx)
	for _, x := range all {
		if x.Limits.Mode == Off {
			if e := s.End(ctx, x); e == nil {
				err = errors.Join(err, s.ended(ctx, uuid(x.ID), x.Igloo.ID, "policy"))
			} else if !errors.Is(e, ErrNotFound) {
				err = errors.Join(err, e)
			}
			continue
		}
		for _, g := range x.Guests {
			if !g.Blocked || g.JoinedAt == nil {
				continue
			}
			_, e := store.New(s.pool).LeaveCollabSession(ctx, store.LeaveCollabSessionParams{SessionID: uuid(x.ID), UserID: uuid(g.UserID)})
			if errors.Is(e, pgx.ErrNoRows) {
				continue
			}
			err = errors.Join(err, e, s.left(ctx, x.Igloo.ID, uuid(x.ID), uuid(g.UserID), g.Invited, "access"))
		}
	}
	return err
}

func (s *Service) left(ctx context.Context, igloo, session, user pgtype.UUID, role, why string) error {
	return s.Audit(ctx, audit.Event{Action: "collab.leave", TargetType: "igloo", TargetID: igloo.String(), Outcome: audit.Success,
		Details: map[string]any{"session_id": session.String(), "user_id": user.String(), "role": role, "reason": why}})
}

func (s *Service) ended(ctx context.Context, session, igloo pgtype.UUID, why string) error {
	return s.Audit(ctx, audit.Event{Action: "collab.end", TargetType: "igloo", TargetID: igloo.String(), Outcome: audit.Success,
		Details: map[string]any{"session_id": session.String(), "reason": why}})
}
