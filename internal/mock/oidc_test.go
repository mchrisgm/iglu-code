package mock

import (
	"errors"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

func TestTheOIDCAccountIsItsOwn(t *testing.T) {
	ctx, provider := t.Context(), OIDC{Issuer: func() string { return "https://login.other.example" }}
	got, err := provider.Exchange(ctx, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	if issuer, sub := identity.SplitOIDCSubject(got.Subject); got.Provider != identity.OIDC || issuer != "https://login.other.example" || sub != "mock-sub-alice" || got.AuthenticatedAt.IsZero() {
		t.Errorf("profile = %+v", got)
	}
	again, err := provider.Refresh(ctx, got.RefreshToken)
	if err != nil || again.Subject != got.Subject || len(again.Groups) != len(got.Groups) {
		t.Errorf("refreshed = %+v (%v)", again, err)
	}
	// A token of the mock Microsoft account is worth nothing here.
	if _, err := provider.Refresh(ctx, "mock-refresh-alice"); !errors.Is(err, identity.ErrRevoked) {
		t.Errorf("another provider's token = %v, want ErrRevoked", err)
	}
	for _, code := range []string{"hugo", "nobody", ""} {
		if _, err := provider.Exchange(ctx, code, ""); err == nil {
			t.Errorf("%q signed in", code)
		}
	}
	short, err := provider.Exchange(ctx, "alice+no-refresh+no-auth-time+many-groups", "")
	if err != nil || short.RefreshToken != "" || !short.AuthenticatedAt.IsZero() || !short.GroupsCut || len(short.Groups) != 100 {
		t.Errorf("a provider that falls short = %+v (%v)", short, err)
	}
}
