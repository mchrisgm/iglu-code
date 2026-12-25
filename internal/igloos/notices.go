package igloos

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ready tells the owner an igloo has finished building (spec §22), new or
// back from its archive.
func (s *Service) ready(ctx context.Context, id pgtype.UUID, restored bool) {
	s.tell(ctx, id, func(name string) notify.Notice {
		if restored {
			return notify.Notice{Kind: notify.IglooReady, Severity: "info", Title: name + " is back", Body: "Your igloo is restored from its archive and running. Open it from its card."}
		}
		return notify.Notice{Kind: notify.IglooReady, Severity: "info", Title: name + " is ready", Body: "Your new igloo has finished building. Open it from its card."}
	})
}

// restored tells the owner their igloo was put back from a backup, on request
// or because its node failed, and what that lost (spec §22).
func (s *Service) restored(ctx context.Context, id pgtype.UUID, taken time.Time) {
	s.tell(ctx, id, func(name string) notify.Notice {
		return notify.Notice{Kind: notify.IglooRestored, Severity: "info", Title: name + " was restored from a backup",
			Body: "It is back as it was on " + taken.UTC().Format(noticeTime) + ". What changed in it after that is gone, apart from what you pushed."}
	})
}

// broke tells the owner an igloo stopped with an error, and why (spec §22).
func (s *Service) broke(ctx context.Context, id pgtype.UUID, reason string) {
	s.tell(ctx, id, func(name string) notify.Notice {
		return notify.Notice{Kind: notify.IglooError, Severity: "warning", Title: name + " stopped with an error", Body: reason + ". Its card shows what you can do next."}
	})
}

// failed tells the owner what went wrong, by the status it left the igloo in.
func (s *Service) failed(ctx context.Context, id pgtype.UUID, status, reason string) {
	if status == "error" {
		s.broke(ctx, id, reason)
	} else {
		s.unharmed(ctx, id, status, reason)
	}
}

// poolFull tells the admins the igloo subnet has no address left (spec
// §7.1), once an hour however many igloos fail.
func (s *Service) poolFull(ctx context.Context) {
	s.alert(ctx, "network/no-free-address:"+s.Now().UTC().Format("2006-01-02T15"), notify.Notice{
		Kind: notify.AddressPoolFull, Severity: "warning", Title: "No free addresses for igloos",
		Body: "An igloo could not be made: the igloo subnet is full. Delete igloos that are no longer used, or make network.igloo_subnet larger.",
	})
}

// misplaced tells the admins that Proxmox restarted an igloo on a node where
// Iglu would not have put it, or whose drives it cannot mount (spec §15.3).
func (s *Service) misplaced(ctx context.Context, ig Igloo, why string) {
	s.alert(ctx, "cluster/misplaced:"+ig.ID.String()+":"+s.Now().UTC().Format("2006-01-02T15:04"), notify.Notice{
		Kind: notify.IglooMisplaced, Severity: "warning", Title: ig.Name + " is on the wrong node", Link: "/admin/cluster",
		Body: "Proxmox restarted " + ig.Name + " on " + ig.Node + ", where Iglu would not have put it: " + why + " Correct the node, or stop the igloo and start it again: Iglu then picks its node.",
	})
}

// alert tells the admins something once for each key.
func (s *Service) alert(ctx context.Context, key string, n notify.Notice) {
	if s.Notices == nil || s.Admins == nil {
		return
	}
	to, err := s.Admins(ctx)
	if err == nil {
		_, err = s.Notices.SendOnce(ctx, key, to, n)
	}
	if err != nil {
		slog.ErrorContext(ctx, "admins not alerted", "event", "notify.admins_failed", "kind", n.Kind, "error", err.Error())
	}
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
	ig, err := store.New(store.Route(s.pool)).IglooByID(ctx, id)
	if err == nil {
		n := notice(ig.Name)
		n.Link = "/?igloo=" + id.String()
		_, err = s.Notices.Send(ctx, []string{ig.OwnerID.String()}, n)
	}
	if err != nil {
		slog.Error("the owner was not told about their igloo", "event", "notify.owner_failed", "igloo_id", id.String(), "error", err.Error())
	}
}
