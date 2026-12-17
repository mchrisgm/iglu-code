package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func sessionsOf(t *testing.T, s *Server, c *http.Cookie) []SessionInfo {
	t.Helper()
	rec := call(s, http.MethodGet, "/api/me/sessions", c)
	var body struct {
		Sessions []SessionInfo `json:"sessions"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Sessions == nil {
		t.Fatalf("GET /api/me/sessions = %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("the session list may be cached")
	}
	return body.Sessions
}

func TestMySessionsListsThisSessionFirstWithWhereItCameFrom(t *testing.T) {
	s, _ := authServer(t)
	signIn(t, s, "microsoft", "alice")
	current := signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "bob") // someone else's never shows

	got := sessionsOf(t, s, current)
	if len(got) != 2 {
		t.Fatalf("sessions = %+v, want alice's two", got)
	}
	first := got[0]
	if !first.Current || first.AuthProvider != "microsoft" || first.Ip == nil || *first.Ip != "192.0.2.1" ||
		first.SignedInAt.IsZero() || !first.ExpiresAt.After(first.SignedInAt) || first.LastActiveAt.IsZero() {
		t.Errorf("first = %+v, want the current Microsoft session with its address and times", first)
	}
	if got[1].Current {
		t.Errorf("second = %+v, want the other session", got[1])
	}
}

func TestMySessionsNeedASession(t *testing.T) {
	s, _ := authServer(t)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		rec := call(s, method, "/api/me/sessions")
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session = %d, want 401", method, rec.Code)
		}
		// A cookie as the browser sends it back: only a name and a value.
		madeUp := &http.Cookie{Name: sessionCookie, Value: "made-up"} //nolint:gosec // G124: a request cookie carries no attributes
		rec = call(s, method, "/api/me/sessions", madeUp)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with a made-up cookie = %d, want 401", method, rec.Code)
		}
	}
}

func TestEndMyOtherSessionsKeepsThisOneAndOtherPeople(t *testing.T) {
	s, pool := authServer(t)
	other := signIn(t, s, "microsoft", "alice")
	bobs := signIn(t, s, "microsoft", "bob")
	current := signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "alice")

	rec := call(s, http.MethodDelete, "/api/me/sessions", current)
	var body struct {
		Ended *int `json:"ended"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Ended == nil || *body.Ended != 2 {
		t.Fatalf("DELETE /api/me/sessions = %d %s, want 200 with ended 2", rec.Code, rec.Body)
	}
	if call(s, http.MethodGet, "/api/me", other).Code != http.StatusUnauthorized {
		t.Error("the other session still works")
	}
	for name, c := range map[string]*http.Cookie{"current": current, "bob's": bobs} {
		if call(s, http.MethodGet, "/api/me", c).Code != http.StatusOK {
			t.Errorf("%s session was ended", name)
		}
	}
	if n := count(t, pool, "sessions"); n != 2 {
		t.Errorf("sessions left = %d, want 2", n)
	}
	if got := sessionsOf(t, s, current); len(got) != 1 || !got[0].Current {
		t.Errorf("list afterwards = %+v, want only this session", got)
	}
}

func TestEndMyOtherSessionsRefusesAnotherSitesRequest(t *testing.T) {
	s, pool := authServer(t)
	signIn(t, s, "microsoft", "alice")
	current := signIn(t, s, "microsoft", "alice")

	req := httptest.NewRequest(http.MethodDelete, "/api/me/sessions", nil)
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", "https://evil.example")
	req.AddCookie(current)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || count(t, pool, "sessions") != 2 {
		t.Errorf("cross-site DELETE = %d, sessions left %d; want 403 and both", rec.Code, count(t, pool, "sessions"))
	}
}
