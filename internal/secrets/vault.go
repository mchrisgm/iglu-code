package secrets

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// Vault is the secrets store Iglu reads values from: Azure Key Vault,
// HashiCorp Vault or OpenBao. Iglu reads with its own identity; users never
// reach the store (spec §12.10, §37).
type Vault interface {
	// Secret returns the current version of the named secret, or
	// ErrNoSecret when the store has none by that name.
	Secret(ctx context.Context, name string) (string, error)
}

// ErrNoSecret means the store has no secret by that name.
var ErrNoSecret = errors.New("secrets: the secrets store has no such secret")

// KeyVault reads Azure Key Vault.
type KeyVault struct{ client *azsecrets.Client }

// VaultURL checks AZURE_KEYVAULT_URL: an https address with no path.
func VaultURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return "", errors.New("must be the vault's address, such as https://firm-iglu.vault.azure.net")
	}
	return "https://" + u.Host, nil
}

// Credential picks Iglu's identity for the vault from the standard Azure
// variables: a client secret or certificate when AZURE_CLIENT_SECRET or
// AZURE_CLIENT_CERTIFICATE_PATH is set, otherwise the managed identity (a
// user-assigned one when AZURE_CLIENT_ID names it). No developer sign-ins
// such as the Azure CLI, so the server never borrows a person's access.
func Credential(getenv func(string) string) (azcore.TokenCredential, error) {
	if getenv("AZURE_CLIENT_SECRET") != "" || getenv("AZURE_CLIENT_CERTIFICATE_PATH") != "" {
		return azidentity.NewEnvironmentCredential(nil)
	}
	var opts azidentity.ManagedIdentityCredentialOptions
	if id := getenv("AZURE_CLIENT_ID"); id != "" {
		opts.ID = azidentity.ClientID(id)
	}
	return azidentity.NewManagedIdentityCredential(&opts)
}

// Timed is the client options that time and count every request to the vault
// as the external system "keyvault" (spec §19.2). A nil next is Go's default
// transport.
func Timed(next http.RoundTripper) *azsecrets.ClientOptions {
	return &azsecrets.ClientOptions{ClientOptions: policy.ClientOptions{
		Transport: &http.Client{Transport: metrics.Transport{Next: next, System: metrics.To(metrics.KeyVault)}},
	}}
}

// NewKeyVault returns a KeyVault at vaultURL, already checked by VaultURL.
func NewKeyVault(vaultURL string, cred azcore.TokenCredential, opts *azsecrets.ClientOptions) (*KeyVault, error) {
	c, err := azsecrets.NewClient(vaultURL, cred, opts)
	if err != nil {
		return nil, fmt.Errorf("secrets: key vault: %w", err)
	}
	return &KeyVault{client: c}, nil
}

// Secret implements Vault. An empty version asks for the current one.
func (v *KeyVault) Secret(ctx context.Context, name string) (string, error) {
	resp, err := v.client.GetSecret(ctx, name, "", nil)
	var re *azcore.ResponseError
	switch {
	case errors.As(err, &re) && re.StatusCode == http.StatusNotFound:
		return "", ErrNoSecret
	case err != nil:
		// The SDK's error carries the request and the vault's answer, never
		// a value, so it is safe to wrap.
		return "", fmt.Errorf("secrets: key vault: %w", err)
	case resp.Value == nil:
		return "", ErrNoSecret
	}
	metrics.SecretsFetched.Inc()
	return *resp.Value, nil
}

// Fake is the vault of mock mode (spec §30): fixed values by name.
type Fake map[string]string

// Secret implements Vault.
func (f Fake) Secret(_ context.Context, name string) (string, error) {
	v, ok := f[name]
	if !ok {
		return "", ErrNoSecret
	}
	metrics.SecretsFetched.Inc()
	return v, nil
}
