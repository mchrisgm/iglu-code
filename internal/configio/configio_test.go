package configio

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/internal/accessreviews"
	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func newExporter(t *testing.T) (*Exporter, *policies.Service) {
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
	ring, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	cfg := settings.New(pool)
	if err := cfg.Load(ctx); err != nil {
		t.Fatal(err)
	}
	p := policies.New(pool)
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	return &Exporter{Keys: NewKeys(pool, ring), Settings: cfg, Policies: p, Versions: changes.New(pool), Version: "test",
		Groups: groups.New(pool), Roles: roles.New(pool), Pool: pool, Now: func() time.Time { return at },
		EgressSets: egress.NewSets(pool), Registries: packages.NewRegistries(pool), Profiles: packages.NewProfiles(pool),
		CABundles: packages.NewCABundles(pool), Secrets: secrets.NewCatalog(pool), Reviews: accessreviews.New(pool),
		DataSources:  datasources.NewCatalog(pool, func() []netip.Prefix { return nil }),
		Entitlements: entitlements.NewService(pool, cfg)}, p
}

func TestAnExportIsASignedBundleOfOneFilePerObject(t *testing.T) {
	e, p := newExporter(t)
	ctx := t.Context()
	if _, err := p.Create(ctx, policies.Draft{Name: "Dev & Quants", Kind: policies.Grant,
		Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(`3`)}}); err != nil {
		t.Fatal(err)
	}
	me := Person{Name: "Carol Clark", UPN: "carol@example.com"}

	bundle, m, err := e.Export(ctx, Selection{Settings: []string{"all"}, Kinds: []string{"policies"}}, "yaml", me, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.SchemaVersion != 1 || m.Exporter != me || m.Selection.PolicyVersions != "current" || m.Counts["settings"] == 0 || m.Counts["policies"] == 0 {
		t.Fatalf("manifest = %+v", m)
	}
	got, files, signed, err := Read(bundle)
	if err != nil || !signed || got.Signature.KeyID == "" {
		t.Fatalf("read back: signed %v, %v", signed, err)
	}
	var policy policyFile
	if err := yaml.Unmarshal(files["policies/dev-and-quants.yaml"], &policy); err != nil {
		t.Fatalf("policy file: %v (files: %v)", err, keys(files))
	}
	if policy.Name != "Dev & Quants" || policy.Kind != "grant" || policy.Fields["igloos.max_igloos"] != 3 {
		t.Fatalf("policy = %+v", policy)
	}
	var general settingsFile
	if err := yaml.Unmarshal(files["settings/01-general.yaml"], &general); err != nil || general.Category != "general" || len(general.Settings) == 0 {
		t.Fatalf("general settings = %+v, %v", general, err)
	}

	again, _, err := e.Export(ctx, Selection{Settings: []string{"all"}, Kinds: []string{"policies"}}, "yaml", me, nil)
	if err != nil || !bytes.Equal(again, bundle) {
		t.Fatal("the same configuration at the same moment exports to different bytes, or the key changed")
	}

	// Each check catches its own kind of tampering.
	tampered := func(name string, change func([]byte) []byte) []byte {
		t.Helper()
		var out bytes.Buffer
		if err := rezip(bundle, &out, name, change); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	if _, _, _, err := Read(tampered("policies/dev-and-quants.yaml", func(b []byte) []byte { return append(b, '#') })); err == nil ||
		!strings.Contains(err.Error(), "checksum") {
		t.Fatalf("an edited policy file reads as %v", err)
	}
	if _, _, signed, err := Read(tampered("manifest.yaml", func(b []byte) []byte { return append(b, []byte("# edited\n")...) })); err != nil || signed {
		t.Fatalf("an edited manifest: signed %v, %v", signed, err)
	}
	if _, _, _, err := Read(tampered("../escape", nil)); err == nil {
		t.Fatal("a file outside the bundle was accepted")
	}

	history, m, err := e.Export(ctx, Selection{Kinds: []string{"policies"}, PolicyVersions: "all"}, "json", me, nil)
	if err != nil || m.Format != "json" || m.Counts["settings"] != 0 {
		t.Fatalf("json export: %+v, %v", m, err)
	}
	if _, files, signed, err := Read(history); err != nil || !signed || files["manifest.json"] == nil || files["policies/dev-and-quants.json"] == nil {
		t.Fatalf("json bundle: signed %v, %v, files %v", signed, err, keys(files))
	}

	for _, bad := range []Selection{{}, {Settings: []string{"nope"}}, {Kinds: []string{"users"}}, {Kinds: []string{"policies"}, PolicyVersions: "some"}} {
		if _, _, err := e.Export(ctx, bad, "yaml", me, nil); err == nil {
			t.Errorf("%+v was exported", bad)
		}
	}
}

func TestSlugsAreStableAndUnique(t *testing.T) {
	got := Slugs([]string{"Quant Research", "quant-research", "Quant Research 2", "  ", "Igloos & resources"})
	want := []string{"quant-research", "quant-research-2", "quant-research-2-2", "unnamed", "igloos-and-resources"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Slugs = %v, want %v", got, want)
		}
	}
}

func TestSlugsBesideABundleGoByItsNames(t *testing.T) {
	for _, c := range []struct {
		why     string
		bundled map[string]string
		here    []string
		want    []string
	}{
		{"the first of two went", map[string]string{"c": "C#", "c-2": "C++"}, []string{"C++"}, []string{"c-2"}},
		{"another one than the bundle's", map[string]string{"c": "C#"}, []string{"C++"}, []string{"c-2"}},
		{"renamed in its file", map[string]string{"quant": "Quantitative"}, []string{"Quant"}, []string{"quant"}},
		{"renamed by such a file before", map[string]string{"quant": "Quantitative"}, []string{"Quant", "Quantitative"}, []string{"quant-2", "quant"}},
		{"only the case differs", map[string]string{"ops": "OPS"}, []string{"Ops"}, []string{"ops"}},
	} {
		if got := slugsBeside(c.bundled, c.here); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.why, got, c.want)
		}
	}
}

func keys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// rezip copies a bundle, changing one file, or adding it when change is nil.
func rezip(bundle []byte, out *bytes.Buffer, name string, change func([]byte) []byte) error {
	r, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		return err
	}
	w := zip.NewWriter(out)
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			return err
		}
		body, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
		if f.Name == name && change != nil {
			body = change(body)
		}
		if err := add(w, f.Name, body); err != nil {
			return err
		}
	}
	if change == nil {
		if err := add(w, name, []byte("x")); err != nil {
			return err
		}
	}
	return w.Close()
}

func add(w *zip.Writer, name string, body []byte) error {
	f, err := w.Create(name)
	if err != nil {
		return err
	}
	_, err = f.Write(body)
	return err
}

func TestTheSigningKeyComesFromTheSecretsStoreWhenNamed(t *testing.T) {
	e, _ := newExporter(t)
	ctx := t.Context()
	seed := bytes.Repeat([]byte{9}, 32)
	want := KeyID(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
	ref := "iglu-config-signing"
	e.Keys.Ref = func() string { return ref }

	if _, err := e.Keys.Current(ctx); err == nil {
		t.Fatal("a named key with no vault was used")
	}
	e.Keys.Vault = secrets.Fake{ref: base64.StdEncoding.EncodeToString(seed), "short": "c2hvcnQ=",
		"other": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32))}
	bundle, m, err := e.Export(ctx, Selection{Kinds: []string{"policies"}}, "yaml", Person{Name: "Carol"}, nil)
	if err != nil || m.Signature.KeyID != want {
		t.Fatalf("signed with %q, %v; want the vault's key %q", m.Signature.KeyID, err, want)
	}
	if _, _, signed, err := Read(bundle); err != nil || !signed {
		t.Fatalf("read back: signed %v, %v", signed, err)
	}
	if v, _, err := e.Inspect(ctx, bundle); err != nil || v.Signature.Status != "trusted" {
		t.Fatalf("the vault's own bundle = %+v, %v", v.Signature, err)
	}
	ref = "other" // rotated: what the earlier key signed is still ours
	if v, _, err := e.Inspect(ctx, bundle); err != nil || v.Signature.Status != "trusted" {
		t.Fatalf("signed by the earlier key = %+v, %v", v.Signature, err)
	}
	// An Iglu that never signed with the key tells by the vault alone.
	if _, err := e.Pool.Exec(ctx, `DELETE FROM config_signing_keys`); err != nil {
		t.Fatal(err)
	}
	if v, _, err := e.Inspect(ctx, bundle); err != nil || v.Signature.Status != "foreign" {
		t.Fatalf("signed by another key = %+v, %v", v.Signature, err)
	}
	ref = "gone" // the vault cannot be read: not ours to say, but no failure
	if v, _, err := e.Inspect(ctx, bundle); err != nil || v.Signature.Status != "foreign" {
		t.Fatalf("with the vault unreadable = %+v, %v", v.Signature, err)
	}
	ref = "short"
	if _, err := e.Keys.Current(ctx); err == nil || strings.Contains(err.Error(), "c2hvcnQ") {
		t.Fatalf("a short key = %v", err)
	}
	ref = ""
	if k, err := e.Keys.Current(ctx); err != nil || k.ID == want {
		t.Fatalf("without a name the database key is used: %+v, %v", k, err)
	}
}

func TestGroupsAndRolesReferToEachOtherBySlugAndPeopleByUPN(t *testing.T) {
	e, p := newExporter(t)
	ctx := t.Context()
	person := func(name, upn string) string {
		t.Helper()
		var id string
		if err := e.Pool.QueryRow(ctx, `INSERT INTO users (display_name, email) VALUES ($1, $2) RETURNING id::text`, name, upn).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	olga, mia := person("Olga", "olga@firm.example"), person("Mia", "mia@firm.example")
	policy, err := p.Create(ctx, policies.Draft{Name: "Dev standard", Kind: policies.Grant,
		Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(`2`)}})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := e.Groups.Create(ctx, groups.Draft{Name: "Research", Owners: []string{olga}})
	if err != nil {
		t.Fatal(err)
	}
	quants, err := e.Groups.Create(ctx, groups.Draft{Name: "Quant Research", Owners: []string{olga}, Parents: []string{parent.ID}})
	if err != nil {
		t.Fatal(err)
	}
	link := "3f2c0a9e-6f0b-4c2e-9d1a-5b7e8c9d0a1b"
	if err := e.Groups.AddLink(ctx, quants.ID, groups.Link{Provider: "microsoft", Ref: link, Name: "SG-Quant"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Groups.AddMembers(ctx, quants.ID, olga, []string{mia}, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.Attach(ctx, quants.ID, policy.ID); err != nil {
		t.Fatal(err)
	}
	var role string
	if err := e.Pool.QueryRow(ctx, `INSERT INTO roles (name, description, permissions_json) VALUES ('desk-lead', 'Leads a desk', '["groups.read","igloos.read_any"]') RETURNING id::text`).Scan(&role); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json, reason) VALUES ($1, 'user', $2, jsonb_build_object('type', 'groups', 'group_ids', jsonb_build_array($3::text), 'include_descendants', true), 'Desk lead')`,
		`INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json) VALUES ($1, 'entra_group', '` + link + `', '{"type":"global"}')`,
	} {
		args := []any{role, mia, quants.ID}
		if !strings.Contains(sql, "$2") {
			args = args[:1]
		}
		if _, err := e.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	bundle, m, err := e.Export(ctx, Selection{Kinds: []string{"groups", "roles", "role_assignments"}, GroupMembers: true}, "yaml", Person{Name: "Carol"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Counts["groups"] < 2 || m.Counts["roles"] < 1 || m.Counts["role_assignments"] != 1 || !m.Selection.GroupMembers {
		t.Fatalf("manifest = %+v", m)
	}
	_, files, _, err := Read(bundle)
	if err != nil {
		t.Fatal(err)
	}
	var g groupFile
	if err := yaml.Unmarshal(files["groups/quant-research.yaml"], &g); err != nil {
		t.Fatalf("group: %v (files %v)", err, keys(files))
	}
	if !slices.Equal(g.Owners, []string{"olga@firm.example"}) || !slices.Equal(g.Parents, []string{"research"}) ||
		!slices.Equal(g.Policies, []string{"dev-standard"}) || len(g.ExternalLinks) != 1 || g.ExternalLinks[0].Ref != link ||
		len(g.Members) != 1 || g.Members[0].UPN != "mia@firm.example" {
		t.Fatalf("group = %+v", g)
	}
	var r roleFile
	if err := yaml.Unmarshal(files["roles/desk-lead.yaml"], &r); err != nil || !slices.Equal(r.Permissions, []string{"groups.read", "igloos.read_any"}) {
		t.Fatalf("role = %+v, %v", r, err)
	}
	var a assignmentsFile
	if err := yaml.Unmarshal(files["role-assignments/desk-lead.yaml"], &a); err != nil || len(a.Assignments) != 2 {
		t.Fatalf("assignments = %+v, %v", a, err)
	}
	byGroup, byUser := a.Assignments[0], a.Assignments[1]
	if byGroup.EntraGroup != link || byGroup.Scope.Type != "global" ||
		byUser.User != "mia@firm.example" || !slices.Equal(byUser.Scope.Groups, []string{"quant-research"}) || !byUser.Scope.IncludeDescendants {
		t.Fatalf("assignments = %+v", a.Assignments)
	}

	_, files, _, err = Read(must(e.Export(ctx, Selection{Kinds: []string{"groups"}}, "yaml", Person{Name: "Carol"}, nil)))
	if err != nil || bytes.Contains(files["groups/quant-research.yaml"], []byte("mia@")) {
		t.Fatalf("members are left out unless asked for: %s, %v", files["groups/quant-research.yaml"], err)
	}
}

func must(b []byte, _ Manifest, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

func TestCataloguesExportByIDWithoutSecretsOrDisks(t *testing.T) {
	e, _ := newExporter(t)
	ctx := t.Context()
	var olga, campaign string
	if err := e.Pool.QueryRow(ctx, `INSERT INTO users (display_name, email) VALUES ('Olga', 'olga@firm.example') RETURNING id::text`).Scan(&olga); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO egress_sets (id, name, domains, owner_id, review_due_at) VALUES ('market-data', 'Market data', '{b.example,a.example}', '` + olga + `', '2027-03-01')`,
		`INSERT INTO package_registries (id, name, ecosystem, url, auth_type, auth_secret_name) VALUES ('pypi-mirror', 'PyPI mirror', 'pip', 'https://pypi.firm.example/simple', 'basic', 'pypi-mirror-token')`,
		`INSERT INTO package_profiles (id, name, entries_json) VALUES ('python', 'Python', '{"pip":["pypi-mirror"]}')`,
		`INSERT INTO ca_bundles (id, name, pem) VALUES ('firm-root', 'Firm root', 'not really a certificate')`,
		`INSERT INTO secrets_catalog (id, name, keyvault_secret_name, env_var_name, owner_user_id) VALUES ('market-key', 'Market key', 'market-data-api-key', 'MARKET_KEY', '` + olga + `')`,
		`INSERT INTO templates (id, version, name, flavour, vmid, enrol_key_hash, status) VALUES ('code', '2026.12.1', 'Code', 'code', 9000, '\\x01', 'current'), ('code', '2026.11.1', 'Code', 'code', 9001, '\\x02', 'deprecated')`,
		`INSERT INTO access_review_campaigns (name, reviewer_rule, reviewer_ids, cadence, start_at, due_at, auto_action_on_no_response, status, created_by)
		 VALUES ('Old one-off', 'named_users', ARRAY['` + olga + `']::uuid[], 'one_off', now() - interval '60 days', now() - interval '30 days', 'keep', 'closed', '` + olga + `')`,
	} {
		if _, err := e.Pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := e.Pool.QueryRow(ctx, `INSERT INTO access_review_campaigns (name, reviewer_rule, reviewer_ids, cadence, start_at, due_at, auto_action_on_no_response, status, created_by)
		VALUES ('Quarterly', 'named_users', ARRAY[$1::uuid], 'quarterly', now(), now() + interval '14 days', 'remove', 'open', $1) RETURNING id::text`, olga).Scan(&campaign); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Pool.Exec(ctx, `INSERT INTO access_review_campaigns (name, reviewer_rule, reviewer_ids, cadence, start_at, due_at, auto_action_on_no_response, status, created_by, previous_id)
		VALUES ('Quarterly', 'named_users', ARRAY[$1::uuid], 'quarterly', now() + interval '90 days', now() + interval '104 days', 'remove', 'scheduled', $1, $2)`, olga, campaign); err != nil {
		t.Fatal(err)
	}

	bundle, m, err := e.Export(ctx, Selection{Kinds: []string{"egress_sets", "package_registries", "package_profiles", "ca_bundles", "secrets", "templates", "access_reviews"}},
		"yaml", Person{Name: "Carol"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, files, _, err := Read(bundle)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"egress-sets/market-data.yaml", "package-registries/pypi-mirror.yaml", "package-profiles/python.yaml",
		"ca-bundles/firm-root.yaml", "secrets/market-key.yaml", "templates/code.yaml", "access-reviews/quarterly.yaml"}
	for _, name := range want {
		if files[name] == nil {
			t.Errorf("no %s in %v", name, keys(files))
		}
	}
	if m.Counts["access_reviews"] != 1 {
		t.Errorf("access review definitions = %d; want only the next quarterly run", m.Counts["access_reviews"])
	}
	var set egressSetFile
	if err := yaml.Unmarshal(files["egress-sets/market-data.yaml"], &set); err != nil || set.Owner != "olga@firm.example" ||
		!slices.Equal(set.Domains, []string{"a.example", "b.example"}) || set.ReviewDue != "2027-03-01" {
		t.Errorf("egress set = %+v, %v", set, err)
	}
	var secret secretFile
	if err := yaml.Unmarshal(files["secrets/market-key.yaml"], &secret); err != nil || secret.VaultName != "market-data-api-key" || secret.Owner != "olga@firm.example" {
		t.Errorf("secret = %+v, %v", secret, err)
	}
	var tpl templateFile
	if err := yaml.Unmarshal(files["templates/code.yaml"], &tpl); err != nil || len(tpl.Versions) != 2 || bytes.Contains(files["templates/code.yaml"], []byte("vmid")) {
		t.Errorf("template = %s, %v", files["templates/code.yaml"], err)
	}
	var review accessReviewFile
	if err := yaml.Unmarshal(files["access-reviews/quarterly.yaml"], &review); err != nil || review.Cadence != "quarterly" ||
		!slices.Equal(review.Reviewers, []string{"olga@firm.example"}) || review.StartAt.Before(time.Now().AddDate(0, 0, 80)) {
		t.Errorf("review = %+v, %v", review, err)
	}
}

func TestOneObjectExportsAsItsBundleFile(t *testing.T) {
	e, p := newExporter(t)
	ctx := t.Context()
	var olga string
	if err := e.Pool.QueryRow(ctx, `INSERT INTO users (display_name, email) VALUES ('Olga', 'olga@firm.example') RETURNING id::text`).Scan(&olga); err != nil {
		t.Fatal(err)
	}
	policy, err := p.Create(ctx, policies.Draft{Name: "Dev standard", Kind: policies.Grant,
		Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(`3`)}})
	if err != nil {
		t.Fatal(err)
	}
	quants, err := e.Groups.Create(ctx, groups.Draft{Name: "Quant Research", Owners: []string{olga}})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Attach(ctx, quants.ID, policy.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Groups.Create(ctx, groups.Draft{Name: "Other desk", Owners: []string{olga}}); err != nil {
		t.Fatal(err)
	}

	name, body, err := e.Object(ctx, "groups", quants.ID, ObjectOptions{Format: "yaml", Entitlements: true})
	if err != nil {
		t.Fatal(err)
	}
	var g groupFile
	if err := yaml.Unmarshal(body, &g); err != nil || name != "quant-research.yaml" || g.Name != "Quant Research" ||
		!slices.Equal(g.Policies, []string{"dev-standard"}) || g.Entitlements["igloos.max_igloos"] != 3 {
		t.Fatalf("%s = %s, %v", name, body, err)
	}
	_, body, err = e.Object(ctx, "groups", quants.ID, ObjectOptions{Format: "json"})
	if err != nil || bytes.Contains(body, []byte("entitlements")) || !json.Valid(body) {
		t.Fatalf("entitlements are left out unless asked for: %s, %v", body, err)
	}

	name, body, err = e.Object(ctx, "settings", "config_export_import", ObjectOptions{Format: "yaml"})
	if err != nil || !strings.HasSuffix(name, "-configuration-export-and-import.yaml") || !bytes.Contains(body, []byte("configio.signing_key_ref")) {
		t.Fatalf("settings %s = %s, %v", name, body, err)
	}
	var role string
	if err := e.Pool.QueryRow(ctx, `INSERT INTO roles (name, permissions_json) VALUES ('desk-lead', '["groups.read"]') RETURNING id::text`).Scan(&role); err != nil {
		t.Fatal(err)
	}
	name, body, err = e.Object(ctx, "role_assignments", role, ObjectOptions{Format: "yaml"})
	if err != nil || name != "desk-lead.yaml" || !bytes.Contains(body, []byte("role: desk-lead")) {
		t.Fatalf("a role given to nobody: %s = %s, %v", name, body, err)
	}

	for _, c := range []struct{ kind, id string }{
		{"groups", "00000000-0000-0000-0000-000000000000"}, {"settings", "all"}, {"settings", "nope"}, {"egress_sets", "nope"},
		{"role_assignments", "00000000-0000-0000-0000-000000000000"},
	} {
		if _, _, err := e.Object(ctx, c.kind, c.id, ObjectOptions{Format: "yaml"}); !errors.Is(err, ErrNoObject) {
			t.Errorf("%s/%s: err = %v; want ErrNoObject", c.kind, c.id, err)
		}
	}
	var problem *Problem
	if _, _, err := e.Object(ctx, "nope", "x", ObjectOptions{Format: "yaml"}); !errors.As(err, &problem) {
		t.Errorf("unknown kind: err = %v", err)
	}
}

func TestAScopedExportHoldsOnlyWhatTheScopeCovers(t *testing.T) {
	e, _ := newExporter(t)
	ctx := t.Context()
	var olga string
	if err := e.Pool.QueryRow(ctx, `INSERT INTO users (display_name, email) VALUES ('Olga', 'olga@firm.example') RETURNING id::text`).Scan(&olga); err != nil {
		t.Fatal(err)
	}
	quants, err := e.Groups.Create(ctx, groups.Draft{Name: "Quant Research", Owners: []string{olga}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Groups.Create(ctx, groups.Draft{Name: "Other desk", Owners: []string{olga}}); err != nil {
		t.Fatal(err)
	}
	var role string
	if err := e.Pool.QueryRow(ctx, `INSERT INTO roles (name, permissions_json) VALUES ('desk-lead', '["groups.read"]') RETURNING id::text`).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Pool.Exec(ctx, `INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json) VALUES
		($1, 'user', $2, jsonb_build_object('type', 'groups', 'group_ids', jsonb_build_array($3::text))),
		($1, 'user', $2, '{"type":"global"}')`, role, olga, quants.ID); err != nil {
		t.Fatal(err)
	}
	for _, g := range []string{`ARRAY[$2::uuid]`, `NULL`} {
		args := []any{olga, quants.ID}
		if g == `NULL` {
			args = args[:1]
		}
		if _, err := e.Pool.Exec(ctx, `INSERT INTO access_review_campaigns (name, scope_group_ids, reviewer_rule, reviewer_ids, cadence, start_at, due_at, auto_action_on_no_response, status, created_by)
			VALUES ('Review `+g[:4]+`', `+g+`, 'named_users', ARRAY[$1::uuid], 'one_off', now(), now() + interval '14 days', 'keep', 'open', $1)`, args...); err != nil {
			t.Fatal(err)
		}
	}
	within := Within(func(on roles.Resource) bool { return slices.Contains(on.GroupIDs, quants.ID) })

	bundle, m, err := e.Export(ctx, Selection{Kinds: ScopedKinds}, "yaml", Person{Name: "Gail"}, within)
	if err != nil {
		t.Fatal(err)
	}
	_, files, _, err := Read(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Selection.Scoped || m.Counts["groups"] != 1 || files["groups/quant-research.yaml"] == nil || m.Counts["access_reviews"] != 1 {
		t.Fatalf("manifest %+v, files %v", m, keys(files))
	}
	var a assignmentsFile
	if err := yaml.Unmarshal(files["role-assignments/desk-lead.yaml"], &a); err != nil || len(a.Assignments) != 1 || a.Assignments[0].Scope.Type != "groups" {
		t.Fatalf("assignments = %+v, %v", a, err)
	}
	var outside *Outside
	for _, sel := range []Selection{{Kinds: []string{"policies"}}, {Settings: []string{"all"}}, {Kinds: []string{"groups", "egress_sets"}}} {
		if _, _, err := e.Export(ctx, sel, "yaml", Person{Name: "Gail"}, within); !errors.As(err, &outside) {
			t.Errorf("%+v: err = %v; want Outside", sel, err)
		}
	}
	if _, _, err := e.Object(ctx, "settings", "config_export_import", ObjectOptions{Format: "yaml", Within: within}); !errors.As(err, &outside) {
		t.Errorf("a settings category: err = %v; want Outside", err)
	}
	if _, _, err := e.Object(ctx, "groups", quants.ID, ObjectOptions{Format: "yaml", Within: within}); err != nil {
		t.Errorf("a group in scope: %v", err)
	}
	if _, err := e.Pool.Exec(ctx, `INSERT INTO igloos (owner_id, name, template_id) VALUES ($1, 'olgas-box', 'base')`, olga); err != nil {
		t.Fatal(err)
	}
	if _, m, err := e.Export(ctx, Selection{Kinds: []string{"igloos"}}, "yaml", Person{Name: "Gail"}, within); err != nil || m.Counts["igloos"] != 0 {
		t.Fatalf("an igloo whose owner is outside the scope: %+v, %v", m, err)
	}
	if err := e.Groups.AddMembers(ctx, quants.ID, olga, []string{olga}, nil); err != nil {
		t.Fatal(err)
	}
	if _, m, err := e.Export(ctx, Selection{Kinds: []string{"igloos"}}, "yaml", Person{Name: "Gail"}, within); err != nil || m.Counts["igloos"] != 1 {
		t.Fatalf("an igloo whose owner is inside the scope: %+v, %v", m, err)
	}
	all, _ := e.Groups.List(ctx)
	for _, g := range all {
		if g.ID != quants.ID {
			if _, _, err := e.Object(ctx, "groups", g.ID, ObjectOptions{Format: "yaml", Within: within}); !errors.Is(err, ErrNoObject) {
				t.Errorf("group %s outside the scope: err = %v", g.Name, err)
			}
		}
	}
}

func TestIglooConfigurationsExportAsStartingIgluYml(t *testing.T) {
	e, _ := newExporter(t)
	ctx := t.Context()
	person := func(name, upn string) string {
		t.Helper()
		var id string
		if err := e.Pool.QueryRow(ctx, `INSERT INTO users (display_name, email) VALUES ($1, $2) RETURNING id::text`, name, upn).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	olga, mia := person("Olga", "olga@firm.example"), person("Mia", "mia@firm.example")
	var igloo string
	if err := e.Pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, template_id, settings_json) VALUES
		($1, 'quant-lab', 'python-data', '{"igloos.cores": 2, "igloos.memory_mb": 4096, "igloos.disk_gb": 20, "network.egress_sets": ["python-docs"],
		  "packages.package_profiles": [], "secrets.secret_names": ["MARKET_TOKEN"], "features.sudo": false}') RETURNING id::text`, olga).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO igloos (owner_id, name, template_id) VALUES ('` + mia + `', 'mias-box', 'base')`,
		`INSERT INTO igloo_presets (user_id, name, template_id, settings) VALUES ('` + olga + `', 'Big box', 'base', '{"igloos.cores": 8}')`,
	} {
		if _, err := e.Pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}

	name, body, err := e.IglooSettings(ctx, igloo, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	var f iglooFile
	if err := yaml.Unmarshal(body, &f); err != nil || name != "quant-lab.yaml" || f.Version != 1 || f.Template != "python-data" ||
		f.Size == nil || f.Size.Cores != 2 || f.Network == nil || !slices.Equal(f.Network.EgressSets, []string{"python-docs"}) || f.Packages != nil ||
		!slices.Equal(f.Secrets, []string{"MARKET_TOKEN"}) || f.Owner != "olga@firm.example" || f.Settings["features.sudo"] != false {
		t.Fatalf("%s = %s, %v", name, body, err)
	}
	if bytes.Contains(body, []byte("vmid")) || bytes.Contains(body, []byte("agent")) {
		t.Fatalf("an igloo file holds no machine details: %s", body)
	}

	bundle, m, err := e.Personal(ctx, olga, "yaml", Person{Name: "Olga", UPN: "olga@firm.example"})
	if err != nil {
		t.Fatal(err)
	}
	_, files, signed, err := Read(bundle)
	if err != nil || !signed || m.Selection.Owner != "olga@firm.example" || m.Counts["igloos"] != 1 || m.Counts["presets"] != 1 ||
		files["igloos/olga-firm-example/quant-lab.yaml"] == nil || files["presets/olga-firm-example/big-box.yaml"] == nil {
		t.Fatalf("personal bundle: manifest %+v, files %v, %v", m, keys(files), err)
	}
	_, m, err = e.Export(ctx, Selection{Kinds: []string{"igloos"}}, "yaml", Person{Name: "Carol"}, nil)
	if err != nil || m.Counts["igloos"] != 2 || m.Selection.Owner != "" {
		t.Fatalf("everyone's igloos: %+v, %v", m, err)
	}
	if _, _, err := e.IglooSettings(ctx, "00000000-0000-0000-0000-000000000000", "yaml"); !errors.Is(err, ErrNoObject) {
		t.Fatalf("a missing igloo: %v", err)
	}
}
