package api

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/metrics/metricstest"
)

func scrape(s *Server, remote, authorization string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	r.RemoteAddr = remote
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, r)
	return rec
}

func TestMetricsAccess(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("iglu_igloos 1\n")) })
	token := "0123456789abcdef0123456789abcdef"
	lan := []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16")}
	for _, tc := range []struct {
		name          string
		access        MetricsAccess
		remote, auth  string
		want          int
		wantChallenge bool
	}{
		{"nothing configured", MetricsAccess{}, "10.1.2.3:99", "Bearer " + token, http.StatusNotFound, false},
		{"right token", MetricsAccess{Token: token}, "192.0.2.1:99", "Bearer " + token, http.StatusOK, false},
		{"scheme in any case", MetricsAccess{Token: token}, "192.0.2.1:99", "bearer " + token, http.StatusOK, false},
		{"wrong token", MetricsAccess{Token: token}, "192.0.2.1:99", "Bearer " + token + "x", http.StatusUnauthorized, true},
		{"no token sent", MetricsAccess{Token: token}, "192.0.2.1:99", "", http.StatusUnauthorized, true},
		{"empty token never matches", MetricsAccess{Allow: lan}, "192.0.2.1:99", "Bearer ", http.StatusUnauthorized, true},
		{"allowed address", MetricsAccess{Allow: lan}, "10.1.2.3:99", "", http.StatusOK, false},
		{"allowed address, IPv4 in IPv6", MetricsAccess{Allow: lan}, "[::ffff:10.1.2.3]:99", "", http.StatusOK, false},
		{"address outside", MetricsAccess{Allow: lan}, "10.2.0.1:99", "", http.StatusUnauthorized, true},
		{"outside with the token", MetricsAccess{Token: token, Allow: lan}, "10.2.0.1:99", "Bearer " + token, http.StatusOK, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := scrape(New(Config{Metrics: handler, MetricsAccess: tc.access}), tc.remote, tc.auth)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
			if got := rec.Header().Get("WWW-Authenticate") != ""; got != tc.wantChallenge {
				t.Errorf("WWW-Authenticate present = %v, want %v", got, tc.wantChallenge)
			}
			if served := strings.Contains(rec.Body.String(), "iglu_igloos"); served != (tc.want == http.StatusOK) {
				t.Errorf("metrics served = %v with status %d", served, rec.Code)
			}
		})
	}
}

// A forwarded address counts only when it comes through a trusted proxy.
func TestMetricsIgnoresForgedForwardedAddress(t *testing.T) {
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	s := New(Config{Metrics: handler, MetricsAccess: MetricsAccess{Allow: []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16")}}})
	r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	r.RemoteAddr = "192.0.2.1:99"
	r.Header.Set("X-Forwarded-For", "10.1.2.3")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

// A refused sign-in's provider comes from the address: it must not become a
// label value, or anyone could grow the metrics without limit.
func TestLoginsCountUnknownProvidersTogether(t *testing.T) {
	s, pool := authServer(t)
	before := metricstest.Total(metrics.Logins, "provider", "unknown")
	call(s, http.MethodGet, "/auth/callback/made-up-by-a-stranger?code=x&state=y")
	if metricstest.Total(metrics.Logins, "provider", "made-up-by-a-stranger") != 0 {
		t.Error("a provider name from the address became a label value")
	}
	if got := metricstest.Total(metrics.Logins, "provider", "unknown"); got < before+1 {
		t.Errorf("unknown = %v, was %v: the refused sign-in was not counted", got, before)
	}
	// The anomaly rule about sign-ins hears of it too, and who signed in after.
	signIn(t, s, "microsoft", "alice")
	var seen string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(concat_ws(' ', e.provider, e.outcome, u.display_name), ', ' ORDER BY e.id) FROM sign_in_events e LEFT JOIN users u ON u.id = e.user_id`).Scan(&seen); err != nil ||
		seen != "unknown failure, microsoft success Alice Adams" {
		t.Errorf("sign-ins = %q, %v", seen, err)
	}
}
