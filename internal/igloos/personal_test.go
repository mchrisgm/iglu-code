package igloos

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// own is a test igloo's editor settings and dotfiles, as its agent has them.
type own struct {
	now       agentapi.EditorSettings
	exportErr error
	importErr error
	// refuse is the agent's answer to an extension; shipped are the template's.
	refuse   map[string]error
	shipped  []string
	asked    []string
	dotfiles []agentapi.DotfilesRequest
	result   agentapi.DotfilesResult
	dotErr   error
	// lateFiles says the files came after the igloo's configuration.
	lateFiles bool
}

func (d *dialled) ExportSettings(context.Context) (agentapi.EditorSettings, error) {
	return agentapi.EditorSettings{Files: maps.Clone(d.own.now.Files), Extensions: slices.Clone(d.own.now.Extensions)}, d.own.exportErr
}

func (d *dialled) ImportSettings(_ context.Context, files map[string]string) error {
	d.own.lateFiles = len(d.applied) > 0
	if d.own.importErr == nil {
		d.own.now.Files = maps.Clone(files)
	}
	return d.own.importErr
}

func (d *dialled) InstallExtension(_ context.Context, id string) (agentapi.ExtensionInstalled, error) {
	d.own.asked = append(d.own.asked, id)
	if err := d.own.refuse[id]; err != nil {
		return agentapi.ExtensionInstalled{}, err
	}
	if slices.Contains(d.own.shipped, id) {
		return agentapi.ExtensionInstalled{Shipped: true}, nil
	}
	d.own.now.Extensions = append(d.own.now.Extensions, id)
	return agentapi.ExtensionInstalled{}, nil
}

func (d *dialled) ApplyDotfiles(_ context.Context, req agentapi.DotfilesRequest) (agentapi.DotfilesResult, error) {
	d.own.dotfiles = append(d.own.dotfiles, req)
	return d.own.result, d.own.dotErr
}

// synced is a person who may have both.
var synced = ents{"sync.settings_sync": "true", "sync.dotfiles": "true"}

// tended runs one pass over the igloos' personal settings and waits for it.
func (f *fixture) tended(t *testing.T) {
	t.Helper()
	slots := make(chan struct{}, 2)
	if err := f.TendPersonal(slots)(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range cap(slots) {
		slots <- struct{}{}
	}
}

// later moves the service's clock.
func (f *fixture) later(d time.Duration) {
	now := f.Now()
	f.Now = func() time.Time { return now.Add(d) }
}

// saved gives the owner a version of their settings from another igloo.
func (f *fixture) saved(t *testing.T, s agentapi.EditorSettings) {
	t.Helper()
	owner := toUUID(f.owner)
	if err := f.keepSettings(t.Context(), store.New(f.pool), Igloo{OwnerID: owner}, s, settingsHash(s)); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) versions(t *testing.T) []EditorSettings {
	t.Helper()
	v, err := f.SettingsVersions(t.Context(), f.owner)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func fontSize(n int) map[string]string {
	return map[string]string{"settings.json": fmt.Sprintf(`{"editor.fontSize": %d}`, n)}
}

func TestRunningIgloosSaveTheirSettingsWhenTheyChange(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = synced
	d := &dialled{}
	id := f.built(t, d)

	// Nothing before half an hour, and nothing from an igloo without any.
	d.own.now = agentapi.EditorSettings{Files: fontSize(12), Extensions: []string{"vscodevim.vim"}}
	f.tended(t)
	if v := f.versions(t); len(v) != 0 {
		t.Fatalf("saved at once: %+v", v)
	}
	f.later(31 * time.Minute)
	f.tended(t)
	v := f.versions(t)
	if len(v) != 1 || v[0].Igloo == "" || !maps.Equal(v[0].Files, fontSize(12)) || !slices.Equal(v[0].Extensions, []string{"vscodevim.vim"}) {
		t.Fatalf("after half an hour: %+v", v)
	}
	var sealed []byte
	if err := f.pool.QueryRow(t.Context(), "SELECT files_enc FROM user_settings_sync").Scan(&sealed); err != nil || strings.Contains(string(sealed), "fontSize") {
		t.Errorf("the files are stored as they are: %q, %v", sealed, err)
	}

	f.later(31 * time.Minute)
	f.tended(t)
	if v := f.versions(t); len(v) != 1 {
		t.Errorf("unchanged settings made %d versions", len(v))
	}

	// Stopping saves what changed since, and only five versions stay.
	d.own.now.Files = fontSize(13)
	if _, err := f.Stop(t.Context(), id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if v := f.versions(t); len(v) != 2 || !maps.Equal(v[0].Files, fontSize(13)) {
		t.Errorf("after the stop: %+v", v)
	}
	for i := range 5 {
		f.later(time.Minute)
		f.saved(t, agentapi.EditorSettings{Files: fontSize(20 + i)})
	}
	if v := f.versions(t); len(v) != SettingsVersions || !maps.Equal(v[4].Files, fontSize(20)) {
		t.Errorf("kept %d versions, the oldest %v", len(v), v[len(v)-1].Files)
	}
}

func TestAnIglooWithOlderSettingsDoesNotReplaceNewerOnes(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = synced
	f.saved(t, agentapi.EditorSettings{Files: fontSize(12)})
	d := &dialled{}
	id := f.built(t, d)
	if !maps.Equal(d.own.now.Files, fontSize(12)) || d.own.lateFiles {
		t.Fatalf("the new igloo has %v, written after its configuration: %v", d.own.now.Files, d.own.lateFiles)
	}
	if ev := f.events(t, id, "settings.imported"); len(ev) != 1 || ev[0]["files"] != 1.0 {
		t.Errorf("events %v", ev)
	}

	// Another igloo saves newer ones; this one has not changed.
	f.later(time.Minute)
	f.saved(t, agentapi.EditorSettings{Files: fontSize(14)})
	f.later(31 * time.Minute)
	f.tended(t)
	if v := f.versions(t); len(v) != 2 || !maps.Equal(v[0].Files, fontSize(14)) {
		t.Errorf("newest is %v of %d", v[0].Files, len(v))
	}

	// A save point brings back a state older than both: not a change either.
	d.own.now.Files = fontSize(9)
	if err := store.New(f.pool).IglooPersonalRolledBack(t.Context(), store.IglooPersonalRolledBackParams{IglooID: id}); err != nil {
		t.Fatal(err)
	}
	f.later(31 * time.Minute)
	f.tended(t)
	if v := f.versions(t); !maps.Equal(v[0].Files, fontSize(14)) {
		t.Errorf("a rolled back igloo saved %v", v[0].Files)
	}
	d.own.now.Files = fontSize(10)
	f.later(31 * time.Minute)
	f.tended(t)
	if v := f.versions(t); !maps.Equal(v[0].Files, fontSize(10)) {
		t.Errorf("a change after it was not saved: %v", v[0].Files)
	}

	// The person can go back to an earlier one, or forget them all.
	v := f.versions(t)
	f.later(time.Minute)
	if ok, err := f.UseSettings(t.Context(), f.owner, v[2].ID); err != nil || !ok {
		t.Errorf("UseSettings = %v, %v", ok, err)
	}
	if again := f.versions(t); again[0].ID != v[2].ID || len(again) != 3 {
		t.Errorf("newest is %v", again[0])
	}
	var other string
	if err := f.pool.QueryRow(t.Context(), "INSERT INTO users (display_name) VALUES ('Nosy') RETURNING id::text").Scan(&other); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.UseSettings(t.Context(), other, v[2].ID); err != nil || ok {
		t.Errorf("another person's version = %v, %v", ok, err)
	}
	if n, err := f.ClearSettings(t.Context(), f.owner); err != nil || n != 3 {
		t.Errorf("ClearSettings = %d, %v", n, err)
	}
	f.later(31 * time.Minute)
	f.tended(t)
	if v := f.versions(t); len(v) != 0 {
		t.Errorf("cleared settings came back unchanged: %v", v)
	}
}

func TestExtensionsArePutInAsTheIgloosPolicyAllows(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = synced
	want := []string{"gone.missing", "ms-python.python", "redhat.vscode-yaml", "vscodevim.vim"}
	f.saved(t, agentapi.EditorSettings{Extensions: want})
	d := &dialled{}
	d.own.refuse = map[string]error{"gone.missing": &agentapi.Refused{Status: 422, Message: "Extension 'gone.missing' not found."}}
	d.own.shipped = []string{"ms-python.python"}
	id := f.built(t, d)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"features.extensions": "allowlist", "features.extension_allowlist": ["Gone.missing", "ms-python.python", "vscodevim.vim"]}'`)
	f.tended(t)
	if !slices.Equal(d.own.asked, []string{"gone.missing", "ms-python.python", "vscodevim.vim"}) {
		t.Errorf("asked for %v", d.own.asked)
	}
	ev := f.events(t, id, "settings.extensions")
	if len(ev) != 1 || !reflect.DeepEqual(ev[0]["installed"], []any{"ms-python.python", "vscodevim.vim"}) || !reflect.DeepEqual(ev[0]["skipped"], []any{"redhat.vscode-yaml"}) ||
		!reflect.DeepEqual(ev[0]["failed"], []any{map[string]any{"id": "gone.missing", "error": "Extension 'gone.missing' not found."}}) {
		t.Errorf("events %v", ev)
	}
	f.tended(t)
	if len(d.own.asked) != 3 {
		t.Errorf("asked again: %v", d.own.asked)
	}

	// What this igloo could not have is still the person's.
	d.own.now.Extensions = append(d.own.now.Extensions, "esbenp.prettier-vscode")
	f.later(31 * time.Minute)
	f.tended(t)
	if v := f.versions(t); len(v) != 2 || !slices.Equal(v[0].Extensions, slices.Insert(slices.Clone(want), 0, "esbenp.prettier-vscode")) {
		t.Errorf("newest %v", v[0].Extensions)
	}
}

func TestAnInterruptedInstallCarriesOn(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = synced
	f.saved(t, agentapi.EditorSettings{Extensions: []string{"a.one", "b.two"}})
	d := &dialled{}
	d.own.refuse = map[string]error{"b.two": errors.New("connection refused")}
	id := f.built(t, d)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"features.extensions": "marketplace"}'`)
	f.tended(t)
	f.tended(t) // not at once
	if !slices.Equal(d.own.asked, []string{"a.one", "b.two"}) {
		t.Fatalf("asked for %v", d.own.asked)
	}
	d.own.refuse = nil
	f.later(2 * time.Minute)
	f.tended(t)
	if !slices.Equal(d.own.asked, []string{"a.one", "b.two", "b.two"}) || len(f.events(t, id, "settings.extensions")) != 1 {
		t.Errorf("asked for %v", d.own.asked)
	}

	// An agent that never answers is given up on, and the person is told.
	d.own.refuse = map[string]error{"c.three": errors.New("connection refused")}
	f.exec(t, `UPDATE igloo_personal SET extensions_due = true, missing_extensions = '{c.three}'`)
	for range personalTries + 2 {
		f.later(10 * time.Minute)
		f.tended(t)
	}
	if ev := f.events(t, id, "settings.failed"); len(ev) != 1 || ev[0]["error"] != "connection refused" {
		t.Errorf("events %v", ev)
	}
	if n := len(d.own.asked) - 3; n != personalTries {
		t.Errorf("tried %d times", n)
	}
}

func TestSettingsThatDoNotArriveNeverStopAnIgloo(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"refused": {&agentapi.Refused{Status: 500, Message: "the editor settings were not written"}, "the editor settings were not written"},
		"old":     {&agentapi.Refused{Status: 404, Message: "404 page not found"}, errTooOld.Error()},
	} {
		f := newFixture(t, 20000, 20099)
		f.Entitlements = synced
		f.saved(t, agentapi.EditorSettings{Files: fontSize(12)})
		d := &dialled{}
		d.own.importErr = tc.err
		id := f.built(t, d) // it runs
		if ev := f.events(t, id, "settings.failed"); len(ev) != 1 || ev[0]["error"] != tc.want {
			t.Errorf("%s: events %v", name, ev)
		}
		// What it has instead does not replace the person's settings.
		d.own.now.Files = fontSize(8)
		f.later(31 * time.Minute)
		f.tended(t)
		if v := f.versions(t); len(v) != 1 {
			t.Errorf("%s: newest %v", name, v[0].Files)
		}
	}
}

func TestSettingsThatCannotBeReadAreSaidOnce(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = synced
	d := &dialled{}
	id := f.built(t, d)
	d.own.exportErr = &agentapi.Refused{Status: 422, Message: "the editor settings are larger than 1 MB together"}
	for range 3 {
		f.later(31 * time.Minute)
		f.tended(t)
	}
	if ev := f.events(t, id, "settings.not_saved"); len(ev) != 1 {
		t.Errorf("events %v", ev)
	}
}

func TestSettingsSyncIsOnlyForPeopleWhoMayHaveIt(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = ents{"sync.settings_sync": "false", "sync.dotfiles": "false"}
	f.Repos = repos{}
	f.saved(t, agentapi.EditorSettings{Files: fontSize(12), Extensions: []string{"a.one"}})
	if err := f.SetDotfiles(t.Context(), f.owner, Dotfiles{Provider: "github", Repo: "firm/app", Script: "install.sh"}); err != nil {
		t.Fatal(err)
	}
	d := &dialled{}
	id := f.built(t, d)
	d.own.now.Files = fontSize(15)
	f.later(31 * time.Minute)
	f.tended(t)
	if _, err := f.Stop(t.Context(), id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if v := f.versions(t); len(v) != 1 || len(d.own.asked) != 0 || len(d.own.dotfiles) != 0 {
		t.Errorf("%d versions, asked for %v and %v", len(v), d.own.asked, d.own.dotfiles)
	}
}

func TestSettingsComeInAgainAfterAReset(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = synced
	f.Repos = repos{}
	d := &dialled{}
	id := f.built(t, d)
	f.saved(t, agentapi.EditorSettings{Files: fontSize(16), Extensions: []string{"a.one"}})
	if err := f.SetDotfiles(t.Context(), f.owner, Dotfiles{Provider: "github", Repo: "firm/app", Script: "install.sh"}); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"features.extensions": "marketplace"}'`)
	f.tended(t)
	if len(d.own.asked) != 0 || len(d.own.dotfiles) != 0 {
		t.Fatalf("a running igloo got %v and %v", d.own.asked, d.own.dotfiles)
	}
	if _, err := f.Reset(t.Context(), id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	f.tended(t)
	if !maps.Equal(d.own.now.Files, fontSize(16)) || !slices.Equal(d.own.asked, []string{"a.one"}) || len(d.own.dotfiles) != 1 {
		t.Errorf("after the reset it has %v, %v and %v", d.own.now.Files, d.own.asked, d.own.dotfiles)
	}
}

func TestDotfilesGoIntoANewIglooOnce(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = synced
	f.Repos = repos{}
	f.Notices = notify.New(f.pool)
	if err := f.SetDotfiles(t.Context(), f.owner, Dotfiles{Provider: "github", Repo: "firm/secret", Script: "install.sh"}); err == nil {
		t.Error("a repository the person may not clone was kept")
	}
	if err := f.SetDotfiles(t.Context(), f.owner, Dotfiles{Provider: "github", Repo: "firm/app", Script: "../x"}); err == nil {
		t.Error("a script outside the repository was kept")
	}
	if err := f.SetDotfiles(t.Context(), f.owner, Dotfiles{Provider: "github", Repo: "firm/app", Script: "setup/linux.sh"}); err != nil {
		t.Fatal(err)
	}
	d := &dialled{}
	d.own.result = agentapi.DotfilesResult{Script: "setup/linux.sh", Output: strings.Repeat("é", 5000)}
	id := f.built(t, d)
	f.tended(t)
	f.tended(t)
	if want := []agentapi.DotfilesRequest{{URL: "https://github.com/firm/app.git", Authorization: "Basic dG9rZW4=", Script: "setup/linux.sh"}}; !reflect.DeepEqual(d.own.dotfiles, want) {
		t.Errorf("the agent was asked %+v", d.own.dotfiles)
	}
	ev := f.events(t, id, "dotfiles.applied")
	if len(ev) != 1 || ev[0]["repo"] != "firm/app" || ev[0]["script"] != "setup/linux.sh" || len([]rune(ev[0]["output"].(string))) != 4000 {
		t.Errorf("events %v", ev)
	}
	var providers []string
	if err := f.pool.QueryRow(t.Context(), "SELECT scm_providers FROM igloos WHERE id = $1", id).Scan(&providers); err != nil || !slices.Contains(providers, "github") {
		t.Errorf("providers %v, %v", providers, err)
	}

	// A script that fails is told, with what it printed, and not run again.
	d.own.result = agentapi.DotfilesResult{Script: "setup/linux.sh", Output: "stow: not found", Problem: "setup/linux.sh failed: exit status 127"}
	f.exec(t, "UPDATE igloo_personal SET dotfiles_due = true")
	f.tended(t)
	f.tended(t)
	ev = f.events(t, id, "dotfiles.failed")
	if len(ev) != 1 || ev[0]["error"] != "setup/linux.sh failed: exit status 127" || ev[0]["output"] != "stow: not found" || len(d.own.dotfiles) != 2 {
		t.Errorf("events %v, asked %d times", ev, len(d.own.dotfiles))
	}
	if told := f.told(t, notify.IglooCloneFailed); len(told) != 1 || !strings.HasPrefix(told[0], "Your dotfiles were not applied to ") {
		t.Errorf("told %v", told)
	}

	// Signed out of the provider since.
	f.Repos = repos{signedOut: true}
	f.exec(t, "UPDATE igloo_personal SET dotfiles_due = true")
	f.tended(t)
	if ev := f.events(t, id, "dotfiles.failed"); len(ev) != 2 || !strings.Contains(fmt.Sprint(ev[1]["error"], ev[0]["error"]), "sign in") {
		t.Errorf("events %v", ev)
	}
	if ok, err := f.ClearDotfiles(t.Context(), f.owner); err != nil || !ok {
		t.Errorf("ClearDotfiles = %v, %v", ok, err)
	}
	if got, err := f.DotfilesOf(t.Context(), f.owner); err != nil || got != nil {
		t.Errorf("DotfilesOf = %v, %v", got, err)
	}
}

// An igloo under an emergency stop may be compromised: it gets no token for
// the person's dotfiles, and its settings do not reach their other igloos.
func TestAnIglooThatWasCutOffGetsAndGivesNothing(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = synced
	d := &dialled{own: own{now: agentapi.EditorSettings{Files: fontSize(10)}}}
	id := f.built(t, d)
	f.tended(t)
	before := len(f.versions(t))
	d.own.now.Files = fontSize(20)
	f.exec(t, `UPDATE igloos SET network_cut_at = now() WHERE id = $1`, id)
	f.exec(t, `UPDATE igloo_personal SET dotfiles_due = true`)
	f.later(settingsEvery + time.Hour)
	f.tended(t)
	if _, err := f.Stop(t.Context(), id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if got := len(f.versions(t)); got != before || len(d.own.dotfiles) != 0 {
		t.Errorf("%d versions after %d, dotfiles asked for %d times", got, before, len(d.own.dotfiles))
	}
	var due bool
	if err := f.pool.QueryRow(t.Context(), `SELECT dotfiles_due FROM igloo_personal WHERE igloo_id = $1`, id).Scan(&due); err != nil || !due {
		t.Errorf("the dotfiles still to come = %v, %v", due, err)
	}
}

func TestOneInstanceWorksOnAnIglooAtATime(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = synced
	f.built(t, &dialled{})
	q := store.New(f.pool)
	claim := func(at time.Time) int {
		stamp := func(at time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: at, Valid: true} }
		rows, err := q.ClaimIglooPersonal(t.Context(), store.ClaimIglooPersonalParams{Now: stamp(at), Until: stamp(at.Add(personalHold)), ExportBefore: stamp(at), Most: 5})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	at := f.Now().Add(time.Hour)
	if a, b, c := claim(at), claim(at.Add(time.Minute)), claim(at.Add(personalHold)); a != 1 || b != 0 || c != 1 {
		t.Errorf("claimed %d, %d while held, %d after", a, b, c)
	}
}
