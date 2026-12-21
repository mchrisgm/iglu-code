package datasources

import (
	"context"
	"net/netip"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func accessDB(t *testing.T) (*pgxpool.Pool, func(name, manager string) string) {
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
	person := func(name, manager string) (id string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `INSERT INTO users (display_name, email, manager_user_id) VALUES ($1, $1 || '@firm.example', nullif($2, '')::uuid) RETURNING id::text`,
			name, manager).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	return pool, person
}

func TestARequestIsDecidedByOwnersAndTheManagerThenGranted(t *testing.T) {
	ctx := context.Background()
	pool, person := accessDB(t)
	olga, mona := person("olga", ""), person("mona", "")
	rita := person("rita", mona)
	nobody := person("nemo", "")
	c := NewCatalog(pool, func() []netip.Prefix { return nil })
	src, err := c.Create(ctx, "trades-prod", Draft{Name: "Trades", Type: "postgres", Environment: "prod", Classification: "confidential",
		Owners: []string{olga}, Config: Config{Host: "trades.db.firm.example", Database: "t"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	a := NewAccess(pool)
	free := []Option{{Rule: Rule{Mode: "read", RequiresApproval: "none", AuthMode: "user_password", MaxGrantDays: 90}}}
	ask := []Option{{Rule: Rule{Mode: "read", RequiresApproval: "owner_and_manager", AuthMode: "user_password", MaxGrantDays: 30, From: Origin{Policy: "Prod", PolicyID: "p1", Version: 2}}}}
	draft := RequestDraft{Source: "trades-prod", Mode: "read", Justification: "month-end checks", Days: 14}

	_, err = a.Request(ctx, rita, draft, src, free)
	problem(t, err, "not_needed", "source")
	_, err = a.Request(ctx, rita, draft, src, nil)
	problem(t, err, "not_entitled", "source")
	_, err = a.Request(ctx, rita, RequestDraft{Source: "trades-prod", Mode: "read_write", Justification: "x", Days: 1}, src, ask)
	problem(t, err, "not_entitled", "mode")
	_, err = a.Request(ctx, rita, RequestDraft{Source: "trades-prod", Mode: "read", Justification: "x", Days: 31}, src, ask)
	problem(t, err, "invalid", "days")
	_, err = a.Request(ctx, nobody, draft, src, ask)
	problem(t, err, "no_manager", "source")

	r, err := a.Request(ctx, rita, draft, src, ask)
	if err != nil || r.Status != "pending" || r.Approval != "owner_and_manager" || r.ManagerID != mona || r.Rule.PolicyID != "p1" {
		t.Fatalf("request %+v (%v)", r, err)
	}
	_, err = a.Request(ctx, rita, draft, src, ask)
	problem(t, err, "pending", "source")

	if q, _ := a.ToDecide(ctx, olga); len(q) != 1 || q[0].ID != r.ID {
		t.Errorf("owner's queue %+v", q)
	}
	if q, _ := a.ToDecide(ctx, rita); len(q) != 0 {
		t.Errorf("the requester decides her own: %+v", q)
	}
	_, _, err = a.Decide(ctx, r.ID, nobody, true, "")
	problem(t, err, "forbidden", "")

	r, g, err := a.Decide(ctx, r.ID, olga, true, "ok")
	if err != nil || r.Status != "pending" || r.OwnerDecidedBy != olga || g != nil {
		t.Fatalf("after the owner %+v %+v (%v)", r, g, err)
	}
	if q, _ := a.ToDecide(ctx, olga); len(q) != 0 {
		t.Errorf("decided twice: %+v", q)
	}
	r, g, err = a.Decide(ctx, r.ID, mona, true, "")
	if err != nil || r.Status != "approved" || g == nil || g.Mode != "read" || g.Rule == nil || g.Rule.PolicyID != "p1" || len(g.ApprovedBy) != 2 ||
		g.ExpiresAt.Sub(g.ApprovedAt).Hours() != 14*24 {
		t.Fatalf("after the manager %+v %+v (%v)", r, g, err)
	}
	if grants, _ := a.Grants(ctx, rita); len(grants) != 1 || grants[0].Source != "trades-prod" {
		t.Errorf("grants %+v", grants)
	}

	// A denial by either ends it; a withdrawal is the requester's own.
	r2, err := a.Request(ctx, rita, draft, src, ask)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Withdraw(ctx, olga, r2.ID); err == nil {
		t.Error("someone else withdrew it")
	}
	if r2, _, err = a.Decide(ctx, r2.ID, mona, false, "not now"); err != nil || r2.Status != "denied" {
		t.Errorf("denied %+v (%v)", r2, err)
	}
	r3, _ := a.Request(ctx, rita, draft, src, ask)
	if err := a.Withdraw(ctx, rita, r3.ID); err != nil {
		t.Error(err)
	}
	if mine, _ := a.Mine(ctx, rita); len(mine) != 3 || mine[0].Status != "withdrawn" || mine[0].SourceName != "Trades" {
		t.Errorf("mine %+v", mine)
	}
}

func TestAnOwnerGrantsDirectlyOnlyWhereTheSourceAllowsIt(t *testing.T) {
	ctx := context.Background()
	pool, person := accessDB(t)
	olga, rita, nemo := person("olga", ""), person("rita", ""), person("nemo", "")
	c := NewCatalog(pool, func() []netip.Prefix { return nil })
	src, err := c.Create(ctx, "trades-prod", Draft{Name: "Trades", Type: "postgres", Environment: "prod", Classification: "confidential",
		Owners: []string{olga}, Config: Config{Host: "trades.db.firm.example", Database: "t"}, AuthModes: []string{"service", "user_password"}, Secrets: SecretRefs{Read: "trades-ro"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	a := NewAccess(pool)
	safe := Guardrails{ProdRequiresApproval: true, ProdDenyOpenNetwork: true}
	draft := OwnerGrantDraft{UserID: rita, Mode: "read", Days: 7, Reason: "Month-end close"}

	_, err = a.Grant(ctx, olga, src, draft, safe)
	problem(t, err, "not_allowed", "")
	src.OwnerCanGrant = true
	_, err = a.Grant(ctx, nemo, src, draft, safe)
	problem(t, err, "forbidden", "")
	self := draft
	self.UserID = olga
	_, err = a.Grant(ctx, olga, src, self, safe)
	problem(t, err, "forbidden", "")
	rw := draft
	rw.Mode = "read_write"
	_, err = a.Grant(ctx, olga, src, rw, safe)
	problem(t, err, "invalid", "mode")
	odd := draft
	odd.AuthMode = "entra_token"
	_, err = a.Grant(ctx, olga, src, odd, safe)
	problem(t, err, "invalid", "auth_mode")
	_, err = a.Grant(ctx, olga, src, OwnerGrantDraft{UserID: rita, Mode: "read", Days: 7}, safe)
	problem(t, err, "invalid", "reason")

	g, err := a.Grant(ctx, olga, src, draft, safe)
	if err != nil || g.Rule != nil || g.AuthMode != "service" || g.ApprovedBy[0] != olga || g.ExpiresAt.Sub(g.ApprovedAt).Hours() != 7*24 {
		t.Fatalf("grant %+v (%v)", g, err)
	}
	held, err := a.Holders(ctx, src)
	if err != nil || len(held) != 1 || held[0].UserID != rita {
		t.Fatalf("holders %+v (%v)", held, err)
	}
	if _, err := a.Revoke(ctx, src, g.ID, olga); err != nil {
		t.Fatal(err)
	}
	_, err = a.Revoke(ctx, src, g.ID, olga)
	problem(t, err, "not_found", "")
	if held, _ := a.Holders(ctx, src); len(held) != 0 {
		t.Errorf("after revoking %+v", held)
	}
}

func TestARequestWithNoFoldersKeepsTheRulesFolders(t *testing.T) {
	ctx := context.Background()
	pool, person := accessDB(t)
	olga, rita := person("olga", ""), person("rita", "")
	c := NewCatalog(pool, func() []netip.Prefix { return nil })
	src, err := c.Create(ctx, "trades-prod", Draft{Name: "Trades", Type: "postgres", Environment: "prod", Classification: "confidential",
		Owners: []string{olga}, Config: Config{Host: "trades.db.firm.example", Database: "t"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	ask := []Option{{Rule: Rule{Mode: "read", RequiresApproval: "owner", AuthMode: "user_password", MaxGrantDays: 30, Subpaths: []string{`\Public`}}}}
	a := NewAccess(pool)
	r, err := a.Request(ctx, rita, RequestDraft{Source: "trades-prod", Mode: "read", Justification: "x", Days: 1}, src, ask)
	if err != nil || len(r.Subpaths) != 1 || r.Subpaths[0] != `\Public` {
		t.Fatalf("request %+v (%v)", r, err)
	}
	if _, g, err := a.Decide(ctx, r.ID, olga, true, ""); err != nil || g == nil || len(g.Subpaths) != 1 {
		t.Errorf("grant %+v (%v)", g, err)
	}
}

// A request goes through the lightest rule that covers the mode, not the
// widest one (spec §8.3).
func TestARequestUsesTheLightestRuleThatCoversItsMode(t *testing.T) {
	ctx := context.Background()
	pool, person := accessDB(t)
	olga, rita := person("olga", ""), person("rita", "")
	c := NewCatalog(pool, func() []netip.Prefix { return nil })
	src, err := c.Create(ctx, "trades-uat", Draft{Name: "Trades", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{olga}, Config: Config{Host: "trades.db.firm.example", Database: "t"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	opts := []Option{ // widest first, as Options sorts them
		{Rule: Rule{Mode: "read_write", RequiresApproval: "owner_and_manager", AuthMode: "user_password", MaxGrantDays: 7}},
		{Rule: Rule{Mode: "read", RequiresApproval: "owner", AuthMode: "user_password", MaxGrantDays: 30, From: Origin{PolicyID: "read"}}},
	}
	r, err := NewAccess(pool).Request(ctx, rita, RequestDraft{Source: "trades-uat", Mode: "read", Justification: "x", Days: 20}, src, opts)
	if err != nil || r.Approval != "owner" || r.Rule.PolicyID != "read" {
		t.Fatalf("request %+v (%v)", r, err)
	}
}
