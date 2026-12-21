package configio

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/policies"
)

func actions(v Validation) map[string]string {
	out := map[string]string{}
	for _, o := range v.Objects {
		out[o.Path] = o.Action
	}
	return out
}

func TestValidateDiffsABundleAgainstIgluNow(t *testing.T) {
	e, p := newExporter(t)
	ctx := t.Context()
	var olga string
	if err := e.Pool.QueryRow(ctx, `INSERT INTO users (display_name, email) VALUES ('Olga', 'olga@firm.example') RETURNING id::text`).Scan(&olga); err != nil {
		t.Fatal(err)
	}
	policy, err := p.Create(ctx, policies.Draft{Name: "Dev standard", Kind: policies.Grant, Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(`2`)}})
	if err != nil {
		t.Fatal(err)
	}
	quants, err := e.Groups.Create(ctx, groups.Draft{Name: "Quants", Owners: []string{olga}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Groups.AddLink(ctx, quants.ID, groups.Link{Provider: "microsoft", Ref: "3f2c0a9e-6f0b-4c2e-9d1a-5b7e8c9d0a1b", Name: "SG-Quant"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Attach(ctx, quants.ID, policy.ID); err != nil {
		t.Fatal(err)
	}
	sel := Selection{Settings: []string{"all"}, Kinds: []string{"policies", "groups"}}
	bundle := must(e.Export(ctx, sel, "yaml", Person{Name: "Carol"}, nil))

	v, err := e.Validate(ctx, bundle, olga)
	if err != nil {
		t.Fatal(err)
	}
	if v.ID == "" || v.Signature.Status != "trusted" || len(v.Problems) != 0 || len(v.Warnings) != 0 || len(v.Mappings) != 0 {
		t.Fatalf("validation = %+v", v)
	}
	for path, a := range actions(v) {
		if a != "unchanged" {
			t.Errorf("%s: %s, want unchanged", path, a)
		}
	}
	var stored int
	if err := e.Pool.QueryRow(ctx, `SELECT count(*) FROM config_imports WHERE id = $1 AND status = 'validated' AND created_by = $2 AND length(bundle) = $3`,
		v.ID, olga, len(bundle)).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("config_imports: %d, %v", stored, err)
	}

	// Iglu moves on: the group changes, a policy appears; the bundle's
	// policy version number alone is not a change.
	if _, err := e.Pool.Exec(ctx, `UPDATE groups SET description = 'Changed here' WHERE id = $1`, quants.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, policies.Draft{Name: "Newer", Kind: policies.Grant, Fields: map[string]json.RawMessage{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Pool.Exec(ctx, `UPDATE policies SET version = version + 5 WHERE id = $1`, policy.ID); err != nil {
		t.Fatal(err)
	}
	v, err = e.Validate(ctx, bundle, "")
	if err != nil {
		t.Fatal(err)
	}
	got := actions(v)
	if got["groups/quants"] != "update" || got["policies/newer"] != "delete" || got["policies/dev-standard"] != "unchanged" {
		t.Fatalf("actions = %v", got)
	}
	if got["settings/01-general"] != "unchanged" {
		t.Fatalf("settings: %v", got)
	}
}

func TestValidateFindsWhatAnImportCannotUse(t *testing.T) {
	e, _ := newExporter(t)
	ctx := t.Context()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	foreign := Key{ID: KeyID(public), Public: public, private: private}
	m := Manifest{IgluVersion: "other", SchemaVersion: SchemaVersion, Format: "yaml", Selection: Selection{Settings: []string{"all"}, Kinds: []string{"groups", "roles"}}}
	files := []file{
		{kind: "groups", path: "groups/traders", object: &groupFile{Slug: "traders", Name: "Traders", Owners: []string{"nobody@elsewhere.example"},
			Policies: []string{"missing-policy"}, ExternalLinks: []groupLink{{Provider: "microsoft", Ref: "unknown-entra-id"}}}},
		{kind: "roles", path: "roles/odd", object: &roleFile{Slug: "odd", Name: "Odd", Permissions: []string{"groups.read", "made.up"}, Parents: []string{}}},
		{kind: "settings", path: "settings/01-general", object: &settingsFile{Category: "general", Settings: map[string]any{"no.such.setting": 1}}},
	}
	bundle, err := write(m, files, foreign)
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.Validate(ctx, bundle, "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Signature.Status != "foreign" || len(v.Warnings) != 1 {
		t.Fatalf("signature = %+v, warnings %v", v.Signature, v.Warnings)
	}
	problems := strings.Join(v.Problems, "\n")
	for _, want := range []string{`policies "missing-policy"`, "made.up", "no.such.setting"} {
		if !strings.Contains(problems, want) {
			t.Errorf("problems lack %q:\n%s", want, problems)
		}
	}
	if len(v.Mappings) != 2 || v.Mappings[0].Type != "user" || v.Mappings[1].Type != "microsoft" ||
		!slices.Equal(v.Mappings[0].UsedBy, []string{"groups/traders"}) {
		t.Fatalf("mappings = %+v", v.Mappings)
	}

	// An unknown field, a folder Iglu does not read, a newer schema and a
	// broken signature each say so.
	files[0].object = map[string]any{"slug": "traders", "name": "Traders", "colour": "red"}
	files = append(files, file{kind: "users", path: "users/x", object: map[string]any{"a": 1}})
	bundle, err = write(m, files, foreign)
	if err != nil {
		t.Fatal(err)
	}
	if v, err = e.Validate(ctx, bundle, ""); err != nil || len(v.Problems) != 2 || !strings.Contains(v.Problems[0]+v.Problems[1], "colour") {
		t.Fatalf("problems = %q, %v", v.Problems, err)
	}
	m.SchemaVersion = 2
	bundle, err = write(m, files[1:2], foreign)
	if err != nil {
		t.Fatal(err)
	}
	if v, err = e.Validate(ctx, bundle, ""); err != nil || len(v.Problems) != 1 || !strings.Contains(v.Problems[0], "schema version 2") || v.ID != "" {
		t.Fatalf("schema: %+v, %v", v, err)
	}
	var out bytes.Buffer
	if err := rezip(bundle, &out, "manifest.sig", func([]byte) []byte { return []byte("AAAA\n") }); err != nil {
		t.Fatal(err)
	}
	if v, err = e.Validate(ctx, out.Bytes(), ""); err != nil || v.Signature.Status != "unsigned" {
		t.Fatalf("unsigned: %+v, %v", v.Signature, err)
	}
	if v, err = e.Validate(ctx, []byte("not a zip"), ""); err != nil || len(v.Problems) != 1 || v.ID != "" || v.Signature.Status != "unsigned" {
		t.Fatalf("not a zip: %+v, %v", v, err)
	}
}

// A dry run nobody imports is not kept for ever; a proposed or applied
// import is.
func TestDryRunsNobodyImportedAreDropped(t *testing.T) {
	e, _ := newExporter(t)
	ctx := t.Context()
	if _, err := e.Pool.Exec(ctx, `INSERT INTO config_imports (bundle, manifest_json, diff_json, status, created_at)
		SELECT 'x', '{}', '{}', s, $1::timestamptz - make_interval(days => d)
		FROM (VALUES ('validated', 31), ('validated', 29), ('proposed', 31), ('applied', 31)) v(s, d)`, e.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.DropStaleImports(ctx); err != nil {
		t.Fatal(err)
	}
	var left string
	if err := e.Pool.QueryRow(ctx, `SELECT string_agg(status, ' ' ORDER BY status) FROM config_imports`).Scan(&left); err != nil || left != "applied proposed validated" {
		t.Fatalf("left %q, %v", left, err)
	}
}
