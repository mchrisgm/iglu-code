package api

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/apidocs"
)

func TestTheAPIDocsAreServedToAdminsOnly(t *testing.T) {
	s, _ := authServer(t)
	const path = "/api/docs"
	if rec := call(s, http.MethodGet, path); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
	dave := signIn(t, s, "microsoft", "dave") // no role
	if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusForbidden {
		t.Errorf("with no role = %d", rec.Code)
	}
	erin := signIn(t, s, "microsoft", "erin") // auditor
	rec := call(s, http.MethodGet, path, erin)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("an auditor = %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "style-src "+apidocs.StyleHash) || !strings.Contains(csp, "default-src 'self'") || strings.Contains(csp, "unsafe-inline") {
		t.Errorf("CSP = %q", csp)
	}
	body := rec.Body.String()
	for _, want := range []string{"/api/admin/admins", "The status page", `id="schema-Me"`, `href="#schema-Me"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not show %q", want)
		}
	}
	// Operations tagged internal (the igloo listener's) are left out.
	if strings.Contains(body, "EnrolRequest") || strings.Contains(body, "<script") {
		t.Error("the page shows an internal operation or a script")
	}
	ids := map[string]bool{}
	for _, m := range regexp.MustCompile(`id="([^"]+)"`).FindAllStringSubmatch(body, -1) {
		ids[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`href="#([^"]+)"`).FindAllStringSubmatch(body, -1) {
		if !ids[m[1]] {
			t.Errorf("link to #%s goes nowhere", m[1])
		}
	}
}
