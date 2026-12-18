package main

import (
	"context"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestABrokenChainAlertsAuditorsAndSecurityOnce(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := roles.Sync(ctx, pool); err != nil {
		t.Fatal(err)
	}
	person := func(name, role string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ($1) RETURNING id::text", name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO identities (provider, subject, user_id, login) VALUES ('microsoft', $1, $2, $1)", "oid-"+name, id); err != nil {
			t.Fatal(err)
		}
		if role != "" {
			if _, err := pool.Exec(ctx, `INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
				SELECT id, 'user', $2, '{"type":"global"}' FROM roles WHERE name = $1`, role, id); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	erin, sam, carol, dave := person("erin", "auditor"), person("sam", "security"), person("carol", "admin"), person("dave", "")
	notices := notify.New(pool)
	alertBrokenChain(roles.New(pool), notices)(ctx, 7)

	for who, want := range map[string]int{"erin": 1, "sam": 1, "carol": 1, "dave": 0} {
		id := map[string]string{"erin": erin, "sam": sam, "carol": carol, "dave": dave}[who]
		got, err := notices.List(ctx, id, "", 10)
		if err != nil || len(got) != want {
			t.Errorf("%s got %d alerts (%v), want %d", who, len(got), err, want)
		}
		if want == 1 && (got[0].Kind != notify.AuditChainBroken || got[0].Severity != "critical") {
			t.Errorf("%s got %+v", who, got[0])
		}
	}
}
