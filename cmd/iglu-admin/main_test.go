package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// Two well-formed keys: 32 bytes of 0x01 and of 0x02.
const (
	oldKey = "old:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	newKey = "new:AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI="
)

// admin runs the tool with the given environment.
func admin(env map[string]string, args ...string) (code int, stdout, stderr string) {
	var out, errs bytes.Buffer
	code = run(context.Background(), args, func(k string) string { return env[k] }, &out, &errs)
	return code, out.String(), errs.String()
}

// databaseWithToken is a prepared database where one person signed in while
// oldKey was the only key.
func databaseWithToken(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	url := storetest.NewDatabase(t)
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	people := identity.New(pool, keys, func() (time.Duration, time.Duration) { return time.Hour, time.Hour })
	alice := identity.Profile{Provider: identity.Microsoft, Subject: "oid-alice", Login: "alice@firm.example", DisplayName: "Alice Adams", RefreshToken: "refresh-one"}
	if _, err := people.SignIn(ctx, alice, identity.Client{}); err != nil {
		t.Fatal(err)
	}
	return url
}

func TestRotateKeysSealsStoredTokensWithTheNewestKey(t *testing.T) {
	url := databaseWithToken(t)
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": newKey + "," + oldKey}

	code, out, errs := admin(env, "rotate-keys")
	if code != 0 || !strings.Contains(out, "1 stored token") {
		t.Fatalf("first run: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	code, out, errs = admin(env, "rotate-keys")
	if code != 0 || !strings.Contains(out, "Nothing to do") {
		t.Fatalf("second run: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	// With the old key retired the token must still be current.
	env["IGLU_ENC_KEYS"] = newKey
	if code, out, errs := admin(env, "rotate-keys"); code != 0 || !strings.Contains(out, "Nothing to do") {
		t.Fatalf("after retiring the old key: exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

func TestRotateKeysFailsLoudlyWhenAKeyWasRemovedTooEarly(t *testing.T) {
	url := databaseWithToken(t)
	code, _, errs := admin(map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": newKey}, "rotate-keys")
	if code != 1 || !strings.Contains(errs, "1 stored token") || !strings.Contains(errs, "unchanged") {
		t.Fatalf("exit %d, stderr %q; want exit 1 naming the token that could not be opened", code, errs)
	}
}

func TestRotateKeysNamesEveryConfigurationProblemWithoutRepeatingKeys(t *testing.T) {
	code, _, errs := admin(map[string]string{"IGLU_ENC_KEYS": "bad:c2hvcnQ="}, "rotate-keys")
	if code != 2 || !strings.Contains(errs, "IGLU_DATABASE_URL") || !strings.Contains(errs, "IGLU_ENC_KEYS") {
		t.Fatalf("exit %d, stderr %q; want exit 2 naming both variables", code, errs)
	}
	if strings.Contains(errs, "c2hvcnQ=") {
		t.Error("the error repeats key material")
	}
}

func TestUnknownCommandsPrintUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"frobnicate"}, {"rotate-keys", "extra"}} {
		if code, _, errs := admin(nil, args...); code != 2 || !strings.Contains(errs, "rotate-keys") {
			t.Errorf("args %q: exit %d, stderr %q; want exit 2 and the usage", args, code, errs)
		}
	}
}
