package entra

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

const pushClient = "push-client-id"

func (f *fakeEntra) pushApp() *PushApp {
	f.claims["aud"] = pushClient
	return NewPushApp(Config{
		Authority:    f.URL,
		TenantID:     tenant,
		ClientID:     pushClient,
		ClientSecret: "push-s3cret",
		RedirectURL:  "https://iglu.firm.example/auth/callback/azure-devops-push",
	})
}

func TestThePushAppAsksOnlyForAzureDevOpsWrite(t *testing.T) {
	f := newFake(t)
	u, err := url.Parse(f.pushApp().AuthURL("the-state", secret, false))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	for key, want := range map[string]string{
		"client_id":    pushClient,
		"redirect_uri": "https://iglu.firm.example/auth/callback/azure-devops-push",
		"state":        "the-state",
		"scope":        "openid offline_access " + AzureDevOpsWriteScope,
		"nonce":        nonce(secret),
	} {
		if q.Get(key) != want {
			t.Errorf("%s = %q, want %q", key, q.Get(key), want)
		}
	}
}

func TestThePushAppNamesTheVerifiedAccountAndKeepsItsRefreshToken(t *testing.T) {
	f := newFake(t)
	app := f.pushApp()
	subject, refresh, err := app.Exchange(context.Background(), "the-code", secret)
	if err != nil || subject != "11111111-2222-3333-4444-555555555555" || refresh != "rt-alice" {
		t.Fatalf("Exchange = %q, %q, %v", subject, refresh, err)
	}
	if f.tokenForm.Get("code_verifier") != secret || f.tokenForm.Get("client_id") != pushClient {
		t.Errorf("token request = %v", f.tokenForm)
	}
	// A token for another sign-in, another tenant or another app is refused.
	for name, change := range map[string]func(){
		"nonce":  func() { f.claims["nonce"] = "other" },
		"tenant": func() { f.claims["tid"] = "other-tenant" },
		"aud":    func() { f.claims["aud"] = clientID },
	} {
		g := newFake(t)
		f = g
		app = g.pushApp()
		change()
		if _, _, err := app.Exchange(context.Background(), "the-code", secret); err == nil {
			t.Errorf("%s: Exchange accepted the token", name)
		}
	}
}

func TestThePushAppRedeemsItsRefreshTokenForAWriteToken(t *testing.T) {
	f := newFake(t)
	app := f.pushApp()
	got, err := app.Token(context.Background(), "rt-push")
	if err != nil || got.AccessToken != "ado-at" || got.RefreshToken != "rt-ado" || time.Until(got.AccessExpiry) < 50*time.Minute {
		t.Fatalf("Token = %+v, %v", got, err)
	}
	for key, want := range map[string]string{"grant_type": "refresh_token", "refresh_token": "rt-push", "scope": AzureDevOpsWriteScope + " offline_access", "client_id": pushClient, "client_secret": "push-s3cret"} {
		if f.adoForm.Get(key) != want {
			t.Errorf("request %s = %q, want %q", key, f.adoForm.Get(key), want)
		}
	}
	// invalid_grant (consent withdrawn, account disabled) means link again.
	f.adoFail = true
	if _, err := app.Token(context.Background(), "rt-push"); !errors.Is(err, identity.ErrRevoked) {
		t.Errorf("refused Token = %v, want ErrRevoked", err)
	}
}

func TestThePushAppAsksForManageOnlyWhenToldTo(t *testing.T) {
	f := newFake(t)
	u, err := url.Parse(f.pushApp().AuthURL("the-state", secret, true))
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("scope"); got != "openid offline_access "+AzureDevOpsManageScope {
		t.Errorf("scope = %q", got)
	}
}
