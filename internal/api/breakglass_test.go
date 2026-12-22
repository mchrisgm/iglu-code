package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

func breakGlassCall(s *Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/auth/break-glass", strings.NewReader(body))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestBreakGlassSignsInAsAnAdminAndTellsTheAdmins(t *testing.T) {
	ctx := context.Background()
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // an admin in the mock cast
	secret, err := s.identity.SetUpBreakGlass(ctx)
	if err != nil {
		t.Fatal(err)
	}
	password, _, err := s.identity.EnableBreakGlass(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := identity.TOTPCode(secret, time.Now())

	if rec := breakGlassCall(s, `{"password":"`+password+`x","code":"`+code+`"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d %s, want 401", rec.Code, rec.Body)
	}
	rec := breakGlassCall(s, `{"password":"`+password+`","code":"`+code+`"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("sign-in = %d %s, want 204", rec.Code, rec.Body)
	}
	glass := cookie(rec, sessionCookie)
	if glass == nil {
		t.Fatal("no session cookie")
	}
	me := call(s, http.MethodGet, "/api/me", glass)
	if body := me.Body.String(); !strings.Contains(body, `"auth_provider":"breakglass"`) || !strings.Contains(body, `"settings.manage"`) {
		t.Errorf("/api/me = %s, want the break-glass provider and admin permissions", body)
	}
	if rec := call(s, http.MethodPost, "/api/me/link/microsoft", glass); rec.Code != http.StatusForbidden {
		t.Errorf("linking from a break-glass session = %d, want 403", rec.Code)
	}
	var alerts int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kind = 'alert.break_glass' AND severity = 'critical'`).Scan(&alerts); err != nil {
		t.Fatal(err)
	}
	if alerts == 0 {
		t.Error("no admin was told")
	}
	var denied, success int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE outcome = 'denied'), count(*) FILTER (WHERE outcome = 'success')
		FROM audit_events WHERE action = 'auth.break_glass'`).Scan(&denied, &success); err != nil {
		t.Fatal(err)
	}
	if denied != 1 || success != 1 {
		t.Errorf("audit: %d denied, %d success; want 1 and 1", denied, success)
	}
	// The emergency way in is not offered for suspending or merging, which are refused.
	listed := decode[ListUsers200JSONResponse](t, call(s, http.MethodGet, "/api/admin/users?q=break-glass", carol)).Users
	if len(listed) != 1 || listed[0].CanSuspend || listed[0].CanMerge {
		t.Errorf("listed %+v", listed)
	}
}
