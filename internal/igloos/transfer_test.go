package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// person is an active user with this name.
func (f *fixture) person(t *testing.T, name string) string {
	t.Helper()
	var id string
	if err := f.pool.QueryRow(t.Context(), `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO identities (provider, subject, user_id, login) VALUES ('microsoft', $1, $2, lower($1) || '@firm.example')`, name, id)
	return id
}

func as(user string) audit.Event { return audit.Event{Actor: audit.Actor{UserID: user}} }

// takes is who an igloo goes to, with its settings as they are.
func (f *fixture) takes(t *testing.T, id pgtype.UUID, user string) Recipient {
	t.Helper()
	ig := f.get(t, id)
	to := Recipient{ID: user, Was: ig.SettingsJson, MaxIgloos: 3}
	if err := json.Unmarshal(ig.SettingsJson, &to.Settings); err != nil {
		t.Fatal(err)
	}
	return to
}

// offered is the owner's offer of the igloo to a new person.
func (f *fixture) offered(t *testing.T, id pgtype.UUID) (Offer, Recipient) {
	t.Helper()
	f.Notices = notify.New(f.pool)
	to := f.takes(t, id, f.person(t, "Rita"))
	o, err := f.OfferTransfer(t.Context(), f.get(t, id), to, "All yours.", as(f.owner))
	if err != nil {
		t.Fatal(err)
	}
	return o, to
}

func noJobs(context.Context) error { return nil }

func (f *fixture) accepted(t *testing.T, o Offer, to Recipient) Igloo {
	t.Helper()
	if _, err := f.AcceptOffer(t.Context(), o, to, noJobs, as(to.ID)); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	return f.get(t, o.TransferOffer.IglooID)
}

// toldTo are the titles of what a person was told of transfers, newest first.
func (f *fixture) toldTo(t *testing.T, user string) []string {
	t.Helper()
	rows, err := f.pool.Query(t.Context(), `SELECT title FROM notifications WHERE user_id = $1 AND kind = 'igloo.transfer' ORDER BY created_at DESC, id DESC`, user)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var titles []string
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			t.Fatal(err)
		}
		titles = append(titles, title)
	}
	return titles
}

func (f *fixture) count(t *testing.T, sql string, args ...any) (n int) {
	t.Helper()
	if err := f.pool.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// refusedAs is the code a refusal carries, or what came instead.
func refusedAs(err error) string {
	if refused, ok := errors.AsType[*Refusal](err); ok {
		return refused.Code
	}
	if busy, ok := errors.AsType[*Busy](err); ok {
		return "busy: " + busy.Status
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestAnAcceptedIglooIsSavedAndChangesHandsWithoutWhatWasItsOwners(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	var closed []string
	f.EndSites = func(_ context.Context, igloo pgtype.UUID, why string) error {
		closed = append(closed, igloo.String()+" "+why)
		return nil
	}
	job, run := f.jobRunning(t, id.String())
	f.exec(t, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at) VALUES ('s', $1, 'microsoft', '', now(), now(), now() + interval '1 hour')`, f.owner)
	f.exec(t, `INSERT INTO workspace_sessions (hash, user_id, session_hash, igloo_id, expires_at) VALUES ('w', $1, 's', $2, now() + interval '1 hour')`, f.owner, id)
	f.exec(t, `INSERT INTO workspace_tickets (hash, user_id, session_hash, igloo_id, agent_hash, expires_at) VALUES ('t', $1, 's', $2, 'a', now() + interval '1 hour')`, f.owner, id)
	for _, status := range []string{"approved", "pending"} {
		f.exec(t, `INSERT INTO download_requests (kind, igloo_id, igloo_name, requester_id, justification, files, total_bytes, checks, rules, approvals_needed, status, expires_at, link_expires_at, uses_left)
			VALUES ('duplicate', $1, 'x', $2, 'a second one', '[]', 0, '{}', '{}', 1, $3, now() + interval '1 day', now() + interval '1 day', 1)`, id, f.owner, status)
	}
	helper := f.person(t, "Hana Helper")
	f.exec(t, `INSERT INTO shares (igloo_id, grantee_user_id, created_by, created_at, expires_at) VALUES ($1, $2, $3, now(), now() + interval '1 day')`, id, helper, f.owner)
	f.exec(t, `INSERT INTO support_sessions (igloo_id, user_id, level, reason, security_investigation, created_at, expires_at) VALUES ($1, $2, 'workspace', 'Help', false, now(), now() + interval '1 hour')`, id, helper)
	f.exec(t, `UPDATE igloos SET delivered_secrets = '{K}', data_files_hash = 'h', kind = 'pr', finish_after_jobs = '{}', settings_json = settings_json || '{"igloos.cores": 8}' WHERE id = $1`, id)

	f.exec(t, `INSERT INTO igloo_events (igloo_id, kind, data_json) VALUES ($1, 'dotfiles.applied', '{"repo": "olga/dotfiles", "output": "hello Olga"}'),
		($1, 'settings.extensions', '{"installed": ["olga.theme"]}'), ($1, 'alert.raised', '{"what": "Odd hours"}'), ($1, 'settings.edited', '{"keys": ["igloos.cores"]}'),
		($1, 'setup.step_ended', '{"name": "Install", "result": "done", "run": "r", "output": "hello Olga"}')`, id)

	o, to := f.offered(t, id)
	if ig := f.get(t, id); ig.OwnerID.String() != f.owner || ig.Status != "running" || o.ByName != "Olga Owner" || o.ToName != "Rita" {
		t.Fatalf("offering already changed the igloo: %s %s, %+v", ig.OwnerID, ig.Status, o)
	}
	to.Settings["igloos.cores"] = json.RawMessage(`2`)
	cancelled := false
	if _, err := f.AcceptOffer(ctx, o, to, func(context.Context) error { cancelled = true; return nil }, as(to.ID)); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()

	ig := f.get(t, id)
	if ig.OwnerID.String() != to.ID || ig.Status != "saved" || !ig.SavedAt.Valid || ig.Error != "" {
		t.Fatalf("after accepting: owner %s, %s (%s)", ig.OwnerID, ig.Status, ig.Error)
	}
	if len(ig.DeliveredSecrets) != 0 || ig.DataFilesHash != "" || ig.Kind != "normal" || ig.FinishAfterJobs != nil || !strings.Contains(string(ig.SettingsJson), `"igloos.cores": 2`) {
		t.Errorf("it still has its owner's: %s, %q, %s, %s, %s", ig.DeliveredSecrets, ig.DataFilesHash, ig.Kind, ig.FinishAfterJobs, ig.SettingsJson)
	}
	if !cancelled || !slices.Equal(closed, []string{id.String() + " Its igloo has a new owner."}) {
		t.Errorf("jobs ended %t, sites %v", cancelled, closed)
	}
	for what, sql := range map[string]string{
		"jobs":                   `SELECT count(*) FROM jobs WHERE igloo_id = $1`,
		"workspace sessions":     `SELECT count(*) FROM workspace_sessions WHERE igloo_id = $1`,
		"workspace tickets":      `SELECT count(*) FROM workspace_tickets WHERE igloo_id = $1`,
		"downloads still usable": `SELECT count(*) FROM download_requests WHERE igloo_id = $1 AND status <> 'expired'`,
		"shares":                 `SELECT count(*) FROM shares WHERE igloo_id = $1`,
		"support sessions":       `SELECT count(*) FROM support_sessions WHERE igloo_id = $1`,
		"personal events":        `SELECT count(*) FROM igloo_events WHERE igloo_id = $1 AND (kind IN ('dotfiles.applied', 'settings.extensions', 'alert.raised') OR data_json::text LIKE '%Olga%')`,
		"open offers":            `SELECT count(*) FROM transfer_offers WHERE igloo_id = $1 AND status <> 'accepted'`,
	} {
		if n := f.count(t, sql, id); n != 0 {
			t.Errorf("%d %s left (job %s, run %s)", n, what, job, run)
		}
	}
	if n := f.count(t, `SELECT count(*) FROM igloo_events WHERE igloo_id = $1 AND kind IN ('settings.edited', 'setup.step_ended')`, id); n != 2 {
		t.Errorf("%d of the 2 events about the igloo itself are left", n)
	}
	c, _ := f.fake.Container(int(ig.Vmid.Int32))
	if len(c.Snapshots) != 2 || c.Status != "stopped" {
		t.Errorf("the container is %s with %v", c.Status, c.Snapshots)
	}
	if !strings.Contains(c.Config.Get("description"), "rita@firm.example") || !strings.Contains(c.Config.Get("tags"), tagOf(ig.OwnerID)) || strings.Contains(c.Config.Get("tags"), "owner-"+f.owner[:8]) {
		t.Errorf("the container's labels: %q, %q", c.Config.Get("description"), c.Config.Get("tags"))
	}

	// Both sides have a record, and hear of it.
	for action, owner := range map[string]string{"igloo.transfer_offer": f.owner, "igloo.transfer_out": f.owner, "igloo.transfer_in": to.ID} {
		if n := f.count(t, `SELECT count(*) FROM audit_events WHERE action = $1 AND target_id = $2 AND details_json->>'owner' = $3`, action, id.String(), owner); n != 1 {
			t.Errorf("%d %s records for %s", n, action, owner)
		}
	}
	if got := f.toldTo(t, to.ID); len(got) != 2 || got[0] != ig.Name+" is yours now" {
		t.Errorf("the new owner was told %q", got)
	}
	if got := f.toldTo(t, f.owner); !slices.Equal(got, []string{ig.Name + " now belongs to Rita"}) {
		t.Errorf("the previous owner was told %q", got)
	}
	if _, err := f.AcceptOffer(ctx, o, to, noJobs, as(to.ID)); !errors.Is(err, ErrNoOffer) {
		t.Errorf("accepting twice = %v", err)
	}

	// The new owner starts it as theirs.
	f.actions.Wait()
	if _, err := f.Start(ctx, id.String(), as(to.ID)); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Errorf("the new owner's start left it %s (%s)", status, reason)
	}
}

func TestIgloosAreHandedOverFromEveryStoppedState(t *testing.T) {
	for status, want := range map[string]struct {
		after  string
		points int
	}{"stopped": {"saved", 2}, "saved": {"saved", 1}} {
		f := newFixture(t, 20000, 20099)
		id := f.built(t, &dialled{})
		if _, err := f.Stop(t.Context(), id.String(), as(f.owner)); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
		f.exec(t, `UPDATE igloos SET status = $2, saved_at = CASE WHEN $2 = 'saved' THEN now() END WHERE id = $1`, id, status)
		o, to := f.offered(t, id)
		ig := f.accepted(t, o, to)
		if c, _ := f.fake.Container(int(ig.Vmid.Int32)); ig.Status != want.after || ig.OwnerID.String() != to.ID || len(c.Snapshots) != want.points {
			t.Errorf("one that was %s is %s (%s) with %v", status, ig.Status, ig.Error, c.Snapshots)
		}
	}
	f := newFixture(t, 20000, 20099)
	id := f.archived(t, &dialled{})
	o, to := f.offered(t, id)
	// Its owner asked for it back, and it waits for room.
	f.exec(t, `UPDATE igloos SET wait_action = 'resume', wait_since = now(), wait_until = now() + interval '1 hour', wait_reason = 'The team is full.' WHERE id = $1`, id)
	if ig := f.accepted(t, o, to); ig.Status != "archived" || ig.OwnerID.String() != to.ID || ig.WaitAction.Valid {
		t.Errorf("an archived one is %s, of %s, and waits to %s", ig.Status, ig.OwnerID, ig.WaitAction.String)
	}
}

func TestARecipientNeedsRoomForTheIgloo(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	o, to := f.offered(t, id)
	ig := f.get(t, id)

	// They have one of that name and one of the next.
	for _, name := range []string{ig.Name, ig.Name + "-2"} {
		f.exec(t, `UPDATE igloos SET owner_id = $2, name = $3 WHERE id = $1`, f.igloo(t, "other-"+name, "stopped", 0, 0), to.ID, name)
	}
	if name, err := f.CanTake(ctx, ig, to); err != nil || name != ig.Name+"-3" {
		t.Errorf("it would be called %q, %v", name, err)
	}
	if now := f.get(t, id); now.OwnerID != ig.OwnerID || now.Name != ig.Name {
		t.Fatalf("looking gave it to %s as %s", now.OwnerID, now.Name)
	}

	to.MaxIgloos = 2
	if _, err := f.AcceptOffer(ctx, o, to, noJobs, as(to.ID)); refusedAs(err) != "igloo_limit" {
		t.Errorf("with no room for a third = %v", err)
	}
	to.MaxIgloos = 3

	// The group it is billed to has a pool, which it does not fit.
	var group string
	if err := f.pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Quant') RETURNING id::text`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO group_quotas (group_id, total_disk_gb) VALUES ($1, 1)`, group)
	billed := to
	billed.BillingGroup = group
	if _, err := f.CanTake(ctx, ig, billed); refusedAs(err) != "team_full" {
		t.Errorf("beyond the pool = %v", err)
	}

	// Its settings changed since they were worked out.
	stale := to
	stale.Was = []byte(`{}`)
	if _, err := f.CanTake(ctx, ig, stale); refusedAs(err) != "changed" {
		t.Errorf("from old settings = %v", err)
	}
	f.exec(t, `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, to.ID)
	if _, err := f.AcceptOffer(ctx, o, to, noJobs, as(to.ID)); refusedAs(err) != "not_active" {
		t.Errorf("someone suspended = %v", err)
	}
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Errorf("refusals left it %s", status)
	}
}

// whileSaved is a Proxmox that lets something happen before each save point.
type whileSaved struct {
	*proxmox.Fake
	happens func()
}

func (w whileSaved) Snapshot(ctx context.Context, node string, vmid int, name, note string) (string, error) {
	w.happens()
	return w.Fake.Snapshot(ctx, node, vmid, name, note)
}

func TestAnIglooHeldWhileItIsHandedOverStays(t *testing.T) {
	for _, hold := range []string{"legal_hold = true", "network_cut_at = now()"} {
		f := newFixture(t, 20000, 20099)
		id := f.built(t, &dialled{})
		o, to := f.offered(t, id)
		f.pve = whileSaved{f.fake, func() { f.exec(t, "UPDATE igloos SET "+hold+" WHERE id = $1", id) }} //nolint:gosec // the cases above
		if ig := f.accepted(t, o, to); ig.OwnerID.String() != f.owner || ig.Status != "stopped" {
			t.Errorf("with %s it is %s, of %s", hold, ig.Status, ig.OwnerID)
		}
	}
}

func TestAFailedHandOverLeavesTheIglooWithItsOwner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	o, to := f.offered(t, id)
	ig := f.get(t, id)

	// Another igloo of theirs takes the last place while it is being saved.
	to.MaxIgloos = 1
	f.pve = whileSaved{f.fake, func() {
		f.exec(t, `UPDATE igloos SET owner_id = $2 WHERE id = $1`, f.igloo(t, "quick", "stopped", 0, 0), to.ID)
	}}
	f.EndSites = func(context.Context, pgtype.UUID, string) error {
		t.Error("its sites were taken offline")
		return nil
	}
	if _, err := f.AcceptOffer(ctx, o, to, noJobs, as(to.ID)); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	now := f.get(t, id)
	if now.OwnerID != ig.OwnerID || now.Status != "stopped" || now.Name != ig.Name {
		t.Fatalf("it is %s (%s), of %s", now.Status, now.Error, now.OwnerID)
	}
	again, err := f.Offer(ctx, o.TransferOffer.ID.String())
	if err != nil || again.TransferOffer.Status != "open" || !strings.Contains(again.TransferOffer.Problem, "as many igloos as they may") {
		t.Errorf("the offer is %+v, %v", again.TransferOffer, err)
	}
	if got := f.toldTo(t, to.ID); len(got) != 2 || got[0] != "The igloo "+ig.Name+" was not handed over" {
		t.Errorf("the recipient was told %q", got)
	}

	// It can be accepted again once there is room.
	f.later(time.Second) // for the save point's name
	to.MaxIgloos, f.EndSites, f.pve = 3, nil, f.fake
	if ig := f.accepted(t, o, to); ig.OwnerID.String() != to.ID || ig.Status != "saved" {
		t.Errorf("accepted again it is %s (%s), of %s", ig.Status, ig.Error, ig.OwnerID)
	}
}

func TestAnOfferIsDeclinedOrWithdrawnOnce(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	o, to := f.offered(t, id)
	if _, err := f.OfferTransfer(ctx, f.get(t, id), to, "", as(f.owner)); refusedAs(err) != "offered" {
		t.Errorf("a second offer = %v", err)
	}
	for _, user := range []string{f.owner, to.ID} {
		if all, err := f.OffersOf(ctx, user); err != nil || len(all) != 1 {
			t.Errorf("%s has %d offers, %v", user, len(all), err)
		}
	}
	if err := f.DeclineOffer(ctx, o, as(to.ID)); err != nil {
		t.Fatal(err)
	}
	if err := f.WithdrawOffer(ctx, o, as(f.owner)); !errors.Is(err, ErrNoOffer) {
		t.Errorf("withdrawing a declined one = %v", err)
	}
	if got := f.toldTo(t, f.owner); !slices.Equal(got, []string{"Rita declined the igloo " + o.IglooName}) {
		t.Errorf("the owner was told %q", got)
	}

	// An admin's offer: the owner hears of it, and may take it back.
	admin := f.person(t, "Ada")
	o, err := f.OfferTransfer(ctx, f.get(t, id), to, "Olga has left the team.", as(admin))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.toldTo(t, f.owner); len(got) != 2 || got[0] != "Ada offered your igloo "+o.IglooName+" to Rita" {
		t.Errorf("the owner was told %q", got)
	}
	if err := f.WithdrawOffer(ctx, o, as(admin)); err != nil {
		t.Fatal(err)
	}
	if on, err := f.OfferOn(ctx, id); err != nil || on != nil {
		t.Errorf("the igloo is still offered: %+v, %v", on, err)
	}
	if _, err := f.AcceptOffer(ctx, o, to, noJobs, as(to.ID)); !errors.Is(err, ErrNoOffer) {
		t.Errorf("accepting a withdrawn one = %v", err)
	}
	if status, _ := f.statusOf(t, id); status != "running" || f.audits(t, "igloo.transfer_decline", audit.Success) != 1 || f.audits(t, "igloo.transfer_withdraw", audit.Success) != 1 {
		t.Errorf("it is %s, or the records are missing", status)
	}
}

// A deletion locks the igloo and then its offer. Whatever ends the offer beside
// it waits for the igloo first, so neither of the two fails in a deadlock.
func TestOffersEndBesideADeletion(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	for name, c := range map[string]struct {
		end  func(context.Context, Offer) error
		want error
	}{
		"in time": {end: func(ctx context.Context, _ Offer) error { return f.EndOffers(ctx) }},
		"by hand": {end: func(ctx context.Context, o Offer) error { return f.WithdrawOffer(ctx, o, as(f.owner)) }, want: ErrNoOffer},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			id := f.igloo(t, strings.ReplaceAll(name, " ", "-"), "stopped", 0, 0)
			f.Notices = notify.New(f.pool)
			o, err := f.OfferTransfer(ctx, f.get(t, id), f.takes(t, id, f.person(t, name)), "", as(f.owner))
			if err != nil {
				t.Fatal(err)
			}
			f.exec(t, `UPDATE transfer_offers SET expires_at = $1 WHERE igloo_id = $2`, f.Now(), id)
			deletion, err := f.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = deletion.Rollback(context.WithoutCancel(ctx)) }()
			if _, err := deletion.Exec(ctx, `SELECT 1 FROM igloos WHERE id = $1 FOR UPDATE`, id); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- c.end(ctx, o) }()
			for waiting, until := false, time.Now().Add(10*time.Second); !waiting; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(until) {
					t.Fatal("it does not wait for the igloo")
				}
				if err := f.pool.QueryRow(ctx, `SELECT count(*) > 0 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := deletion.Exec(ctx, `DELETE FROM igloos WHERE id = $1`, id); err != nil {
				t.Errorf("the deletion = %v", err)
			}
			if err := deletion.Commit(ctx); err != nil {
				t.Errorf("the deletion = %v", err)
			}
			if err := <-done; !errors.Is(err, c.want) {
				t.Errorf("ending the offer = %v, want %v", err, c.want)
			}
		})
	}
}

func TestOffersEnd(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	open := func() int { return f.count(t, `SELECT count(*) FROM transfer_offers WHERE status = 'open'`) }
	_, to := f.offered(t, id)
	if err := f.EndOffers(ctx); err != nil || open() != 1 {
		t.Fatalf("a new offer ended: %v", err)
	}
	f.later(OfferFor + time.Minute)
	if err := f.EndOffers(ctx); err != nil || open() != 0 {
		t.Fatalf("an old offer is open: %v", err)
	}
	if got := f.toldTo(t, f.owner); len(got) != 1 || !strings.HasSuffix(got[0], " ended") || f.audits(t, "igloo.transfer_expire", audit.Success) != 1 {
		t.Errorf("the owner was told %q", got)
	}

	// One to someone who was suspended ends at once.
	if _, err := f.OfferTransfer(ctx, f.get(t, id), to, "", as(f.owner)); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, to.ID)
	if err := f.EndOffers(ctx); err != nil || open() != 0 {
		t.Errorf("an offer to someone suspended is open: %v", err)
	}
	f.later(offersKept + time.Hour)
	if err := f.EndOffers(ctx); err != nil || f.count(t, `SELECT count(*) FROM transfer_offers`) != 0 {
		t.Errorf("old offers are kept: %v", err)
	}
}

func TestSomeIgloosCanNotBeTransferred(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	if err := f.Transferable(ctx, f.get(t, id)); err != nil {
		t.Fatalf("a running one = %v", err)
	}
	for set, want := range map[string]string{
		`practice = true, practice_tutorial = 'x'`:     "practice",
		`quarantine_json = '{"reason": "mining"}'`:     "kept",
		`network_cut_at = now()`:                       "kept",
		`legal_hold = true`:                            "kept",
		`status = 'starting'`:                          "busy: starting",
		`status = 'error', error = 'the disk is full'`: "busy: error",
	} {
		f.exec(t, `UPDATE igloos SET `+set+` WHERE id = $1`, id) //nolint:gosec // the cases above
		if got := refusedAs(f.Transferable(ctx, f.get(t, id))); got != want {
			t.Errorf("one with %s = %q", set, got)
		}
		f.exec(t, `UPDATE igloos SET practice = false, practice_tutorial = NULL, quarantine_json = '{}', network_cut_at = NULL, legal_hold = false, status = 'running', error = '' WHERE id = $1`, id)
	}

	// A copy is being made from it.
	n := f.asked(t, id, "", false)
	if _, err := f.Create(ctx, as(f.owner), n); err != nil {
		t.Fatal(err)
	}
	if got := refusedAs(f.Transferable(ctx, f.get(t, id))); got != "in_use" {
		t.Errorf("one that a copy waits for = %q", got)
	}
}

func TestTheNewOwnersEditorSettingsReplaceTheOldOnes(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = synced
	f.saved(t, agentapi.EditorSettings{Files: fontSize(12)})
	d := &dialled{}
	id := f.built(t, d)
	f.tended(t)
	o, to := f.offered(t, id)
	f.accepted(t, o, to)
	p, err := store.New(f.pool).IglooPersonal(t.Context(), id)
	if err != nil || p.FilesDue || p.ExtensionsDue || p.DotfilesDue || p.SavedHash.String != "" {
		t.Errorf("with none of their own: %+v, %v", p, err)
	}
}

// The warnings of the archive went to the owner before, so the new one gets
// their own, and three days with it (spec §12.8, §25.2).
func TestTheNewOwnerIsWarnedBeforeAnArchiveIsDeleted(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id := f.archived(t, &dialled{})
	f.exec(t, "UPDATE igloos SET archived_at = date_trunc('second', now()) - interval '91 days', status_at = now() - interval '2 days' WHERE id = $1", id)
	f.tend(t)
	f.warnedAgo(t, id, 73*time.Hour) // the retention and the three days are over
	o, to := f.offered(t, id)
	f.accepted(t, o, to)
	f.tend(t)
	told := func() int {
		return f.count(t, `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'igloo.archive'`, to.ID)
	}
	if !f.exists(t, id) || told() != 1 {
		t.Fatalf("after the transfer: there %t, %d warnings to the new owner", f.exists(t, id), told())
	}
	f.warnedAgo(t, id, 73*time.Hour)
	f.tend(t)
	if f.exists(t, id) {
		t.Error("it stays after the new owner's three days")
	}
}
