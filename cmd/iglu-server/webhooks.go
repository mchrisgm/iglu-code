package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// secretFor is how long a secret of Iglu's own, or that Key Vault did not give
// it, is remembered: anyone may send a webhook, and must not make Iglu ask Key
// Vault each time. A changed secret works as soon.
const secretFor = time.Minute

// webhookSecrets gives the secret of a provider's webhooks (spec §11.2), from
// Key Vault under the name its setting holds; "" without one.
func webhookSecrets(config *settings.Service, vault secrets.Vault) func(context.Context, string) (string, error) {
	keys := map[string]string{source.GitHub: "source.github_webhook_secret_ref", source.AzureDevOps: "source.ado_webhook_secret_ref"}
	secret := keptSecrets(vault)
	return func(ctx context.Context, provider string) (string, error) {
		var name string
		if err := config.Decode(keys[provider], &name); err != nil || name == "" {
			return "", err
		}
		return secret(ctx, name)
	}
}

// keptSecrets reads secrets from Key Vault by name, and remembers each for a
// little.
func keptSecrets(vault secrets.Vault) func(ctx context.Context, name string) (string, error) {
	type kept struct {
		value string
		err   error
		until time.Time
	}
	var mu sync.Mutex
	known := map[string]kept{} // by name; there are as many as names set since the start
	return func(ctx context.Context, name string) (string, error) {
		if vault == nil {
			return "", errors.New("a Key Vault secret is named, and Iglu has no Key Vault")
		}
		mu.Lock()
		defer mu.Unlock()
		k := known[name]
		if time.Now().After(k.until) {
			// Not the caller's context: hanging up would be remembered as a failure.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			k.value, k.err = vault.Secret(ctx, name)
			if k.value = strings.TrimSpace(k.value); k.value == "" && k.err == nil {
				k.err = errors.New("the secret is empty")
			}
			k.until = time.Now().Add(secretFor)
			known[name] = k
		}
		return k.value, k.err
	}
}
