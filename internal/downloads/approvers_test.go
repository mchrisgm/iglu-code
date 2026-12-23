package downloads

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestApproverRulesResolveToPeopleButNeverTheRequester(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, name := range []string{"req", "boss", "owner", "ownown", "member", "roley", "named", "upn", "linked", "off", "gone", "scoped", "elsewhere"} {
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[name] = id
	}
	var granting, own, named string
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Granting') RETURNING id::text`).Scan(&granting))
	must(pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Own') RETURNING id::text`).Scan(&own))
	must(pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Named') RETURNING id::text`).Scan(&named))
	var linked string
	must(pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Linked') RETURNING id::text`).Scan(&linked))
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE users SET manager_user_id = $2 WHERE id = $1`, []any{ids["req"], ids["boss"]}},
		{`INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2), ($1, $3), ($4, $5)`, []any{granting, ids["owner"], ids["req"], own, ids["ownown"]}},
		{`INSERT INTO group_members (group_id, user_id, expires_at) VALUES ($1, $2, NULL), ($3, $4, NULL), ($3, $5, now() - interval '1 day')`,
			[]any{own, ids["req"], named, ids["member"], ids["gone"]}},
		{`INSERT INTO identities (provider, subject, user_id, login) VALUES ('microsoft', 'upn', $1, 'Upn@Firm.Example'), ('microsoft', 'roley', $2, 'roley@firm.example'),
			('microsoft', 'scoped', $3, 'scoped@firm.example'), ('microsoft', 'elsewhere', $4, 'elsewhere@firm.example')`,
			[]any{ids["upn"], ids["roley"], ids["scoped"], ids["elsewhere"]}},
		{`INSERT INTO group_external_links (group_id, provider, group_ref, display_name) VALUES ($1, 'microsoft', 'sg-1', 'SG-Compliance')`, []any{linked}},
		{`INSERT INTO identities (provider, subject, user_id, login, status) VALUES ('microsoft', 'linked', $1, 'l@firm.example', 'active'), ('microsoft', 'off', $2, 'o@firm.example', 'disabled')`,
			[]any{ids["linked"], ids["off"]}},
		{`INSERT INTO external_groups (provider, subject, group_id, name) VALUES ('microsoft', 'linked', 'sg-1', ''), ('microsoft', 'off', 'sg-1', '')`, nil},
		{`INSERT INTO roles (name) VALUES ('desk_head')`, nil},
		{`INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT id, 'user', $1 FROM roles WHERE name = 'desk_head'`, []any{ids["roley"]}},
		// A role held for the requester's group only counts; one for another group does not.
		{`INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
			SELECT r.id, 'user', x.person, jsonb_build_object('type', 'groups', 'group_ids', jsonb_build_array(x.grp))
			FROM roles r, (VALUES ($1, $2), ($3, $4)) AS x(person, grp) WHERE r.name = 'desk_head'`, []any{ids["scoped"], own, ids["elsewhere"], named}},
	} {
		_, err := pool.Exec(ctx, step.sql, step.args...)
		must(err)
	}

	s := &Service{pool: store.Route(pool), Now: time.Now, Holders: roles.New(pool).HoldersOver}
	names := func(got []pgtype.UUID) []string {
		var out []string
		for _, g := range got {
			for n, id := range ids {
				if id == g.String() {
					out = append(out, n)
				}
			}
		}
		slices.Sort(out)
		return out
	}
	all := Rules{Approvers: []string{"line_manager", "group_owners", "group:" + named, "group:" + linked, "role:desk_head", "user:" + ids["named"], "user:UPN@firm.example", "user:" + ids["req"]}}
	got, err := s.approvers(ctx, ids["req"], all, []pgtype.UUID{pgUUID(granting)})
	must(err)
	if want := []string{"boss", "linked", "member", "named", "owner", "roley", "scoped", "upn"}; !slices.Equal(names(got), want) {
		t.Errorf("approvers %v, want %v", names(got), want)
	}
	// With no granting group (the global default set approval), the owners of
	// the requester's own groups decide.
	got, err = s.approvers(ctx, ids["req"], Rules{Approvers: []string{"group_owners"}}, nil)
	must(err)
	if want := []string{"ownown"}; !slices.Equal(names(got), want) {
		t.Errorf("fallback approvers %v", names(got))
	}
}

func TestPolicyReadsTheRulesAndTheGroupsThatSetApproval(t *testing.T) {
	held := map[string]entitlements.Field{
		"features.file_download": {Steps: []entitlements.Step{
			{Layer: "default", Value: json.RawMessage(`"off"`)},
			{Layer: "grant", GroupID: "g1", Value: json.RawMessage(`"approval"`)},
			{Layer: "grant", GroupID: "g2", Value: json.RawMessage(`"on"`)},
			{Layer: "grant", GroupID: "g1", Value: json.RawMessage(`"approval"`)},
		}},
		"features.download_approval": {Value: json.RawMessage(`{"approvers":["group_owners"],"min_approvals":2}`)},
	}
	rules, groups, err := PolicyFrom(func(context.Context, string) (map[string]entitlements.Field, error) { return held, nil })(context.Background(), "u", "features.file_download")
	if err != nil || !slices.Equal(groups, []string{"g1"}) || rules.MinApprovals != 2 || !slices.Equal(rules.Approvers, []string{"group_owners"}) {
		t.Errorf("policy = %+v %v %v", rules, groups, err)
	}
}

func TestApproversAcrossABarrierFromTheRequesterAreSkipped(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var req, near, far string
	for name, to := range map[string]*string{"req": &req, "near": &near, "far": &far} {
		if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name).Scan(to); err != nil {
			t.Fatal(err)
		}
	}
	s := &Service{pool: store.Route(pool), Now: time.Now}
	rules := Rules{Approvers: []string{"user:" + near, "user:" + far}}
	s.Across = func(_ context.Context, requester, candidate string) (bool, error) {
		return requester == req && candidate == far, nil
	}
	got, err := s.approvers(ctx, req, rules, nil)
	if err != nil || len(got) != 1 || got[0].String() != near {
		t.Errorf("approvers %v, %v; want only %s", got, err, near)
	}
}
