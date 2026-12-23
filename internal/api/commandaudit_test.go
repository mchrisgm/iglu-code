package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/commandaudit"
	"github.com/mchrisgm/iglu-code/internal/desktop"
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
	igloos := func(query string) string {
		return call(s, http.MethodGet, "/api/admin/command-audit/igloos?"+query, gina).Body.String()
	}
	if got := igloos("q=RIS&user=" + owner); strings.Count(got, `"name":"risk"`) != 1 || !strings.Contains(got, "Alice Adams") {
		t.Errorf("the igloos to choose from: %s", got)
	}
	if got := igloos("q=other") + igloos("user="+userID(t, pool, "Carol Clark")); strings.Contains(got, "risk") {
		t.Errorf("igloos nobody asked for: %s", got)
	}
	if rec := call(s, http.MethodGet, "/api/admin/command-audit/igloos", carol); rec.Code != http.StatusForbidden {
		t.Errorf("an admin lists the igloos = %d", rec.Code)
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

func TestCommandsJoinAnExportOnlyWithAnAuditorsYes(t *testing.T) {
	s, pool := authServer(t)
	gina := signIn(t, s, "microsoft", "gina")   // command auditor
	rita := signIn(t, s, "microsoft", "rita")   // privacy officer
	carol := signIn(t, s, "microsoft", "carol") // admin
	signIn(t, s, "microsoft", "alice")          // whose commands they are
	s.commands = commandaudit.New(pool, s.audit, func() ([]string, error) { return agentapi.DefaultRedaction, nil })
	alice := userID(t, pool, "Alice Adams")
	if _, err := pool.Exec(t.Context(), `INSERT INTO command_events (id, igloo_id, igloo_name, user_id, at, received_at, tty, cwd, exit_code, command)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'risk', $1, now(), now(), '/dev/pts/0', '/home/dev', 0, 'python var.py')`, alice); err != nil {
		t.Fatal(err)
	}
	ask := func(who *http.Cookie, person, reason string) *httptest.ResponseRecorder {
		return send(s, http.MethodPost, "/api/admin/users/"+person+"/command-request", `{"reason":"`+reason+`"}`, who)
	}
	decide := func(who *http.Cookie, id, body string) *httptest.ResponseRecorder {
		return send(s, http.MethodPut, "/api/admin/command-audit/requests/"+id, body, who)
	}
	export := func() (sections map[string]json.RawMessage, left map[string]string) {
		t.Helper()
		rec := send(s, http.MethodPost, "/api/admin/users/"+alice+"/personal-data", "", rita)
		if rec.Code != http.StatusCreated {
			t.Fatalf("export = %d %s", rec.Code, rec.Body)
		}
		rec = call(s, http.MethodGet, decode[PersonalDataExport](t, rec).File, rita)
		z, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
		if err != nil {
			t.Fatal(err)
		}
		f, err := z.Open("export.json")
		if err != nil {
			t.Fatal(err)
		}
		var x struct {
			Sections    map[string]json.RawMessage `json:"sections"`
			NotIncluded map[string]string          `json:"not_included"`
		}
		if err := json.NewDecoder(f).Decode(&x); err != nil {
			t.Fatal(err)
		}
		return x.Sections, x.NotIncluded
	}
	told := func(who, kind string) (n int) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id WHERE u.display_name = $1 AND n.kind = $2`, who, kind).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	const why = "Subject access request 17 from Alice"
	for what, got := range map[string]struct{ code, want int }{
		"an admin asks":              {ask(carol, alice, why).Code, http.StatusForbidden},
		"a command auditor asks":     {ask(gina, alice, why).Code, http.StatusForbidden},
		"for oneself":                {ask(rita, userID(t, pool, "Rita Rossi"), why).Code, http.StatusConflict},
		"for nobody":                 {ask(rita, "00000000-0000-0000-0000-000000000009", why).Code, http.StatusNotFound},
		"without a proper reason":    {ask(rita, alice, "why not").Code, http.StatusUnprocessableEntity},
		"an officer lists requests":  {call(s, http.MethodGet, "/api/admin/command-audit/requests", rita).Code, http.StatusForbidden},
		"an answer to no request":    {decide(gina, "00000000-0000-0000-0000-000000000009", `{"approve":true}`).Code, http.StatusNotFound},
		"the request before the ask": {call(s, http.MethodGet, "/api/admin/users/"+alice+"/command-request", rita).Code, http.StatusOK},
	} {
		if got.code != got.want {
			t.Errorf("%s = %d, want %d", what, got.code, got.want)
		}
	}
	rec := ask(rita, alice, why)
	if rec.Code != http.StatusCreated {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	r := decode[CommandExportRequest](t, rec)
	if r.Status != "waiting" || r.Subject.Name != "Alice Adams" || r.RequestedBy.Name != "Rita Rossi" || r.Reason != why {
		t.Errorf("request %+v", r)
	}
	if rec := ask(rita, alice, why); rec.Code != http.StatusConflict {
		t.Errorf("a second ask = %d %s", rec.Code, rec.Body)
	}
	if told("Gina Gray", "privacy.command_request") != 1 {
		t.Error("the command auditor was not told")
	}
	if sections, left := export(); sections["command_events"] != nil || !strings.Contains(left["command_events"], "co-approval") {
		t.Errorf("an export before the yes holds commands, or does not say so: %v", left)
	}
	if rec := decide(rita, r.Id.String(), `{"approve":true}`); rec.Code != http.StatusForbidden {
		t.Errorf("the officer decides = %d", rec.Code)
	}
	rec = decide(gina, r.Id.String(), `{"approve":true,"comment":"Checked with HR"}`)
	if got := decode[CommandExportRequest](t, rec); rec.Code != http.StatusOK || got.Status != "approved" || got.ValidUntil == nil || got.DecidedByName == nil || *got.DecidedByName != "Gina Gray" {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	if rec := decide(gina, r.Id.String(), `{"approve":false}`); rec.Code != http.StatusConflict {
		t.Errorf("a second answer = %d", rec.Code)
	}
	if told("Rita Rossi", "privacy.command_decision") != 1 {
		t.Error("the officer was not told")
	}
	recording := filepath.Join(t.TempDir(), "recording")
	if err := os.WriteFile(recording, []byte("4.sync,1.0;"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO desktop_sessions (id, igloo_id, igloo_name, owner_id, user_id, started_at, ended_at, file)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'windows', $1, $1, now(), now(), $2)`, alice, recording); err != nil {
		t.Fatal(err)
	}
	s.desktops = desktop.New(pool)
	s.desktops.Log = s.audit.Write
	if sections, left := export(); !strings.Contains(string(sections["command_events"]), "python var.py") || left["command_events"] != "" ||
		!strings.Contains(string(sections["session_recordings"]), `.guac"`) || left["session_recordings"] != "" {
		t.Errorf("the export with a yes: %s, left out %v", sections["command_events"], left)
	}
	if sections, _ := export(); sections["command_events"] != nil || sections["session_recordings"] != nil {
		t.Error("one yes served two exports")
	}
	latest := decode[struct{ Request CommandExportRequest }](t, call(s, http.MethodGet, "/api/admin/users/"+alice+"/command-request", rita)).Request
	if latest.Status != "used" || latest.Comment != "Checked with HR" {
		t.Errorf("latest %+v", latest)
	}
	log := strings.Join(events(t, pool), "\n")
	for _, want := range []string{"command_audit.export_ask success", "command_audit.export_approve success", "command_audit.read success", "session_recording.read success"} {
		if strings.Count(log, want) != 1 {
			t.Errorf("%q is in the audit log %d times", want, strings.Count(log, want))
		}
	}
}

func TestAnIgloosPageSaysThatItsCommandsAreRecorded(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	id := hostingIgloo(t, s, pool)
	kept := func() *int {
		return decode[Igloo](t, call(s, http.MethodGet, "/api/igloos/"+id, alice)).CommandsKeptDays
	}
	if got := kept(); got != nil {
		t.Errorf("command audit is off, but commands are kept %d days", *got)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET settings_json = settings_json || '{"audit.command_audit": "commands"}'`); err != nil {
		t.Fatal(err)
	}
	if got := kept(); got == nil || *got != 180 {
		t.Errorf("command audit is on, and the page has %v", got)
	}
	if got := decode[IglooChoices](t, call(s, http.MethodGet, "/api/igloos/choices", alice)); got.CommandsKeptDays != 180 || got.RecordingsKeptDays != 180 {
		t.Errorf("the dialog has %d and %d days", got.CommandsKeptDays, got.RecordingsKeptDays)
	}
	// In Windows it is the desktop that is recorded in their place (spec §12.18).
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET workspace_kind = 'vm_windows'`); err != nil {
		t.Fatal(err)
	}
	if got := decode[Igloo](t, call(s, http.MethodGet, "/api/igloos/"+id, alice)); got.CommandsKeptDays != nil || got.RecordingsKeptDays == nil || *got.RecordingsKeptDays != 180 {
		t.Errorf("a recorded Windows igloo's page has %v and %v", got.CommandsKeptDays, got.RecordingsKeptDays)
	}
}
