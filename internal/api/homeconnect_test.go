package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestTheOwnerConnectsAnotherProxmoxServer(t *testing.T) {
	s, pool := homeServer(t)
	device := enter(t, s)
	var saved home.Server
	restarts := 0
	refuse := error(nil)
	s.connections = &Connections{
		Look: func(context.Context, home.Server, string) (proxmox.Found, error) {
			return proxmox.Found{Version: "9.3.1", Storages: []proxmox.Storage{{Name: "tank", Fits: true}}}, nil
		},
		SaveProxmox: func(_ context.Context, server home.Server, trusted string) error {
			if refuse == nil && trusted == "AA:BB" {
				saved = server
			}
			return refuse
		},
		Restart: func() { restarts++ },
	}
	got := decode[LookAtHomeProxmox200JSONResponse](t, nearby(s, http.MethodPost, "/api/home/proxmox/look", `{"address":"pve.lan","token_id":"iglu@pve!a","secret":"s3cret"}`, nil, device))
	if got.Address != "https://pve.lan:8006" || got.Storages == nil || (*got.Storages)[0].Name != "tank" {
		t.Errorf("look = %+v", got)
	}
	says(t, nearby(s, http.MethodPost, "/api/home/proxmox/look", `{}`, nil, device), http.StatusBadRequest, "incomplete")

	const choice = `{"address":"pve.lan","token_id":" iglu@pve!a ","secret":"s3cret","storage":"tank","fingerprint":"AA:BB"}`
	put := func() int { return nearby(s, http.MethodPut, "/api/home/proxmox", choice, nil, device).Code }
	refuse = &home.WrongError{Page: "server", Message: "Choose another storage."}
	if e := says(t, nearby(s, http.MethodPut, "/api/home/proxmox", choice, nil, device), http.StatusBadRequest, "wrong_server"); e.Message != "Choose another storage." || restarts != 0 {
		t.Errorf("a server that does not fit: %+v, %d restarts", e, restarts)
	}
	refuse = nil
	if code := put(); code != http.StatusNoContent || restarts != 1 {
		t.Errorf("PUT /api/home/proxmox = %d, %d restarts", code, restarts)
	}
	if saved != (home.Server{Address: "https://pve.lan:8006", TokenID: "iglu@pve!a", Secret: "s3cret", Storage: "tank"}) { //nolint:gosec // G101: made up
		t.Errorf("saved %+v", saved)
	}
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'home.proxmox' AND details_json::text NOT LIKE '%s3cret%'`).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("%d audit events, %v", audited, err)
	}

	s.connections.Managed = true
	says(t, nearby(s, http.MethodPut, "/api/home/proxmox", choice, nil, device), http.StatusConflict, "managed")
	if now := decode[GetHome200JSONResponse](t, nearby(s, http.MethodGet, "/api/home", "", nil, device)); !now.Proxmox.Managed || now.StartedAt.IsZero() || restarts != 1 {
		t.Errorf("GET /api/home = %+v, %d restarts", now, restarts)
	}
}

func TestTheOwnerConnectsGitHubWithAToken(t *testing.T) {
	s, pool := homeServer(t)
	device := enter(t, s)
	s.connections = &Connections{GitHub: func(_ context.Context, token string) (identity.Profile, error) {
		if token != "github_pat_1" { //nolint:gosec // G101: made up
			return identity.Profile{}, identity.ErrRevoked
		}
		return identity.Profile{Provider: identity.GitHub, Subject: "7", Login: "robin", DisplayName: "Robin", RefreshToken: token}, nil
	}}
	put := func(token string) *Error {
		e := says(t, nearby(s, http.MethodPut, "/api/home/github", `{"token":"`+token+`"}`, nil, device), http.StatusBadRequest, "token_refused")
		return &e
	}
	if e := put("wrong"); strings.Contains(e.Message, "wrong") {
		t.Error("the token is repeated")
	}
	account := func() string {
		return deref(decode[GetHome200JSONResponse](t, nearby(s, http.MethodGet, "/api/home", "", nil, device)).Github)
	}
	if got := decode[SetHomeGithub200JSONResponse](t, nearby(s, http.MethodPut, "/api/home/github", `{"token":" github_pat_1 "}`, nil, device)); got.Login != "robin" || account() != "robin" {
		t.Errorf("connected %+v, shown as %q", got, account())
	}
	if rec := nearby(s, http.MethodDelete, "/api/home/github", "", nil, device); rec.Code != http.StatusNoContent || account() != "" {
		t.Errorf("DELETE /api/home/github = %d, shown as %q", rec.Code, account())
	}
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action IN ('home.github', 'home.github_removed') AND details_json::text NOT LIKE '%pat%'`).Scan(&audited); err != nil || audited != 2 {
		t.Errorf("%d audit events, %v", audited, err)
	}
}

func TestACompanyConnectsNothingLikeAHome(t *testing.T) {
	s, _ := authServer(t)
	admin := signIn(t, s, "microsoft", "carol")
	at := func(r *http.Request) { r.Host = "iglu.firm.example"; r.Header.Set("Origin", origin) }
	for _, c := range [][3]string{
		{http.MethodPost, "/api/home/proxmox/look", `{}`},
		{http.MethodPut, "/api/home/proxmox", `{"address":"a","token_id":"b","secret":"c","storage":"d"}`},
		{http.MethodPut, "/api/home/github", `{"token":"x"}`},
		{http.MethodDelete, "/api/home/github", ``},
	} {
		says(t, nearby(s, c[0], c[1], c[2], at, admin), http.StatusNotFound, "not_found")
	}
}
