package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/commandaudit"
)

func TestOnlyCommandAuditorsReadCommandsAndSayWhy(t *testing.T) {
	s, pool := authServer(t)
	gina := signIn(t, s, "microsoft", "gina")   // command auditor
	carol := signIn(t, s, "microsoft", "carol") // admin
	alice := signIn(t, s, "microsoft", "alice") // whose commands they are
	s.commands = commandaudit.New(pool, s.audit, func() ([]string, error) { return agentapi.DefaultRedaction, nil })
	owner := userID(t, pool, "Alice Adams")
	if _, err := pool.Exec(t.Context(), `INSERT INTO command_events (id, igloo_id, igloo_name, user_id, at, received_at, tty, cwd, exit_code, command)
		SELECT gen_random_uuid(), '0b7d8f0a-3f0e-4c1b-9a55-6f1f2c3d4e5f', 'risk', $1, now() - make_interval(mins => n), now(), '/dev/pts/0', '/home/dev', 0, 'step ' || n FROM generate_series(1, 3) n`, owner); err != nil {
		t.Fatal(err)
	}
	read := func(who *http.Cookie, query, reason string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/command-audit?from=2020-01-01T00:00:00Z&"+query, nil)
		req.Host = "iglu.firm.example"
		if reason != "" {
			req.Header.Set("Iglu-Read-Reason", url.PathEscape(reason))
		}
		req.AddCookie(who)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		return rec
	}
	const why = "Fall 42: ungewöhnlicher Datenverkehr"
	for _, c := range []struct {
		what   string
		who    *http.Cookie
		query  string
		reason string
		want   int
	}{
		{"an admin", carol, "user=" + owner, why, http.StatusForbidden},
		{"the person themselves", alice, "user=" + owner, why, http.StatusForbidden},
		{"no reason", gina, "user=" + owner, "", http.StatusBadRequest},
		{"a short reason", gina, "user=" + owner, "because", http.StatusUnprocessableEntity},
		{"everybody", gina, "", why, http.StatusUnprocessableEntity},
	} {
		if rec := read(c.who, c.query, c.reason); rec.Code != c.want || strings.Contains(rec.Body.String(), "step") {
			t.Errorf("%s = %d %s, want %d", c.what, rec.Code, rec.Body, c.want)
		}
	}
	if slices.ContainsFunc(events(t, pool), func(e string) bool { return strings.HasPrefix(e, "command_audit.read success") }) {
		t.Error("a refused read is audited as one that was answered")
	}

	var page struct {
		Events []struct {
			Command   string `json:"command"`
			UserName  string `json:"user_name"`
			IglooName string `json:"igloo_name"`
		} `json:"events"`
		Next string `json:"next_before"`
	}
	rec := read(gina, "limit=2&user="+owner, why)
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK || len(page.Events) != 2 || page.Events[0].Command != "step 1" ||
		page.Events[0].UserName != "Alice Adams" || page.Events[0].IglooName != "risk" || page.Next == "" {
		t.Fatalf("a read = %d %s", rec.Code, rec.Body)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control = %q: a browser may keep the commands", cc)
	}
	rec = read(gina, "limit=2&igloo=0b7d8f0a-3f0e-4c1b-9a55-6f1f2c3d4e5f&before="+page.Next, why)
	page.Next = ""
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Events) != 1 || page.Events[0].Command != "step 3" || page.Next != "" {
		t.Fatalf("the last page = %d %s", rec.Code, rec.Body)
	}
	ginaID, reads := userID(t, pool, "Gina Gray"), 0
	for _, e := range events(t, pool) {
		if strings.HasPrefix(e, "command_audit.read success "+ginaID) && strings.Contains(e, why) {
			reads++
		}
	}
	if reads != 2 {
		t.Errorf("%d audited reads, want both: %q", reads, events(t, pool))
	}
}
