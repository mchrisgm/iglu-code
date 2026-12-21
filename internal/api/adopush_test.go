package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// pushEnts gives Azure DevOps and, when push is true, source.git_push.
type pushEnts struct{ push *bool }

func (e pushEnts) For(context.Context, string) (map[string]entitlements.Field, error) {
	v := "false"
	if *e.push {
		v = "true"
	}
	return map[string]entitlements.Field{
		"source.providers": {Value: json.RawMessage(`["azure_devops"]`)},
		"source.git_push":  {Value: json.RawMessage(v)},
	}, nil
}

// startPush asks to link the push app and returns the login cookie and the
// state Microsoft would send back.
func startPush(t *testing.T, s *Server, session *http.Cookie) (*http.Cookie, string) {
	t.Helper()
	rec := call(s, http.MethodPost, "/api/me/azure-devops-push", session)
	body := decode[struct{ Location string }](t, rec)
	loc, err := url.Parse(body.Location)
	login := cookie(rec, loginCookie)
	if rec.Code != http.StatusOK || err != nil || loc.Query().Get("state") == "" || login == nil {
		t.Fatalf("POST /api/me/azure-devops-push = %d %s", rec.Code, rec.Body)
	}
	return login, loc.Query().Get("state")
}

func TestPeopleWhoMayPushLinkThePushAppWithTheirOwnAccount(t *testing.T) {
	s, _ := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	push := true
	s.source = source.New(nil, nil, pushEnts{&push})

	if got := decode[AdoPushLink](t, call(s, http.MethodGet, "/api/me/azure-devops-push", alice)); got.Available || !got.Allowed || got.Linked {
		t.Errorf("before the app is configured = %+v", got)
	}
	if rec := call(s, http.MethodPost, "/api/me/azure-devops-push", alice); rec.Code != http.StatusNotFound {
		t.Errorf("start with no push app = %d", rec.Code)
	}
	s.pushApp = mock.PushApp{}

	// Consenting with somebody else's account links nothing.
	login, state := startPush(t, s, alice)
	rec := call(s, http.MethodGet, "/auth/ado-push/callback?code=bob&state="+url.QueryEscape(state), alice, login)
	if rec.Header().Get("Location") != "/profile?push_error=other_account" {
		t.Fatalf("other account = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	// A state from another trip, or no login cookie, is refused.
	_, state = startPush(t, s, alice)
	if rec := call(s, http.MethodGet, "/auth/ado-push/callback?code=alice&state="+url.QueryEscape(state), alice); rec.Header().Get("Location") != "/profile?push_error=failed" {
		t.Errorf("no login cookie = %q", rec.Header().Get("Location"))
	}

	login, state = startPush(t, s, alice)
	rec = call(s, http.MethodGet, "/auth/ado-push/callback?code=alice&state="+url.QueryEscape(state), alice, login)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/profile?push_linked=1" {
		t.Fatalf("link = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := decode[AdoPushLink](t, call(s, http.MethodGet, "/api/me/azure-devops-push", alice)); !got.Available || !got.Linked || got.LinkedAt == nil {
		t.Errorf("after linking = %+v", got)
	}
	if rec := call(s, http.MethodDelete, "/api/me/azure-devops-push", alice); rec.Code != http.StatusNoContent {
		t.Errorf("unlink = %d", rec.Code)
	}
	if rec := call(s, http.MethodDelete, "/api/me/azure-devops-push", alice); rec.Code != http.StatusNotFound {
		t.Errorf("unlink again = %d", rec.Code)
	}

	// Without source.git_push there is nothing to link, and a trip begun
	// before push was taken away does not finish.
	login, state = startPush(t, s, alice)
	push = false
	if rec := call(s, http.MethodPost, "/api/me/azure-devops-push", alice); rec.Code != http.StatusForbidden {
		t.Errorf("start without push = %d", rec.Code)
	}
	rec = call(s, http.MethodGet, "/auth/ado-push/callback?code=alice&state="+url.QueryEscape(state), alice, login)
	if rec.Header().Get("Location") != "/profile?push_error=not_allowed" {
		t.Errorf("finish after push was taken away = %q", rec.Header().Get("Location"))
	}
}
