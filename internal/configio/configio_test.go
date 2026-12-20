package configio

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/policies"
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
		Now: func() time.Time { return at }}, p
}

func TestAnExportIsASignedBundleOfOneFilePerObject(t *testing.T) {
	e, p := newExporter(t)
	ctx := t.Context()
	if _, err := p.Create(ctx, policies.Draft{Name: "Dev & Quants", Kind: policies.Grant,
		Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(`3`)}}); err != nil {
		t.Fatal(err)
	}
	me := Person{Name: "Carol Clark", UPN: "carol@example.com"}

	bundle, m, err := e.Export(ctx, Selection{Settings: []string{"all"}, Kinds: []string{"policies"}}, "yaml", me)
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

	again, _, err := e.Export(ctx, Selection{Settings: []string{"all"}, Kinds: []string{"policies"}}, "yaml", me)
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

	history, m, err := e.Export(ctx, Selection{Kinds: []string{"policies"}, PolicyVersions: "all"}, "json", me)
	if err != nil || m.Format != "json" || m.Counts["settings"] != 0 {
		t.Fatalf("json export: %+v, %v", m, err)
	}
	if _, files, signed, err := Read(history); err != nil || !signed || files["manifest.json"] == nil || files["policies/dev-and-quants.json"] == nil {
		t.Fatalf("json bundle: signed %v, %v, files %v", signed, err, keys(files))
	}

	for _, bad := range []Selection{{}, {Settings: []string{"nope"}}, {Kinds: []string{"users"}}, {Kinds: []string{"policies"}, PolicyVersions: "some"}} {
		if _, _, err := e.Export(ctx, bad, "yaml", me); err == nil {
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

func TestTheSigningKeyComesFromKeyVaultWhenNamed(t *testing.T) {
	e, _ := newExporter(t)
	ctx := t.Context()
	seed := bytes.Repeat([]byte{9}, 32)
	want := KeyID(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
	ref := "iglu-config-signing"
	e.Keys.Ref = func() string { return ref }

	if _, err := e.Keys.Current(ctx); err == nil {
		t.Fatal("a named key with no vault was used")
	}
	e.Keys.Vault = secrets.Fake{ref: base64.StdEncoding.EncodeToString(seed), "short": "c2hvcnQ="}
	bundle, m, err := e.Export(ctx, Selection{Kinds: []string{"policies"}}, "yaml", Person{Name: "Carol"})
	if err != nil || m.Signature.KeyID != want {
		t.Fatalf("signed with %q, %v; want the vault's key %q", m.Signature.KeyID, err, want)
	}
	if _, _, signed, err := Read(bundle); err != nil || !signed {
		t.Fatalf("read back: signed %v, %v", signed, err)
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
