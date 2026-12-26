package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/ops"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// TestFreezeUserHoldsOnePersonOnce: the rule action keeps a person from
// starting igloos, says so in the audit log, and adds nothing the second time.
func TestFreezeUserHoldsOnePersonOnce(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse("test:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")
	if err != nil {
		t.Fatal(err)
	}
	controls, log := ops.New(pool), audit.New(pool, keys)
	controls.Audit = log
	const ana, bob = "0b2d3c1a-0000-4000-8000-00000000000a", "0b2d3c1a-0000-4000-8000-00000000000b"
	for range 2 {
		if err := freezeUser(ctx, controls, ana, "The anomaly rule X fired."); err != nil {
			t.Fatal(err)
		}
	}
	all, err := controls.Freezes(ctx)
	if err != nil || len(all) != 1 || all[0].Scope != ops.ScopeUsers || strings.Contains(all[0].Message, "rule") || all[0].Reason != "The anomaly rule X fired." {
		t.Fatalf("freezes %+v, %v", all, err)
	}
	for person, want := range map[string]bool{ana: true, bob: false} {
		var id pgtype.UUID
		if err := id.Scan(person); err != nil {
			t.Fatal(err)
		}
		if held, err := controls.Frozen(ctx, id, "base"); err != nil || (held != "") != want {
			t.Errorf("%s: %q, %v", person, held, err)
		}
	}
	if got, err := log.Find(ctx, audit.Filter{ActionPrefix: "ops.freeze"}, 0, 10); err != nil || len(got) != 1 || got[0].TargetID != all[0].ID {
		t.Errorf("audit %+v, %v", got, err)
	}
}

func TestLoadConfigChecksSecretsAndTheGeoIPFile(t *testing.T) {
	junk := filepath.Join(t.TempDir(), "country.mmdb")
	if err := os.WriteFile(junk, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, key, value string
		problem          bool
	}{
		{"no secret", "IGLU_ALERT_WEBHOOK_SECRET", "", false},
		{"a short secret", "IGLU_ALERT_WEBHOOK_SECRET", "hunter2", true},
		{"a long secret", "IGLU_ALERT_WEBHOOK_SECRET", strings.Repeat("x", 32), false},
		{"no collaboration key", "IGLU_COLLAB_KEY", "", false},
		{"a short collaboration key", "IGLU_COLLAB_KEY", "hunter2", true},
		{"a missing file", "GEOIP_DATABASE_FILE", junk + ".gone", true},
		{"another kind of file", "GEOIP_DATABASE_FILE", junk, true},
	} {
		env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_MOCK": "1", tc.key: tc.value}
		if _, problems := loadConfig(false, func(k string) string { return env[k] }); (len(problems) > 0) != tc.problem || tc.problem && !strings.Contains(problems[0], tc.key) {
			t.Errorf("%s: problems %q", tc.name, problems)
		}
	}
}

type oneIgloo struct {
	status string
	parked bool
}

func (o *oneIgloo) Get(context.Context, string) (ig igloos.Igloo, err error) {
	ig.Status = o.status
	return ig, nil
}

func (o *oneIgloo) Park(context.Context, string, string) (igloos.Igloo, error) {
	o.parked = true
	return igloos.Igloo{}, nil
}

// A rule's stop is done when the igloo does not run any more, and not while
// an autosave, which ends with it running, is under way.
func TestARulesStop(t *testing.T) {
	for _, status := range []string{"queued", "creating", "starting", "running", "saving", "moving", "stopped", "saved", "archived", "quarantined"} {
		o := &oneIgloo{status: status}
		err := saveAndStop(t.Context(), o, "igloo", "why")
		later := slices.Contains([]string{"creating", "starting", "saving", "moving"}, status)
		if errors.Is(err, alerts.ErrLater) != later || !later && err != nil || o.parked != (status == "running") {
			t.Errorf("%s: %v, parked %v", status, err, o.parked)
		}
	}
}
