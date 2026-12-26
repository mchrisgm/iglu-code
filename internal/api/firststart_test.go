package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// firstStart is a server that was never set up.
func firstStart(t *testing.T, f Wizard) *Server {
	t.Helper()
	company, pool := authServer(t)
	return New(Config{FirstStart: &f, Export: &configio.Exporter{Pool: pool}, Identity: company.identity, Audit: company.audit, Mock: true,
		Checks: map[string]Check{"set_up": func(context.Context) error { return ErrNotSetUp }},
		UI:     fstest.MapFS{"index.html": {Data: []byte("<title>Iglu</title>")}}})
}

func says(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) Error {
	t.Helper()
	var e Error
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	if rec.Code != status || e.Error != code {
		t.Errorf("%d %s, want %d %s", rec.Code, rec.Body, status, code)
	}
	return e
}

func TestAServerThatIsNotSetUpServesTheFirstStartOnly(t *testing.T) {
	s := firstStart(t, Wizard{Proxmox: home.Server{Address: "https://pve.lan:8006", TokenID: "iglu@pve!iglu", Secret: "s3cret"}}) //nolint:gosec // G101: made up

	got := decode[GetFirstStart200JSONResponse](t, nearby(s, http.MethodGet, "/api/first-start", "", nil))
	if got.CodeNeeded || got.Features == nil || len(*got.Features) != len(home.Features) || !(*got.Features)[0].On {
		t.Errorf("GET /api/first-start = %+v", got)
	}
	if got.Proxmox == nil || !got.Proxmox.Managed || deref(got.Proxmox.Address) != "https://pve.lan:8006" {
		t.Errorf("the server that the environment names = %+v", got.Proxmox)
	}
	if rec := nearby(s, http.MethodGet, "/api/first-start", "", nil); strings.Contains(rec.Body.String(), "s3cret") {
		t.Error("the configured secret is shown")
	}
	for _, path := range []string{"/api/me", "/auth/providers", "/api/home", "/scim/v2/Users", "/metrics"} {
		says(t, nearby(s, http.MethodGet, path, "", nil), http.StatusServiceUnavailable, "not_set_up")
	}
	if rec := nearby(s, http.MethodGet, "/healthz", "", nil); rec.Code != http.StatusOK {
		t.Errorf("/healthz = %d", rec.Code)
	}
	if rec := nearby(s, http.MethodGet, "/readyz", "", nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("/readyz = %d", rec.Code)
	}
	if rec := nearby(s, http.MethodGet, "/", "", func(r *http.Request) { r.Header.Set("Accept", "text/html") }); rec.Code != http.StatusOK {
		t.Errorf("the app = %d", rec.Code)
	}
}

func TestTheFirstStartIsForTheHomeNetworkAlone(t *testing.T) {
	s := firstStart(t, Wizard{})
	for name, change := range map[string]func(*http.Request){
		"from the internet": func(r *http.Request) { r.RemoteAddr = "203.0.113.9:443" },
		"a name that somebody else controls": func(r *http.Request) {
			r.Host = "iglu.attacker.example"
			r.Header.Set("Origin", "http://iglu.attacker.example")
		},
	} {
		says(t, nearby(s, http.MethodGet, "/api/first-start", "", change), http.StatusForbidden, "not_near")
		says(t, nearby(s, http.MethodPost, "/api/first-start/finish", `{"home":true,"time_zone":"UTC"}`, change), http.StatusForbidden, "not_near")
		if rec := nearby(s, http.MethodGet, "/", "", change); rec.Code != http.StatusForbidden {
			t.Errorf("%s, the app = %d, want 403", name, rec.Code)
		}
		if rec := nearby(s, http.MethodGet, "/healthz", "", change); rec.Code != http.StatusOK {
			t.Errorf("%s, /healthz = %d", name, rec.Code)
		}
	}
	// Another page in the owner's browser cannot answer for them.
	says(t, nearby(s, http.MethodPost, "/api/first-start/finish", `{"home":true,"time_zone":"UTC"}`, func(r *http.Request) { r.Header.Set("Origin", "http://192.168.1.99") }),
		http.StatusForbidden, "bad_origin")
}

func TestTheFirstStartAsksForItsCode(t *testing.T) {
	s := firstStart(t, Wizard{Code: "blue-ice", Proxmox: home.Server{Address: "https://pve.lan:8006"}})
	got := decode[GetFirstStart200JSONResponse](t, nearby(s, http.MethodGet, "/api/first-start", "", nil))
	if !got.CodeNeeded || got.Proxmox != nil || got.Features != nil {
		t.Errorf("without the code: %+v", got)
	}
	code := func(value string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set("Iglu-Setup-Code", value) }
	}
	if got := decode[GetFirstStart200JSONResponse](t, nearby(s, http.MethodGet, "/api/first-start", "", code("blue-ice"))); got.CodeNeeded || got.Proxmox == nil {
		t.Errorf("with the code: %+v", got)
	}
	for _, path := range []string{"/api/first-start/proxmox", "/api/first-start/finish"} {
		says(t, nearby(s, http.MethodPost, path, `{"home":true,"time_zone":"UTC"}`, code("red-ice")), http.StatusUnauthorized, "wrong_code")
	}
	says(t, nearby(s, http.MethodPost, "/api/first-start/restore?confirm=true", "a backup", func(r *http.Request) {
		code("red-ice")(r)
		r.Header.Set("Content-Type", "application/octet-stream")
		r.Header.Set("Iglu-Backup-Passphrase", "twelve%20or%20more")
	}), http.StatusUnauthorized, "wrong_code")
	// Guessing is slow.
	for range loginRatePerMinute {
		nearby(s, http.MethodGet, "/api/first-start", "", code("guess"))
	}
	if rec := nearby(s, http.MethodGet, "/api/first-start", "", code("blue-ice")); rec.Code != http.StatusTooManyRequests {
		t.Errorf("after many wrong codes = %d, want 429", rec.Code)
	}
}

func TestAProxmoxServerIsTriedBeforeItIsUsed(t *testing.T) {
	var asked home.Server
	s := firstStart(t, Wizard{Proxmox: home.Server{Address: "https://set.lan:8006", TokenID: "iglu@pve!set", Secret: "set"}, //nolint:gosec // G101: made up
		Look: func(_ context.Context, server home.Server, trusted string) (proxmox.Found, error) {
			asked = server
			switch {
			case server.Address == "https://other.lan:8006":
				return proxmox.Found{}, &proxmox.OtherNameError{Names: []string{"pve.lan"}}
			case server.Secret == "wrong":
				return proxmox.Found{}, &proxmox.Error{Kind: proxmox.Denied, Op: "GET /version", Message: "invalid token s3cret"}
			case server.Address == "https://off.lan:8006":
				return proxmox.Found{}, &proxmox.Error{Kind: proxmox.Unavailable, Op: "connect"}
			case trusted != "AA:BB":
				return proxmox.Found{}, &proxmox.UntrustedError{Fingerprint: "AA:BB", Names: []string{"pve.lan"}, Issuer: "Proxmox", Expires: time.Unix(2e9, 0)}
			}
			return proxmox.Found{Version: "9.3.1", Nodes: []string{"pve"}, Storages: []proxmox.Storage{{Name: "tank", Kind: "zfspool", Fits: true, Free: 5, Size: 9}}}, nil
		}})
	try := func(body string) *httptest.ResponseRecorder {
		return nearby(s, http.MethodPost, "/api/first-start/proxmox", body, nil)
	}
	got := decode[TryFirstStartProxmox200JSONResponse](t, try(`{"address":"pve.lan","token_id":"iglu@pve!iglu","secret":"x"}`))
	if got.Address != "https://pve.lan:8006" || got.Certificate == nil || got.Certificate.Fingerprint != "AA:BB" || got.Storages != nil {
		t.Errorf("a certificate to trust: %+v", got)
	}
	got = decode[TryFirstStartProxmox200JSONResponse](t, try(`{"address":"https://pve.lan:8006/","token_id":" iglu@pve!iglu ","secret":"x","fingerprint":"AA:BB"}`))
	if got.Certificate != nil || deref(got.Version) != "9.3.1" || got.Storages == nil || (*got.Storages)[0].Name != "tank" || !(*got.Storages)[0].Fits {
		t.Errorf("the storages: %+v", got)
	}
	if asked != (home.Server{Address: "https://pve.lan:8006", TokenID: "iglu@pve!iglu", Secret: "x"}) { //nolint:gosec // G101: made up
		t.Errorf("asked %+v", asked)
	}
	// The installer's token never comes to the browser, and goes to no server of
	// the browser's choosing.
	try(`{"fingerprint":"AA:BB"}`)
	if asked != (home.Server{Address: "https://set.lan:8006", TokenID: "iglu@pve!set", Secret: "set"}) { //nolint:gosec // G101: made up
		t.Errorf("the configured server: asked %+v", asked)
	}
	says(t, try(`{"address":"https://evil.lan:8006"}`), http.StatusBadRequest, "incomplete")

	says(t, try(`{"address":"other.lan","token_id":"iglu@pve!a","secret":"b"}`), http.StatusBadRequest, "other_name")
	if e := says(t, try(`{"address":"pve.lan","token_id":"iglu@pve!a","secret":"wrong"}`), http.StatusBadRequest, "token_refused"); strings.Contains(e.Message, "s3cret") {
		t.Error("Proxmox's own words reach the browser")
	}
	says(t, try(`{"address":"off.lan","token_id":"iglu@pve!a","secret":"b"}`), http.StatusBadRequest, "unreachable")
	says(t, try(`{"address":"pve.lan","token_id":"iglu","secret":"b"}`), http.StatusBadRequest, "bad_token_id")
	says(t, try(`{"address":"http://pve.lan:8006","token_id":"iglu@pve!a","secret":"b"}`), http.StatusBadRequest, "bad_address")
	says(t, try(`{"address":"pve lan","token_id":"iglu@pve!a","secret":"b"}`), http.StatusBadRequest, "bad_address")
}

func TestFinishingSignsTheOwnerIn(t *testing.T) {
	ctx := context.Background()
	var with home.Answers
	var s *Server
	refuse := error(nil)
	s = firstStart(t, Wizard{Finish: func(ctx context.Context, a home.Answers, trusted string) error {
		if with = a; refuse != nil {
			return refuse
		}
		if !a.Home {
			return nil
		}
		_, err := s.identity.SignIn(ctx, home.OwnerProfile(a.Name), identity.Client{})
		return err
	}})
	const answers = `{"home":true,"time_zone":"Europe/London","name":"Robin","passcode":"246810","features_off":["docker"],"github_token":" github_pat_1 "}`
	finish := func(body string) *httptest.ResponseRecorder {
		return nearby(s, http.MethodPost, "/api/first-start/finish", body, nil)
	}

	refuse = &home.WrongError{Page: "server", Message: "Iglu cannot reach that address."}
	if e := says(t, finish(answers), http.StatusBadRequest, "wrong_answer"); e.Details == nil || (*e.Details)["page"] != "server" || e.Message != "Iglu cannot reach that address." {
		t.Errorf("a wrong answer = %+v", e)
	}
	refuse = home.ErrSetUp
	says(t, finish(answers), http.StatusConflict, "set_up")
	refuse = nil

	rec := finish(answers)
	device := cookie(rec, "iglu")
	if rec.Code != http.StatusOK || device == nil || device.Secure || device.MaxAge != int(DeviceIdle.Seconds()) {
		t.Fatalf("finish = %d %s, cookie %+v", rec.Code, rec.Body, device)
	}
	if got := decode[FinishFirstStart200JSONResponse](t, rec); got.Address != homeOrigin {
		t.Errorf("Iglu is at %q", got.Address)
	}
	if with.Address != homeOrigin || with.Name != "Robin" || with.Passcode != "246810" || len(with.FeaturesOff) != 1 || with.Proxmox != nil || with.GitHubToken != "github_pat_1" {
		t.Errorf("the answers = %+v", with)
	}
	if session, err := s.identity.Session(ctx, device.Value); err != nil || session.DisplayName != "Robin" {
		t.Errorf("the session = %+v, %v", session, err)
	}
	var audited int
	if err := s.export.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'first_start.finish' AND details_json::text NOT LIKE '%246810%' AND details_json::text NOT LIKE '%pat%'`).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("%d audit events, %v", audited, err)
	}

	rec = finish(`{"home":false,"time_zone":"UTC","address":"https://iglu.firm.example/","company":{"workspace_domain":"ws.iglu.firm.example","provider":"oidc","issuer":"https://id.firm.example","client_id":"iglu","client_secret":"x","admin":"iglu-admins"},"proxmox":{"address":"pve.lan","token_id":"iglu@pve!a","secret":"b","storage":"tank"}}`)
	if got := decode[FinishFirstStart200JSONResponse](t, rec); got.Address != "https://iglu.firm.example" || cookie(rec, "iglu") != nil {
		t.Errorf("a company = %+v", got)
	}
	if with.Company.Provider != identity.OIDC || with.Company.Admin != "iglu-admins" || with.Proxmox == nil || with.Proxmox.Address != "https://pve.lan:8006" {
		t.Errorf("a company's answers = %+v", with)
	}
}

func TestTheFirstStartIsGoneOnceIgluIsSetUp(t *testing.T) {
	s, _ := homeServer(t)
	for path, method := range map[string]string{"/api/first-start": http.MethodGet, "/api/first-start/proxmox": http.MethodPost, "/api/first-start/finish": http.MethodPost} {
		body := ""
		if method == http.MethodPost {
			body = `{"home":true,"time_zone":"UTC"}`
			if path == "/api/first-start/proxmox" {
				body = `{}`
			}
		}
		says(t, nearby(s, method, path, body, nil), http.StatusNotFound, "not_found")
	}
}
