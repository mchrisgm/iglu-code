package igloos

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ready tells the owner a new igloo has finished building (spec §22).
func (s *Service) ready(ctx context.Context, id pgtype.UUID) {
	s.tell(ctx, id, func(name string) notify.Notice {
		return notify.Notice{Kind: notify.IglooReady, Severity: "info", Title: name + " is ready", Body: "Your new igloo has finished building. Open it from its card."}
	})
}

// broke tells the owner an igloo stopped with an error, and why (spec §22).
func (s *Service) broke(ctx context.Context, id pgtype.UUID, reason string) {
	s.tell(ctx, id, func(name string) notify.Notice {
		return notify.Notice{Kind: notify.IglooError, Severity: "warning", Title: name + " stopped with an error", Body: reason + ". Its card shows what you can do next."}
	})
}

// unharmed tells the owner something failed without harming their igloo.
func (s *Service) unharmed(ctx context.Context, id pgtype.UUID, status, reason string) {
	s.tell(ctx, id, func(name string) notify.Notice {
		return notify.Notice{Kind: notify.IglooError, Severity: "warning", Title: "Something did not work on " + name, Body: reason + ". The igloo is " + status + " and its files are untouched. You can try again."}
	})
}

// tell sends a notice about an igloo to its owner. A notice that cannot be
// sent is logged, never allowed to fail the igloo's own work.
func (s *Service) tell(ctx context.Context, id pgtype.UUID, notice func(name string) notify.Notice) {
	if s.Notices == nil {
		return
	}
	ig, err := store.New(s.pool).IglooByID(ctx, id)
	if err == nil {
		n := notice(ig.Name)
		n.Link = "/?igloo=" + id.String()
		_, err = s.Notices.Send(ctx, []string{ig.OwnerID.String()}, n)
	}
	if err != nil {
		slog.Error("the owner was not told about their igloo", "event", "notify.owner_failed", "igloo_id", id.String(), "error", err.Error())
	}
}
