package accessreviews

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// items collects the rows a campaign starts with.
type items struct{ p store.InsertReviewItemsParams }

func (b *items) add(subjectType, subjectID string, group, user pgtype.UUID, reviewer, pool string) {
	b.p.SubjectTypes = append(b.p.SubjectTypes, subjectType)
	b.p.SubjectIds = append(b.p.SubjectIds, subjectID)
	b.p.GroupIds = append(b.p.GroupIds, idOf(group))
	b.p.UserIds = append(b.p.UserIds, idOf(user))
	b.p.ReviewerIds = append(b.p.ReviewerIds, reviewer)
	b.p.ReviewerPools = append(b.p.ReviewerPools, pool)
}

// chooser picks each item's reviewer by the campaign's rule. Several
// candidates take turns, so the work spreads; nobody gets their own access.
type chooser struct {
	rule     string
	owners   map[string][]string // group → owners
	managers map[string]string   // user → manager
	named    []string
	turn     map[string]int
}

func (c *chooser) pick(candidates []string, key, user string) string {
	var ok []string
	for _, p := range candidates {
		if p != user {
			ok = append(ok, p)
		}
	}
	if len(ok) == 0 {
		return ""
	}
	n := c.turn[key]
	c.turn[key] = n + 1
	return ok[n%len(ok)]
}

// reviewer returns who reviews user's access, under group when it is a
// membership; empty leaves it to the helpdesk pool.
func (c *chooser) reviewer(group, user string) string {
	switch c.rule {
	case "group_owners":
		return c.pick(c.owners[group], "g:"+group, user)
	case "managers":
		if m := c.managers[user]; m != user {
			return m
		}
		return ""
	default:
		return c.pick(c.named, "named", user)
	}
}

func poolFor(reviewer string) string {
	if reviewer == "" {
		return PoolHelpdesk
	}
	return ""
}

// Start opens a scheduled campaign: it lists every item to review, and
// schedules the next run of a recurring campaign.
func (s *Service) Start(ctx context.Context, id string) error {
	key := uuidOf(id)
	started := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		c, err := q.LockReviewCampaign(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoCampaign
		}
		if err != nil || c.Status != "scheduled" {
			return err
		}
		b, err := build(ctx, q, c, s.now())
		if err != nil {
			return err
		}
		b.p.CampaignID = key
		if err := q.InsertReviewItems(ctx, b.p); err != nil {
			return err
		}
		if months := cadence[c.Cadence]; months > 0 {
			if _, err := q.InsertReviewCampaign(ctx, store.InsertReviewCampaignParams{
				Name: c.Name, ScopeGroupIds: c.ScopeGroupIds, ReviewerRule: c.ReviewerRule, ReviewerIds: c.ReviewerIds, Cadence: c.Cadence,
				StartAt:                pgtype.Timestamptz{Time: c.StartAt.Time.AddDate(0, months, 0), Valid: true},
				DueAt:                  pgtype.Timestamptz{Time: c.DueAt.Time.AddDate(0, months, 0), Valid: true},
				AutoActionOnNoResponse: c.AutoActionOnNoResponse, PreviousID: key, CreatedBy: c.CreatedBy,
			}); err != nil && !errors.Is(err, pgx.ErrNoRows) { // ErrNoRows: the next run exists already
				return err
			}
		}
		started = true
		return q.SetReviewCampaignStatus(ctx, store.SetReviewCampaignStatusParams{Status: "open", ID: key})
	})
	if err != nil {
		return fmt.Errorf("accessreviews: start: %w", err)
	}
	if started {
		s.record(ctx, audit.Event{Action: "access_review.start", TargetType: "access_review", TargetID: id, Outcome: audit.Success})
	}
	return nil
}

// build lists a campaign's items: the direct members of the groups it
// reviews (and, for information, those a linked group makes members) and
// their team templates, and for a campaign over everything, overrides, temporary grants, role
// assignments, data grants, firm-wide sites older than 30 days and wall
// crossings in force too (D-211, D-233).
func build(ctx context.Context, q *store.Queries, c store.AccessReviewCampaign, now time.Time) (*items, error) {
	ch := &chooser{rule: c.ReviewerRule, owners: map[string][]string{}, managers: map[string]string{}, turn: map[string]int{}}
	for _, u := range c.ReviewerIds {
		ch.named = append(ch.named, u.String())
	}
	owners, err := q.ReviewGroupOwners(ctx)
	if err != nil {
		return nil, err
	}
	for _, o := range owners {
		ch.owners[o.GroupID.String()] = append(ch.owners[o.GroupID.String()], o.UserID.String())
	}
	managers, err := q.ReviewManagers(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range managers {
		ch.managers[m.ID.String()] = m.ManagerUserID.String()
	}

	b := &items{}
	members, err := q.ReviewMemberships(ctx, c.ScopeGroupIds)
	if err != nil {
		return nil, err
	}
	for _, m := range members {
		r := ch.reviewer(m.GroupID.String(), m.UserID.String())
		b.add("membership", m.GroupID.String(), m.GroupID, m.UserID, r, poolFor(r))
	}
	external, err := q.ReviewExternalMembers(ctx, c.ScopeGroupIds)
	if err != nil {
		return nil, err
	}
	for _, m := range external {
		// Listed for whoever reviews the group, with nothing to decide.
		owners := ch.owners[m.GroupID.String()]
		r := ""
		if c.ReviewerRule == "group_owners" && len(owners) > 0 {
			r = owners[0]
		}
		b.add("external_member", m.GroupID.String(), m.GroupID, m.UserID, r, "")
	}
	invited, err := q.ReviewPendingMembers(ctx, c.ScopeGroupIds)
	if err != nil {
		return nil, err
	}
	for _, m := range invited {
		// Invited but never signed in (spec §4.2): removing it takes the group
		// off the invitation.
		r := ch.reviewer(m.GroupID.String(), "")
		b.add("pending_member", m.PendingUserID.String()+":"+m.GroupID.String(), m.GroupID, pgtype.UUID{}, r, poolFor(r))
	}
	teams, err := q.ReviewTeamTemplates(ctx, c.ScopeGroupIds)
	if err != nil {
		return nil, err
	}
	for _, t := range teams {
		// Its group's owners review it, whatever the campaign's rule (spec
		// §13.3), but not one that they published themselves.
		r, pool := ch.pick(ch.owners[idOf(t.OwnerGroupID)], "t:"+idOf(t.OwnerGroupID), idOf(t.AuthorID)), ""
		if r == "" {
			pool = PoolAdmins
		}
		b.add("team_template", t.ID, t.OwnerGroupID, t.AuthorID, r, pool)
	}
	if c.ScopeGroupIds != nil {
		return b, nil
	}

	overrides, err := q.ReviewOverrides(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range overrides {
		r := ch.reviewer("", u.String())
		b.add("override", u.String(), pgtype.UUID{}, u, r, poolFor(r))
	}
	grants, err := q.ReviewGrants(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range grants {
		r := ch.reviewer("", g.UserID.String())
		b.add("grant", g.ID.String(), pgtype.UUID{}, g.UserID, r, poolFor(r))
	}
	assignments, err := q.ReviewRoleAssignments(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range assignments {
		var user, group pgtype.UUID
		switch a.PrincipalType {
		case "user":
			user = uuidOf(a.PrincipalID)
		case "iglu_group":
			group = uuidOf(a.PrincipalID)
		}
		b.add("role_assignment", a.ID.String(), group, user, "", PoolAdmins)
	}
	// Roles pre-assigned on invitations (spec §4.2): "<invitation>:" with no
	// group, one item however many roles.
	invitedRoles, err := q.ReviewPendingRoles(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range invitedRoles {
		b.add("pending_member", id.String()+":", pgtype.UUID{}, pgtype.UUID{}, "", PoolAdmins)
	}
	dataGrants, err := q.ReviewDataGrants(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range dataGrants {
		// The source's owners review it, whatever the campaign's rule.
		var candidates []string
		for _, o := range g.OwnerUserIds {
			candidates = append(candidates, o.String())
		}
		r, pool := ch.pick(candidates, "d:"+g.SourceID.String(), g.UserID.String()), ""
		if r == "" {
			pool = PoolAdmins
		}
		b.add("data_grant", g.ID.String(), pgtype.UUID{}, g.UserID, r, pool)
	}
	sites, err := q.ReviewFirmSites(ctx, pgtype.Timestamptz{Time: now.AddDate(0, 0, -30), Valid: true})
	if err != nil {
		return nil, err
	}
	for _, site := range sites {
		r := ch.reviewer("", site.OwnerID.String())
		b.add("site", site.ID.String(), pgtype.UUID{}, site.OwnerID, r, poolFor(r))
	}
	crossings, err := q.ReviewCrossings(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range crossings {
		b.add("barrier_crossing", c.ID.String(), pgtype.UUID{}, c.UserID, "", PoolCompliance)
	}
	return b, nil
}

// Close ends an open campaign: what nobody answered follows its rule, and
// every removal takes effect. On a closed campaign it makes the removals an
// interrupted close left behind.
func (s *Service) Close(ctx context.Context, id string) error {
	key := uuidOf(id)
	var c store.AccessReviewCampaign
	closed := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		c, err = q.LockReviewCampaign(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoCampaign
		}
		if err != nil || c.Status != "open" {
			return err
		}
		if err := q.AutoDecideReviewItems(ctx, store.AutoDecideReviewItemsParams{
			Decision: pgtype.Text{String: c.AutoActionOnNoResponse, Valid: true}, CampaignID: key}); err != nil {
			return err
		}
		closed = true
		return q.SetReviewCampaignStatus(ctx, store.SetReviewCampaignStatusParams{Status: "closed", ID: key})
	})
	if err != nil {
		return fmt.Errorf("accessreviews: close: %w", err)
	}
	// The campaign stays locked while its removals are made, so two servers
	// sweeping at once never make one twice.
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		locked, err := q.LockReviewCampaign(ctx, key)
		if err != nil || locked.Status != "closed" {
			return err
		}
		removals, err := q.ReviewRemovalsToApply(ctx, key)
		if err != nil || !closed && len(removals) == 0 {
			return err
		}
		for _, item := range removals {
			s.apply(ctx, item, idOf(c.CreatedBy))
		}
		// Once, also when another server, or a later sweep, finishes the job.
		if done, err := q.ReviewCloseRecorded(ctx, id); err != nil || done {
			return err
		}
		s.recordClose(ctx, c, len(removals))
		return nil
	})
	if err != nil {
		return fmt.Errorf("accessreviews: close: %w", err)
	}
	return nil
}

// recordClose audits the end of a campaign with its summary.
func (s *Service) recordClose(ctx context.Context, c store.AccessReviewCampaign, removals int) {
	id := c.ID.String()
	// The report's summary is kept with the audit log (§13.3).
	details := map[string]any{"removals": removals, "auto_action": c.AutoActionOnNoResponse}
	if items, err := s.Items(ctx, id); err != nil {
		slog.ErrorContext(ctx, "access review summary not recorded", "event", "access_review.summary_failed", "review_id", id, "error", err.Error())
	} else {
		sum := Summarize(Campaign{DueAt: c.DueAt.Time, Status: "closed"}, items, s.now())
		details["to_decide"], details["answered"], details["completion_percent"] = sum.ToDecide, sum.Answered, sum.CompletionPercent()
		details["auto_decided"], details["kept"], details["removed"] = sum.AutoDecided, sum.Kept, sum.Removed
		details["applied"], details["failed"], details["overdue_reviewers"] = sum.Applied, sum.Failed, sum.Overdue
	}
	s.record(ctx, audit.Event{Action: "access_review.close", TargetType: "access_review", TargetID: id, Outcome: audit.Success, Details: details})
}

// apply takes away one removed access and records how it went. fallback
// acts for a removal nobody decided (the campaign's creator). A refusal is
// final and stays on the item; what the database could not do now is tried
// again at each sweep once the review has closed.
func (s *Service) apply(ctx context.Context, item store.AccessReviewItem, fallback string) {
	q := store.New(s.pool)
	var err error
	switch item.SubjectType {
	case "membership":
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			remove := func() error {
				_, err := store.New(tx).RemoveReviewedMembership(ctx, store.RemoveReviewedMembershipParams{GroupID: item.GroupID, UserID: item.UserID})
				return err
			}
			if s.KeepAdmins == nil {
				return remove()
			}
			return s.KeepAdmins(ctx, tx, remove)
		})
	case "pending_member":
		pendingID, _, _ := strings.Cut(item.SubjectID, ":")
		var n int64
		if item.GroupID.Valid {
			n, err = q.RemovePendingMembership(ctx, store.RemovePendingMembershipParams{PendingUserID: uuidOf(pendingID), GroupID: item.GroupID})
		} else {
			n, err = q.RemovePendingRolesReviewed(ctx, uuidOf(pendingID))
		}
		if err == nil && n == 0 {
			err = errors.New("the invitation is no longer open: they signed in, or it was revoked or expired")
		}
	case "override":
		_, err = q.RemoveReviewedOverride(ctx, item.UserID)
	case "grant":
		_, err = q.EndReviewedGrant(ctx, uuidOf(item.SubjectID))
	case "data_grant":
		// The reconcile loop takes the source off their igloos.
		_, err = q.RevokeReviewedDataGrant(ctx, store.RevokeReviewedDataGrantParams{RevokedBy: item.DecidedBy, ID: item.SubjectID})
	case "site":
		actor := idOf(item.DecidedBy)
		if actor == "" {
			actor = fallback
		}
		reason := item.Reason
		if reason == "" {
			reason = "Removed in an access review."
		}
		if s.NarrowSite == nil {
			err = errors.New("hosted sites cannot be narrowed here")
		} else {
			err = s.NarrowSite(ctx, actor, item.SubjectID, reason)
		}
	case "team_template":
		actor := idOf(item.DecidedBy)
		if actor == "" {
			actor = fallback
		}
		if s.DeleteTemplate == nil {
			err = errors.New("team templates cannot be deleted here")
		} else {
			err = s.DeleteTemplate(ctx, actor, item.SubjectID)
		}
	case "barrier_crossing":
		_, err = q.RevokeReviewedCrossing(ctx, item.SubjectID)
	case "role_assignment":
		actor := idOf(item.DecidedBy)
		if actor == "" {
			actor = fallback
		}
		switch {
		case s.Unassign == nil:
			err = errors.New("role assignments cannot be removed here")
		case actor == "":
			err = errors.New("nobody to remove it as: the review's creator was deleted")
		default:
			err = s.Unassign(ctx, actor, item.SubjectID)
		}
	}
	msg, outcome := "", audit.Success
	again := false
	if err != nil {
		msg, outcome = "Not removed: "+err.Error(), audit.Failure
		var refused *pgconn.PgError
		var away *pgconn.ConnectError
		if errors.As(err, &refused) || errors.As(err, &away) || pgconn.Timeout(err) {
			msg, again = "Not removed yet: Iglu could not save it, and tries again.", true
		}
		slog.WarnContext(ctx, "access review removal failed", "event", "access_review.remove_failed", "item_id", item.ID.String(), "error", err.Error())
	}
	if len(msg) > 1000 {
		msg = msg[:1000]
	}
	if err := q.MarkReviewItemApplied(ctx, store.MarkReviewItemAppliedParams{Again: again, ApplyError: msg, ID: item.ID}); err != nil {
		slog.ErrorContext(ctx, "access review removal not marked", "event", "access_review.mark_failed", "item_id", item.ID.String(), "error", err.Error())
	}
	if again && item.ApplyError != "" {
		return // recorded the first time
	}
	s.record(ctx, audit.Event{Actor: audit.Actor{UserID: idOf(item.DecidedBy)}, Action: "access_review.remove", TargetType: item.SubjectType,
		TargetID: item.SubjectID, Outcome: outcome, Details: map[string]any{"item_id": item.ID.String(), "campaign_id": item.CampaignID.String(),
			"user_id": idOf(item.UserID), "group_id": idOf(item.GroupID)}})
}

// Sweeper does access reviews' timed work: it starts campaigns whose start
// has come, reminds reviewers 7, 3 and 1 days before the due date, and
// closes campaigns that are due.
type Sweeper struct {
	Reviews *Service
	Notify  *notify.Service
	// Holders lists who may do a permission everywhere now.
	Holders func(ctx context.Context, permission string) ([]string, error)
}

// Once runs one pass.
func (w Sweeper) Once(ctx context.Context) error {
	s := w.Reviews
	q := store.New(s.pool)
	now := pgtype.Timestamptz{Time: s.now(), Valid: true}
	start, err := q.ReviewCampaignsToStart(ctx, now)
	if err != nil {
		return err
	}
	for _, id := range start {
		if err := s.Start(ctx, id.String()); err != nil {
			return err
		}
	}
	open, err := q.OpenReviewCampaigns(ctx)
	if err != nil {
		return err
	}
	for _, c := range open {
		if err := w.remind(ctx, q, c); err != nil {
			return err
		}
	}
	due, err := q.ReviewCampaignsToClose(ctx, now)
	if err != nil {
		return err
	}
	for _, id := range due {
		if err := s.Close(ctx, id.String()); err != nil {
			return err
		}
	}
	return nil
}

// remind sends the 7, 3 or 1 day reminder that is due, once: a campaign
// that starts two days before its due date gets the 3-day one, then the
// 1-day one.
func (w Sweeper) remind(ctx context.Context, q *store.Queries, c store.AccessReviewCampaign) error {
	left := c.DueAt.Time.Sub(w.Reviews.now()).Hours() / 24
	if left <= 0 {
		return nil
	}
	days := 0
	for _, n := range []int{1, 3, 7} {
		if left <= float64(n) {
			days = n
			break
		}
	}
	if days == 0 {
		return nil
	}
	rows, err := q.ReviewDueReviewers(ctx, c.ID)
	if err != nil || len(rows) == 0 {
		return err
	}
	var users []string
	seen := map[string]bool{}
	for _, r := range rows {
		people := []string{r.ReviewerID}
		if r.ReviewerID == "" {
			if people, err = w.Holders(ctx, r.ReviewerPool); err != nil {
				return err
			}
		}
		for _, p := range people {
			if p != "" && !seen[p] {
				seen[p] = true
				users = append(users, p)
			}
		}
	}
	body := fmt.Sprintf("%s is due in %d day%s. Keep or remove each access before then.", c.Name, int(math.Ceil(left)), plural(int(math.Ceil(left))))
	if _, err := w.Notify.SendOnce(ctx, fmt.Sprintf("access_review:%s:%d", c.ID.String(), days), users, notify.Notice{
		Kind: notify.AccessReviewDue, Title: "An access review is waiting for you", Body: body, Link: "/reviews"}); err != nil {
		slog.ErrorContext(ctx, "notice not sent", "event", "access_review.notice_failed", "kind", notify.AccessReviewDue, "error", err.Error())
	}
	return nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
