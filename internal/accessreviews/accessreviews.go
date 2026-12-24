// Package accessreviews runs access reviews (spec §13.3): campaigns that ask
// reviewers to keep or remove each access in their scope by a due date, then
// take away what was removed or left unanswered when the campaign closes.
package accessreviews

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The permissions items with no reviewer of their own are left to (D-211).
const (
	// PoolHelpdesk takes items nobody else may review: no owner but the
	// member, no manager, no named reviewer but the person themselves.
	PoolHelpdesk = "access_requests.decide"
	// PoolAdmins reviews role assignments: admins other than the assignee.
	PoolAdmins = "roles.assign"
	// PoolCompliance reviews active wall crossings (spec §5.9): crossing
	// approvers other than the two people in the crossing.
	PoolCompliance = "barriers.cross_approve"
)

// Pools are every permission an item can be left to.
var Pools = []string{PoolHelpdesk, PoolAdmins, PoolCompliance}

// Campaign is one access review.
type Campaign struct {
	ID, Name string
	// GroupIDs is nil for a campaign that reviews everything.
	GroupIDs                      []string
	ReviewerRule, Cadence, Status string
	ReviewerIDs                   []string
	StartAt, DueAt                time.Time
	AutoAction                    string
	CreatedBy                     string
	CreatedAt                     time.Time
	StartedAt, ClosedAt           *time.Time
	Items, Decided, Removed       int
	PreviousID                    string
}

// Draft is a campaign as someone wants it.
type Draft struct {
	Name                  string
	GroupIDs              []string // nil: everything
	ReviewerRule, Cadence string
	ReviewerIDs           []string
	StartAt, DueAt        time.Time
	AutoAction            string
}

// Item is one access to keep or remove.
type Item struct {
	ID, CampaignID, CampaignName, CampaignStatus string
	DueAt                                        time.Time
	SubjectType, SubjectID                       string
	GroupID, GroupName                           string
	UserID, UserName                             string
	LastLoginAt, LastIglooActivityAt             *time.Time
	// GroupPolicies are the policies the item's group carries now.
	GroupPolicies []PolicyRef
	// CrossingDetail says, for a wall crossing, with whom and across which barrier.
	CrossingDetail string
	// DataDetail says, for a data grant, which source and access.
	DataDetail string
	// SiteDetail names a firm-wide hosted site.
	SiteDetail string
	// TemplateDetail names a team template.
	TemplateDetail                           string
	ReviewerID, ReviewerName, ReviewerPool   string
	Decision, Reason, DecidedBy, DeciderName string
	DecidedAt, AppliedAt                     *time.Time
	ApplyError                               string
}

// PolicyRef names a policy at a version.
type PolicyRef struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
}

// Action is what a reviewer does with an item.
type Action struct {
	// Decision is keep, remove or delegate.
	Decision, Reason, DelegateTo string
}

// Reviewer is the person deciding, with the pools they belong to.
type Reviewer struct {
	UserID string
	Pools  []string
}

// Problem is a refusal the caller can show.
type Problem struct{ Code, Message string }

func (p *Problem) Error() string { return "accessreviews: " + p.Code + ": " + p.Message }

var (
	errNotFound   = &Problem{"not_found", "There is no access review item with that id."}
	errNoCampaign = &Problem{"not_found", "There is no access review with that id."}
	errClosed     = &Problem{"closed", "This access review is not open, so its items cannot be decided."}
	errNotYours   = &Problem{"not_yours", "This item is not yours to review."}
	errOwn        = &Problem{"own_access", "You cannot review your own access. Delegate it, or leave it to another reviewer."}
	errInfo       = &Problem{"informational", "This person is a member through a linked group of a sign-in provider. Fix it with that provider: Iglu cannot remove them."}
	errApplied    = &Problem{"applied", "This removal has already taken effect."}
)

// Writer writes audit events.
type Writer interface {
	Write(ctx context.Context, events ...audit.Event) error
}

// Service runs campaigns.
type Service struct {
	pool *store.DB
	Now  func() time.Time
	// Audit records every start, decision, removal and close.
	Audit Writer
	// Unassign takes away a role assignment as actor, with the roles
	// service's own guards (the admin minimum).
	Unassign func(ctx context.Context, actor, id string) error
	// KeepAdmins runs the removal of a membership in tx, with the same guard.
	KeepAdmins func(ctx context.Context, tx pgx.Tx, change func() error) error
	// NarrowSite makes a hosted site private as actor; the owner is told why.
	NarrowSite func(ctx context.Context, actor, id, reason string) error
	// DeleteTemplate deletes a team template, all of its versions, as actor.
	DeleteTemplate func(ctx context.Context, actor, id string) error
	// RemoveNow says whether a removal takes effect when it is decided
	// rather than when the campaign closes (admins.review_remove_immediately).
	RemoveNow func(ctx context.Context) bool
}

// New returns a Service on pool.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: store.Route(pool), Now: time.Now}
}

func (s *Service) now() time.Time { return s.Now() }

var (
	rules   = []string{"group_owners", "managers", "named_users"}
	cadence = map[string]int{"one_off": 0, "quarterly": 3, "semiannual": 6, "annual": 12}
)

func uuidOf(id string) pgtype.UUID {
	var u pgtype.UUID
	_ = u.Scan(id) // an id that is none matches no row
	return u
}

func uuids(ids []string) ([]pgtype.UUID, bool) {
	out := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		var u pgtype.UUID
		if u.Scan(id) != nil {
			return nil, false
		}
		out = append(out, u)
	}
	return out, true
}

func idOf(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	return u.String()
}

func when(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

func check(d Draft) (Draft, error) {
	d.Name = strings.TrimSpace(d.Name)
	switch {
	case d.Name == "" || utf8.RuneCountInString(d.Name) > 200:
		return d, &Problem{"invalid", "Give the review a name of up to 200 characters."}
	case !slices.Contains(rules, d.ReviewerRule):
		return d, &Problem{"invalid", "Choose who reviews: group owners, managers or named people."}
	case d.ReviewerRule == "named_users" && len(d.ReviewerIDs) == 0:
		return d, &Problem{"invalid", "Name at least one reviewer."}
	case d.ReviewerRule != "named_users" && len(d.ReviewerIDs) > 0:
		return d, &Problem{"invalid", "Name reviewers only when named people review."}
	case d.GroupIDs != nil && len(d.GroupIDs) == 0:
		return d, &Problem{"invalid", "Choose at least one group, or review everything."}
	case d.AutoAction != "keep" && d.AutoAction != "remove":
		return d, &Problem{"invalid", "Choose what happens to items nobody answers: keep or remove."}
	case !d.DueAt.After(d.StartAt):
		return d, &Problem{"invalid", "The due date must come after the start."}
	}
	if _, ok := cadence[d.Cadence]; !ok {
		return d, &Problem{"invalid", "Choose how often the review runs: once, quarterly, every six months or yearly."}
	}
	return d, nil
}

// TooSoonToRemove reports whether a review that removes what nobody answers
// gives less than 7 days (the first reminder) to answer: from its start, or
// from now when the start has passed. Its removals need no second person, so
// without this one person could take access away at once.
func TooSoonToRemove(start, due, now time.Time) bool {
	if start.Before(now) {
		start = now
	}
	return due.Before(start.Add(7 * 24 * time.Hour))
}

// Create schedules a campaign, and starts it at once when its start has come.
func (s *Service) Create(ctx context.Context, d Draft, by string) (Campaign, error) {
	d, err := check(d)
	if err != nil {
		return Campaign{}, err
	}
	if d.AutoAction == "remove" && TooSoonToRemove(d.StartAt, d.DueAt, s.now()) {
		return Campaign{}, &Problem{"invalid", "A review that removes unanswered access must be due at least 7 days after it starts, and at least 7 days from now."}
	}
	reviewers, ok := uuids(d.ReviewerIDs)
	var groups []pgtype.UUID
	if ok && d.GroupIDs != nil {
		groups, ok = uuids(d.GroupIDs)
	}
	if !ok {
		return Campaign{}, &Problem{"invalid", "A group or reviewer id is not valid."}
	}
	id, err := store.New(s.pool).InsertReviewCampaign(ctx, store.InsertReviewCampaignParams{
		Name: d.Name, ScopeGroupIds: groups, ReviewerRule: d.ReviewerRule, ReviewerIds: reviewers, Cadence: d.Cadence,
		StartAt: pgtype.Timestamptz{Time: d.StartAt, Valid: true}, DueAt: pgtype.Timestamptz{Time: d.DueAt, Valid: true},
		AutoActionOnNoResponse: d.AutoAction, CreatedBy: uuidOf(by),
	})
	if err != nil {
		return Campaign{}, fmt.Errorf("accessreviews: create: %w", err)
	}
	if !d.StartAt.After(s.now()) {
		if err := s.Start(ctx, id.String()); err != nil {
			return Campaign{}, err
		}
	}
	return s.Get(ctx, id.String())
}

// List returns every campaign, newest first.
func (s *Service) List(ctx context.Context) ([]Campaign, error) {
	return s.campaigns(ctx, pgtype.UUID{})
}

// Get returns one campaign.
func (s *Service) Get(ctx context.Context, id string) (Campaign, error) {
	key := uuidOf(id)
	if !key.Valid {
		return Campaign{}, errNoCampaign
	}
	out, err := s.campaigns(ctx, key)
	if err != nil {
		return Campaign{}, err
	}
	if len(out) == 0 {
		return Campaign{}, errNoCampaign
	}
	return out[0], nil
}

func (s *Service) campaigns(ctx context.Context, id pgtype.UUID) ([]Campaign, error) {
	rows, err := store.New(s.pool).ReviewCampaigns(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("accessreviews: list: %w", err)
	}
	out := make([]Campaign, 0, len(rows))
	for _, r := range rows {
		c := r.AccessReviewCampaign
		v := Campaign{ID: c.ID.String(), Name: c.Name, ReviewerRule: c.ReviewerRule, Cadence: c.Cadence, Status: c.Status,
			StartAt: c.StartAt.Time, DueAt: c.DueAt.Time, AutoAction: c.AutoActionOnNoResponse, CreatedBy: idOf(c.CreatedBy),
			CreatedAt: c.CreatedAt.Time, StartedAt: when(c.StartedAt), ClosedAt: when(c.ClosedAt),
			Items: int(r.Items), Decided: int(r.Decided), Removed: int(r.Removed), PreviousID: idOf(c.PreviousID),
			ReviewerIDs: []string{}}
		if c.ScopeGroupIds != nil {
			v.GroupIDs = []string{}
			for _, g := range c.ScopeGroupIds {
				v.GroupIDs = append(v.GroupIDs, g.String())
			}
		}
		for _, u := range c.ReviewerIds {
			v.ReviewerIDs = append(v.ReviewerIDs, u.String())
		}
		out = append(out, v)
	}
	return out, nil
}

// Items returns a campaign's items.
func (s *Service) Items(ctx context.Context, campaign string) ([]Item, error) {
	return s.items(ctx, store.ReviewItemsParams{Campaign: uuidOf(campaign), Pools: []string{}})
}

// Mine returns the items of open campaigns a reviewer may decide, with the
// members of their groups that only a linked group makes members.
func (s *Service) Mine(ctx context.Context, r Reviewer) ([]Item, error) {
	return s.items(ctx, store.ReviewItemsParams{Reviewer: uuidOf(r.UserID), Pools: append([]string{}, r.Pools...)})
}

func (s *Service) items(ctx context.Context, p store.ReviewItemsParams) ([]Item, error) {
	rows, err := store.New(s.pool).ReviewItems(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("accessreviews: items: %w", err)
	}
	out := make([]Item, 0, len(rows))
	for _, r := range rows {
		i := r.AccessReviewItem
		var policies []PolicyRef
		if err := json.Unmarshal(r.GroupPolicies, &policies); err != nil {
			return nil, fmt.Errorf("accessreviews: items: %w", err)
		}
		out = append(out, Item{GroupPolicies: policies, LastIglooActivityAt: when(r.LastIglooActivityAt), ID: i.ID.String(), CampaignID: i.CampaignID.String(), CampaignName: r.CampaignName,
			CampaignStatus: r.CampaignStatus, DueAt: r.DueAt.Time, SubjectType: i.SubjectType, SubjectID: i.SubjectID,
			GroupID: idOf(i.GroupID), GroupName: r.GroupName, UserID: idOf(i.UserID), UserName: r.UserName,
			LastLoginAt: when(r.LastLoginAt), ReviewerID: idOf(i.ReviewerID), ReviewerName: r.ReviewerName,
			ReviewerPool: i.ReviewerPool, Decision: i.Decision.String, Reason: i.Reason, DecidedBy: idOf(i.DecidedBy),
			DeciderName: r.DeciderName, DecidedAt: when(i.DecidedAt), AppliedAt: when(i.AppliedAt), ApplyError: i.ApplyError, CrossingDetail: r.CrossingDetail, DataDetail: r.DataDetail, SiteDetail: r.SiteDetail, TemplateDetail: r.TemplateDetail})
	}
	return out, nil
}

func (s *Service) record(ctx context.Context, e audit.Event) {
	if s.Audit == nil {
		return
	}
	if err := s.Audit.Write(ctx, e); err != nil {
		slog.ErrorContext(ctx, "audit event not written", "event", "audit.write_failed", "action", e.Action,
			"target_id", e.TargetID, "user_id", e.Actor.UserID, "error", err.Error())
	}
}

// Decide keeps, removes or delegates one item as r. The caller audits it.
func (s *Service) Decide(ctx context.Context, id string, r Reviewer, a Action) (Item, error) {
	key := uuidOf(id)
	if !key.Valid {
		return Item{}, errNotFound
	}
	a.Reason = strings.TrimSpace(a.Reason)
	switch {
	case a.Decision != "keep" && a.Decision != "remove" && a.Decision != "delegate":
		return Item{}, &Problem{"invalid", "Choose keep, remove or delegate."}
	case a.Decision == "remove" && a.Reason == "":
		return Item{}, &Problem{"reason_required", "Say why this access should be removed."}
	case utf8.RuneCountInString(a.Reason) > 1000:
		return Item{}, &Problem{"invalid", "Keep the reason under 1000 characters."}
	}
	var item store.AccessReviewItem
	var applyNow bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		item, err = q.LockReviewItem(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		c, err := q.LockReviewCampaign(ctx, item.CampaignID)
		if err != nil {
			return err
		}
		switch {
		case c.Status != "open":
			return errClosed
		case item.SubjectType == "external_member":
			return errInfo
		case idOf(item.UserID) == r.UserID:
			return errOwn
		case idOf(item.ReviewerID) != r.UserID && (item.ReviewerID.Valid || !slices.Contains(r.Pools, item.ReviewerPool)):
			return errNotYours
		case item.AppliedAt.Valid:
			return errApplied
		}
		if through, err := holdsThrough(ctx, q, item, uuidOf(r.UserID)); err != nil || through {
			return cmp.Or(err, error(errOwn))
		}
		if item.SubjectType == "barrier_crossing" {
			other, err := q.CrossingCounterpart(ctx, item.SubjectID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if other == r.UserID {
				return errOwn
			}
		}
		if a.Decision == "delegate" {
			return delegate(ctx, q, item, r, a.DelegateTo)
		}
		applyNow = a.Decision == "remove" && s.RemoveNow != nil && s.RemoveNow(ctx)
		return q.DecideReviewItem(ctx, store.DecideReviewItemParams{Decision: pgtype.Text{String: a.Decision, Valid: true},
			Reason: a.Reason, DecidedBy: uuidOf(r.UserID), ID: key})
	})
	if err != nil {
		var p *Problem
		var pg *pgconn.PgError
		switch {
		case errors.As(err, &p):
			return Item{}, p
		case errors.As(err, &pg) && pg.Code == "23503": // the delegate is nobody
			return Item{}, &Problem{"invalid", "There is no person with that id."}
		}
		return Item{}, fmt.Errorf("accessreviews: decide: %w", err)
	}
	if applyNow {
		item.Decision = pgtype.Text{String: "remove", Valid: true}
		item.DecidedBy = uuidOf(r.UserID)
		item.Reason = a.Reason
		s.apply(ctx, item, r.UserID)
	}
	out, err := s.items(ctx, store.ReviewItemsParams{Item: key, Pools: []string{}})
	if err != nil || len(out) == 0 {
		return Item{}, fmt.Errorf("accessreviews: decide: %w", err)
	}
	return out[0], nil
}

// holdsThrough reports whether the item is a role given to a group that the
// person holds it through: it is then their own access.
func holdsThrough(ctx context.Context, q *store.Queries, item store.AccessReviewItem, person pgtype.UUID) (bool, error) {
	if item.SubjectType != "role_assignment" || !item.GroupID.Valid {
		return false, nil
	}
	return q.HoldsRolesThrough(ctx, store.HoldsRolesThroughParams{Person: person, GroupID: item.GroupID})
}

// delegate hands an item to someone else: another owner of the item's
// group, or for an item outside a group, anyone but its own subject.
func delegate(ctx context.Context, q *store.Queries, item store.AccessReviewItem, r Reviewer, to string) error {
	target := uuidOf(to)
	switch {
	case !target.Valid || to == r.UserID:
		return &Problem{"invalid", "Choose someone else to delegate to."}
	case target == item.UserID:
		return &Problem{"invalid", "Nobody reviews their own access: choose someone else."}
	}
	if through, err := holdsThrough(ctx, q, item, target); err != nil {
		return err
	} else if through {
		return &Problem{"invalid", "That person holds this role through the group: choose someone else."}
	}
	if item.GroupID.Valid {
		owner, err := q.IsGroupOwner(ctx, store.IsGroupOwnerParams{GroupID: item.GroupID, UserID: target})
		if err != nil {
			return err
		}
		if !owner {
			return &Problem{"not_owner", "Delegate a group's members to another owner of the group."}
		}
	}
	return q.DelegateReviewItem(ctx, store.DelegateReviewItemParams{ReviewerID: target, ID: item.ID})
}
