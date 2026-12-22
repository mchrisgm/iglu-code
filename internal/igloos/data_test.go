package igloos

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/secrets"
)

func TestTheDataBrokerChecksEverythingAgainAndAuditsEachIssue(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, _ := f.running(t, generous)
	igloo := id.String()
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	creds := datasources.NewCredentials(f.pool, keys)
	on := true
	f.Data = &datasources.Broker{Credentials: creds, Vault: secrets.Fake{"prices-token": "tok-123"},
		Checker: &datasources.Checker{Catalog: catalog, Access: access, Fields: dataRules{&on}, Decode: func(string, any) error { return nil }}}
	warehouse, err := catalog.Create(ctx, "warehouse", datasources.Draft{Name: "Warehouse", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Host: "10.20.1.5", Database: "w"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	prices, err := catalog.Create(ctx, "prices", datasources.Draft{Name: "Prices", Type: "http_api", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{BaseURLs: []string{"https://prices.firm.example/v1"}, AuthStyle: "none"},
		AuthModes: []string{"anonymous"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	refused := func(what string, err error, code string) {
		t.Helper()
		var p *datasources.Problem
		if !errors.As(err, &p) || p.Code != code {
			t.Errorf("%s: %v, want %s", what, err, code)
		}
	}

	_, err = f.DataCredential(ctx, igloo, "warehouse", "connect")
	refused("not attached", err, "not_attached")
	if _, err := access.Attach(ctx, igloo, warehouse, datasources.Use{Mode: "read", AuthMode: "user_password"}); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, igloo, prices, datasources.Use{Mode: "read", AuthMode: "anonymous"}); err != nil {
		t.Fatal(err)
	}
	_, err = f.DataCredential(ctx, igloo, "warehouse", "Connect now")
	refused("a purpose that is not a word", err, "invalid")
	_, err = f.DataCredential(ctx, igloo, "warehouse", "connect")
	refused("no personal sign-in stored", err, "no_credential")

	if _, err := f.pool.Exec(ctx, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
		VALUES ('\x01', $1, 'github', '', now(), now(), now() + interval '1 hour')`, f.owner); err != nil {
		t.Fatal(err)
	}
	if _, err := creds.Put(ctx, f.owner, []byte{1}, warehouse, "olga", "pw-1", true); err != nil {
		t.Fatal(err)
	}
	got, err := f.DataCredential(ctx, igloo, "warehouse", "connect")
	if err != nil || got.Username != "olga" || got.Password != "pw-1" || got.AuthMode != "user_password" || got.Mode != "read" {
		t.Fatalf("issued %+v %v", got, err)
	}
	if got, err := f.DataCredential(ctx, igloo, "prices", "env"); err != nil || got.AuthMode != "anonymous" || got.Password != "" {
		t.Errorf("anonymous %+v %v", got, err)
	}

	on = false // the rule behind the attachment is gone: refused at once, before the reconcile loop runs
	_, err = f.DataCredential(ctx, igloo, "warehouse", "connect")
	refused("rule gone", err, "refused")
	on = true

	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'quarantined' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	_, err = f.DataCredential(ctx, igloo, "warehouse", "connect")
	refused("quarantined", err, "refused")
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'running' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}

	if _, err := f.pool.Exec(ctx, `INSERT INTO data_credential_issues (igloo_id, source_id, user_id, auth_mode, purpose)
		SELECT $1, $2, $3, 'user_password', 'connect' FROM generate_series(1, 120)`, id, warehouse.ID, f.owner); err != nil {
		t.Fatal(err)
	}
	_, err = f.DataCredential(ctx, igloo, "warehouse", "connect")
	refused("past the hourly limit", err, "rate_limited")

	var issued, denied int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE outcome = 'success'), count(*) FILTER (WHERE outcome = 'denied')
		FROM audit_events WHERE action = 'data_credential.issue'`).Scan(&issued, &denied); err != nil {
		t.Fatal(err)
	}
	if issued != 2 || denied != 6 {
		t.Errorf("audited %d issued, %d denied", issued, denied)
	}
	var leaked bool
	if err := f.pool.QueryRow(ctx, `SELECT bool_or(details_json::text LIKE '%pw-1%') FROM audit_events`).Scan(&leaked); err != nil || leaked {
		t.Errorf("the value reached the audit log: %v", err)
	}
}

type fakeTokens map[[2]string]string // person and scope -> token

func (f fakeTokens) ResourceToken(_ context.Context, person, scope string) (string, time.Time, error) {
	if t, ok := f[[2]string{person, scope}]; ok {
		return t, time.Now().Add(time.Hour), nil
	}
	return "", time.Time{}, datasources.ErrNoEntra
}

type fakeRoles struct{ caller, session *string }

func (f fakeRoles) AssumeRole(_ context.Context, _ datasources.Source, caller datasources.AWSKeys, session, _ string) (datasources.Temporary, error) {
	*f.caller, *f.session = caller.AccessKeyID, session
	return datasources.Temporary{AccessKeyID: "ASIA1", SecretAccessKey: "temp", SessionToken: "tok", Expires: time.Now().Add(time.Hour)}, nil
}

// cloudRules grant the lake by Entra token and the bucket by its role.
type cloudRules struct{}

func (cloudRules) For(context.Context, string) (map[string]entitlements.Field, error) {
	return map[string]entitlements.Field{"data.data_access": {Steps: []entitlements.Step{{Layer: entitlements.LayerGrant, Policy: "Data",
		Value: json.RawMessage(`[{"source": "slug:lake", "mode": "read", "auth_mode": "entra_token"},
			{"source": "slug:bucket", "mode": "read", "auth_mode": "service"}]`)}}}}, nil
}

func TestTheDataBrokerIssuesEntraTokensAndRoleSessionsAsTheOwner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	id, _, _ := f.running(t, generous)
	igloo := id.String()
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	var caller, session string
	theirs := [2]string{f.owner, "2ff814a6-3304-4ab8-85cb-cd0e6f879c1d/.default"}
	tokens := fakeTokens{theirs: "entra-at"} // nobody else's token exists, so the broker must ask as the owner
	f.Data = &datasources.Broker{Tokens: tokens, Roles: fakeRoles{&caller, &session}, AWS: datasources.AWSKeys{AccessKeyID: "AKIAIGLU", SecretAccessKey: "s"},
		Checker: &datasources.Checker{Catalog: catalog, Access: access, Fields: cloudRules{}, Decode: func(string, any) error { return nil }}}
	lake, err := catalog.Create(ctx, "lake", datasources.Draft{Name: "Lake", Type: "databricks", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Host: "adb-1.azuredatabricks.net", HTTPPath: "/sql/1.0/warehouses/abc"}, AuthModes: []string{"entra_token"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	bucket, err := catalog.Create(ctx, "bucket", datasources.Draft{Name: "Bucket", Type: "s3", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Endpoint: "https://10.20.1.7:9000", Bucket: "research", RoleARN: "arn:aws:iam::1:role/read"},
		AuthModes: []string{"service"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, igloo, lake, datasources.Use{Mode: "read", AuthMode: "entra_token"}); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, igloo, bucket, datasources.Use{Mode: "read", AuthMode: "service"}); err != nil {
		t.Fatal(err)
	}
	got, err := f.DataCredential(ctx, igloo, "lake", "connect")
	if err != nil || got.Token != "entra-at" || got.AuthMode != "entra_token" || time.Until(got.Expires) > time.Hour {
		t.Errorf("entra token %+v %v", got, err)
	}
	got, err = f.DataCredential(ctx, igloo, "bucket", "connect")
	if err != nil || got.AccessKeyID != "ASIA1" || got.SessionToken != "tok" || caller != "AKIAIGLU" || session == "" {
		t.Errorf("role session %+v %v (caller %q, session %q)", got, err, caller, session)
	}

	delete(tokens, theirs) // the owner's Microsoft sign-in is gone
	_, err = f.DataCredential(ctx, igloo, "lake", "connect")
	var p *datasources.Problem
	if !errors.As(err, &p) || p.Code != "no_credential" {
		t.Errorf("no Microsoft sign-in: %v", err)
	}
	var leaked bool
	if err := f.pool.QueryRow(ctx, `SELECT bool_or(details_json::text LIKE '%entra-at%' OR details_json::text LIKE '%temp%') FROM audit_events`).Scan(&leaked); err != nil || leaked {
		t.Errorf("a value reached the audit log: %v", err)
	}
}

// ruleJSON gives everyone one data access rule.
type ruleJSON string

func (r ruleJSON) For(context.Context, string) (map[string]entitlements.Field, error) {
	return map[string]entitlements.Field{"data.data_access": {Steps: []entitlements.Step{{Layer: entitlements.LayerGrant, Policy: "Data",
		Value: json.RawMessage(`[` + string(r) + `]`)}}}}, nil
}

// Spec §8.3, §8.6: a database is reachable, and its credential handed out,
// only inside the rule's hours and only while the owner's grant lasts.
func TestADatabaseClosesOutsideItsHoursAndWhenTheGrantExpires(t *testing.T) {
	const rule = `{"source": "slug:warehouse", "mode": "read", "auth_mode": "user_password", `
	for name, c := range map[string]struct {
		rule  ruleJSON
		grant bool
	}{
		"hours":         {rule: rule + `"conditions": {"hours": "Mon-Fri 07:00-20:00"}}`},
		"expired grant": {rule: rule + `"requires_approval": "owner", "max_grant_days": 7}`, grant: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			f := newFixture(t, 20000, 20099)
			id, agent, r := f.running(t, generous)
			allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
			catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
			keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
			if err != nil {
				t.Fatal(err)
			}
			creds := datasources.NewCredentials(f.pool, keys)
			now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC) // a Monday
			checker := &datasources.Checker{Catalog: catalog, Access: access, Fields: c.rule,
				Decode: func(string, any) error { return nil }, Now: func() time.Time { return now }}
			f.Data = &datasources.Broker{Credentials: creds, Checker: checker}
			r.Data = &datasources.Delivery{Allowed: allowed, Checker: checker}
			src, err := catalog.Create(ctx, "warehouse", datasources.Draft{Name: "Warehouse", Type: "postgres", Environment: "uat", Classification: "internal",
				Owners: []string{f.owner}, Config: datasources.Config{Host: "10.20.1.5", Database: "w"}, AuthModes: []string{"user_password"}, Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			if c.grant {
				if _, err := f.pool.Exec(ctx, `INSERT INTO data_access_grants (user_id, source_id, mode, auth_mode, rule_ref, approved_at, expires_at)
					VALUES ($1, $2, 'read', 'user_password', '{"Policy": "Data"}', now() - interval '6 days', now() + interval '1 day')`, f.owner, src.ID); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := access.Attach(ctx, id.String(), src, datasources.Use{Mode: "read", AuthMode: "user_password"}); err != nil {
				t.Fatal(err)
			}
			if _, err := f.pool.Exec(ctx, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
				VALUES ('\x01', $1, 'github', '', now(), now(), now() + interval '1 hour')`, f.owner); err != nil {
				t.Fatal(err)
			}
			if _, err := creds.Put(ctx, f.owner, []byte{1}, src, "olga", "pw-1", true); err != nil {
				t.Fatal(err)
			}
			open := func() bool {
				rules, _ := f.fake.FirewallRules(ctx, "pve-mock", f.vmidOf(t, id))
				return slices.ContainsFunc(rules, network.IsData)
			}

			if err := r.Pass(ctx); err != nil {
				t.Fatal(err)
			}
			if got, err := f.DataCredential(ctx, id.String(), "warehouse", "connect"); err != nil || got.Password != "pw-1" || !open() {
				t.Fatalf("while allowed: %v, firewall open %v", err, open())
			}
			if c.grant {
				if _, err := f.pool.Exec(ctx, `UPDATE data_access_grants SET expires_at = now() - interval '1 minute'`); err != nil {
					t.Fatal(err)
				}
			} else {
				now = now.Add(9 * time.Hour) // 21:00
			}
			// The broker checks for itself, before the next pass.
			_, err = f.DataCredential(ctx, id.String(), "warehouse", "connect")
			var p *datasources.Problem
			if !errors.As(err, &p) || p.Code != "refused" {
				t.Errorf("the broker afterwards: %v", err)
			}
			sent := len(agent.data)
			if err := r.Pass(ctx); err != nil {
				t.Fatal(err)
			}
			// The agent drops a cached credential with the source's file.
			if open() || len(agent.data) != sent+1 || len(agent.data[sent].Sources) != 0 {
				t.Errorf("after the pass: firewall open %v, data files %+v", open(), agent.data[sent:])
			}
		})
	}
}
