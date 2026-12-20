package packages

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"
)

// testCA returns a self-signed CA certificate and its key, both PEM-encoded.
func testCA(t *testing.T, name string) (cert, key string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kder, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}))
}

func TestCABundlesAreKeptAndChecked(t *testing.T) {
	r, pool := registriesDB(t)
	b := NewCABundles(pool)
	ctx := context.Background()
	root, key := testCA(t, "Firm Root CA")
	issuing, _ := testCA(t, "Firm Issuing CA")

	got, err := b.Create(ctx, "firm-root", CABundleDraft{Name: " Firm CAs ", PEM: "# exported 2026\n" + root + "\n\n" + issuing, Notes: "From PKI"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Firm CAs" || got.PEM != root+issuing || got.Version != 1 || len(got.Certificates) != 2 ||
		got.Certificates[0].Subject != "CN=Firm Root CA" || !got.Certificates[0].CA || len(got.Certificates[1].Fingerprint) != 64 {
		t.Errorf("created %+v", got)
	}
	_, err = b.Create(ctx, "firm-root", CABundleDraft{Name: "Other", PEM: root})
	problem(t, err, "id_taken", "id")
	_, err = b.Create(ctx, "other", CABundleDraft{Name: "firm cas", PEM: root})
	problem(t, err, "name_taken", "name")

	bad := map[string]CABundleDraft{
		"no certificate":  {Name: "X", PEM: "  "},
		"not PEM":         {Name: "X", PEM: "hello"},
		"a private key":   {Name: "X", PEM: root + key},
		"text after":      {Name: "X", PEM: root + "trailing"},
		"a broken body":   {Name: "X", PEM: "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"},
		"more than 64 KB": {Name: "X", PEM: root + strings.Repeat("\n", 65536)},
	}
	for what, d := range bad {
		if _, err := b.Create(ctx, "xx", d); err == nil {
			t.Errorf("%s was accepted", what)
		} else {
			problem(t, err, "invalid", "pem")
		}
	}
	_, err = b.Create(ctx, "Bad Id", CABundleDraft{Name: "X", PEM: root})
	problem(t, err, "invalid", "id")
	_, err = b.Create(ctx, "xx", CABundleDraft{PEM: root})
	problem(t, err, "invalid", "name")

	changed, err := b.Change(ctx, "firm-root", 1, CABundleDraft{Name: "Firm CAs", PEM: root})
	if err != nil || changed.Version != 2 || len(changed.Certificates) != 1 {
		t.Fatalf("changed %+v, %v", changed, err)
	}
	_, err = b.Change(ctx, "firm-root", 1, CABundleDraft{Name: "Firm CAs", PEM: root})
	problem(t, err, "conflict", "")
	_, err = b.Get(ctx, "missing")
	problem(t, err, "not_found", "")

	// A registry points at a bundle by id, and holds it in place.
	reg := RegistryDraft{Name: "Internal PyPI", Ecosystem: "pip", URL: "https://nexus.firm.example/simple/", CABundle: "firm-root", Enabled: true}
	if made, err := r.Create(ctx, "nexus-pypi", reg); err != nil || made.CABundle != "firm-root" {
		t.Fatalf("registry %+v, %v", made, err)
	}
	reg.Name, reg.CABundle = "Other", "missing"
	_, err = r.Create(ctx, "other", reg)
	problem(t, err, "invalid", "ca_bundle")
	problem(t, b.Delete(ctx, "firm-root"), "in_use", "")
	reg.Name, reg.CABundle = "Internal PyPI", ""
	if made, err := r.Change(ctx, "nexus-pypi", 1, reg); err != nil || made.CABundle != "" {
		t.Fatalf("registry without a bundle %+v, %v", made, err)
	}
	if err := b.Delete(ctx, "firm-root"); err != nil {
		t.Fatal(err)
	}
	if all, err := b.List(ctx); err != nil || len(all) != 0 {
		t.Errorf("after delete: %+v, %v", all, err)
	}
}
