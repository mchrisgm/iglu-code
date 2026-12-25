package igloos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// builtWindows builds an igloo from a Windows template through to running.
func builtWindows(t *testing.T, d *dialled) (*fixture, pgtype.UUID) {
	t.Helper()
	f := newFixture(t, 20000, 20099)
	f.vm, f.windows = true, true
	return f, f.built(t, d)
}

// signIn is how guacd would sign in to the igloo's desktop.
func (f *fixture) signIn(t *testing.T, id pgtype.UUID) SignIn {
	t.Helper()
	in, err := f.DesktopSignIn(context.Background(), f.get(t, id))
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestAWindowsIglooGetsAPasswordNobodySees(t *testing.T) {
	d := &dialled{}
	f, id := builtWindows(t, d)
	if len(d.desktops) != 1 || d.desktops[0].Sudo {
		t.Fatalf("the desktop was set %d times: %+v", len(d.desktops), d.desktops)
	}
	password := d.desktops[0].Password
	if !regexp.MustCompile(`^aA1-[a-zA-Z]{26}$`).MatchString(password) || strings.ContainsAny(password, "gG") {
		t.Errorf("password %q", password)
	}
	if in := f.signIn(t, id); in.Password != password || in.CertSHA256 != strings.Repeat("ab", 32) {
		t.Errorf("sign-in = %+v", in)
	}
	var plain bool
	if err := f.pool.QueryRow(context.Background(), `SELECT position($1::bytea IN secret_enc) > 0 FROM vm_credentials`, []byte(password)).Scan(&plain); err != nil || plain {
		t.Errorf("the password is kept as it is: %v, %v", plain, err)
	}
	rules := f.guest(t, id).Rules
	if i := slices.IndexFunc(rules, func(r proxmox.Rule) bool { return r.Dport == "3389" }); len(rules) != 6 || i < 0 || rules[i].Source != "10.77.0.2" || rules[i].Action != "ACCEPT" {
		t.Errorf("firewall %+v", rules)
	}
	if len(d.apps) != 1 || !slices.Equal(d.apps[0].Apps, []string{"desktop"}) || len(d.hooks) != 0 {
		t.Errorf("apps %+v, %d editors, %d checks", d.apps, len(d.editor), len(d.hooks))
	}
}

// Its owner's settings are there before its editor starts, and their own editor may
// connect to it, as with any igloo (spec §26).
func TestAWindowsIglooHasItsOwnersSettingsAndEditor(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, 20000, 20099)
	f.vm, f.windows, f.Entitlements = true, true, synced
	f.saved(t, agentapi.EditorSettings{Files: fontSize(12)})
	d := &dialled{desktop: &agentapi.DesktopState{}}
	id := f.built(t, d)
	if !maps.Equal(d.own.now.Files, fontSize(12)) || d.own.lateFiles {
		t.Errorf("it has %v, written after its configuration: %v", d.own.now.Files, d.own.lateFiles)
	}

	policy := maps.Clone(generous)
	policy["sync.local_ide"], policy["features.file_download"], policy["features.file_upload"] = `"ssh_gateway"`, `"on"`, `"on"`
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"sync.local_ide": "ssh_gateway", "features.file_download": "on", "features.file_upload": "on"}' WHERE id = $1`, id)
	if err := NewReconciler(f.Service, testNetwork, policy, notify.New(f.pool)).Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if rules := f.guest(t, id).Rules; !slices.ContainsFunc(rules, func(r proxmox.Rule) bool { return r.Dport == "22" && r.Source == "10.77.0.2" }) || !d.applied[len(d.applied)-1].SSH {
		t.Errorf("firewall %+v, and the agent was told %+v", rules, d.applied[len(d.applied)-1])
	}
}

func TestEveryStartGivesTheDesktopANewPassword(t *testing.T) {
	ctx := context.Background()
	d := &dialled{}
	f, id := builtWindows(t, d)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	_, err := f.Stop(ctx, id.String(), by)
	f.done(t, id, err, "stopped")
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"features.sudo": true}' WHERE id = $1`, id)
	f.exec(t, `INSERT INTO sites (igloo_id, owner_id, name, type, port, relay_port, exposure) VALUES ($1, $2, 'fx-dash', 'live_port', 8501, 40000, 'private')`, id, f.owner)
	_, err = f.Start(ctx, id.String(), by)
	f.done(t, id, err, "running")
	if len(d.desktops) != 2 || d.desktops[0].Password == d.desktops[1].Password || !d.desktops[1].Sudo {
		t.Fatalf("desktops %+v", d.desktops)
	}
	if in := f.signIn(t, id); in.Password != d.desktops[1].Password {
		t.Error("Iglu kept the old password")
	}
	if n := len(d.sites); n == 0 || len(d.sites[n-1].Sites) != 1 {
		t.Errorf("its sites %+v", d.sites)
	}
}

func TestAWindowsIglooMayReachTheActivationServer(t *testing.T) {
	ctx := context.Background()
	d := &dialled{desktop: &agentapi.DesktopState{}}
	f, id := builtWindows(t, d)
	out := func() (to []string) {
		for _, r := range f.guest(t, id).Rules {
			if strings.HasSuffix(r.Comment, ":activation") {
				to = append(to, r.Type+" "+r.Proto+" "+r.Dest+":"+r.Dport)
			}
		}
		return to
	}
	if d.desktops[0].ActivationServer != "" || len(out()) != 0 {
		t.Errorf("without a server: %+v, %v", d.desktops[0], out())
	}
	f.Settings = settingsMap{"windows.activation_server": "10.0.0.20"}
	if err := NewReconciler(f.Service, testNetwork, generous, notify.New(f.pool)).Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := out(); !slices.Equal(got, []string{"out tcp 10.0.0.20:1688"}) {
		t.Errorf("rules %v", got)
	}
	if err := f.RenewDesktop(ctx, f.get(t, id)); err != nil {
		t.Fatal(err)
	}
	if got := d.desktops[1].ActivationServer; got != "10.0.0.20" {
		t.Errorf("the agent was told %q", got)
	}
}

// The agent keeps what it is given in memory only, so it lacks all of it when
// Windows starts again by itself.
// Rights that were taken away stay away, and so do shared accounts from a disk
// that an administrator may have changed.
func TestAFormerAdministratorIsRemembered(t *testing.T) {
	ctx := context.Background()
	d := &dialled{}
	f, id := builtWindows(t, d)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"igloos.disk_gb": 100}' WHERE id = $1`, id)
	n := f.asked(t, id, "", false)
	n.Name = "clean"
	if made, _ := f.duplicated(t, n); f.get(t, id).HadAdmin || made.Status != "starting" || made.HadAdmin {
		t.Fatalf("nobody was an administrator: %s (%s), %t", made.Status, made.Error, made.HadAdmin)
	}

	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"features.sudo": true}' WHERE id = $1`, id)
	open := f.get(t, id) // as a desktop that is open keeps it
	if n := f.asked(t, id, "", false); !n.HadAdmin {
		t.Error("a copy of an administrator's igloo passes for clean")
	}
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"features.sudo": false}' WHERE id = $1`, id)
	if err := f.RenewDesktop(ctx, open); err != nil {
		t.Fatal(err)
	}
	if last := d.desktops[len(d.desktops)-1]; last.Sudo {
		t.Error("a new password gave the rights back")
	}
	if !f.get(t, id).HadAdmin {
		t.Error("the igloo passes for clean once the rights are taken away")
	}
	if made, _ := f.duplicated(t, f.asked(t, id, "", false)); !made.HadAdmin {
		t.Error("so does its copy")
	}
}

func TestADesktopThatLostItsPartsGetsThemAgain(t *testing.T) {
	ctx := context.Background()
	d := &dialled{desktop: &agentapi.DesktopState{}}
	f, id := builtWindows(t, d)
	r := NewReconciler(f.Service, testNetwork, generous, notify.New(f.pool))
	pass := func() {
		t.Helper()
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	f.exec(t, `INSERT INTO sites (igloo_id, owner_id, name, type, port, relay_port, exposure) VALUES ($1, $2, 'fx-dash', 'live_port', 8501, 40000, 'private')`, id, f.owner)
	pass()
	if !slices.ContainsFunc(f.guest(t, id).Rules, func(r proxmox.Rule) bool { return r.Dport == "40000" && r.Source == "10.77.0.2" }) || len(d.sites[len(d.sites)-1].Sites) != 1 {
		t.Errorf("its site: %+v, let in by %+v", d.sites, f.guest(t, id).Rules)
	}
	if len(d.desktops) != 1 {
		t.Fatalf("a desktop that lacks nothing was set again: %+v", d.desktops)
	}
	d.applied, d.desktop = nil, &agentapi.DesktopState{Missing: []string{agentapi.DesktopPassword, agentapi.DesktopConfig, "newer"}}
	pass()
	if len(d.desktops) != 2 || len(d.applied) != 1 || f.signIn(t, id).Password != d.desktops[1].Password {
		t.Errorf("%d passwords and %d configurations given", len(d.desktops), len(d.applied))
	}
	if len(d.hooks) != 1 {
		t.Errorf("the checks were sent %d times", len(d.hooks))
	}
	if got := f.fixes(t, id); !slices.Equal(got, []string{"firewall", "desktop"}) {
		t.Errorf("fixes %v", got)
	}
}

// The Iglu extension in its VS Code shows the igloo too (spec §12.20). An agent
// from before that has no such route.
func TestAWindowsIgloosEditorIsToldAboutIt(t *testing.T) {
	d := &dialled{}
	f, id := builtWindows(t, d)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"audit.session_recording": "on"}' WHERE id = $1`, id)
	r := NewReconciler(f.Service, testNetwork, generous, notify.New(f.pool))
	d.editorErr = &agentapi.Refused{Status: http.StatusNotFound}
	if err := r.Pass(t.Context()); err != nil {
		t.Fatalf("an older agent: %v", err)
	}
	d.editorErr = nil
	if err := r.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Recording the desktop records the commands typed there too.
	if len(d.editor) != 1 || d.editor[0].IglooID != id.String() || !d.editor[0].CommandsRecorded || !d.applied[len(d.applied)-1].CommandAudit {
		t.Errorf("the editor was told %+v, and the agent %+v", d.editor, d.applied)
	}
}

func TestAWindowsIgloosChangedPackageSettingsAreAudited(t *testing.T) {
	d := &dialled{desktop: &agentapi.DesktopState{}}
	f, id := builtWindows(t, d)
	d.drift = []string{"~/AppData/Roaming/pip/pip.ini"}
	locked := ents{"packages.package_config_locked": "true"}
	maps.Copy(locked, generous)
	f.Entitlements = locked
	if err := NewReconciler(f.Service, testNetwork, locked, notify.New(f.pool)).Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.fixes(t, id); !slices.Contains(got, "package_config") {
		t.Errorf("fixes %v", got)
	}
}

// Iglu keeps the password before the agent has it, so an answer that got lost
// leaves an igloo whose desktop is set again, not one that nobody can open.
func TestAPasswordWithoutAnAnswerIsGivenAgain(t *testing.T) {
	ctx := context.Background()
	d := &dialled{desktop: &agentapi.DesktopState{}}
	f, id := builtWindows(t, d)
	d.desktopErr = errors.New("i/o timeout")
	if err := f.RenewDesktop(ctx, f.get(t, id)); err == nil {
		t.Fatal("no error from an agent that did not answer")
	}
	if _, err := f.DesktopSignIn(ctx, f.get(t, id)); !errors.Is(err, ErrNoDesktop) {
		t.Fatalf("sign-in = %v, want none", err)
	}
	d.desktopErr = nil
	if err := NewReconciler(f.Service, testNetwork, generous, notify.New(f.pool)).Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.signIn(t, id).Password; len(d.desktops) != 3 || got != d.desktops[2].Password {
		t.Errorf("%d passwords given, kept %q", len(d.desktops), got)
	}
}

func TestWindowsMayTakeLongerToEnrol(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		windows bool
		after   time.Duration
		want    bool
	}{
		"Linux":              {false, 11 * time.Minute, false},
		"Windows":            {true, 19 * time.Minute, true},
		"Windows, too late":  {true, 21 * time.Minute, false},
		"Linux, just inside": {false, 9 * time.Minute, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			f.vm, f.windows = c.windows, c.windows
			_, req := f.starting(t)
			f.Now = func() time.Time { return time.Now().Add(c.after) }
			if _, err := f.Enrol(ctx, req); (err == nil) != c.want {
				t.Errorf("Enrol = %v", err)
			}
		})
	}
}

func TestAWindowsTemplateShipsItsDesktop(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	tpl := Template{ID: "windows-11", Version: "1", Name: "Windows 11", Flavour: "windows", VMID: 9100, BuildID: "b1", Kind: KindWindowsVM}
	for name, apps := range map[string][]string{"with an editor": {"desktop", "vscode"}, "without its desktop": {"vscode"}} {
		tpl.Manifest = &Manifest{Apps: apps}
		if err := RegisterTemplate(ctx, f.pool, tpl, testKey); err == nil {
			t.Errorf("registered %s", name)
		}
	}
	tpl.Manifest = nil
	if err := RegisterTemplate(ctx, f.pool, tpl, testKey); err != nil {
		t.Fatal(err)
	}
	list, err := f.Templates(ctx)
	if err != nil || len(list) != 1 || !slices.Equal(list[0].Apps, []string{"desktop"}) {
		t.Errorf("templates %+v, %v", list, err)
	}
	tpl.Kind, tpl.ID, tpl.Manifest = KindLinuxVM, "machine", &Manifest{Apps: []string{"vscode", "desktop"}}
	if err := RegisterTemplate(ctx, f.pool, tpl, testKey); err == nil {
		t.Error("a Linux template ships a Windows desktop")
	}

	// Windows has a list of its own in the policies.
	for name, c := range map[string]struct {
		rights TemplateRights
		want   bool
	}{
		"in its own list":    {TemplateRights{Windows: []string{"windows-11"}}, true},
		"in the list of all": {TemplateRights{Allowed: []string{"windows-11"}}, false},
		"in neither":         {TemplateRights{}, false},
		"another one is":     {TemplateRights{Windows: []string{"windows-10"}}, false},
	} {
		if ok, err := f.MayUseTemplate(ctx, f.owner, c.rights, "windows-11"); err != nil || ok != c.want {
			t.Errorf("%s: may use = %v, %v", name, ok, err)
		}
	}
}

// A Windows igloo becomes a team template too. Its node does not read its disk,
// which a person made: it looks up the list of parts that the copy gave.
func TestAWindowsIglooBecomesATeamTemplate(t *testing.T) {
	ctx := context.Background()
	x := publishingOf(t, true)
	x.agents(t, testKey)
	x.mode = "auto"
	parts := json.RawMessage(`{"bomFormat": "CycloneDX", "specVersion": "1.6", "components": [{"name": "log4j-core"}]}`)
	x.agent.in = &agentapi.Contents{Programs: []agentapi.Installed{{Name: "DBeaver", Version: "26.0"}}, Pip: []agentapi.Installed{{Name: "polars", Version: "1.32"}}, SBOM: parts}
	x.agent.look = func() {
		if c, _ := x.fake.Container(x.containers(t)[0].VMID); !c.VM || c.Status != "running" {
			t.Errorf("the copy is %+v", c)
		}
	}
	id := x.ask(t, x.draft("research-desk", x.quants)).ID
	x.work(t)

	got := x.reload(t, id)
	var m Manifest
	if got.Status != "published" || json.Unmarshal(got.ManifestJson, &m) != nil || len(m.Dpkg) != 1 || m.Dpkg[0].Name != "DBeaver" || len(m.Pip) != 1 || bytes.Contains(got.CleanJson, []byte("log4j")) {
		t.Fatalf("it is %s (%s, %s) with %s, cleaned %s", got.Status, got.Detail, got.ScanProblem, got.ManifestJson, got.CleanJson)
	}
	made, err := x.Templates(ctx)
	i := slices.IndexFunc(made, func(l LatestTemplate) bool { return l.Scope == "team" })
	if err != nil || i < 0 || made[i].Kind != KindWindowsVM {
		t.Fatalf("the templates are %+v, %v", made, err)
	}
	left := x.containers(t)
	if len(left) != 1 || !bool(left[0].Template) || left[0].Type != "qemu" {
		t.Errorf("on the cluster: %+v", left)
	}
	for _, c := range []struct {
		rights TemplateRights
		want   bool
	}{{TemplateRights{Windows: []string{x.igloo.TemplateID}}, true}, {TemplateRights{Allowed: []string{x.igloo.TemplateID}}, false}} {
		if may, err := x.MayUseTemplate(ctx, x.owner, c.rights, made[i].ID); err != nil || may != c.want {
			t.Errorf("with %+v it may be used: %v, %v", c.rights, may, err)
		}
	}
	x.p.svc.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if err := x.p.rescanTemplates(ctx); err != nil {
		t.Fatal(err)
	}
	if asked := x.host.SBOMs; len(asked) != 2 || slices.ContainsFunc(asked, func(b json.RawMessage) bool { return !bytes.Contains(b, []byte("log4j")) }) {
		t.Errorf("the node was asked to look up %d lists: %s", len(asked), asked)
	}
}

// Its owners decide when a Windows copy could not say what is in it, and an
// agent from before says that its template is too old.
func TestAWindowsCopyThatSaysNothingIsNotPublishedByItself(t *testing.T) {
	x := publishingOf(t, true)
	x.agents(t, testKey)
	x.mode = "auto"
	x.agent.in = &agentapi.Contents{}
	id := x.ask(t, x.draft("research-desk", x.quants)).ID
	x.work(t)
	if got := x.reload(t, id); got.Status != "waiting" || !strings.Contains(got.ScanProblem, "nothing to scan") {
		t.Errorf("it is %s (%s)", got.Status, got.ScanProblem)
	}
	if _, err := x.WithdrawPublishing(context.Background(), id.String(), by(x.owner)); err != nil {
		t.Fatal(err)
	}
	x.agent.err = &agentapi.Refused{Status: http.StatusNotFound}
	id = x.ask(t, x.draft("another", x.quants)).ID
	x.work(t)
	if got := x.reload(t, id); got.Status != "failed" || !strings.Contains(got.Detail, "build the Windows template again") {
		t.Errorf("it is %s (%s)", got.Status, got.Detail)
	}
}
