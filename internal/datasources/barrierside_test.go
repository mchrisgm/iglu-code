package datasources

import (
	"context"
	"net/netip"
	"strings"
	"testing"
)

func TestABarrierSideNamesAGroup(t *testing.T) {
	ctx := context.Background()
	pool, person := accessDB(t)
	olga := person("olga", "")
	var research string
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Research') RETURNING id::text`).Scan(&research); err != nil {
		t.Fatal(err)
	}
	catalog := NewCatalog(pool, func() []netip.Prefix { return nil })
	draft := Draft{Name: "Trades", Type: "postgres", Environment: "uat", Classification: "internal", Owners: []string{olga},
		Config: Config{Host: "db.firm.example", Database: "t"}, AuthModes: []string{"user_password"}, Enabled: true}
	for _, bad := range []string{"research", "00000000-0000-0000-0000-000000000001"} {
		draft.BarrierSide = bad
		_, err := catalog.Create(ctx, "trades", draft)
		problem(t, err, "invalid", "barrier_side")
	}
	draft.BarrierSide = " " + strings.ToUpper(research) + " "
	src, err := catalog.Create(ctx, "trades", draft)
	if err != nil || src.BarrierSide != research {
		t.Fatalf("a group: %q %v", src.BarrierSide, err)
	}
	draft.BarrierSide = "Research"
	_, err = catalog.Change(ctx, "trades", src.Version, draft)
	problem(t, err, "invalid", "barrier_side")
	draft.BarrierSide = ""
	if src, err = catalog.Change(ctx, "trades", src.Version, draft); err != nil || src.BarrierSide != "" {
		t.Errorf("no side: %q %v", src.BarrierSide, err)
	}
}
