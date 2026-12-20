package igloos

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

func TestABlockedVersionIsSwitchedAtTheFirstStartAfterItsGracePeriod(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Notices = notify.New(f.pool)
	allowed := `{"python": ["3.12.*", "3.13.*"], "ruff": ["0.8.*"]}`
	e := ents{"runtimes.allowed": allowed}
	maps.Copy(e, generous)
	id, d, r := f.running(t, e)
	sum := strings.Repeat("c", 64)
	f.exec(t, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at, blocked_at) VALUES
		('python', '3.12.7', 'blocked', '`+sum+`', '`+sum+`', false, now(), now() - interval '13 days'),
		('python', '3.12.8', 'current', '`+sum+`', '`+sum+`', false, now(), NULL),
		('python', '3.13.1', 'supported', '`+sum+`', '`+sum+`', false, now(), NULL),
		('ruff', '0.8.4', 'current', '`+sum+`', '`+sum+`', false, now(), NULL)`)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || jsonb_build_object('runtimes.allowed', '`+allowed+`'::jsonb),
		runtimes_json = '{"python": {"version": "3.12.7", "source": "policy"}, "ruff": {"version": "0.8.4", "source": "policy"}}' WHERE id = $1`, id)
	f.exec(t, `INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES ($1, 'python', '3.12.7', 'policy'), ($1, 'ruff', '0.8.4', 'policy')`, id)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	restart := func() {
		t.Helper()
		for _, act := range []func(context.Context, string, audit.Event) (Igloo, error){f.Stop, f.Start} {
			if _, err := act(ctx, id.String(), by); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
		}
		if status, reason := f.statusOf(t, id); status != "running" {
			t.Fatalf("after the restart: %s (%s)", status, reason)
		}
	}

	// Within the grace period: the owner is told once, and a start changes nothing.
	for range 2 {
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var title string
	if err := f.pool.QueryRow(ctx, "SELECT string_agg(title, '; ') FROM notifications WHERE kind = $1", notify.IglooRuntimeBlocked).Scan(&title); err != nil ||
		!strings.HasPrefix(title, "python 3.12.7 in ") || strings.Contains(title, ";") {
		t.Errorf("blocked-version notices %q, %v", title, err)
	}
	restart()
	if len(d.runtimes) != 0 {
		t.Fatalf("switched within the grace period: %+v", d.runtimes)
	}

	// After it: a save point of the stopped disk, then 3.12.8 in its place.
	f.exec(t, `UPDATE runtimes SET blocked_at = now() - interval '15 days' WHERE version = '3.12.7'`)
	restart()
	want := agentapi.RuntimesRequest{
		Runtimes: []agentapi.Runtime{{Lang: "ruff", Version: "0.8.4", SHA256: sum}, {Lang: "python", Version: "3.12.8", SHA256: sum}},
		Defaults: map[string]string{"python": "3.12.8", "ruff": "0.8.4"},
		Remove:   []agentapi.Runtime{{Lang: "python", Version: "3.12.7"}},
	}
	if len(d.runtimes) != 1 || !reflect.DeepEqual(d.runtimes[0], want) {
		t.Fatalf("the agent was asked %+v,\nwant %+v", d.runtimes, want)
	}
	ig, _ := f.Get(ctx, id.String())
	if autos := f.autosaves(t, ig); len(autos) != 1 {
		t.Errorf("autosaves %v, want the one before the switch", autos)
	}
	rows, err := f.pool.Query(ctx, "SELECT lang || '@' || version || ' ' || source FROM igloo_runtimes WHERE igloo_id = $1 ORDER BY 1", id)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || !slices.Equal(got, []string{"python@3.12.8 policy", "ruff@0.8.4 policy"}) {
		t.Errorf("recorded %v, %v", got, err)
	}
	if !strings.Contains(string(ig.RuntimesJson), `"python": {"source": "policy", "version": "3.12.8"}`) {
		t.Errorf("chosen versions %s", ig.RuntimesJson)
	}
	if f.audits(t, "igloo.runtime.forced_switch", "success") != 1 {
		t.Error("the switch was not audited once")
	}
	var body string
	if err := f.pool.QueryRow(ctx, "SELECT body FROM notifications WHERE kind = $1 AND title LIKE 'Blocked%'", notify.IglooRuntimeBlocked).Scan(&body); err != nil ||
		!strings.HasPrefix(body, "python 3.12.7 was replaced by 3.12.8.") {
		t.Errorf("switch notice %q, %v", body, err)
	}

	// Done once: the next start has nothing to switch.
	restart()
	if len(d.runtimes) != 1 {
		t.Errorf("switched again: %+v", d.runtimes[1:])
	}
}
