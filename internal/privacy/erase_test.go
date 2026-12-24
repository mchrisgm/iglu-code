package privacy

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

func TestAnErasureWaitsForBlockersDeletesIgloosAndWritesACertificate(t *testing.T) {
	pool, log := privacyDB(t)
	ctx := context.Background()
	ana := row(t, pool, `INSERT INTO users (display_name, status, suspended_reason, suspended_at) VALUES ('Ana', 'suspended', 'manual', now()) RETURNING id::text`)
	officer := row(t, pool, `INSERT INTO users (display_name) VALUES ('Olga') RETURNING id::text`)
	// The account Ana had before, merged into this one, names them in the audit log too.
	before := row(t, pool, `INSERT INTO users (display_name, email, status, suspended_reason, suspended_at, merged_into) VALUES ('Ana B', 'ana@home.example', 'suspended', 'merged', now(), $1) RETURNING id::text`, ana)
	if err := log.Write(ctx, audit.Event{Actor: audit.Actor{UserID: before, Display: "Ana B"}, Action: "igloo.stop", Outcome: audit.Success}); err != nil {
		t.Fatal(err)
	}
	record(t, pool, ana, "ana", true)
	record(t, pool, officer, "olga", true)
	igloo := row(t, pool, `INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'work', 'running') RETURNING id::text`, ana)
	row(t, pool, `INSERT INTO pending_users (email_normalised, display_name, status, claimed_user_id, claimed_at) VALUES ('ana@firm.example', 'Ana', 'claimed', $1, now()) RETURNING id::text`, ana)
	if err := log.Write(ctx, audit.Event{Actor: audit.Actor{UserID: ana, Display: "Ana"}, Action: "igloo.create", Outcome: audit.Success}); err != nil {
		t.Fatal(err)
	}
	svc := New(pool, log, defaults{})
	var deleted []string
	svc.DeleteIgloo = func(ctx context.Context, id string, _ audit.Event) error {
		deleted = append(deleted, id)
		_, err := pool.Exec(ctx, `DELETE FROM igloos WHERE id = $1`, id)
		return err
	}

	var blocked *Blocked
	if _, err := svc.Erase(ctx, officer, ana); !errors.As(err, &blocked) || len(blocked.Blockers) != 1 || blocked.Blockers[0].Code != "active_igloo" {
		t.Fatalf("a running igloo: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE igloos SET status = 'stopped'`); err != nil {
		t.Fatal(err)
	}
	e, err := svc.Erase(ctx, officer, ana)
	if err != nil || e.FinishedAt != nil || e.IgloosLeft != 1 || len(deleted) != 1 || deleted[0] != igloo {
		t.Fatalf("first pass = %+v, %v, deleted %v", e, err, deleted)
	}
	if err := svc.FinishErasures(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM users WHERE id IN ($1, $2)`, ana, before); n != 0 {
		t.Error("the person, or the account merged into theirs, is still there")
	}
	if n := count(t, pool, `SELECT count(*) FROM pending_users`); n != 0 {
		t.Error("the invitation that names the person is still there")
	}
	if got := row(t, pool, `SELECT string_agg(user_name, ' ') FROM scim_people`); got != "olga" {
		t.Errorf("directory records left = %q", got)
	}
	done, err := svc.Erase(ctx, officer, ana)
	if err != nil || done.FinishedAt == nil || !strings.Contains(string(done.Certificate), `"destroyed"`) {
		t.Fatalf("after finishing = %+v, %v", done, err)
	}
	certs, err := log.Find(ctx, audit.Filter{ActionPrefix: "privacy.erase", TargetID: ana}, 0, 10)
	if err != nil || len(certs) != 2 || certs[0].Action != "privacy.erase" || certs[1].Action != "privacy.erase.request" {
		t.Fatalf("events = %+v, %v", certs, err)
	}
	for _, id := range []string{ana, before} {
		old, err := log.Find(ctx, audit.Filter{Actor: id}, 0, 10)
		if err != nil || len(old) != 1 || !strings.HasPrefix(old[0].ActorName, "Former user #") {
			t.Errorf("Ana's own event after erasure = %+v, %v", old, err)
		}
	}
	if v, err := log.Verify(ctx); err != nil || v.BrokenAt != 0 {
		t.Errorf("chain after erasure: %+v %v", v, err)
	}
}

func TestAnErasureListsEveryBlocker(t *testing.T) {
	pool, log := privacyDB(t)
	ctx := context.Background()
	ana := row(t, pool, `INSERT INTO users (display_name) VALUES ('Ana') RETURNING id::text`)
	row(t, pool, `INSERT INTO igloos (owner_id, name, status, legal_hold) VALUES ($1, 'held', 'stopped', true) RETURNING id::text`, ana)
	row(t, pool, `INSERT INTO igloos (owner_id, name, status, quarantine_json) VALUES ($1, 'probe', 'quarantined', '{"by":"x"}') RETURNING id::text`, ana)
	g := row(t, pool, `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`)
	row(t, pool, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2) RETURNING group_id::text`, g, ana)
	row(t, pool, `INSERT INTO projects (name, slug, owner_id) VALUES ('Alpha', 'alpha', $1) RETURNING id::text`, ana)
	row(t, pool, `INSERT INTO alerts (rule_id, rule_name, severity, user_id, subject_key, subject_json, evidence_json, evidence_at, status, status_at, first_at, last_at) VALUES
		('a', 'Odd hours', 'low', $1, '', '{}', '{}', now(), 'acknowledged', now(), now(), now()), ('b', 'Closed', 'low', $1, '', '{}', '{}', now(), 'resolved', now(), now(), now()) RETURNING id::text`, ana)
	row(t, pool, `INSERT INTO igloo_exports (igloo_name, owner_id, reason, made_of, status, storage, node) VALUES
		('old', $1, 'x', '{}', 'ready', 'exports', 'n1'), ('never', $1, 'x', '{}', 'failed', 'exports', 'n1') RETURNING id::text`, ana)
	row(t, pool, `INSERT INTO template_publishes (requested_by, igloo_name, template_id, next_version, name, keep_work, based_on_template_id, based_on_version, mode, status, ended_at, template_vmid) VALUES
		($1, 'held', 'team-a', false, 'asked', false, 'base', '1', 'owner_approval', 'waiting', NULL, 900), ($1, 'held', 'team-b', false, 'failed', false, 'base', '1', 'auto', 'failed', now(), 901),
		($1, 'held', 'team-c', false, 'done', false, 'base', '1', 'auto', 'published', now(), 902), ($1, 'held', 'team-d', false, 'gone', false, 'base', '1', 'auto', 'denied', now(), NULL) RETURNING id::text`, ana)
	// She helped Ben with a desktop that was recorded, and handed him an igloo:
	// what was recorded there goes with her, and Ben's igloos are on hold.
	ben := row(t, pool, `INSERT INTO users (display_name) VALUES ('Ben') RETURNING id::text`)
	bens := row(t, pool, `INSERT INTO igloos (owner_id, name, status, legal_hold) VALUES ($1, 'desk', 'stopped', true) RETURNING id::text`, ben)
	row(t, pool, `INSERT INTO desktop_sessions (id, igloo_id, igloo_name, owner_id, user_id, started_at, file) VALUES
		(gen_random_uuid(), $1, 'desk', $2, $3, now(), '/r/1'), (gen_random_uuid(), $1, 'desk', $2, $3, now(), '/r/2') RETURNING id::text`, bens, ben, ana)
	row(t, pool, `INSERT INTO command_events (id, igloo_id, igloo_name, user_id, at, received_at, tty, cwd, exit_code, command) VALUES
		(gen_random_uuid(), $1, 'as it was', $2, now(), now(), '', '/', 0, 'ls') RETURNING id::text`, bens, ana)
	got, err := New(pool, log, defaults{}).Blockers(ctx, ana)
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, b := range got {
		if b.Message == "" {
			t.Errorf("%s has no message", b.Code)
		}
		codes = append(codes, b.Code+":"+b.Name)
	}
	if strings.Join(codes, ",") != "group_owner:Quants,held_record:as it was,held_record:desk,igloo_export:never,igloo_export:old,investigation:probe,legal_hold:held,open_alert:Odd hours,project_owner:Alpha,template_publish:asked,template_publish:failed" {
		t.Errorf("blockers = %v", codes)
	}
}
