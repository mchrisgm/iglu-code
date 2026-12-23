package main

import (
	"context"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// countingVault counts how often it is asked.
type countingVault struct {
	secrets.Fake
	asked int
}

func (v *countingVault) Secret(ctx context.Context, name string) (string, error) {
	v.asked++
	return v.Fake.Secret(ctx, name)
}

func TestAWebhookSecretIsReadFromKeyVaultOnceAMinute(t *testing.T) {
	pool, err := store.Open(t.Context(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	config := settings.New(pool)
	set := func(key, value string) {
		if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ($1, $2)`, key, value); err != nil {
			t.Fatal(err)
		}
		if err := config.Load(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	vault := &countingVault{Fake: secrets.Fake{"github-hook": "s3cret\n"}}
	secret := webhookSecrets(config, vault)
	if got, err := secret(t.Context(), source.GitHub); got != "" || err != nil || vault.asked != 0 {
		t.Errorf("no name set = %q %v, asked %d times", got, err, vault.asked)
	}
	set("source.github_webhook_secret_ref", `"github-hook"`)
	set("source.ado_webhook_secret_ref", `"missing"`)
	for range 3 {
		if got, err := secret(t.Context(), source.GitHub); got != "s3cret" || err != nil {
			t.Errorf("GitHub's = %q %v", got, err)
		}
		if got, err := secret(t.Context(), source.AzureDevOps); got != "" || err == nil {
			t.Errorf("one Key Vault does not hold = %q %v", got, err)
		}
	}
	if vault.asked != 2 {
		t.Errorf("Key Vault was asked %d times, want once for each name", vault.asked)
	}
	if _, err := webhookSecrets(config, nil)(t.Context(), source.GitHub); err == nil {
		t.Error("a name without a Key Vault gives no error")
	}
}
