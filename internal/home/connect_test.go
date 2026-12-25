package home

import (
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

func TestTheOwnersGitHubAccountBringsAPlaceForNewRepositories(t *testing.T) {
	f := newFixture(t)
	owner := f.ready(t)
	f.exec(t, `INSERT INTO settings (key, value_json) VALUES ('identity.login_providers', '["home"]')`)
	accounts := identity.New(f.pool, f.keys, func() (time.Duration, time.Duration) { return time.Hour, time.Hour })
	robin := identity.Profile{Provider: identity.GitHub, Subject: "7", Login: "Robin_corp", DisplayName: "Robin", RefreshToken: "github_pat_1"} //nolint:gosec // G101: a made-up token
	linked := func() (login string) {
		t.Helper()
		held, err := accounts.Identities(t.Context(), owner)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range held {
			if a.Provider == identity.GitHub && a.Active {
				login += a.Login
			}
		}
		return login
	}
	for range 2 { // the second time is a new token for the same account
		if err := f.ConnectGitHub(t.Context(), accounts, robin); err != nil {
			t.Fatal(err)
		}
	}
	if got := linked(); got != "Robin_corp" {
		t.Errorf("linked %q", got)
	}
	var id, org, visibility string
	if err := f.pool.QueryRow(t.Context(), `SELECT id, org, default_visibility FROM repo_locations WHERE provider = 'github'`).Scan(&id, &org, &visibility); err != nil {
		t.Fatal(err)
	}
	if id != "github-robin-corp" || org != "Robin_corp" || visibility != "private" {
		t.Errorf("the place for new repositories = %s, %s, %s", id, org, visibility)
	}
	if fields, _ := f.policy(t); len(fields["projects.repo_locations"].([]any)) == 0 {
		t.Error("the owner may not use it yet")
	}

	// Another account takes the place of the first.
	if err := f.ConnectGitHub(t.Context(), accounts, identity.Profile{Provider: identity.GitHub, Subject: "8", Login: "robin-too", DisplayName: "Robin", RefreshToken: "github_pat_2"}); err != nil { //nolint:gosec // G101: a made-up token
		t.Fatal(err)
	}
	if got := linked(); got != "robin-too" {
		t.Errorf("linked %q", got)
	}
	if err := f.DisconnectGitHub(t.Context(), accounts); err != nil {
		t.Fatal(err)
	}
	if got := linked(); got != "" {
		t.Errorf("still linked: %q", got)
	}
	if err := f.DisconnectGitHub(t.Context(), accounts); err != nil {
		t.Errorf("taking away what is gone: %v", err)
	}
}

func TestAnotherProxmoxServerKeepsItsSecretSealed(t *testing.T) {
	f := newFixture(t)
	if err := f.SetServer(t.Context(), Server{Secret: "s"}); !errors.Is(err, ErrNotHome) {
		t.Errorf("without an installation: %v", err)
	}
	f.atHome(t, map[string]string{"IGLU_BASE_URL": "http://192.168.1.20:8787", "IGLU_PVE_TOKEN_SECRET": "old", "IGLU_PVE_CA": "old"})
	if err := f.SetServer(t.Context(), Server{Address: "https://pve.lan:8006", TokenID: "iglu@pve!iglu", Secret: "new", Storage: "tank"}); err != nil { //nolint:gosec // G101: made up
		t.Fatal(err)
	}
	now, err := f.Installation(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"IGLU_BASE_URL": "http://192.168.1.20:8787", "IGLU_PVE_TOKEN_SECRET": "new"}; !maps.Equal(now.Values, want) {
		t.Errorf("the saved values = %v, want %v", now.Values, want)
	}
}
