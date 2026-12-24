package roles

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Extension spec §35.4: the preview says who loses what and keeps nothing, and
// the switch itself ends the sessions that carried roles, and no other.
func TestSwitchingTheCompanySignIn(t *testing.T) {
	const entra = "aaaaaaaa-0000-4000-8000-000000000001"
	f := newAuthFixture(t)
	ctx := context.Background()
	f.MinAdmins = func() int { return 1 }
	carol, dan, eve := f.user(t, "carol"), f.user(t, "dan", entra), f.user(t, "eve")
	f.account(t, carol, "oidc", "sub-carol")
	f.assign(t, "admin", "user", carol, everywhere)
	f.assign(t, "helpdesk", "entra_group", entra, everywhere)
	desk := f.group(t, "Desk")
	exec(t, f.pool, "INSERT INTO group_external_links (group_id, provider, group_ref, display_name) VALUES ($1, 'microsoft', $2, 'All desks')", desk, entra)
	f.assign(t, "auditor", "iglu_group", desk, everywhere)
	for i, s := range []struct{ person, provider string }{{carol, "microsoft"}, {dan, "microsoft"}, {dan, "github"}, {eve, "microsoft"}} {
		exec(t, f.pool, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at) VALUES ($1, $2, $3, '', now(), now(), now() + interval '1 hour')`, []byte{byte(i)}, s.person, s.provider)
	}
	toOIDC := func(ctx context.Context) error {
		_, err := store.Route(f.pool).Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('identity.company_provider', '"oidc"')`)
		return err
	}

	got, err := f.TryCompanySwitch(ctx, toOIDC)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Stops) != 1 || got.Stops[0].RoleName != "helpdesk" {
		t.Errorf("stops = %+v, want the role of the Entra group", got.Stops)
	}
	if want := []CompanyLink{{"Desk", "microsoft", entra, "All desks"}}; fmt.Sprint(got.Links) != fmt.Sprint(want) {
		t.Errorf("links = %+v, want %+v", got.Links, want)
	}
	if len(got.Loses) != 1 || got.Loses[0].Name != "dan" || fmt.Sprint(got.Loses[0].Roles) != "[auditor helpdesk]" {
		t.Errorf("loses = %+v, want both roles of dan", got.Loses)
	}
	if fmt.Sprint(got.Without) != "[dan eve]" || got.Admins != 1 || got.Needed != 1 {
		t.Errorf("without = %v, %d of %d admins", got.Without, got.Admins, got.Needed)
	}
	sessions := func() (n int) {
		if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM sessions").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if company, err := store.New(f.pool).CompanyProvider(ctx); err != nil || company != "microsoft" || sessions() != 4 {
		t.Fatalf("the preview left %q (%v) and %d sessions", company, err, sessions())
	}

	f.MinAdmins = func() int { return 2 }
	_, err = f.SwitchCompany(ctx, false, toOIDC)
	if p, ok := errors.AsType[*Problem](err); !ok || p.Code != "min_admins" || sessions() != 4 {
		t.Errorf("below MIN_ADMINS: %v and %d sessions, want a refusal and all 4", err, sessions())
	}
	if done, err := f.SwitchCompany(ctx, true, toOIDC); err != nil || done.SessionsEnded != 2 || sessions() != 2 {
		t.Errorf("forced: %+v, %v; %d sessions left, want 2 ended and 2 left", done, err, sessions())
	}
}
