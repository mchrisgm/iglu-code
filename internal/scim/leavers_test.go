package scim

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func (f *fixture) standing(user string) (s string) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.t.Context(), `SELECT status || coalesce(' by ' || suspended_reason, '') FROM users WHERE id = $1`, user).Scan(&s); err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) sessions(user string) int {
	f.t.Helper()
	return f.count(`SELECT count(*) FROM sessions WHERE user_id = $1`, user)
}

// tries signs somebody in, and says whether Iglu let them.
func (f *fixture) tries(p identity.Profile) bool {
	f.t.Helper()
	_, err := f.people.SignIn(f.t.Context(), p, identity.Client{})
	if err != nil && !errors.Is(err, identity.ErrDenied) {
		f.t.Fatal(err)
	}
	return err == nil
}

func gitHub(login string) identity.Profile {
	return identity.Profile{Provider: identity.GitHub, Subject: "gh-" + login, Login: login, DisplayName: login}
}

func (f *fixture) active(record string, on bool) {
	f.t.Helper()
	f.ask(200, "PATCH", "/Users/"+record, fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"active":%t}}]}`, on))
}

// Acceptance criterion 7 (extension spec §41.3).
func TestTheDirectorySuspendsALeaverAtOnce(t *testing.T) {
	f := newFixture(t)
	jobs, err := f.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Release()
	if _, err := jobs.Exec(t.Context(), "LISTEN iglu_changes"); err != nil {
		t.Fatal(err)
	}
	ann := f.signIn("sub-ann", "ann@firm.example")
	if err := f.people.Link(t.Context(), ann, gitHub("ann")); err != nil {
		t.Fatal(err)
	}
	record := f.person("sub-ann", "ann@firm.example")

	for _, gone := range []struct {
		name       string
		out, again func()
	}{
		{"active: false", func() { f.active(record, false) }, func() { f.active(record, true) }},
		{"DELETE", func() { f.ask(204, "DELETE", "/Users/"+record, "") }, func() { f.person("sub-ann", "ann@firm.example") }},
	} {
		gone.out()
		if got := f.standing(ann); got != "suspended by directory" || f.sessions(ann) != 0 {
			t.Fatalf("%s: %s, with %d sessions", gone.name, got, f.sessions(ann))
		}
		for heard := ""; heard != "worker:jobs"; {
			soon, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			n, err := jobs.Conn().WaitForNotification(soon)
			cancel()
			if err != nil {
				t.Fatalf("%s: jobs were not told to look now: %v", gone.name, err)
			}
			heard = n.Payload
		}
		if f.tries(profile("sub-ann", "ann@firm.example")) || f.tries(gitHub("ann")) {
			t.Errorf("%s: a leaver signed in", gone.name)
		}
		// The record is kept while it keeps them out, however long that is.
		f.now = f.now.AddDate(0, 0, 40)
		if err := f.Tend(t.Context()); err != nil {
			t.Fatal(err)
		}
		if f.tries(profile("sub-ann", "ann@firm.example")) {
			t.Errorf("%s: a leaver signed in after their record's time was over", gone.name)
		}
		gone.again()
		if got := f.standing(ann); got != "active" {
			t.Errorf("%s: after they came back: %s", gone.name, got)
		}
		if !f.tries(gitHub("ann")) {
			t.Errorf("%s: they cannot sign in again", gone.name)
		}
	}
	if n := f.count(`SELECT count(*) FROM audit_events WHERE action IN ('user.suspend', 'user.reinstate') AND target_id = $1 AND details_json->>'reason' = 'directory'`, ann); n != 4 {
		t.Errorf("%d audit events, want 4", n)
	}
}

func TestNeitherSignalUndoesTheOther(t *testing.T) {
	f := newFixture(t)
	ann := f.signIn("sub-ann", "ann@firm.example")
	record := f.person("sub-ann", "ann@firm.example")
	refuse := func() {
		t.Helper()
		f.exec(`UPDATE identities SET status = 'disabled' WHERE user_id = $1`, ann)
	}
	is := func(want string) {
		t.Helper()
		if got := f.standing(ann); got != want {
			t.Fatalf("Ann is %s, want %s", got, want)
		}
	}

	// The provider's own check, and then the directory saying they are here.
	refuse()
	f.exec(`UPDATE users SET status = 'suspended', suspended_reason = 'provider', suspended_at = now() WHERE id = $1`, ann)
	f.active(record, true)
	is("suspended by provider")
	f.active(record, false)
	if f.tries(profile("sub-ann", "ann@firm.example")) {
		t.Error("a sign-in undid what the directory says")
	}
	is("suspended by provider")
	f.active(record, true)
	if !f.tries(profile("sub-ann", "ann@firm.example")) {
		t.Error("cannot sign in, although both have them back")
	}

	// The directory first, and then the provider's own check.
	f.active(record, false)
	refuse()
	f.active(record, true)
	is("suspended by provider")
	if !f.tries(profile("sub-ann", "ann@firm.example")) {
		t.Error("cannot sign in, although both have them back")
	}

	// A person of the firm outranks both.
	f.active(record, false)
	f.exec(`UPDATE users SET suspended_reason = 'manual' WHERE id = $1`, ann)
	f.active(record, true)
	is("suspended by manual")

	// Without the directory, a sign-in at its provider counts again, and no other.
	f.exec(`UPDATE users SET status = 'active', suspended_reason = NULL WHERE id = $1`, ann)
	if err := f.people.Link(t.Context(), ann, gitHub("ann")); err != nil {
		t.Fatal(err)
	}
	f.active(record, false)
	is("suspended by directory")
	f.setting("identity.scim_enabled", false)
	if f.tries(gitHub("ann")) {
		t.Error("a GitHub sign-in lifted what the directory did")
	}
	if !f.tries(profile("sub-ann", "ann@firm.example")) {
		t.Error("cannot sign in with the directory off")
	}
}

// While another provider is the company sign-in, the directory ends only what
// its own provider let in, as that provider's check does.
func TestADirectoryThatIsNotTheCompanys(t *testing.T) {
	f := newFixture(t)
	f.setting("identity.company_provider", "microsoft")
	f.setting("identity.login_providers", []string{"microsoft", "github", "oidc"})
	ann, ben := f.signIn("sub-ann", "ann@firm.example"), f.signIn("sub-ben", "ben@firm.example")
	if err := f.people.Link(t.Context(), ann, gitHub("ann")); err != nil {
		t.Fatal(err)
	}
	if !f.tries(gitHub("ann")) {
		t.Fatal("Ann cannot sign in")
	}
	f.active(f.person("sub-ann", "ann@firm.example"), false)
	f.active(f.person("sub-ben", "ben@firm.example"), false)
	if got := f.standing(ann); got != "active" || f.sessions(ann) != 1 {
		t.Errorf("Ann is %s with %d sessions, want only the GitHub one", got, f.sessions(ann))
	}
	if got := f.standing(ben); got != "suspended by directory" {
		t.Errorf("Ben is %s, and has no other way in", got)
	}
	if f.tries(profile("sub-ann", "ann@firm.example")) || !f.tries(gitHub("ann")) {
		t.Error("Ann must get in with GitHub and nothing else")
	}
}

func TestALeaverDoesNotStartANewAccount(t *testing.T) {
	f := newFixture(t)
	f.active(f.person("sub-ann", "ann@firm.example"), false)
	if f.tries(profile("sub-ann", "ann@firm.example")) {
		t.Error("somebody whom the directory has as inactive signed in for the first time")
	}
	if n := f.count(`SELECT count(*) FROM users WHERE display_name = 'ann@firm.example'`); n != 0 {
		t.Error("and got an account")
	}
	if !f.tries(profile("sub-ben", "ben@firm.example")) {
		t.Error("somebody whom the directory does not have cannot sign in, although none is needed")
	}
}

func TestOnlyPeopleOfTheDirectory(t *testing.T) {
	f := newFixture(t)
	ann := f.signIn("sub-ann", "ann@firm.example")
	if err := f.people.Link(t.Context(), ann, gitHub("ann")); err != nil {
		t.Fatal(err)
	}
	f.person("sub-ann", "ann@firm.example")
	f.person("sub-new", "new@firm.example")
	f.set["identity.scim_required"] = true
	for p, want := range map[*identity.Profile]bool{
		new(profile("sub-ann", "ann@firm.example")): true, new(gitHub("ann")): true, new(profile("sub-new", "new@firm.example")): true,
		new(profile("admin", "admin@firm.example")): false, new(profile("sub-ben", "ben@firm.example")): false, new(gitHub("ben")): false,
	} {
		if got := f.tries(*p); got != want {
			t.Errorf("%s with %s: let in = %v, want %v", p.Login, p.Provider, got, want)
		}
	}
	f.setting("identity.scim_enabled", false)
	if !f.tries(gitHub("ben")) {
		t.Error("a directory that is off keeps people out")
	}
}

func TestTheRecordSaysWhoTheManagerIs(t *testing.T) {
	f := newFixture(t)
	ann, max := f.signIn("sub-ann", "ann@firm.example"), f.signIn("sub-max", "max@firm.example")
	manager := func(want string) {
		t.Helper()
		var got string
		if err := f.pool.QueryRow(t.Context(), `SELECT coalesce(manager_user_id::text, '') FROM users WHERE id = $1`, ann).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("Ann's manager is %q, want %q", got, want)
		}
	}
	boss := f.person("sub-max", "Max@firm.example")
	record := f.person("sub-ann", "ann@firm.example")
	set := func(ref string) {
		t.Helper()
		f.ask(200, "PATCH", "/Users/"+record, fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","path":"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:manager","value":%q}]}`, ref))
	}
	for _, ref := range []string{boss, "sub-max", "max@firm.example"} {
		set(ref)
		manager(max)
		set("nobody")
		manager("")
	}
	set(record)
	manager("")
	set(boss)
	f.signIn("sub-ann", "ann@firm.example") // the token names no manager, and that takes none away
	manager(max)
	f.setting("identity.scim_enabled", false)
	claims := profile("sub-ann", "ann@firm.example")
	claims.Directory = &identity.Directory{}
	if !f.tries(claims) {
		t.Fatal("Ann cannot sign in")
	}
	manager("")
}

func TestAdminsHearOfManyLeavers(t *testing.T) {
	f := newFixture(t)
	f.Notices, f.Admins = notify.New(f.pool), func(context.Context) ([]string, error) { return []string{f.admin}, nil }
	heard := func(title string) int {
		t.Helper()
		return f.count(`SELECT count(*) FROM notifications WHERE title = $1 AND severity = 'critical'`, title)
	}
	const many, few = "The identity provider removed many people at once", "Iglu has too few admins"
	f.set["identity.scim_mass_alert"] = 2
	leave := func(name string) {
		t.Helper()
		f.signIn("sub-"+name, name)
		f.active(f.person("sub-"+name, name), false)
	}
	leave("one")
	leave("two")
	f.now = f.now.Add(11 * time.Minute)
	leave("three")
	leave("four")
	if n := heard(many); n != 0 {
		t.Fatalf("heard %d times of two in ten minutes", n)
	}
	leave("five")
	leave("six")
	if n := heard(many); n != 1 {
		t.Errorf("heard %d times, want once", n)
	}

	// One of the last admins leaves all the same.
	f.signIn("sub-boss one", "boss one")
	f.AdminCount = func(ctx context.Context) (have, need int, err error) {
		err = store.Route(f.pool).QueryRow(ctx, `SELECT count(*) FROM users WHERE status = 'active' AND display_name LIKE 'boss%'`).Scan(&have)
		return have, 2, err
	}
	leave("seven")
	if n := heard(few); n != 0 {
		t.Errorf("heard %d times of too few admins, although none of them left", n)
	}
	leave("boss two")
	if n := heard(few); n != 1 {
		t.Errorf("heard %d times that an admin left, want once", n)
	}
}
