package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
)

func TestDataIsAttachedToIgloosOnlyAsRulesAndGrantsAllow(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank")
	dave := signIn(t, s, "microsoft", "dave")
	erin := signIn(t, s, "microsoft", "erin")
	owner := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "fiona")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.runtimes = runtimes.New(pool)
	for _, q := range []string{
		`INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`,
		`INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000)`,
		`WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Data', 'grant', '{"igloos.max_igloos": 3, "igloos.max_running_igloos": 3, "igloos.allowed_templates": ["base"],
			"data.data_access": [{"source": "slug:trades-uat", "mode": "read"}, {"source": "slug:risk-uat", "mode": "read", "conditions": {"templates": ["gpu"]}},
				{"source": "slug:audited-uat", "mode": "read", "conditions": {"require_command_audit": true}},
				{"source": "slug:trades-prod", "mode": "read", "requires_approval": "owner"}]}') RETURNING id)
		 INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`,
	} {
		if _, err := pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	const src = `{"slug":"%s","name":"%s","type":"postgres","environment":"%s","classification":"internal","owners":[%q],
		"config":{"host":"db.firm.example","database":"x"},"auth_modes":["service"],"secrets":{"read":"ro"}}`
	carol := userID(t, pool, "Carol Clark")
	for _, x := range [][2]string{{"trades-uat", "uat"}, {"risk-uat", "uat"}, {"audited-uat", "uat"}, {"trades-prod", "prod"}} {
		if rec := send(s, http.MethodPost, "/api/admin/data-sources", fmt.Sprintf(src, x[0], x[0], x[1], carol), frank); rec.Code != http.StatusCreated {
			t.Fatalf("source %s = %d %s", x[0], rec.Code, rec.Body)
		}
	}
	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}

	const igloo = `{"name":"%s","template_id":"base","settings":{},"data":[{"source":"%s","mode":"read"}]}`
	// Command audit is the enum the registry defines: "commands" meets the condition.
	expect("command audit on", http.MethodPost, "/api/igloos",
		`{"name":"three","template_id":"base","settings":{"audit.command_audit":"commands"},"data":[{"source":"audited-uat","mode":"read"}]}`, dave, http.StatusAccepted, "")
	expect("a source the template blocks", http.MethodPost, "/api/igloos", fmt.Sprintf(igloo, "two", "risk-uat"), dave, http.StatusUnprocessableEntity, "data_not_allowed")
	rec := send(s, http.MethodPost, "/api/igloos", fmt.Sprintf(igloo, "one", "trades-uat"), dave)
	made := decode[Igloo](t, rec)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	data := "/api/igloos/" + made.Id.String() + "/data"
	got := decode[ListIglooData200JSONResponse](t, send(s, http.MethodGet, data, "", dave))
	if len(got.Attachments) != 1 || got.Attachments[0].Source != "trades-uat" || got.Attachments[0].Via != "rule" || got.Attachments[0].Status != "attached" {
		t.Fatalf("after create %+v", got)
	}
	// The Data card offers ready snippets (spec §8.4), the same ones the editors get.
	if x := got.Attachments[0].Snippets; len(x) != 5 || !strings.Contains(x[0].Code, `iglu_data.connect("trades-uat")`) {
		t.Errorf("snippets %+v", x)
	}

	// The reconcile loop resolves what it reaches, inside the allowed networks only.
	allowed := []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")}
	deliver := &datasources.Delivery{Checker: s.dataCheck, Allowed: func() []netip.Prefix { return allowed },
		Resolve: func(_ context.Context, host string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("10.20.1.5")}, nil
		}}
	reach, changed, err := deliver.Deliver(t.Context(), made.Id.String(), made.OwnerId.String(), "base", nil, nil)
	if err != nil || len(changed) != 0 || len(reach) != 1 || reach[0].Slug != "trades-uat" || len(reach[0].To) != 1 || reach[0].To[0].String() != "10.20.1.5:5432" {
		t.Fatalf("delivery = %+v %+v %v", reach, changed, err)
	}
	allowed = nil
	deliver.Resolve = nil // the first answer is still used
	if reach, changed, err = deliver.Deliver(t.Context(), made.Id.String(), made.OwnerId.String(), "base", nil, nil); err != nil || len(reach) != 0 ||
		len(changed) != 1 || changed[0].To != "error" || !strings.Contains(changed[0].Reason, "outside the networks") {
		t.Fatalf("outside the allowed networks = %+v %+v %v", reach, changed, err)
	}
	got = decode[ListIglooData200JSONResponse](t, send(s, http.MethodGet, data, "", dave))
	if got.Attachments[0].Status != "error" || !strings.Contains(got.Attachments[0].Reason, "10.20.1.5") {
		t.Errorf("an undeliverable source %+v", got.Attachments[0])
	}
	allowed = []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")}
	if reach, changed, err = deliver.Deliver(t.Context(), made.Id.String(), made.OwnerId.String(), "base", nil, nil); err != nil || len(reach) != 1 ||
		len(changed) != 1 || changed[0].From != "error" || changed[0].To != "attached" {
		t.Fatalf("back inside = %+v %+v %v", reach, changed, err)
	}
	expect("blocked by a condition", http.MethodPost, data, `{"source":"risk-uat","mode":"read"}`, dave, http.StatusConflict, "blocked")
	expect("more than the rule allows", http.MethodPost, data, `{"source":"trades-uat","mode":"read_write"}`, dave, http.StatusUnprocessableEntity, "not_entitled")
	expect("needs approval first", http.MethodPost, data, `{"source":"trades-prod","mode":"read"}`, dave, http.StatusUnprocessableEntity, "not_entitled")
	expect("an auditor, who sees the igloo", http.MethodPost, data, `{"source":"trades-uat","mode":"read"}`, erin, http.StatusForbidden, "forbidden")

	// Asking for production names the igloo; approval attaches it there.
	expect("an igloo not one's own", http.MethodPost, "/api/data-access-requests",
		`{"source":"trades-prod","mode":"read","justification":"Close","igloos":["`+carol+`"]}`, dave, http.StatusUnprocessableEntity, "invalid")
	rec = send(s, http.MethodPost, "/api/data-access-requests", `{"source":"trades-prod","mode":"read","justification":"Close","igloos":["`+made.Id.String()+`"]}`, dave)
	r := decode[DataAccessRequest](t, rec)
	if rec.Code != http.StatusCreated {
		t.Fatalf("request = %d %s", rec.Code, rec.Body)
	}
	// Both the requester and the owner are sent to the Requests page.
	for _, who := range []*http.Cookie{dave, owner} {
		if me := decode[Me](t, send(s, http.MethodGet, "/api/me", "", who)); me.DataRequests == nil || *me.DataRequests != 1 {
			t.Errorf("data requests on /api/me = %v, want 1", me.DataRequests)
		}
	}
	if got := decode[ListIglooData200JSONResponse](t, send(s, http.MethodGet, data, "", dave)); len(got.Pending) != 1 {
		t.Errorf("pending on the Data tab %+v", got)
	}
	expect("approve", http.MethodPost, "/api/data-access-requests/"+r.Id.String()+"/decision", `{"approve":true}`, owner, http.StatusOK, "")
	got = decode[ListIglooData200JSONResponse](t, send(s, http.MethodGet, data, "", dave))
	if len(got.Attachments) != 2 || got.Attachments[1].Source != "trades-prod" || got.Attachments[1].Via != "request" || got.Attachments[1].ExpiresAt == nil || len(got.Pending) != 0 {
		t.Fatalf("after approval %+v", got)
	}

	// Test from the igloo (§8.4): the owner, while it runs.
	expect("test while stopped", http.MethodPost, data+"/trades-uat/test", "", dave, http.StatusConflict, "not_running")
	runningOnTheMockAgent(t, s, pool, made.Id.String())
	if res := decode[IglooDataTest](t, send(s, http.MethodPost, data+"/trades-uat/test", "", dave)); !res.Ok || res.Check != "SELECT 1" {
		t.Errorf("test from the igloo %+v", res)
	}
	expect("test by an auditor", http.MethodPost, data+"/trades-uat/test", "", erin, http.StatusForbidden, "forbidden")
	expect("test what is not attached", http.MethodPost, data+"/risk-uat/test", "", dave, http.StatusNotFound, "not_found")
	expect("detach", http.MethodDelete, data+"/trades-uat", "", dave, http.StatusNoContent, "")
	expect("detach again", http.MethodDelete, data+"/trades-uat", "", dave, http.StatusNotFound, "not_found")
	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'data.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "data.attach,data.attach,data.attach,data.test,data.detach" {
		t.Errorf("audited %q", actions)
	}
}

// runningOnTheMockAgent puts an igloo in the running state with a mock agent.
func runningOnTheMockAgent(t *testing.T, s *Server, pool *pgxpool.Pool, id string) {
	t.Helper()
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, keys, 20000, 29999)
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent { return agentapi.Fake{} }
	sealed, err := keys.Seal([]byte("control"), []byte("igloos.agent_control_sealed:"+id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "UPDATE igloos SET status = 'running', ip = '10.77.0.9', agent_control_sealed = $2 WHERE id = $1", id, sealed); err != nil {
		t.Fatal(err)
	}
}
