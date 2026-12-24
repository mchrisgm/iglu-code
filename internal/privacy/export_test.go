package privacy

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

// record gives a person an OpenID Connect account, and the record of it that
// the provider sent over SCIM, in a group.
func record(t *testing.T, pool *pgxpool.Pool, user, name string, active bool) {
	t.Helper()
	row(t, pool, `INSERT INTO identities (provider, subject, user_id, login) VALUES ('oidc', 'https://login.example ' || $2, $1, $2) RETURNING login`, user, name)
	id := row(t, pool, `INSERT INTO scim_people (subject, user_name, external_id, active, created_at, changed_at) VALUES ('https://login.example ' || $1, $1, 'ext-' || $1, $2, now(), now()) RETURNING id::text`, name, active)
	group := row(t, pool, `INSERT INTO scim_groups (display_name, created_at, changed_at) VALUES ('Everyone', now(), now()) RETURNING id::text`)
	row(t, pool, `INSERT INTO scim_group_members (group_id, person_id) VALUES ($1, $2) RETURNING group_id::text`, group, id)
}

func TestAnExportHoldsThePersonsRecordsAndAuditEvents(t *testing.T) {
	pool, log := privacyDB(t)
	svc := New(pool, log, defaults{})
	ctx := context.Background()
	ana := row(t, pool, `INSERT INTO users (display_name, email) VALUES ('Ana <b>Ames</b>', 'ana@firm.example') RETURNING id::text`)
	bob := row(t, pool, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	record(t, pool, ana, "ana", true)
	record(t, pool, bob, "bob", true)
	group := row(t, pool, `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`)
	row(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2) RETURNING user_id::text`, group, ana)
	p := row(t, pool, `INSERT INTO projects (name, slug, owner_id) VALUES ('Bob''s project', 'bobs', $1) RETURNING id::text`, bob)
	row(t, pool, `INSERT INTO project_members (project_id, user_id) VALUES ($1, $2) RETURNING user_id::text`, p, ana)
	row(t, pool, `INSERT INTO tutorial_progress (user_id, tutorial_id, version, score) VALUES ($1, 'welcome', 1, 90) RETURNING tutorial_id`, ana)
	row(t, pool, `INSERT INTO search_pins (user_id, object_type, object_id) VALUES ($1, 'igloo', 'risk') RETURNING object_id`, ana)
	row(t, pool, `INSERT INTO notifications (user_id, kind, title) VALUES ($1, 'x.y', 'Hello Ana'), ($2, 'x.y', 'Hello Bob') RETURNING id::text`, ana, bob)
	row(t, pool, `INSERT INTO pending_users (email_normalised, display_name, status, claimed_user_id, claimed_at) VALUES ('ana@firm.example', 'Ana', 'claimed', $1, now()) RETURNING id::text`, ana)
	row(t, pool, `INSERT INTO personal_secrets (id, user_id, name, value_enc, delivery) VALUES (gen_random_uuid(), $1, 'API_KEY', 'sealed', 'env') RETURNING id::text`, ana)
	row(t, pool, `INSERT INTO user_settings_sync (id, user_id, files_enc, extensions_json, hash, updated_at) VALUES (gen_random_uuid(), $1, 'sealed', '["vscodevim.vim"]', '', now()) RETURNING id::text`, ana)
	row(t, pool, `INSERT INTO user_dotfiles (user_id, provider, repo, script, updated_at) VALUES ($1, 'github', 'ana/dotfiles', 'install.sh', now()) RETURNING repo`, ana)
	barrier := row(t, pool, `INSERT INTO barriers (name, mode, owner_id) VALUES ('Research wall', 'block', $1) RETURNING id::text`, bob)
	row(t, pool, `INSERT INTO barrier_crossings (barrier_id, user_id, counterpart_json, reason, days, approved_by) VALUES ($1, $2, '{}', 'Joint work', 5, $3) RETURNING id::text`, barrier, bob, ana)
	igloo := row(t, pool, `INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'quant', 'saved') RETURNING id::text`, ana)
	row(t, pool, `INSERT INTO transfer_offers (igloo_id, from_user_id, to_user_id, offered_by, message, expires_at) VALUES ($1, $2, $3, $2, 'Yours from Monday', now()) RETURNING id::text`, igloo, ana, bob)
	row(t, pool, `INSERT INTO igloo_exports (igloo_name, owner_id, exported_by, reason, made_of, storage, node) VALUES ('quant', $1, $2, 'She leaves in May', '{}', 'exports', 'n1') RETURNING id::text`, ana, bob)
	row(t, pool, `INSERT INTO templates (id, version, name, flavour, vmid, scope, owner_group_id, author_id, based_on_template_id, based_on_version, version_note) VALUES ('team-q', '1', 'quant-base', 'base', 900, 'team', $1, $2, 'base', '1', 'With QuantLib') RETURNING id`, group, ana)
	asked := row(t, pool, `INSERT INTO template_publishes (requested_by, igloo_name, template_id, next_version, name, keep_work, based_on_template_id, based_on_version, mode) VALUES ($1, 'quant', 'team-x', false, 'next-one', false, 'base', '1', 'auto') RETURNING id::text`, ana)
	row(t, pool, `INSERT INTO template_publish_groups (publish_id, group_id, decision, decided_by, reason) VALUES ($1, $2, 'approved', $3, 'Looks clean') RETURNING publish_id::text`, asked, group, ana)
	job := row(t, pool, `INSERT INTO jobs (igloo_id, owner_id, name, type, argv_json, workdir, timeout_minutes) VALUES ($1, $2, 'Nightly', 'run_now', '["make","nav"]', '/home/dev/work', 5) RETURNING id::text`, igloo, ana)
	row(t, pool, `INSERT INTO job_runs (job_id, igloo_id, owner_id, trigger, status, ended_at, igloo_was) VALUES ($1, $2, $3, 'manual', 'failed', now(), 'saved') RETURNING id::text`, job, igloo, ana)
	if err := log.Write(ctx,
		audit.Event{Actor: audit.Actor{UserID: ana, Display: "Ana"}, Action: "igloo.create", Outcome: audit.Success},
		audit.Event{Actor: audit.Actor{UserID: bob, Display: "Bob"}, Action: "user.suspend", TargetType: "user", TargetID: ana, Outcome: audit.Success},
		audit.Event{Actor: audit.Actor{UserID: bob, Display: "Bob"}, Action: "igloo.create", Outcome: audit.Success},
		audit.Event{Actor: audit.Actor{UserID: bob, Display: "Bob"}, Action: "command_audit.read", TargetType: "user", TargetID: ana, Outcome: audit.Success, Details: map[string]any{"reason": "Case 42"}},
		audit.Event{Actor: audit.Actor{UserID: ana, Display: "Ana"}, Action: "command_audit.read", TargetType: "user", TargetID: bob, Outcome: audit.Success},
		audit.Event{Actor: audit.Actor{UserID: bob, Display: "Bob"}, Action: "session_recording.list", TargetType: "user", TargetID: ana, Outcome: audit.Success, Details: map[string]any{"reason": "Case 42"}},
	); err != nil {
		t.Fatal(err)
	}

	x, err := svc.Collect(ctx, ana, false)
	if err != nil {
		t.Fatal(err)
	}
	did := func(x Export) (all []string) {
		for _, e := range x.AuditEvents {
			all = append(all, e.Actor+" "+e.Action)
		}
		return all
	}
	if got := did(x); !slices.Equal(got, []string{"Ana igloo.create", "Bob user.suspend", "Bob command_audit.read", "Ana command_audit.read", "Bob session_recording.list"}) {
		t.Errorf("audit events = %v, want Ana's own and those about her", got)
	}
	if !strings.Contains(string(x.Sections["groups"]), "Quants") || strings.Contains(string(x.Sections["notifications"]), "Bob") {
		t.Errorf("sections = %s / %s", x.Sections["groups"], x.Sections["notifications"])
	}
	if !strings.Contains(string(x.Sections["tutorials"]), `"score": 90`) || string(x.Sections["onboarding"]) != "null" || !strings.Contains(string(x.Sections["search"]), `"risk"`) {
		t.Errorf("learning sections = %s / %s / %s", x.Sections["tutorials"], x.Sections["onboarding"], x.Sections["search"])
	}
	if !strings.Contains(string(x.Sections["projects"]), `"owner": false`) {
		t.Errorf("projects = %s, want Bob's project with Ana as a collaborator", x.Sections["projects"])
	}
	for section, want := range map[string]string{"invitation": "ana@firm.example", "personal_secrets": "API_KEY", "editor_settings": "vscodevim.vim", "dotfiles": "ana/dotfiles", "jobs": `["make", "nav"]`, "job_runs": `"job": "Nightly"`, "transfer_offers": "Yours from Monday", "igloo_exports": "She leaves in May", "team_templates": "With QuantLib", "template_requests": "next-one", "template_decisions": "Looks clean", "barrier_crossings": `"decided_by_them": true`} {
		if !strings.Contains(string(x.Sections[section]), want) {
			t.Errorf("%s = %s, want %s", section, x.Sections[section], want)
		}
	}
	if got := string(x.Sections["directory_records"]); !strings.Contains(got, `"ext-ana"`) || !strings.Contains(got, `"Everyone"`) || strings.Contains(got, "bob") {
		t.Errorf("directory records = %s", got)
	}
	for section, raw := range x.Sections {
		if !slices.Contains(sectionOrder, section) {
			t.Errorf("the summary leaves out %s", section)
		}
		if strings.Contains(string(raw), "7365616c6564") { // "sealed" as bytea shows it
			t.Errorf("%s holds a secret's value", section)
		}
	}
	if !strings.Contains(x.NotIncluded[CommandEvents], "co-approval") {
		t.Errorf("not included = %v", x.NotIncluded)
	}
	own, _ := svc.Collect(ctx, ana, true)
	if !strings.Contains(own.NotIncluded[CommandEvents], "never") {
		t.Errorf("own download: %v", own.NotIncluded)
	}
	// A read's reason may name an investigation.
	if got := did(own); !slices.Equal(got, []string{"Ana igloo.create", "Bob user.suspend", "Ana command_audit.read"}) || !strings.Contains(own.NotIncluded["command_audit"], "command auditor") {
		t.Errorf("own audit events = %v, not included = %v", got, own.NotIncluded)
	}
	x.IncludeCommands(json.RawMessage(`[{"command":"make"}]`), "commands typed before May")
	if !strings.Contains(string(x.Sections[CommandEvents]), "make") || x.NotIncluded[CommandEvents] != "commands typed before May" {
		t.Errorf("with commands: %s, not included = %v", x.Sections[CommandEvents], x.NotIncluded)
	}
	if x.IncludeCommands(json.RawMessage(`[]`), ""); x.NotIncluded[CommandEvents] != "" {
		t.Errorf("with all commands: not included = %v", x.NotIncluded)
	}
	if !strings.Contains(x.NotIncluded[SessionRecordings], "co-approval") || !strings.Contains(own.NotIncluded[SessionRecordings], "never") {
		t.Errorf("recordings: %q, and in her own download %q", x.NotIncluded[SessionRecordings], own.NotIncluded[SessionRecordings])
	}
	recording := filepath.Join(t.TempDir(), "r")
	if err := os.WriteFile(recording, []byte("4.sync,1.0;"), 0o600); err != nil {
		t.Fatal(err)
	}
	x.IncludeRecordings(json.RawMessage(`[{"igloo":"win"}]`), map[string]string{"session_recordings/1.guac": recording}, "one did not fit")
	if !strings.Contains(string(x.Sections[SessionRecordings]), "win") || x.NotIncluded[SessionRecordings] != "one did not fit" {
		t.Errorf("with recordings: %s, not included = %v", x.Sections[SessionRecordings], x.NotIncluded)
	}
	if _, err := svc.Collect(ctx, "00000000-0000-0000-0000-000000000009", false); !errors.Is(err, ErrNoPerson) {
		t.Errorf("unknown person: %v", err)
	}

	var buf bytes.Buffer
	if err := WriteZip(&buf, x); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil || len(z.File) != 3 {
		t.Fatalf("zip: %v, %d files", err, len(z.File))
	}
	read := func(i int) string {
		f, _ := z.File[i].Open()
		b, _ := io.ReadAll(f)
		return string(b)
	}
	var back Export
	if err := json.Unmarshal([]byte(read(0)), &back); err != nil || back.Subject != ana {
		t.Errorf("export.json: %v %q", err, back.Subject)
	}
	if got := read(2); z.File[2].Name != "session_recordings/1.guac" || got != "4.sync,1.0;" {
		t.Errorf("the recording is %s: %q", z.File[2].Name, got)
	}
	html := read(1)
	if !strings.Contains(html, "Quants") || strings.Contains(html, "<b>Ames</b>") || !strings.Contains(html, "&lt;b&gt;Ames") {
		t.Errorf("summary.html does not show the data escaped:\n%s", html)
	}
}
