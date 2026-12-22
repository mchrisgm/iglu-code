package secrets

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

type fakeCredential struct{}

func (fakeCredential) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "iglu-token", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

// vaultTransport answers as Key Vault does: a 401 challenge to a request
// without a token, then the secret or a 404.
type vaultTransport struct{ asked []string }

func (v *vaultTransport) Do(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	v.asked = append(v.asked, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
	switch {
	case r.Header.Get("Authorization") == "":
		rec.Header().Set("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://vault.azure.net"`)
		rec.WriteHeader(http.StatusUnauthorized)
	case r.URL.Path == "/secrets/market-data-api-key/":
		rec.Header().Set("Content-Type", "application/json")
		_, _ = rec.WriteString(`{"value":"s3cret","id":"https://firm.vault.azure.net/secrets/market-data-api-key/abc"}`)
	default:
		rec.Header().Set("Content-Type", "application/json")
		rec.WriteHeader(http.StatusNotFound)
		_, _ = rec.WriteString(`{"error":{"code":"SecretNotFound","message":"A secret with (name/id) missing was not found in this key vault."}}`)
	}
	resp := rec.Result()
	resp.Request = r
	return resp, nil
}

func TestKeyVaultReadsTheCurrentVersionWithIglusIdentity(t *testing.T) {
	tr := &vaultTransport{}
	v, err := NewKeyVault("https://firm.vault.azure.net", fakeCredential{}, &azsecrets.ClientOptions{ClientOptions: policy.ClientOptions{Transport: tr}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := v.Secret(t.Context(), "market-data-api-key")
	if err != nil || got != "s3cret" {
		t.Fatalf("Secret = %q, %v", got, err)
	}
	if last := tr.asked[len(tr.asked)-1]; last != "GET /secrets/market-data-api-key/ Bearer iglu-token" {
		t.Errorf("asked %q", tr.asked)
	}
	if _, err := v.Secret(t.Context(), "missing"); !errors.Is(err, ErrNoSecret) {
		t.Errorf("a missing secret = %v", err)
	}
}

// The status page and /metrics watch Key Vault like the other systems (spec §19.2).
func TestVaultRequestsAreTimedAndCounted(t *testing.T) {
	_, before := metrics.External()
	fetched := metrics.Sum(metrics.SecretsFetched)
	tr := &vaultTransport{}
	v, err := NewKeyVault("https://firm.vault.azure.net", fakeCredential{}, Timed(roundTrip(tr.Do)))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := v.Secret(t.Context(), "market-data-api-key"); err != nil || got != "s3cret" {
		t.Fatalf("Secret = %q, %v", got, err)
	}
	if _, after := metrics.External(); after[metrics.KeyVault] <= before[metrics.KeyVault] {
		t.Errorf("Key Vault requests = %v, were %v", after[metrics.KeyVault], before[metrics.KeyVault])
	}
	if got := metrics.Sum(metrics.SecretsFetched) - fetched; got != 1 {
		t.Errorf("secrets fetched = %v, want 1", got)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestVaultURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://firm.vault.azure.net":           "https://firm.vault.azure.net",
		"https://firm.vault.azure.net/":          "https://firm.vault.azure.net",
		"http://firm.vault.azure.net":            "",
		"https://firm.vault.azure.net/secrets/x": "",
		"https://me:pw@firm.vault.azure.net":     "", //nolint:gosec // G101: a made-up address, no credential
		"":                                       "",
	} {
		got, err := VaultURL(raw)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("VaultURL(%q) = %q, %v", raw, got, err)
		}
	}
}

func TestCredentialNeverBorrowsAPersonsSignIn(t *testing.T) {
	env := map[string]string{"AZURE_TENANT_ID": "t", "AZURE_CLIENT_ID": "c", "AZURE_CLIENT_SECRET": "s"}
	for k, v := range env {
		t.Setenv(k, v)
	}
	c, err := Credential(func(k string) string { return env[k] })
	if _, ok := c.(*azidentity.EnvironmentCredential); err != nil || !ok {
		t.Errorf("with a client secret: %T %v", c, err)
	}
	c, err = Credential(func(string) string { return "" })
	if _, ok := c.(*azidentity.ManagedIdentityCredential); err != nil || !ok {
		t.Errorf("with nothing set: %T %v", c, err)
	}
}
