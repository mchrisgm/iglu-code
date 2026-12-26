package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLockWritesUserOverridesAndPutsBackTheUsersOwn(t *testing.T) {
	f, _ := testFiles(t)
	f.Home = t.TempDir()
	at := func(p string) string { return filepath.Join(f.Home, p) }
	if err := os.WriteFile(at(".npmrc"), []byte("registry=https://registry.npmjs.org/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, at(".condarc")); err != nil {
		t.Fatal(err)
	}

	fixed, err := f.lock(true)
	if err != nil {
		t.Fatal(err)
	}
	if len(fixed) != len(userOverrides) {
		t.Errorf("first lock fixed %v", fixed)
	}
	for _, o := range userOverrides {
		raw, err := os.ReadFile(at(o.path))
		if err != nil || string(raw) != o.content {
			t.Errorf("%s = %q, %v", o.path, raw, err)
		}
	}
	if raw, _ := os.ReadFile(at(".npmrc" + setAside)); string(raw) != "registry=https://registry.npmjs.org/\n" {
		t.Errorf("the user's own .npmrc was not set aside: %q", raw)
	}
	if raw, _ := os.ReadFile(outside); string(raw) != "keep" { // #nosec G304 -- a test's own temporary file
		t.Errorf("a link out of the home folder was followed: %q", raw)
	}

	// Unchanged: nothing to fix. Changed or gone: fixed, and named; a
	// changed file is not kept, since only the first lock sets aside.
	if fixed, err := f.recheck(); err != nil || len(fixed) != 0 {
		t.Errorf("an unchanged lock fixed %v, %v", fixed, err)
	}
	if err := os.WriteFile(at(".pip/pip.conf"), []byte("[global]\nindex-url = https://pypi.org/simple\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(at(".cargo/config.toml")); err != nil {
		t.Fatal(err)
	}
	if fixed, err := f.recheck(); err != nil || !slices.Equal(fixed, []string{"~/.pip/pip.conf", "~/.cargo/config.toml"}) {
		t.Errorf("drift fixed %v, %v", fixed, err)
	}

	// Unlocked: Iglu's files go and the user's own come back.
	if _, err := f.lock(false); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(at(".npmrc")); string(raw) != "registry=https://registry.npmjs.org/\n" {
		t.Errorf("the user's .npmrc did not come back: %q", raw)
	}
	if _, err := os.Stat(at(".pip/pip.conf")); !os.IsNotExist(err) {
		t.Errorf("Iglu's pip.conf is still there: %v", err)
	}
}

func TestTheServerRechecksLocksAndReportsDriftOnce(t *testing.T) {
	f, _ := testFiles(t)
	f.Home = t.TempDir()
	s := &Server{Files: f}
	if err := s.setLock(true); err != nil {
		t.Fatal(err)
	}
	if got := s.takeDrift(); len(got) != 0 {
		t.Errorf("the first lock is not drift: %v", got)
	}
	if err := os.WriteFile(filepath.Join(f.Home, ".npmrc"), []byte("registry=https://registry.npmjs.org/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.RecheckLocks()
	if got := s.takeDrift(); !slices.Equal(got, []string{"~/.npmrc"}) {
		t.Errorf("drift = %v", got)
	}
	if got := s.takeDrift(); len(got) != 0 {
		t.Errorf("drift is reported once: %v", got)
	}

	// Unlocked, a recheck touches nothing.
	if err := s.setLock(false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.Home, ".npmrc"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.RecheckLocks()
	if raw, _ := os.ReadFile(filepath.Join(f.Home, ".npmrc")); string(raw) != "mine\n" || len(s.takeDrift()) != 0 {
		t.Errorf("an unlocked recheck changed .npmrc: %q", raw)
	}
}

// One thing in the way of one override must not switch the lock off for the
// rest (#333).
func TestSomethingInTheWayOfOneOverrideDoesNotStopTheOthers(t *testing.T) {
	f, _ := testFiles(t)
	f.Home = t.TempDir()
	at := func(p string) string { return filepath.Join(f.Home, p) }
	s := &Server{Files: f}
	// A file where a folder goes, and a folder link that leads out.
	if err := os.WriteFile(at(".pip"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), at(".config")); err != nil {
		t.Fatal(err)
	}
	// And one override that cannot be written at all.
	all := userOverrides
	t.Cleanup(func() { userOverrides = all })
	userOverrides = append([]override{{strings.Repeat("x", 300), ""}}, all...)

	if err := s.setLock(true); err == nil {
		t.Error("the override that cannot be written was not reported")
	}
	for _, o := range all {
		if raw, err := os.ReadFile(at(o.path)); err != nil || string(raw) != o.content { //nolint:gosec // the test's own file
			t.Errorf("%s = %q, %v", o.path, raw, err)
		}
	}
	if err := os.Remove(at(".npmrc")); err != nil {
		t.Fatal(err)
	}
	s.RecheckLocks()
	if got := s.takeDrift(); !slices.Equal(got, []string{"~/.npmrc"}) {
		t.Errorf("after a partly failed lock, drift = %v", got)
	}
}
