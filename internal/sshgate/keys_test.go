package sshgate

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/ssh"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

func newUser(t *testing.T, pool *pgxpool.Pool, name string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), "INSERT INTO users (display_name, email) VALUES ($1, $1 || '@firm.example') RETURNING id::text", name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// newKey is a fresh ed25519 key and its line for a .pub file.
func newKey(t *testing.T) (ssh.Signer, string) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return signer(t, private)
}

func signer(t *testing.T, private crypto.Signer) (ssh.Signer, string) {
	t.Helper()
	s, err := ssh.NewSignerFromSigner(private)
	if err != nil {
		t.Fatal(err)
	}
	return s, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))
}

func problem(t *testing.T, err error, code, field string) {
	t.Helper()
	p, ok := errors.AsType[*Problem](err)
	if !ok || p.Code != code || p.Field != field {
		t.Fatalf("err = %v, want %s about %q", err, code, field)
	}
}

func TestKeysOfAPerson(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	k := NewKeys(pool)
	clock := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	k.now = func() time.Time { return clock }
	alice, bob := newUser(t, pool, "alice"), newUser(t, pool, "bob")

	private, line := newKey(t)
	got, err := k.Add(ctx, alice, " ", line+" alice@laptop\n", 90)
	if err != nil {
		t.Fatal(err)
	}
	if got.Label != "alice@laptop" || got.Type != "ssh-ed25519" || got.Fingerprint != ssh.FingerprintSHA256(private.PublicKey()) || !got.ExpiresAt.Equal(clock.AddDate(0, 0, 90)) || !got.LastUsedAt.IsZero() {
		t.Fatalf("key = %+v", got)
	}
	_, err = k.Add(ctx, bob, "mine", line, 30)
	problem(t, err, "key_taken", "public_key")

	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, ecLine := signer(t, ec)
	if _, err := k.Add(ctx, alice, "desktop", ecLine, MaxDays); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Minute) // keys are listed by age
	for range MaxKeys - 2 {
		_, line := newKey(t)
		if _, err := k.Add(ctx, alice, "more", line, 1); err != nil {
			t.Fatal(err)
		}
	}
	_, sixth := newKey(t)
	_, err = k.Add(ctx, alice, "one too many", sixth, 1)
	problem(t, err, "too_many", "")

	if _, found, err := k.Remove(ctx, bob, got.ID); found || err != nil {
		t.Fatalf("someone else's key: found %v, %v", found, err)
	}
	if gone, found, err := k.Remove(ctx, alice, got.ID); !found || err != nil || gone.Fingerprint != got.Fingerprint {
		t.Fatalf("removed %+v, %v, %v", gone, found, err)
	}
	if list, err := k.Of(ctx, alice); err != nil || len(list) != MaxKeys-1 || list[0].Label != "desktop" {
		t.Fatalf("left %+v, %v", list, err)
	}
}

func TestKeysThatAreRefused(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	k := NewKeys(pool)
	alice := newUser(t, pool, "alice")
	_, good := newKey(t)

	old, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	_, rsaLine := signer(t, old)
	_, seed, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(seed, "")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		label, key  string
		days        int
		field, says string
	}{
		"RSA":            {"a", rsaLine, 30, "public_key", "ed25519"},
		"a private key":  {"a", string(pem.EncodeToMemory(block)), 30, "public_key", "private key"},
		"options":        {"a", `command="id" ` + good, 30, "public_key", ".pub"},
		"two keys":       {"a", good + "\n" + good, 30, "public_key", ".pub"},
		"nothing":        {"a", "", 30, "public_key", ".pub"},
		"no label":       {" ", good, 30, "label", "Name"},
		"a long label":   {strings.Repeat("a", 101), good, 30, "label", "100"},
		"a line break":   {"a\nb", good, 30, "label", "plain"},
		"over a year":    {"a", good, 366, "expires_in_days", "365"},
		"no time at all": {"a", good, 0, "expires_in_days", "365"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := k.Add(ctx, alice, c.label, c.key, c.days)
			problem(t, err, "invalid", c.field)
			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("says %q", err)
			}
		})
	}
	if list, err := k.Of(ctx, alice); err != nil || len(list) != 0 {
		t.Fatalf("kept %+v, %v", list, err)
	}
}
