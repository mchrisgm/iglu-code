package home

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

const testKeys = "k1:QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUE="

type fixture struct {
	*Service
	pool *pgxpool.Pool
	url  string
	now  time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	f := &fixture{url: storetest.NewDatabase(t), now: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)}
	pool, err := store.Open(ctx, f.url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse(testKeys)
	if err != nil {
		t.Fatal(err)
	}
	f.pool, f.Service = pool, New(pool, keys)
	f.Service.now, f.cost = func() time.Time { return f.now }, bcrypt.MinCost
	return f
}

// atHome saves the installation of an owner with the passcode "246810".
func (f *fixture) atHome(t *testing.T, values map[string]string) string {
	t.Helper()
	sessions := identity.New(f.pool, f.keys, func() (time.Duration, time.Duration) { return time.Hour, time.Hour })
	token, err := sessions.SignIn(t.Context(), OwnerProfile("Chris"), identity.Client{})
	if err != nil {
		t.Fatal(err)
	}
	session, err := sessions.Session(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Save(t.Context(), Setup{Home: true, Values: values, OwnerID: session.UserID, Passcode: "246810"}); err != nil {
		t.Fatal(err)
	}
	return session.UserID
}

func TestAnInstallationIsSavedOnce(t *testing.T) {
	f := newFixture(t)
	if used, err := f.InUse(t.Context()); err != nil || used {
		t.Fatalf("a new database is in use: %v, %v", used, err)
	}
	if now, err := f.Installation(t.Context()); err != nil || now != nil {
		t.Fatalf("a new database holds an installation: %v, %v", now, err)
	}
	f.atHome(t, map[string]string{"IGLU_PVE_TOKEN_SECRET": "s3cret"})
	now, err := f.Installation(t.Context())
	if err != nil || now == nil || !now.Home || now.Values["IGLU_PVE_TOKEN_SECRET"] != "s3cret" {
		t.Fatalf("Installation = %+v, %v", now, err)
	}
	if err := f.Save(t.Context(), Setup{Values: map[string]string{}}); !errors.Is(err, ErrSetUp) {
		t.Errorf("saved a second time: %v", err)
	}
	if used, err := f.InUse(t.Context()); err != nil || !used {
		t.Errorf("an installation is not in use: %v, %v", used, err)
	}
	var sealed []byte
	if err := f.pool.QueryRow(t.Context(), "SELECT values_enc FROM installation").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if string(sealed) == "" || contains(sealed, "s3cret") {
		t.Error("the values are stored readable")
	}
}

func contains(b []byte, s string) bool {
	for i := 0; i+len(s) <= len(b); i++ {
		if string(b[i:i+len(s)]) == s {
			return true
		}
	}
	return false
}

func TestThePasscodeOpensIgluAndWrongOnesRunOut(t *testing.T) {
	f := newFixture(t)
	owner := f.atHome(t, nil)
	if got, err := f.Enter(t.Context(), "246810"); err != nil || got.ID != owner || got.Name != "Chris" {
		t.Fatalf("Enter = %+v, %v", got, err)
	}
	for i := range 30 {
		if _, err := f.Enter(t.Context(), "111222"); !errors.Is(err, ErrWrongPasscode) {
			t.Fatalf("wrong passcode %d: %v", i+1, err)
		}
	}
	for _, passcode := range []string{"111222", "246810"} {
		if _, err := f.Enter(t.Context(), passcode); !errors.Is(err, ErrTooManyPasscodes) {
			t.Errorf("after 30 wrong ones, %s: %v", passcode, err)
		}
	}
	f.now = f.now.Add(61 * time.Minute)
	if _, err := f.Enter(t.Context(), "246810"); err != nil {
		t.Errorf("an hour later: %v", err)
	}
}

func TestRightPasscodesDoNotUseUpTheTries(t *testing.T) {
	f := newFixture(t)
	f.atHome(t, nil)
	for i := range 40 {
		if _, err := f.Enter(t.Context(), "246810"); err != nil {
			t.Fatalf("time %d: %v", i+1, err)
		}
	}
}

func TestANewPasscodeReplacesTheOldOneAndItsWrongTries(t *testing.T) {
	f := newFixture(t)
	f.atHome(t, nil)
	for range 31 {
		_, _ = f.Enter(t.Context(), "wrong!")
	}
	if err := f.SetPasscode(t.Context(), "123456"); err == nil {
		t.Error("an easy passcode was taken")
	}
	if err := f.SetPasscode(t.Context(), "winter day"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Enter(t.Context(), "winter day"); err != nil {
		t.Errorf("the new passcode: %v", err)
	}
	if _, err := f.Enter(t.Context(), "246810"); !errors.Is(err, ErrWrongPasscode) {
		t.Errorf("the old passcode: %v", err)
	}
}

func TestACompanyHasNoPasscode(t *testing.T) {
	f := newFixture(t)
	if err := f.Save(t.Context(), Setup{Values: map[string]string{"IGLU_BASE_URL": "https://iglu.firm.example"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Enter(t.Context(), "246810"); !errors.Is(err, ErrNotHome) {
		t.Errorf("Enter = %v", err)
	}
	if err := f.SetPasscode(t.Context(), "winter day"); !errors.Is(err, ErrNotHome) {
		t.Errorf("SetPasscode = %v", err)
	}
}

func TestTheEnvironmentIsReadBeforeWhatWasSaved(t *testing.T) {
	f := newFixture(t)
	f.atHome(t, map[string]string{"IGLU_PVE_TOKEN_SECRET": "saved", "IGLU_BASE_URL": "http://192.168.1.10:8787"})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "enc-keys"), []byte(testKeys+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	set := map[string]string{"IGLU_DATABASE_URL": f.url, "IGLU_DATA_DIR": dir, "IGLU_PVE_TOKEN_SECRET": "set"}
	env := Environment(t.Context(), func(name string) string { return set[name] })
	for name, want := range map[string]string{
		"IGLU_PVE_TOKEN_SECRET": "set", "IGLU_BASE_URL": "http://192.168.1.10:8787", "IGLU_ENC_KEYS": testKeys, "IGLU_COLLAB_KEY": "",
	} {
		if got := env(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	delete(set, "IGLU_DATABASE_URL")
	if got := Environment(t.Context(), func(name string) string { return set[name] })("IGLU_BASE_URL"); got != "" {
		t.Errorf("without a database, IGLU_BASE_URL = %q", got)
	}
}

func TestAnInstallationNeverGetsNewKeys(t *testing.T) {
	dir := t.TempDir()
	set := map[string]string{"IGLU_DATA_DIR": dir}
	getenv := func(name string) string { return set[name] }
	if _, err := Keys(getenv, false); err == nil {
		t.Error("a missing key file was replaced")
	}
	made, err := Keys(getenv, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := keyring.Parse(made); err != nil {
		t.Errorf("the keys that were made: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "enc-keys"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the key file: %v, %v", info, err)
	}
	if again, err := Keys(getenv, true); err != nil || again != made {
		t.Errorf("a second start read %q, %v", again, err)
	}
	set["IGLU_ENC_KEYS"] = testKeys
	if got, err := Keys(getenv, true); err != nil || got != testKeys {
		t.Errorf("IGLU_ENC_KEYS does not win: %q, %v", got, err)
	}
	set = map[string]string{"IGLU_DATA_DIR": filepath.Join(dir, "nowhere", "at", "all")}
	if _, err := Keys(getenv, true); err != nil {
		t.Errorf("the data folder was not made: %v", err)
	}
}
