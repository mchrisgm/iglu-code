package accessreviews

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

func sqlDo(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func row(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) (id string) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func person(t *testing.T, pool *pgxpool.Pool, name string) string {
	return row(t, pool, `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name)
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) (n int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func problem(err error) string {
	var p *Problem
	if errors.As(err, &p) {
		return p.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func itemOf(items []Item, kind, user string) Item {
	for _, i := range items {
		if i.SubjectType == kind && i.UserID == user {
			return i
		}
	}
	return Item{}
}

var day0 = time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)

func TestAGroupReviewAsksItsOwnersAndRemovesAtClose(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	olga, otto, mia, max, ana := person(t, pool, "Olga"), person(t, pool, "Otto"), person(t, pool, "Mia"), person(t, pool, "Max"), person(t, pool, "Ana")
	group := row(t, pool, `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`)
	other := row(t, pool, `INSERT INTO groups (name) VALUES ('Others') RETURNING id::text`)
	sqlDo(t, pool, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2), ($1, $3), ($4, $2)`, group, olga, otto, other)
	sqlDo(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($1, $3), ($1, $4), ($5, $6)`, group, mia, max, olga, other, ana)

	s := New(pool)
	s.Now = func() time.Time { return day0 }
	log := &events{}
	s.Audit = log
	c, err := s.Create(ctx, Draft{Name: "Quants Q1", GroupIDs: []string{group}, ReviewerRule: "group_owners", Cadence: "one_off",
		StartAt: day0, DueAt: day0.AddDate(0, 0, 14), AutoAction: "keep"}, olga)
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != "open" || c.Items != 3 {
		t.Fatalf("campaign = %+v; it starts at once with the three direct members of Quants alone", c)
	}
	items, err := s.Items(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if own := itemOf(items, "membership", olga); own.ReviewerID != otto {
		t.Fatalf("Olga's own membership goes to %q; want the other owner", own.ReviewerID)
	}

	mine := func(who string) []Item {
		t.Helper()
		out, err := s.Mine(ctx, Reviewer{UserID: who})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	var miaItem Item
	for _, who := range []string{olga, otto} {
		if i := itemOf(mine(who), "membership", mia); i.ID != "" {
			miaItem = i
		}
	}
	if miaItem.ID == "" || itemOf(mine(mia), "membership", mia).ID != "" {
		t.Fatal("Mia's membership must be on an owner's list and never on her own")
	}
	reviewer := miaItem.ReviewerID
	notReviewer := olga
	if reviewer == olga {
		notReviewer = otto
	}

	for _, c := range []struct {
		who  string
		a    Action
		want string
	}{
		{mia, Action{Decision: "keep"}, "own_access"},
		{notReviewer, Action{Decision: "keep"}, "not_yours"},
		{reviewer, Action{Decision: "remove"}, "reason_required"},
		{reviewer, Action{Decision: "delegate", DelegateTo: max}, "not_owner"},
	} {
		if _, err := s.Decide(ctx, miaItem.ID, Reviewer{UserID: c.who}, c.a); problem(err) != c.want {
			t.Errorf("%+v by %s = %v; want %s", c.a, c.who, err, c.want)
		}
	}
	got, err := s.Decide(ctx, miaItem.ID, Reviewer{UserID: reviewer}, Action{Decision: "remove", Reason: "Left the desk"})
	if err != nil || got.Decision != "remove" || got.AppliedAt != nil {
		t.Fatalf("remove = %+v, %v", got, err)
	}
	if count(t, pool, `SELECT count(*) FROM group_members WHERE user_id = $1`, mia) != 1 {
		t.Fatal("a removal waits for the review to close")
	}

	if err := s.Close(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT count(*) FROM group_members WHERE user_id = $1`, mia) != 0 {
		t.Fatal("Mia is still a member after the review closed")
	}
	if count(t, pool, `SELECT count(*) FROM group_members WHERE user_id = $1`, max) != 1 {
		t.Fatal("Max, unanswered in a keep-by-default review, lost his membership")
	}
	if _, err := s.Decide(ctx, miaItem.ID, Reviewer{UserID: reviewer}, Action{Decision: "keep"}); problem(err) != "closed" {
		t.Fatalf("deciding after close = %v", err)
	}
	after, _ := s.Get(ctx, c.ID)
	if after.Status != "closed" || after.Decided != 3 || after.Removed != 1 {
		t.Fatalf("closed campaign = %+v", after)
	}
	closing := log.find("access_review.close")
	if closing.Details["completion_percent"] != 33 || closing.Details["removed"] != 1 || closing.Details["auto_decided"] != 2 {
		t.Fatalf("the close event keeps the report's summary: %+v", closing.Details)
	}
	if overdue, _ := closing.Details["overdue_reviewers"].([]OverdueReviewer); len(overdue) == 0 {
		t.Fatalf("the close event names who left items unanswered: %+v", closing.Details)
	}
}

// events keeps what the service audits.
type events struct{ all []audit.Event }

func (e *events) Write(_ context.Context, es ...audit.Event) error {
	e.all = append(e.all, es...)
	return nil
}

func (e *events) find(action string) audit.Event {
	for _, ev := range e.all {
		if ev.Action == action {
			return ev
		}
	}
	return audit.Event{}
}

func TestAReviewOfEverythingCoversOverridesGrantsAndRoles(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	boss, uma, vic, admin := person(t, pool, "Boss"), person(t, pool, "Uma"), person(t, pool, "Vic"), person(t, pool, "Admin")
	sqlDo(t, pool, `UPDATE users SET manager_user_id = $1 WHERE id = $2`, boss, uma)
	sqlDo(t, pool, `INSERT INTO user_overrides (user_id, fields, reason) VALUES ($1, '{"igloos.cores": 8}', 'Big models')`, uma)
	request := row(t, pool, `INSERT INTO access_requests (user_id, field, value, justification, days, status, decided_at)
		VALUES ($1, 'igloos.cores', '8', 'Deadline', 7, 'approved', now()) RETURNING id::text`, vic)
	sqlDo(t, pool, `INSERT INTO grants (user_id, request_id, field, value, expires_at) VALUES ($1, $2, 'igloos.cores', '8', now() + interval '7 days')`, vic, request)
	role := row(t, pool, `INSERT INTO roles (name) VALUES ('reader') RETURNING id::text`)
	assignment := row(t, pool, `INSERT INTO role_assignments (role_id, principal_type, principal_id) VALUES ($1, 'user', $2) RETURNING id::text`, role, vic)
	sqlDo(t, pool, `INSERT INTO role_assignments (role_id, principal_type, principal_id) VALUES ($1, 'user', gen_random_uuid()::text)`, role)

	var unassigned []string
	s := New(pool)
	s.Now = func() time.Time { return day0 }
	s.Unassign = func(_ context.Context, actor, id string) error {
		unassigned = append(unassigned, actor+":"+id)
		return nil
	}
	c, err := s.Create(ctx, Draft{Name: "Everything", ReviewerRule: "managers", Cadence: "one_off",
		StartAt: day0, DueAt: day0.AddDate(0, 0, 7), AutoAction: "remove"}, admin)
	if err != nil {
		t.Fatal(err)
	}
	items, _ := s.Items(ctx, c.ID)
	if len(items) != 3 {
		t.Fatalf("items = %+v; want the override, the grant and the one role assignment of a person who exists", items)
	}
	if i := itemOf(items, "override", uma); i.ReviewerID != boss {
		t.Errorf("Uma's override goes to %q; want her manager", i.ReviewerID)
	}
	if i := itemOf(items, "grant", vic); i.ReviewerID != "" || i.ReviewerPool != PoolHelpdesk {
		t.Errorf("Vic has no manager, so his grant is the helpdesk's: %+v", i)
	}
	if i := itemOf(items, "role_assignment", vic); i.ReviewerPool != PoolAdmins || i.SubjectID != assignment {
		t.Errorf("a role assignment is the admins': %+v", i)
	}
	pooled, _ := s.Mine(ctx, Reviewer{UserID: admin, Pools: Pools})
	if len(pooled) != 2 {
		t.Fatalf("an admin in both pools sees %d items; want the grant and the role assignment", len(pooled))
	}
	if vicOwn, _ := s.Mine(ctx, Reviewer{UserID: vic, Pools: Pools}); len(vicOwn) != 0 {
		t.Fatalf("Vic sees his own access: %+v", vicOwn)
	}

	if err := s.Close(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT count(*) FROM user_overrides`) != 0 {
		t.Error("the unanswered override was kept in a remove-by-default review")
	}
	if count(t, pool, `SELECT count(*) FROM grants WHERE expires_at > now()`) != 0 {
		t.Error("the unanswered grant still runs")
	}
	if !slices.Equal(unassigned, []string{admin + ":" + assignment}) {
		t.Errorf("unassigned = %v; want the role taken away in the creator's name", unassigned)
	}
}

func TestARemovalCanTakeEffectAtOnce(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	owner, member := person(t, pool, "Owner"), person(t, pool, "Member")
	group := row(t, pool, `INSERT INTO groups (name) VALUES ('Desk') RETURNING id::text`)
	sqlDo(t, pool, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, group, owner)
	sqlDo(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, group, member)
	s := New(pool)
	s.Now = func() time.Time { return day0 }
	s.RemoveNow = func(context.Context) bool { return true }
	if _, err := s.Create(ctx, Draft{Name: "Desk", GroupIDs: []string{group}, ReviewerRule: "group_owners", Cadence: "one_off",
		StartAt: day0, DueAt: day0.AddDate(0, 0, 7), AutoAction: "keep"}, owner); err != nil {
		t.Fatal(err)
	}
	items, _ := s.Mine(ctx, Reviewer{UserID: owner})
	got, err := s.Decide(ctx, items[0].ID, Reviewer{UserID: owner}, Action{Decision: "remove", Reason: "Moved team"})
	if err != nil || got.AppliedAt == nil || got.ApplyError != "" {
		t.Fatalf("remove = %+v, %v", got, err)
	}
	if count(t, pool, `SELECT count(*) FROM group_members`) != 0 {
		t.Fatal("the membership is still there")
	}
	if _, err := s.Decide(ctx, items[0].ID, Reviewer{UserID: owner}, Action{Decision: "keep"}); problem(err) != "applied" {
		t.Fatalf("changing an applied removal = %v", err)
	}
}

func TestARemovalThatLeavesTooFewAdminsIsRefused(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	owner, member := person(t, pool, "Owner"), person(t, pool, "Member")
	group := row(t, pool, `INSERT INTO groups (name) VALUES ('Platform') RETURNING id::text`)
	sqlDo(t, pool, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, group, owner)
	sqlDo(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, group, member)
	s := New(pool)
	s.Now = func() time.Time { return day0 }
	s.RemoveNow = func(context.Context) bool { return true }
	s.KeepAdmins = func(_ context.Context, _ pgx.Tx, change func() error) error {
		if err := change(); err != nil {
			return err
		}
		return errors.New("too few admins")
	}
	if _, err := s.Create(ctx, Draft{Name: "Platform", GroupIDs: []string{group}, ReviewerRule: "group_owners", Cadence: "one_off",
		StartAt: day0, DueAt: day0.AddDate(0, 0, 7), AutoAction: "keep"}, owner); err != nil {
		t.Fatal(err)
	}
	items, _ := s.Mine(ctx, Reviewer{UserID: owner})
	got, err := s.Decide(ctx, items[0].ID, Reviewer{UserID: owner}, Action{Decision: "remove", Reason: "Moved team"})
	if err != nil || got.ApplyError != "Not removed: too few admins" || count(t, pool, `SELECT count(*) FROM group_members`) != 1 {
		t.Fatalf("remove = %+v, %v", got, err)
	}
}

func TestTheSweepStartsRemindsAndClosesRecurringReviews(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	owner, member := person(t, pool, "Owner"), person(t, pool, "Member")
	group := row(t, pool, `INSERT INTO groups (name) VALUES ('Desk') RETURNING id::text`)
	sqlDo(t, pool, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, group, owner)
	sqlDo(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, group, member)

	now := day0
	s := New(pool)
	s.Now = func() time.Time { return now }
	start := day0.AddDate(0, 0, 1)
	c, err := s.Create(ctx, Draft{Name: "Desk quarterly", GroupIDs: []string{group}, ReviewerRule: "group_owners", Cadence: "quarterly",
		StartAt: start, DueAt: start.AddDate(0, 0, 10), AutoAction: "keep"}, owner)
	if err != nil || c.Status != "scheduled" {
		t.Fatalf("a review that starts tomorrow = %+v, %v", c, err)
	}
	w := Sweeper{Reviews: s, Notify: notify.New(pool), Holders: func(context.Context, string) ([]string, error) { return nil, nil }}
	notices := func() int {
		return count(t, pool, `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = $2`, owner, notify.AccessReviewDue)
	}

	now = start
	if err := w.Once(ctx); err != nil {
		t.Fatal(err)
	}
	all, _ := s.List(ctx)
	if len(all) != 2 || all[1].Status != "open" || all[0].Status != "scheduled" || !all[0].StartAt.Equal(start.AddDate(0, 3, 0)) || all[0].PreviousID != c.ID {
		t.Fatalf("after the start = %+v; want it open and the next quarter's scheduled", all)
	}
	if notices() != 0 {
		t.Fatal("reminded ten days before the due date")
	}
	now = start.AddDate(0, 0, 8) // two days left: the 3-day reminder, once
	for range 2 {
		if err := w.Once(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if notices() != 1 {
		t.Fatalf("notices two days before = %d; want one", notices())
	}
	now = start.AddDate(0, 0, 10)
	if err := w.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, c.ID); got.Status != "closed" {
		t.Fatalf("on the due date the review is %s", got.Status)
	}
}

func TestInvitedPeopleWhoNeverSignedInAreReviewed(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	olga := person(t, pool, "Olga")
	group := row(t, pool, `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`)
	other := row(t, pool, `INSERT INTO groups (name) VALUES ('Others') RETURNING id::text`)
	sqlDo(t, pool, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, group, olga)
	invite := row(t, pool, `INSERT INTO pending_users (email_normalised) VALUES ('sam@firm.example') RETURNING id::text`)
	sqlDo(t, pool, `INSERT INTO pending_memberships (pending_user_id, group_id) VALUES ($1, $2), ($1, $3)`, invite, group, other)

	s := New(pool)
	s.Now = func() time.Time { return day0 }
	c, err := s.Create(ctx, Draft{Name: "Quants Q1", GroupIDs: []string{group}, ReviewerRule: "group_owners", Cadence: "one_off",
		StartAt: day0, DueAt: day0.AddDate(0, 0, 14), AutoAction: "keep"}, olga)
	if err != nil {
		t.Fatal(err)
	}
	items, err := s.Items(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	sam := itemOf(items, "pending_member", "")
	if len(items) != 1 || sam.UserName != "sam@firm.example" || sam.ReviewerID != olga || sam.GroupID != group {
		t.Fatalf("items = %+v; want Sam's invitation into Quants for its owner", items)
	}
	if _, err := s.Decide(ctx, sam.ID, Reviewer{UserID: olga}, Action{Decision: "remove", Reason: "Never joined"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM pending_memberships WHERE pending_user_id = $1`, invite); n != 1 {
		t.Fatalf("%d invited groups left; want only Others", n)
	}
}

// Spec §4.2, §13.3: roles pre-assigned to someone who never signed in are
// reviewed by admins, in a review over everything; removing takes them off
// the invitation.
func TestRolesOnInvitationsAreReviewed(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	olga := person(t, pool, "Olga")
	invite := row(t, pool, `INSERT INTO pending_users (email_normalised) VALUES ('sam@firm.example') RETURNING id::text`)
	role := row(t, pool, `INSERT INTO roles (name) VALUES ('Desk') RETURNING id::text`)
	sqlDo(t, pool, `INSERT INTO pending_role_assignments (pending_user_id, role_id, scope_json) VALUES ($1, $2, '{"type":"global"}')`, invite, role)

	s := New(pool)
	s.Now = func() time.Time { return day0 }
	c, err := s.Create(ctx, Draft{Name: "Everything", ReviewerRule: "managers", Cadence: "one_off",
		StartAt: day0, DueAt: day0.AddDate(0, 0, 14), AutoAction: "keep"}, olga)
	if err != nil {
		t.Fatal(err)
	}
	items, err := s.Items(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	sam := itemOf(items, "pending_member", "")
	if sam.UserName != "sam@firm.example" || sam.ReviewerPool != PoolAdmins || sam.GroupID != "" {
		t.Fatalf("items = %+v; want Sam's pre-assigned roles for the admins", items)
	}
	if _, err := s.Decide(ctx, sam.ID, Reviewer{UserID: olga, Pools: []string{PoolAdmins}}, Action{Decision: "remove", Reason: "Never joined"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM pending_role_assignments WHERE pending_user_id = $1`, invite); n != 0 {
		t.Errorf("%d roles left on the invitation", n)
	}
	if n := count(t, pool, `SELECT version FROM pending_users WHERE id = $1`, invite); n != 2 {
		t.Errorf("version %d: a stale edit could put the role back", n)
	}
}

// A review that removes what nobody answers needs a week for people to
// answer, or one person strips access at once without approval.
func TestARemovingReviewGivesAWeekToAnswer(t *testing.T) {
	pool := newPool(t)
	admin := person(t, pool, "Admin")
	s := New(pool)
	s.Now = func() time.Time { return day0 }
	for name, w := range map[string][2]time.Time{
		"due in a second":            {day0, day0.Add(time.Second)},
		"started long ago":           {day0.AddDate(0, 0, -30), day0.Add(time.Second)},
		"due date already passed":    {day0.AddDate(0, 0, -30), day0.AddDate(0, 0, -20)},
		"short window in the future": {day0.AddDate(0, 0, 30), day0.AddDate(0, 0, 36)},
	} {
		_, err := s.Create(t.Context(), Draft{Name: name, ReviewerRule: "managers", Cadence: "one_off",
			StartAt: w[0], DueAt: w[1], AutoAction: "remove"}, admin)
		if problem(err) != "invalid" {
			t.Errorf("%s: %v; want it refused", name, err)
		}
	}
	for _, d := range []Draft{
		{Name: "a week", StartAt: day0, DueAt: day0.AddDate(0, 0, 7), AutoAction: "remove"},
		{Name: "keeps", StartAt: day0, DueAt: day0.Add(time.Hour), AutoAction: "keep"},
	} {
		d.ReviewerRule, d.Cadence = "managers", "one_off"
		if _, err := s.Create(t.Context(), d, admin); err != nil {
			t.Errorf("%s: %v", d.Name, err)
		}
	}
}

// A server that stops after closing a review leaves removals to apply: the
// next pass of the sweeper makes them.
func TestTheSweeperAppliesRemovalsACloseLeftBehind(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	olga, mia := person(t, pool, "Olga"), person(t, pool, "Mia")
	group := row(t, pool, `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`)
	sqlDo(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, group, mia)
	s := New(pool)
	s.Now = func() time.Time { return day0 }
	c, err := s.Create(ctx, Draft{Name: "Desk", GroupIDs: []string{group}, ReviewerRule: "managers", Cadence: "one_off",
		StartAt: day0, DueAt: day0.AddDate(0, 0, 7), AutoAction: "remove"}, olga)
	if err != nil {
		t.Fatal(err)
	}
	// The close committed, then the server stopped before any removal.
	sqlDo(t, pool, `UPDATE access_review_items SET decision = 'remove', decided_at = now() WHERE campaign_id = $1`, c.ID)
	sqlDo(t, pool, `UPDATE access_review_campaigns SET status = 'closed', closed_at = now() WHERE id = $1`, c.ID)

	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.Audit = audit.New(pool, keys)
	w := Sweeper{Reviews: s, Notify: notify.New(pool), Holders: func(context.Context, string) ([]string, error) { return nil, nil }}
	// The database refuses for a while: the item says so and is tried again.
	sqlDo(t, pool, `CREATE FUNCTION busy() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'busy'; END $$`)
	sqlDo(t, pool, `CREATE TRIGGER busy BEFORE DELETE ON group_members FOR EACH ROW EXECUTE FUNCTION busy()`)
	for range 2 {
		if err := w.Once(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM access_review_items WHERE campaign_id = $1 AND applied_at IS NULL AND apply_error LIKE 'Not removed yet%'`, c.ID); n != 1 {
		t.Fatalf("items waiting = %d", n)
	}
	sqlDo(t, pool, `DROP TRIGGER busy ON group_members`)
	if err := w.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM group_members WHERE group_id = $1`, group); n != 0 {
		t.Fatalf("members left = %d", n)
	}
	// One close, one failure and one success are on record, however many sweeps it took.
	for what, want := range map[string]int{"action = 'access_review.close'": 1, "action = 'access_review.remove' AND outcome = 'failure'": 1,
		"action = 'access_review.remove' AND outcome = 'success'": 1} {
		if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE `+what); n != want {
			t.Errorf("%s: %d events, want %d", what, n, want)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM access_review_items WHERE campaign_id = $1 AND applied_at IS NOT NULL`, c.ID); n != 1 {
		t.Fatalf("items applied = %d", n)
	}
}

func TestDataGrantsAreReviewedByTheSourcesOwners(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	olga, uma, vic, admin := person(t, pool, "Olga"), person(t, pool, "Uma"), person(t, pool, "Vic"), person(t, pool, "Admin")
	source := row(t, pool, `INSERT INTO data_sources (slug, name, type, environment, classification, owner_user_ids, config_json, auth_modes_allowed, discoverable)
		VALUES ('trades', 'Trades', 'postgres', 'uat', 'internal', ARRAY[$1::uuid], '{}', '{service}', true) RETURNING id::text`, olga)
	const grant = `INSERT INTO data_access_grants (user_id, source_id, mode, auth_mode, expires_at) VALUES ($1, $2, 'read', 'service', now() + interval '30 days') RETURNING id::text`
	umas, vics, olgas := row(t, pool, grant, uma, source), row(t, pool, grant, vic, source), row(t, pool, grant, olga, source)

	s := New(pool)
	s.Now = func() time.Time { return day0 }
	c, err := s.Create(ctx, Draft{Name: "Quarter", ReviewerRule: "managers", Cadence: "quarterly",
		StartAt: day0, DueAt: day0.AddDate(0, 0, 7), AutoAction: "keep"}, admin)
	if err != nil {
		t.Fatal(err)
	}
	items, _ := s.Items(ctx, c.ID)
	if len(items) != 3 {
		t.Fatalf("items = %+v", items)
	}
	i := itemOf(items, "data_grant", uma)
	if i.SubjectID != umas || i.ReviewerID != olga || i.DataDetail != "Trades (read)" {
		t.Errorf("Uma's grant goes to the source's owner: %+v", i)
	}
	// Nobody reviews their own: the sole owner's grant is the admins'.
	if o := itemOf(items, "data_grant", olga); o.SubjectID != olgas || o.ReviewerID != "" || o.ReviewerPool != PoolAdmins {
		t.Errorf("the owner's own grant: %+v", o)
	}
	s.RemoveNow = func(context.Context) bool { return true }
	if _, err := s.Decide(ctx, i.ID, Reviewer{UserID: olga}, Action{Decision: "remove", Reason: "Left the desk"}); err != nil {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT count(*) FROM data_access_grants WHERE id = $1 AND revoked_at IS NOT NULL AND revoked_by = $2`, umas, olga) != 1 {
		t.Error("the removed grant was not revoked in the owner's name")
	}
	if count(t, pool, `SELECT count(*) FROM data_access_grants WHERE id = $1 AND revoked_at IS NULL`, vics) != 1 {
		t.Error("another grant was touched")
	}
}

func TestOldFirmWideSitesAreReviewed(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	olga, mia, admin := person(t, pool, "Olga"), person(t, pool, "Mia"), person(t, pool, "Admin")
	sqlDo(t, pool, `UPDATE users SET manager_user_id = $1 WHERE id = $2`, mia, olga)
	igloo := row(t, pool, `INSERT INTO igloos (owner_id, name, status, settings_json) VALUES ($1, 'risk', 'running', '{}') RETURNING id::text`, olga)
	site := func(name, exposure string, age int) string {
		return row(t, pool, `INSERT INTO sites (igloo_id, owner_id, name, type, port, exposure, created_at)
			VALUES ($1, $2, $3, 'live_port', 8000, $4, $5) RETURNING id::text`, igloo, olga, name, exposure, day0.AddDate(0, 0, -age))
	}
	old := site("old-firm", "firm", 31)
	site("new-firm", "firm", 29)
	site("old-private", "private", 90)

	s := New(pool)
	s.Now = func() time.Time { return day0 }
	s.RemoveNow = func(context.Context) bool { return true }
	var narrowed []string
	s.NarrowSite = func(_ context.Context, actor, id, reason string) error {
		narrowed = append(narrowed, actor+" "+id+" "+reason)
		return nil
	}
	c, err := s.Create(ctx, Draft{Name: "Quarter", ReviewerRule: "managers", Cadence: "quarterly",
		StartAt: day0, DueAt: day0.AddDate(0, 0, 7), AutoAction: "keep"}, admin)
	if err != nil {
		t.Fatal(err)
	}
	items, _ := s.Items(ctx, c.ID)
	if len(items) != 1 {
		t.Fatalf("items = %+v; only the old firm-wide site is reviewed", items)
	}
	i := items[0]
	if i.SubjectType != "site" || i.SubjectID != old || i.UserID != olga || i.ReviewerID != mia || i.SiteDetail != "old-firm" {
		t.Fatalf("item = %+v", i)
	}
	if _, err := s.Decide(ctx, i.ID, Reviewer{UserID: mia}, Action{Decision: "remove", Reason: "Finished"}); err != nil {
		t.Fatal(err)
	}
	if want := mia + " " + old + " Finished"; len(narrowed) != 1 || narrowed[0] != want {
		t.Fatalf("narrowed = %v, want %q", narrowed, want)
	}
}

// Spec §13.3: the owners of its group review a team template, whatever the
// campaign's rule, but not one they published themselves.
func TestTeamTemplatesAreReviewedByTheOwnersOfTheirGroup(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	olga, mia, admin := person(t, pool, "Olga"), person(t, pool, "Mia"), person(t, pool, "Admin")
	quants := row(t, pool, `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`)
	risk := row(t, pool, `INSERT INTO groups (name) VALUES ('Risk') RETURNING id::text`)
	sqlDo(t, pool, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, quants, olga)
	version := func(id, version, name, group, author, age string) {
		sqlDo(t, pool, `INSERT INTO templates (id, version, name, flavour, vmid, scope, owner_group_id, author_id, based_on_template_id, based_on_version, built_at, deleted_at)
			VALUES ($1, $2, $3, 'base', 9000 + (SELECT count(*) FROM templates), 'team', $4, $5, 'base', '1', now() - $6::interval, CASE WHEN $1 = 'team-gone' THEN now() END)`,
			id, version, name, group, author, age)
	}
	version("team-tools", "1", "quant-tools", quants, olga, "2 days")
	version("team-tools", "2", "quant-tools", quants, mia, "1 day")
	version("team-own", "1", "own", quants, olga, "1 day")
	version("team-risk", "1", "risk", risk, mia, "1 day")
	version("team-gone", "1", "gone", quants, mia, "1 day")

	s := New(pool)
	s.Now = func() time.Time { return day0 }
	s.RemoveNow = func(context.Context) bool { return true }
	var deleted []string
	s.DeleteTemplate = func(_ context.Context, actor, id string) error {
		deleted = append(deleted, actor+" "+id)
		return nil
	}
	review := func(d Draft) map[string]Item {
		t.Helper()
		d.Name, d.ReviewerRule, d.Cadence, d.StartAt, d.DueAt, d.AutoAction = "Quarter", "managers", "quarterly", day0, day0.AddDate(0, 0, 7), "keep"
		c, err := s.Create(ctx, d, admin)
		if err != nil {
			t.Fatal(err)
		}
		all, err := s.Items(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Item{}
		for _, i := range all {
			if i.SubjectType == "team_template" {
				out[i.SubjectID] = i
			}
		}
		return out
	}
	if got := review(Draft{GroupIDs: []string{risk}}); len(got) != 1 || got["team-risk"].ReviewerPool != PoolAdmins {
		t.Errorf("a review of Risk has %+v", got)
	}
	got := review(Draft{})
	if len(got) != 3 {
		t.Fatalf("items = %+v", got)
	}
	tools := got["team-tools"]
	if tools.GroupName != "Quants" || tools.UserID != mia || tools.ReviewerID != olga || tools.TemplateDetail != "quant-tools" {
		t.Errorf("item = %+v", tools)
	}
	if own := got["team-own"]; own.ReviewerID != "" || own.ReviewerPool != PoolAdmins {
		t.Errorf("Olga's own is reviewed by %+v", own)
	}
	if _, err := s.Decide(ctx, tools.ID, Reviewer{UserID: olga}, Action{Decision: "remove", Reason: "Unused"}); err != nil {
		t.Fatal(err)
	}
	if want := olga + " team-tools"; len(deleted) != 1 || deleted[0] != want {
		t.Errorf("deleted %v, want %q", deleted, want)
	}
}

func TestNobodyReviewsARoleTheyHoldThroughAGroup(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	mia, ana := person(t, pool, "Mia"), person(t, pool, "Ana")
	group := row(t, pool, `INSERT INTO groups (name) VALUES ('Ops') RETURNING id::text`)
	sqlDo(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, group, mia)
	sqlDo(t, pool, `INSERT INTO role_assignments (role_id, principal_type, principal_id)
		VALUES ($1, 'iglu_group', $2)`, row(t, pool, `INSERT INTO roles (name) VALUES ('reader') RETURNING id::text`), group)

	s := New(pool)
	s.Now = func() time.Time { return day0 }
	c, err := s.Create(ctx, Draft{Name: "Quarter", ReviewerRule: "managers", Cadence: "one_off",
		StartAt: day0, DueAt: day0.AddDate(0, 0, 7), AutoAction: "keep"}, ana)
	if err != nil {
		t.Fatal(err)
	}
	items, _ := s.Items(ctx, c.ID)
	var role Item
	for _, i := range items {
		if i.SubjectType == "role_assignment" && i.GroupID == group {
			role = i
		}
	}
	admins := func(who string) Reviewer { return Reviewer{UserID: who, Pools: []string{PoolAdmins}} }
	mine, err := s.Mine(ctx, admins(mia))
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range mine {
		if i.ID == role.ID {
			t.Fatal("a member of the group is shown the group's own role")
		}
	}
	if _, err := s.Decide(ctx, role.ID, admins(mia), Action{Decision: "keep"}); problem(err) != "own_access" {
		t.Fatalf("a member deciding = %v", err)
	}
	if _, err := s.Decide(ctx, role.ID, admins(ana), Action{Decision: "keep"}); err != nil {
		t.Fatal(err)
	}
}

func TestEveryReviewerOfAGroupSeesItsLinkedMembers(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	mia, lee, boss, ana := person(t, pool, "Mia"), person(t, pool, "Lee"), person(t, pool, "Boss"), person(t, pool, "Ana")
	sqlDo(t, pool, `UPDATE users SET manager_user_id = $1 WHERE id = $2`, boss, mia)
	group := row(t, pool, `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`)
	sqlDo(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, group, mia)
	sqlDo(t, pool, `INSERT INTO identities (provider, subject, user_id, login) VALUES ('microsoft', 'lee', $1, 'lee@firm')`, lee)
	sqlDo(t, pool, `INSERT INTO external_groups (provider, subject, group_id, name) VALUES ('microsoft', 'lee', 'g1', '')`)
	sqlDo(t, pool, `INSERT INTO group_external_links (group_id, provider, group_ref) VALUES ($1, 'microsoft', 'g1')`, group)

	s := New(pool)
	s.Now = func() time.Time { return day0 }
	if _, err := s.Create(ctx, Draft{Name: "Quarter", GroupIDs: []string{group}, ReviewerRule: "managers", Cadence: "one_off",
		StartAt: day0, DueAt: day0.AddDate(0, 0, 7), AutoAction: "keep"}, ana); err != nil {
		t.Fatal(err)
	}
	mine, err := s.Mine(ctx, Reviewer{UserID: boss})
	if err != nil {
		t.Fatal(err)
	}
	if itemOf(mine, "external_member", lee).ID == "" {
		t.Fatalf("Mia's manager does not see the linked member of her group: %+v", mine)
	}
	// Someone with nothing to decide in the group sees nobody.
	if other, err := s.Mine(ctx, Reviewer{UserID: ana}); err != nil || len(other) != 0 {
		t.Fatalf("an outsider = %+v, %v", other, err)
	}
}
