package datasources

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/secrets"
)

type downVault struct{}

func (downVault) Secret(context.Context, string) (string, error) {
	return "", errors.New("vault.firm.example does not answer")
}

// Spec §37: whoever connects learns whether the secret is missing, which the
// source's owner can put right, or the store is down.
func TestAMissingServiceAccountIsNotAStoreThatIsDown(t *testing.T) {
	src := Source{Slug: "trades", Name: "Trades", Secrets: SecretRefs{Read: "trades-reader"}}
	said := func(vault secrets.Vault) string {
		t.Helper()
		var p *Problem
		if err := (&Broker{Vault: vault}).vaultValue(t.Context(), src, "read", &Issue{}); !errors.As(err, &p) || p.Code != "not_available" {
			t.Fatalf("answered %v", err)
		}
		return p.Message
	}
	missing, down := said(secrets.Fake{}), said(downVault{})
	if !strings.Contains(missing, "is missing from the secrets store") || !strings.Contains(down, "Try again") || strings.Contains(down, "firm.example") {
		t.Errorf("missing: %q, down: %q", missing, down)
	}
}
