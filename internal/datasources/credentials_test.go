package datasources

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/netip"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/keyring"
)

func TestPersonalCredentialsAreSealedOrKeptForTheSessionOnly(t *testing.T) {
	ctx := context.Background()
	pool, person := accessDB(t)
	rita, olga := person("rita", ""), person("olga", "")
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	session := []byte{1}
	if _, err := pool.Exec(ctx, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
		VALUES ($1, $2, 'github', '', now(), now(), now() + interval '1 hour')`, session, rita); err != nil {
		t.Fatal(err)
	}
	cat := NewCatalog(pool, func() []netip.Prefix { return nil })
	legacy, err := cat.Create(ctx, "legacy", Draft{Name: "Legacy", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{olga}, Config: Config{Host: "legacy.db.firm.example", Database: "l"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := cat.Create(ctx, "svc", Draft{Name: "Service only", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{olga}, Config: Config{Host: "svc.db.firm.example", Database: "s"}, AuthModes: []string{"service"}, Secrets: SecretRefs{Read: "svc-read"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	c := NewCredentials(pool, keys)

	_, err = c.Put(ctx, rita, session, svc, "rita", "pw", true)
	problem(t, err, "not_allowed", "")
	_, err = c.Put(ctx, rita, session, legacy, "ri\nta", "pw", true)
	problem(t, err, "invalid", "username")
	_, err = c.Put(ctx, rita, session, legacy, "rita", strings.Repeat("x", MaxCredentialPassword+1), true)
	problem(t, err, "invalid", "password")

	got, err := c.Put(ctx, rita, session, legacy, "rita.k", "s3cret!", true)
	if err != nil || !got.Remember || got.Username != "rita.k" {
		t.Fatalf("put %+v %v", got, err)
	}
	var sealed []byte
	if err := pool.QueryRow(ctx, `SELECT secret_enc FROM data_credentials`).Scan(&sealed); err != nil || bytes.Contains(sealed, []byte("s3cret!")) {
		t.Fatalf("stored in the clear: %v", err)
	}
	if name, pw, err := c.Secret(ctx, rita, legacy.ID); err != nil || name != "rita.k" || pw != "s3cret!" {
		t.Errorf("secret %q %q %v", name, pw, err)
	}
	if _, _, err := c.Secret(ctx, olga, legacy.ID); err == nil {
		t.Error("another person read rita's credential")
	}

	// For this session only: nothing is stored where a backup or a replica
	// would get it (an unlogged table never reaches the WAL), and it ends
	// with the session.
	if got, err := c.Put(ctx, rita, session, legacy, "rita.k", "today", false); err != nil || got.Remember {
		t.Fatalf("session put %+v %v", got, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM data_credentials`).Scan(&n); err != nil || n != 0 {
		t.Errorf("a session-only credential was stored: %d %v", n, err)
	}
	var kind string
	if err := pool.QueryRow(ctx, `SELECT relpersistence::text FROM pg_class WHERE relname = 'data_session_credentials'`).Scan(&kind); err != nil || kind != "u" {
		t.Errorf("data_session_credentials is %q (%v), want unlogged", kind, err)
	}
	if list, err := c.List(ctx, rita); err != nil || len(list) != 1 || list[0].Source != "legacy" || list[0].Remember {
		t.Errorf("list %+v %v", list, err)
	}
	if _, pw, err := c.Secret(ctx, rita, legacy.ID); err != nil || pw != "today" {
		t.Errorf("session secret %q %v", pw, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Secret(ctx, rita, legacy.ID); err == nil {
		t.Error("the credential outlived its session")
	}

	if _, err := c.Put(ctx, rita, session, legacy, "rita.k", "again", true); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, rita, legacy); err != nil {
		t.Fatal(err)
	}
	problem(t, c.Delete(ctx, rita, legacy), "not_found", "")
	if _, err := c.Get(ctx, rita, legacy); err == nil {
		t.Error("deleted credential still there")
	}
}

// A credential kept for the session only is the same on every server, and ends
// with the session.
func TestASessionCredentialIsSeenByEveryServer(t *testing.T) {
	ctx := context.Background()
	pool, person := accessDB(t)
	rita, olga := person("rita", ""), person("olga", "")
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	session := []byte{1}
	if _, err := pool.Exec(ctx, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
		VALUES ($1, $2, 'github', '', now(), now(), now() + interval '1 hour')`, session, rita); err != nil {
		t.Fatal(err)
	}
	cat := NewCatalog(pool, func() []netip.Prefix { return nil })
	legacy, err := cat.Create(ctx, "legacy", Draft{Name: "Legacy", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{olga}, Config: Config{Host: "legacy.db.firm.example", Database: "l"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	a, b := NewCredentials(pool, keys), NewCredentials(pool, keys)
	if _, err := a.Put(ctx, rita, session, legacy, "rita.k", "today", false); err != nil {
		t.Fatal(err)
	}
	if _, pw, err := b.Secret(ctx, rita, legacy.ID); err != nil || pw != "today" {
		t.Errorf("another server: secret %q %v", pw, err)
	}
	if list, err := b.List(ctx, rita); err != nil || len(list) != 1 || list[0].Remember {
		t.Errorf("another server: list %+v %v", list, err)
	}
	if err := b.Delete(ctx, rita, legacy); err != nil {
		t.Errorf("another server: delete: %v", err)
	}
	if _, pw, err := a.Secret(ctx, rita, legacy.ID); err == nil {
		t.Errorf("the removed password %q was still issued", pw)
	}
	if _, err := a.Put(ctx, rita, session, legacy, "rita.k", "later", false); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Secret(ctx, rita, legacy.ID); err == nil {
		t.Error("the credential outlived its session")
	}
}
