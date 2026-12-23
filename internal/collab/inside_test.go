package collab

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// told is what the igloo's agent hears, one line a person.
func (w *world) told() (agentapi.Collab, string) {
	w.t.Helper()
	c, err := w.svc.Inside(w.t.Context(), w.igloo.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	for _, p := range c.People {
		out = append(out, fmt.Sprintf("%s %s editor=%v terminal=%v", p.Name, p.Role, p.Editor, p.Terminal))
	}
	slices.Sort(out)
	return c, strings.Join(out, "; ")
}

func TestTheAgentHearsWhoIsInAndByWhatPass(t *testing.T) {
	w := newWorld(t)
	in := w.invite(Pair, 60, w.bob, w.bea)
	if c, got := w.told(); got != "" || c.Server != "" || c.Token != "" {
		t.Errorf("nobody has joined, and the agent hears %q, %+v", got, c)
	}
	w.join(w.bob, in.Session)
	c, got := w.told()
	if got != "Bob pair editor=true terminal=true" || c.Server != w.server || !slices.Equal(c.Hidden, []string{"*.pem"}) {
		t.Errorf("the agent hears %q, %+v", got, c)
	}
	host, _ := w.svc.Host()
	for token, want := range map[string]string{c.Token: w.alice + " Alice owner", c.People[0].Token: w.bob + " Bob pair"} {
		var claims struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Email string `json:"email"`
		}
		var std jwt.Claims
		parsed, err := jwt.ParseSigned(token, []jose.SignatureAlgorithm{jose.HS256})
		if err == nil {
			err = parsed.Claims(host.Key, &claims, &std)
		}
		if err != nil || claims.ID+" "+claims.Name+" "+claims.Email != want || !std.Expiry.Time().After(w.now) {
			t.Errorf("a pass for %+v until %v, %v; want %q", claims, std.Expiry, err, want)
		}
	}
	if again, _ := w.told(); agentapi.CollabHash(again) != agentapi.CollabHash(c) {
		t.Error("the same people gave another message, so the agent would be told every minute")
	}

	w.ents["collab.pair_terminal"] = `false`
	if _, got := w.told(); got != "Bob pair editor=true terminal=false" {
		t.Errorf("without guest terminals the agent hears %q", got)
	}
	w.server = ""
	if c, got := w.told(); got != "" || c.Token != "" {
		t.Errorf("without a collaboration server the agent hears %q, %+v", got, c)
	}
}

func TestSupportStaffAreInsideAsThemselves(t *testing.T) {
	w := newWorld(t)
	w.exec(`UPDATE igloos SET apps_json = '{"apps": ["vscode", "terminal"]}' WHERE id = $1`, w.igloo.ID)
	support := func(who, level, left string) {
		w.exec(`INSERT INTO support_sessions (igloo_id, user_id, level, reason, security_investigation, created_at, expires_at)
			VALUES ($1, $2, $3, 'ticket 12', false, $4::timestamptz - interval '1 hour', $4::timestamptz + $5::interval)`,
			w.igloo.ID, who, level, w.now, left)
	}
	support(w.carl, "workspace", "30 minutes")
	support(w.bea, "view", "30 minutes")
	support(w.bob, "workspace", "-1 minute")
	in := w.invite(Watch, 60, w.bob)
	w.join(w.bob, in.Session)
	if _, got := w.told(); got != "Bob watch editor=true terminal=false; Carl support editor=true terminal=true" {
		t.Errorf("the agent hears %q", got)
	}
}

func TestAnIgloosAppsForAGuest(t *testing.T) {
	w := newWorld(t)
	in := w.invite(Pair, 60, w.bob)
	w.join(w.bob, in.Session)
	for _, c := range []struct{ name, apps, set, kind, want string }{
		{"as made", `{}`, `{"network.network_mode": "open", "features.terminal": true}`, "lxc", "vscode files terminal"},
		{"the default first", `{"apps": ["jupyterlab", "rstudio", "terminal", "vscode"]}`, `{"network.network_mode": "allowlist"}`, "lxc", "jupyterlab vscode files"},
		{"no network, so no way to the collaboration server", `{"apps": ["vscode", "jupyterlab"]}`, `{"network.network_mode": "none", "features.terminal": true}`, "lxc", "jupyterlab files terminal"},
		{"a Windows igloo", `{}`, `{"network.network_mode": "open", "features.terminal": true}`, "vm_windows", "desktop"},
	} {
		w.exec(`UPDATE igloos SET apps_json = $2, settings_json = $3, workspace_kind = $4 WHERE id = $1`, w.igloo.ID, c.apps, c.set, c.kind)
		a, ok, err := w.svc.Guest(t.Context(), w.bob, w.igloo.ID)
		if got := strings.Join(a.Apps, " "); err != nil || !ok || got != c.want {
			t.Errorf("%s: %q, %v, want %q", c.name, got, err, c.want)
		}
	}
	w.exec(`UPDATE igloos SET workspace_kind = 'lxc', agent_version = 'v1.0.0', agent_protocol = 0 WHERE id = $1`, w.igloo.ID)
	if a, _, err := w.svc.Guest(t.Context(), w.bob, w.igloo.ID); err != nil || strings.Join(a.Apps, " ") != "files" {
		t.Errorf("with an agent that starts no editors: %q, %v", a.Apps, err)
	}
}
