package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"

	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// branchProtectors are the firm's own identities at the providers, which
// protect new repositories' branches (spec §10.1): the GitHub App's private
// key, from Key Vault or keyFile, and a service principal at Azure DevOps.
// Settings are read at each use, so a change works at once.
func branchProtectors(config *settings.Service, vault secrets.Vault, keyFile string) map[string]source.Protector {
	secret := func(ctx context.Context, name string) (string, error) {
		if vault == nil {
			return "", errors.New("a Key Vault secret is named, and Iglu has no Key Vault")
		}
		return vault.Secret(ctx, name)
	}
	github := source.NewGitHubApp(func(ctx context.Context) (string, []byte, error) {
		var client, ref string
		if err := errors.Join(config.Decode("identity.github_client_id", &client), config.Decode("source.github_app_key_ref", &ref)); err != nil {
			return "", nil, err
		}
		if ref != "" {
			key, err := secret(ctx, ref)
			return client, []byte(key), err
		}
		if keyFile == "" {
			return client, nil, nil
		}
		key, err := os.ReadFile(keyFile) //nolint:gosec // G304: the operator names the file
		return client, key, err
	})
	azure := source.NewAzureIdentity(func(ctx context.Context) (azcore.TokenCredential, error) {
		var tenant, client, ref string
		if err := errors.Join(config.Decode("identity.entra_tenant_id", &tenant), config.Decode("source.ado_identity_client_id", &client),
			config.Decode("source.ado_identity_secret_ref", &ref)); err != nil {
			return nil, err
		}
		if tenant == "" || client == "" || ref == "" {
			return nil, source.ErrNoIdentity
		}
		value, err := secret(ctx, ref)
		if err != nil {
			return nil, err
		}
		return azidentity.NewClientSecretCredential(tenant, client, strings.TrimSpace(value), nil)
	})
	return map[string]source.Protector{source.GitHub: github, source.AzureDevOps: azure}
}

// mockProtectors stand in for them in mock mode, where GitHub's identity is
// always set up and Azure DevOps' once its settings are.
func mockProtectors(config *settings.Service) map[string]source.Protector {
	return map[string]source.Protector{source.GitHub: &source.MockProtector{}, source.AzureDevOps: &source.MockProtector{Identity: func() bool {
		var client, ref string
		err := errors.Join(config.Decode("source.ado_identity_client_id", &client), config.Decode("source.ado_identity_secret_ref", &ref))
		return err == nil && client != "" && ref != ""
	}}}
}

// checkAppKey refuses a key file Iglu could not use, at start.
func checkAppKey(path string) error {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the operator names the file
	if err == nil {
		_, err = source.ParseAppKey(bytes.TrimSpace(raw))
	}
	if err != nil {
		return fmt.Errorf("IGLU_GITHUB_APP_KEY_FILE: %w", err)
	}
	return nil
}
