package datasources

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
)

// held gives everyone the same data access rules.
type held string

func (h held) For(context.Context, string) (map[string]entitlements.Field, error) {
	return map[string]entitlements.Field{"data.data_access": {Steps: []entitlements.Step{
		{Layer: entitlements.LayerGrant, Policy: "Data", Value: []byte(h)}}}}, nil
}

// A short grant of less adds to what a person holds and takes nothing away.
func TestALaterGrantLeavesTheEarlierOneInForce(t *testing.T) {
	ctx := t.Context()
	pool, person := accessDB(t)
	olga, rita := person("olga", ""), person("rita", "")
	catalog := NewCatalog(pool, func() []netip.Prefix { return nil })
	src, err := catalog.Create(ctx, "trades", Draft{Name: "Trades", Type: "postgres", Environment: "uat", Classification: "confidential", OwnerCanGrant: true,
		Owners: []string{olga}, Config: Config{Host: "trades.db.firm.example", Database: "t"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	c := &Checker{Catalog: catalog, Access: NewAccess(pool), Decode: func(string, any) error { return errors.New("unset") }, Fields: held(`[]`)}
	for _, d := range []OwnerGrantDraft{{UserID: rita, Mode: "read_write", Days: 90, Reason: "Desk"}, {UserID: rita, Mode: "read", Days: 7, Reason: "Close"}} {
		if _, err := c.Access.Grant(ctx, olga, src, d, Guardrails{}); err != nil {
			t.Fatal(err)
		}
	}
	ch, err := c.For(ctx, rita, "", "base", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, use, no, err := c.Choose(ctx, ch, "trades", "read_write"); err != nil || no != nil || use.Grant.Mode != "read_write" {
		t.Errorf("read-write with both grants: %+v %+v %v", use, no, err)
	}
	if g, ok := Strongest(ch.Grants["trades"]); !ok || g.Mode != "read_write" || len(ch.Grants["trades"]) != 2 {
		t.Errorf("held %+v, the strongest %+v", ch.Grants["trades"], g)
	}
}

func TestMaxSiteExposureSeesTheIgloosSites(t *testing.T) {
	ctx := context.Background()
	pool, person := accessDB(t)
	olga := person("olga", "")
	catalog := NewCatalog(pool, func() []netip.Prefix { return nil })
	src, err := catalog.Create(ctx, "trades-uat", Draft{Name: "Trades", Type: "postgres", Environment: "uat", Classification: "confidential",
		Owners: []string{olga}, Config: Config{Host: "trades.db.firm.example", Database: "t"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var igloo string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name) VALUES ($1, 'risk') RETURNING id::text`, olga).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	c := &Checker{Catalog: catalog, Access: NewAccess(pool), Decode: func(string, any) error { return errors.New("unset") },
		Fields: held(`[{"source":"slug:trades-uat","mode":"read","auth_mode":"user_password","conditions":{"templates":["gpu"]}},
			{"source":"slug:trades-uat","mode":"read","auth_mode":"user_password","conditions":{"max_site_exposure":"private"}}]`)}
	if _, err := c.Access.Attach(ctx, igloo, src, Use{Mode: "read", AuthMode: "user_password"}); err != nil {
		t.Fatal(err)
	}
	cap := func(template string) string {
		t.Helper()
		limit, _, err := c.SiteCap(ctx, olga, igloo, template, nil)
		if err != nil {
			t.Fatal(err)
		}
		return limit
	}
	unmet := func() []string {
		t.Helper()
		ch, err := c.For(ctx, olga, igloo, "base", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _, no, err := c.Choose(ctx, ch, "trades-uat", "read")
		if err != nil {
			t.Fatal(err)
		}
		if no == nil {
			return nil
		}
		return no.Unmet
	}
	if got := cap("base"); got != "private" {
		t.Errorf("cap %q, want private", got)
	}
	if got := cap("gpu"); got != "" {
		t.Errorf("cap %q where a rule sets none", got)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO sites (igloo_id, owner_id, name, type, port, relay_port, exposure, state)
		VALUES ($1, $2, 'board', 'live_port', 8501, 40000, 'firm', 'live')`, igloo, olga); err != nil {
		t.Fatal(err)
	}
	want := []string{"Only in igloos from gpu"}
	if got := unmet(); !slices.Equal(got, want) {
		t.Errorf("with a firm-wide site: unmet %q, want blocked", got)
	}
	if _, err := pool.Exec(ctx, `UPDATE sites SET ended_at = now()`); err != nil {
		t.Fatal(err)
	}
	if got := unmet(); got != nil {
		t.Errorf("after the site ended: %q", got)
	}
}

// Without Microsoft sign-in a source that takes only an Entra token is shown
// with the reason and attached by nobody, while one with another way keeps it.
func TestWithoutMicrosoftNobodyGetsAnEntraToken(t *testing.T) {
	ctx := t.Context()
	pool, person := accessDB(t)
	olga, rita := person("olga", ""), person("rita", "")
	catalog := NewCatalog(pool, func() []netip.Prefix { return nil })
	var sources []Source
	for slug, modes := range map[string][]string{"only-entra": {"entra_token"}, "both-ways": {"entra_token", "user_password"}, "granted": {"entra_token"}} {
		src, err := catalog.Create(ctx, slug, Draft{Name: slug, Type: "mssql", Environment: "uat", Classification: "internal", OwnerCanGrant: true,
			Owners: []string{olga}, Config: Config{Host: slug + ".db.firm.example", Database: "t"}, AuthModes: modes, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, src)
	}
	c := &Checker{Catalog: catalog, Access: NewAccess(pool), Decode: func(string, any) error { return errors.New("unset") },
		Fields: held(`[{"source":"slug:only-entra","mode":"read"},{"source":"slug:both-ways","mode":"read"}]`)}
	for _, src := range sources {
		if src.Slug == "granted" {
			if _, err := c.Access.Grant(ctx, olga, src, OwnerGrantDraft{UserID: rita, Mode: "read", Days: 7, Reason: "Close"}, Guardrails{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, off := range []bool{false, true} {
		c.NoMicrosoft = off
		ch, err := c.For(ctx, rita, "", "base", nil)
		if err != nil {
			t.Fatal(err)
		}
		for slug, entraOnly := range map[string]bool{"only-entra": true, "both-ways": false, "granted": true} {
			if ch.NeedsMicrosoft[slug] != (off && entraOnly) {
				t.Errorf("no Microsoft %v: %s needs it = %v", off, slug, ch.NeedsMicrosoft[slug])
			}
			_, use, no, err := c.Choose(ctx, ch, slug, "read")
			switch {
			case err != nil:
				t.Fatal(err)
			case off && entraOnly:
				if no == nil || no.Code != "blocked" || !slices.Equal(no.Unmet, []string{NeedsMicrosoft}) {
					t.Errorf("%s without Microsoft: %+v", slug, no)
				}
			case no != nil || (off && use.AuthMode != "user_password"):
				t.Errorf("no Microsoft %v: %s = %+v %+v", off, slug, use, no)
			}
		}
	}
}
