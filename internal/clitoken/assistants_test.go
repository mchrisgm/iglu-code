package clitoken

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/cliapi"
)

const (
	verifier = "a-verifier-of-at-least-forty-three-characters-x"
	app      = "iglu-app-registration"
	back     = "http://127.0.0.1:4711/callback"
)

func (f *fixture) connection() Connection {
	sum := sha256.Sum256([]byte(verifier))
	return Connection{
		Approval: Approval{UserID: f.alice, Scopes: []string{cliapi.ScopeMCP, cliapi.ScopeMCPWork}, Name: "Claude\u202e Code\n",
			Confirmed: Confirmed{Provider: "microsoft", At: f.clock.Add(-time.Minute)}},
		ClientID: app, RedirectURI: back, Challenge: base64.RawURLEncoding.EncodeToString(sum[:]),
	}
}

func (f *fixture) connect(t *testing.T) Tokens {
	t.Helper()
	code, err := f.Connect(context.Background(), f.connection())
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := f.RedeemConnection(context.Background(), code, app, back, verifier, netip.MustParseAddr("10.1.2.3"))
	if err != nil {
		t.Fatal(err)
	}
	return tokens
}

func TestAnAssistantConnects(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	tokens := f.connect(t)
	got, err := f.CheckAssistant(ctx, tokens.Access)
	if err != nil {
		t.Fatal(err)
	}
	if got.UserID != f.alice || !slices.Equal(got.Scopes, []string{"mcp", "mcp:work"}) || got.Confirmed.Provider != "microsoft" || !got.Confirmed.At.Equal(f.clock.Add(-time.Minute)) {
		t.Errorf("token = %+v", got)
	}
	list, err := f.Of(ctx, f.alice)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].Name != "Claude Code" || list[0].Kind != App {
		t.Errorf("listed as %q, %s", list[0].Name, list[0].Kind)
	}
	// The iglu command's API does not take it, nor the assistants' address the command's.
	if _, err := f.Check(ctx, tokens.Access); !errors.Is(err, ErrNoToken) {
		t.Errorf("the command's API took an assistant's token: %v", err)
	}
	if _, err := f.CheckAssistant(ctx, f.signIn(t).Access); !errors.Is(err, ErrNoToken) {
		t.Errorf("the assistants' address took the command's token: %v", err)
	}
	if ok, err := f.Revoke(ctx, f.alice, tokens.ID); !ok || err != nil {
		t.Fatalf("revoke = %v, %v", ok, err)
	}
	if _, err := f.CheckAssistant(ctx, tokens.Access); !errors.Is(err, ErrNoToken) {
		t.Errorf("a disconnected assistant still gets in: %v", err)
	}
}

func TestACodeIsForOneRequestAndOneUse(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	code := func() string {
		c, err := f.Connect(ctx, f.connection())
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	var none netip.Addr
	for name, try := range map[string]func(c string) error{
		"another assistant": func(c string) error { _, err := f.RedeemConnection(ctx, c, "other", back, verifier, none); return err },
		"another address": func(c string) error {
			_, err := f.RedeemConnection(ctx, c, app, "http://127.0.0.1:1/callback", verifier, none)
			return err
		},
		"another verifier": func(c string) error { _, err := f.RedeemConnection(ctx, c, app, back, "guess", none); return err },
		"too late": func(c string) error {
			f.clock = f.clock.Add(connectCodeLife)
			_, err := f.RedeemConnection(ctx, c, app, back, verifier, none)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := code()
			refused(t, try(c), "invalid_grant")
			_, err := f.RedeemConnection(ctx, c, app, back, verifier, none)
			refused(t, err, "invalid_grant") // the first try used it up
		})
	}
	c := code()
	if _, err := f.RedeemConnection(ctx, c, app, back, verifier, none); err != nil {
		t.Fatal(err)
	}
	_, err := f.RedeemConnection(ctx, c, app, back, verifier, none)
	refused(t, err, "invalid_grant")

	c = code()
	f.exec(t, "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1", f.alice)
	_, err = f.RedeemConnection(ctx, c, app, back, verifier, none)
	refused(t, err, "invalid_grant")
}

func TestARefreshTokenIsItsAssistantsAndWorksOnce(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	first := f.connect(t)
	_, err := f.RefreshConnection(ctx, first.Refresh, "other")
	refused(t, err, "invalid_grant")
	_, err = f.Refresh(ctx, first.Refresh) // as the iglu command
	refused(t, err, "invalid_grant")
	second, err := f.RefreshConnection(ctx, first.Refresh, app)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.CheckAssistant(ctx, second.Access); err != nil {
		t.Fatal(err)
	}
	_, err = f.RefreshConnection(ctx, first.Refresh, app)
	refused(t, err, "invalid_grant")
	if _, err := f.CheckAssistant(ctx, second.Access); !errors.Is(err, ErrNoToken) {
		t.Errorf("a copied refresh token did not end the connection: %v", err)
	}
}

func TestAKeyLastsAsLongAsAsked(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	key, err := f.MakeKey(ctx, Approval{UserID: f.alice, Scopes: []string{"mcp"}, Name: "Home script"}, 48*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(47 * time.Hour)
	got, err := f.CheckAssistant(ctx, key.Access)
	if err != nil || !got.Confirmed.At.IsZero() {
		t.Fatalf("%+v, %v", got, err)
	}
	if ok, err := f.Confirm(ctx, f.alice, key.ID, Confirmed{Provider: "oidc", At: f.clock}); !ok || err != nil {
		t.Fatalf("confirm = %v, %v", ok, err)
	}
	if got, err = f.CheckAssistant(ctx, key.Access); err != nil || got.Confirmed.Provider != "oidc" || !got.Confirmed.At.Equal(f.clock) {
		t.Errorf("confirmed = %+v, %v", got.Confirmed, err)
	}
	f.clock = f.clock.Add(time.Hour)
	if _, err := f.CheckAssistant(ctx, key.Access); !errors.Is(err, ErrNoToken) {
		t.Errorf("a key outlived its end: %v", err)
	}
	// Somebody else's, and one of the iglu command, cannot be confirmed.
	if ok, _ := f.Confirm(ctx, f.alice, f.signIn(t).ID, Confirmed{Provider: "oidc", At: f.clock}); ok {
		t.Error("the iglu command's sign-in was confirmed")
	}
}
