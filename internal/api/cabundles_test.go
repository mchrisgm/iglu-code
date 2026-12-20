package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"testing"
	"time"
)

func testCAPEM(t *testing.T) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Firm Root CA"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestCABundlesAreManagedByCatalogueAdmins(t *testing.T) {
	s, pool := authServer(t)
	frank := signIn(t, s, "microsoft", "frank") // policy admin: manages the catalogues
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	dave := signIn(t, s, "microsoft", "dave")   // no role
	const path = "/api/admin/ca-bundles"
	body := func(v map[string]any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	cert := testCAPEM(t)
	draft := body(map[string]any{"id": "firm-root", "name": "Firm root", "pem": cert})

	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}
	expect("no role", http.MethodGet, path, "", dave, http.StatusForbidden, "forbidden")
	expect("an auditor creates", http.MethodPost, path, draft, erin, http.StatusForbidden, "forbidden")

	rec := send(s, http.MethodPost, path, draft, frank)
	made := decode[CABundle](t, rec)
	if rec.Code != http.StatusCreated || made.Pem != cert || len(made.Certificates) != 1 || made.Certificates[0].Subject != "CN=Firm Root CA" || !made.Certificates[0].Ca {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, path, body(map[string]any{"id": "other", "name": "Other", "pem": "not a certificate"}), frank)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Details == nil || (*e.Details)["field"] != "pem" {
		t.Errorf("text that is no certificate = %d %s", rec.Code, rec.Body)
	}
	if list := decode[ListCABundles200JSONResponse](t, send(s, http.MethodGet, path, "", erin)); len(list.Bundles) != 1 {
		t.Errorf("an auditor lists %+v", list)
	}

	registry := `{"id":"nexus-pypi","name":"Internal PyPI","ecosystem":"pip","url":"https://nexus.firm.example/simple/","ca_bundle":"firm-root"}`
	rec = send(s, http.MethodPost, "/api/admin/package-registries", registry, frank)
	if reg := decode[PackageRegistry](t, rec); rec.Code != http.StatusCreated || reg.CaBundle != "firm-root" {
		t.Fatalf("a registry with the bundle = %d %s", rec.Code, rec.Body)
	}
	expect("a bundle in use", http.MethodDelete, path+"/firm-root", "", frank, http.StatusConflict, "in_use")
	expect("the registry", http.MethodDelete, "/api/admin/package-registries/nexus-pypi", "", frank, http.StatusNoContent, "")

	change := body(map[string]any{"name": "Firm root CA", "pem": cert, "version": 1})
	rec = send(s, http.MethodPut, path+"/firm-root", change, frank)
	if got := decode[CABundle](t, rec); rec.Code != http.StatusOK || got.Version != 2 || got.Name != "Firm root CA" {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	expect("a stale version", http.MethodPut, path+"/firm-root", change, frank, http.StatusConflict, "stale")
	expect("a missing bundle", http.MethodGet, path+"/missing", "", erin, http.StatusNotFound, "not_found")
	expect("delete", http.MethodDelete, path+"/firm-root", "", frank, http.StatusNoContent, "")

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'ca_bundle.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "ca_bundle.create,ca_bundle.change,ca_bundle.delete" {
		t.Errorf("audited %q", actions)
	}
}

// A proposed bundle is tried in a transaction that is rolled back, so it is
// stored only once a second admin approves it.
func TestAProposedCABundleWaitsForApproval(t *testing.T) {
	s, _ := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "lucy") // a second approver: four-eyes
	pemText, _ := json.Marshal(testCAPEM(t))
	rec := propose(s, http.MethodPost, "/api/admin/ca-bundles", `{"id":"firm-root","name":"Firm root","pem":`+string(pemText)+`}`, "New root", carol)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("propose = %d %s", rec.Code, rec.Body)
	}
	if _, err := s.caBundles.Get(t.Context(), "firm-root"); err == nil {
		t.Fatal("the proposal stored the bundle before approval")
	}
}
