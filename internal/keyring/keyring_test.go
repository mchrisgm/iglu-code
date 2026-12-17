package keyring

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func key(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func parse(t *testing.T, spec string) *Keyring {
	t.Helper()
	k, err := Parse(spec)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return k
}

func TestSealThenOpenReturnsThePlaintext(t *testing.T) {
	k := parse(t, "k1:"+key(t))
	sealed, err := k.Seal([]byte("refresh-token"), []byte("identities.refresh_token"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("refresh-token")) {
		t.Fatal("ciphertext contains the plaintext")
	}
	got, err := k.Open(sealed, []byte("identities.refresh_token"))
	if err != nil || string(got) != "refresh-token" {
		t.Fatalf("Open = %q, %v", got, err)
	}
}

func TestSealingTwiceGivesDifferentCiphertexts(t *testing.T) {
	k := parse(t, "k1:"+key(t))
	a, _ := k.Seal([]byte("same"), nil)
	b, _ := k.Seal([]byte("same"), nil)
	if bytes.Equal(a, b) {
		t.Fatal("two seals of the same value are identical: the nonce is reused")
	}
}

func TestOpenRefusesTamperingAndTheWrongContext(t *testing.T) {
	k := parse(t, "k1:"+key(t))
	sealed, _ := k.Seal([]byte("secret"), []byte("column-a"))

	if _, err := k.Open(sealed, []byte("column-b")); !errors.Is(err, ErrOpen) {
		t.Errorf("wrong context: err = %v, want ErrOpen", err)
	}
	for i := range sealed {
		flipped := bytes.Clone(sealed)
		flipped[i] ^= 1
		if _, err := k.Open(flipped, []byte("column-a")); err == nil {
			t.Fatalf("a flipped bit at byte %d was accepted", i)
		}
	}
	for _, short := range [][]byte{nil, {}, {2}, {2, 'k', '1'}, sealed[:len(sealed)-20]} {
		if _, err := k.Open(short, []byte("column-a")); err == nil {
			t.Errorf("truncated ciphertext %v was accepted", short)
		}
	}
}

func TestNewestKeySealsAndOlderKeysStillOpen(t *testing.T) {
	old, newer := key(t), key(t)
	before := parse(t, "2025:"+old)
	sealed, _ := before.Seal([]byte("secret"), nil)

	after := parse(t, "2026:"+newer+",2025:"+old)
	got, err := after.Open(sealed, nil)
	if err != nil || string(got) != "secret" {
		t.Fatalf("old ciphertext after rotation: %q, %v", got, err)
	}
	if !after.Stale(sealed) {
		t.Error("a value sealed with the old key is not reported stale")
	}
	fresh, _ := after.Seal([]byte("secret"), nil)
	if after.Stale(fresh) {
		t.Error("a value sealed with the newest key is reported stale")
	}
	// Once the old key is removed, its ciphertexts cannot be opened.
	if _, err := parse(t, "2026:"+newer).Open(sealed, nil); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("retired key: err = %v, want ErrUnknownKey", err)
	}
}

func TestParseRefusesBadKeySpecs(t *testing.T) {
	good := key(t)
	for name, spec := range map[string]string{
		"empty":           "",
		"no id":           good,
		"empty id":        ":" + good,
		"id with a space": "k 1:" + good,
		"id too long":     strings.Repeat("a", 33) + ":" + good,
		"not base64":      "k1:not base64!",
		"short key":       "k1:" + base64.StdEncoding.EncodeToString(make([]byte, 16)),
		"duplicate id":    "k1:" + good + ",k1:" + key(t),
		"empty entry":     "k1:" + good + ",",
		"all-zero key":    "k1:" + base64.StdEncoding.EncodeToString(make([]byte, 32)),
	} {
		if _, err := Parse(spec); err == nil {
			t.Errorf("%s: Parse accepted %q", name, spec)
		} else if strings.Contains(err.Error(), good) {
			t.Errorf("%s: the error repeats key material: %v", name, err)
		}
	}
}

func TestParseAllowsSpacesAroundEntries(t *testing.T) {
	parse(t, " k2:"+key(t)+" , k1:"+key(t)+" ")
}
