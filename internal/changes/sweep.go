package changes

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/mchrisgm/iglu-code/internal/notify"
)

// Sweeper does change approval's timed work (spec §13.1): it expires the
// requests nobody decided, alerts admins and approvers each day about
// emergency changes nobody reviewed, and raises an alert each day while
// fewer than two people can approve after bootstrap mode.
type Sweeper struct {
	Changes *Service
	Notify  *notify.Service
	// Holders lists who may do a permission everywhere now.
	Holders func(ctx context.Context, permission string) ([]string, error)
}

// Once runs one pass.
func (w Sweeper) Once(ctx context.Context) error {
	expired, err := w.Changes.Expire(ctx)
	if err != nil {
		return err
	}
	for _, r := range expired {
		if r.AuthorID == "" {
			continue
		}
		w.send(ctx, []string{r.AuthorID}, notify.Notice{Kind: notify.ChangeRequestDecided,
			Title: "Your change request expired", Body: "Nobody approved it in time, so nothing was applied. Propose it again if it is still needed.",
			Link: "/admin/changes", Severity: "warning"})
	}

	day := w.Changes.now().UTC().Format("2006-01-02")
	overdue, err := w.Changes.Overdue(ctx)
	if err != nil {
		return err
	}
	if len(overdue) > 0 {
		approvers, err := w.Holders(ctx, "changes.approve")
		if err != nil {
			return err
		}
		for _, r := range overdue {
			w.once(ctx, "change.emergency:"+r.ID+":"+day, approvers, notify.Notice{Kind: notify.ChangeApprovalAlert,
				Title: "An emergency change has not been reviewed",
				Body:  "It applied more than a day ago without a second person. Review it, or roll it back.",
				Link:  "/admin/changes"})
		}
	}

	st, err := w.Changes.State(ctx)
	if err != nil {
		return err
	}
	if st.BootstrapOver && st.Mode == FourEyes && st.Approvers < 2 {
		admins, err := w.Holders(ctx, "roles.assign")
		if err != nil {
			return err
		}
		w.once(ctx, "change.approvers_low:"+day, admins, notify.Notice{Kind: notify.ChangeApprovalAlert,
			Title: "Too few people can approve changes",
			Body:  fmt.Sprintf("Only %d can approve changes now, so a change made by them can apply only as an emergency. Give the approver role to someone else.", st.Approvers),
			Link:  "/admin/roles"})
	}
	return nil
}

func (w Sweeper) send(ctx context.Context, users []string, n notify.Notice) {
	if _, err := w.Notify.Send(ctx, users, n); err != nil {
		slog.ErrorContext(ctx, "notice not sent", "event", "changes.notice_failed", "kind", n.Kind, "error", err.Error())
	}
}

func (w Sweeper) once(ctx context.Context, key string, users []string, n notify.Notice) {
	if _, err := w.Notify.SendOnce(ctx, key, users, n); err != nil {
		slog.ErrorContext(ctx, "notice not sent", "event", "changes.notice_failed", "kind", n.Kind, "error", err.Error())
	}
}
