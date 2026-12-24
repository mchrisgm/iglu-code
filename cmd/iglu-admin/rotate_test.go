package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Once rotate-keys has run, the old key can go: everything it sealed still opens.
func TestRotateKeysSealsEverythingTheOldKeySealed(t *testing.T) {
	ctx := t.Context()
	url := databaseWithToken(t)
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	old, _ := keyring.Parse(oldKey)
	var user string
	if err := pool.QueryRow(ctx, `SELECT id FROM users`).Scan(&user); err != nil {
		t.Fatal(err)
	}

	trail := audit.New(pool, old)
	if err := trail.Write(ctx, audit.Event{Actor: audit.Actor{UserID: user, Display: "Alice Adams", UPN: "alice@firm.example"}, Action: "igloo.create", Outcome: audit.Success}); err != nil {
		t.Fatal(err)
	}
	secret, err := secrets.NewPersonal(pool, old).Create(ctx, user, 10, secrets.PersonalDraft{Name: "MY_API_KEY", Value: "hunter2hunter2", Delivery: "env"})
	if err != nil {
		t.Fatal(err)
	}
	src := datasources.Source{Slug: "trades", AuthModes: []string{"user_password"}}
	if err := pool.QueryRow(ctx, `INSERT INTO data_sources (slug, name, type, environment, classification, owner_user_ids, auth_modes_allowed, discoverable)
		VALUES ('trades', 'Trades', 'postgres', 'uat', 'confidential', ARRAY[$1::uuid], ARRAY['user_password'], true) RETURNING id::text`, user).Scan(&src.ID); err != nil {
		t.Fatal(err)
	}
	creds := datasources.NewCredentials(pool, old)
	if _, err := creds.Put(ctx, user, nil, src, "alice", "stored", true); err != nil {
		t.Fatal(err)
	}
	starter := archive(t)
	saved, err := projects.NewArchives(pool, old).Save(ctx, starter, user)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := configio.NewKeys(pool, old).Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site, sum := publishedFile(t, pool, old, user)

	code, out, errs := admin(map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": newKey + "," + oldKey}, "rotate-keys")
	if code != 0 {
		t.Fatalf("rotate-keys = %d %q %q", code, out, errs)
	}

	only, _ := keyring.Parse(newKey)
	if code, out, errs := admin(map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": newKey}, "rotate-keys"); code != 0 || !strings.Contains(out, "Nothing to do") {
		t.Errorf("rotate-keys with only the new key = %d %q %q", code, out, errs)
	}
	if err := audit.New(pool, only).Write(ctx, audit.Event{Actor: audit.Actor{UserID: user, UPN: "alice@firm.example"}, Action: "igloo.open", Outcome: audit.Success}); err != nil {
		t.Errorf("audit: %v", err)
	}
	var owner pgtype.UUID
	_ = owner.Scan(user)
	if got, err := secrets.NewPersonal(pool, only).Value(ctx, owner, secret.ID); err != nil || got != "hunter2hunter2" {
		t.Errorf("personal secret = %q, %v", got, err)
	}
	if _, password, err := datasources.NewCredentials(pool, only).Secret(ctx, user, src.ID); err != nil || password != "stored" {
		t.Errorf("data credential = %q, %v", password, err)
	}
	if got, err := projects.NewArchives(pool, only).Open(ctx, saved.Ref); err != nil || !bytes.Equal(got, starter) {
		t.Errorf("starter: %v", err)
	}
	if got, err := configio.NewKeys(pool, only).Current(ctx); err != nil || got.ID != signer.ID {
		t.Errorf("signing key = %s, %v; want %s", got.ID, err, signer.ID)
	}
	var sealed []byte
	if err := pool.QueryRow(ctx, `SELECT sealed FROM site_blobs`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if got, err := only.Open(sealed, slices.Concat([]byte("iglu-site-blob:"), site.Bytes[:], sum)); err != nil || string(got) != "<h1>hello</h1>" {
		t.Errorf("published file = %q, %v", got, err)
	}
}

// publishedFile stores a file of a published site the way hosting does.
func publishedFile(t *testing.T, pool *pgxpool.Pool, keys *keyring.Keyring, owner string) (site pgtype.UUID, sum []byte) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `WITH i AS (INSERT INTO igloos (owner_id, name) VALUES ($1, 'risk') RETURNING id)
		INSERT INTO sites (igloo_id, owner_id, name, type, folder) SELECT id, $1, 'reports', 'static_snapshot', 'public' FROM i RETURNING id`, owner).Scan(&site); err != nil {
		t.Fatal(err)
	}
	page := []byte("<h1>hello</h1>")
	hash := sha256.Sum256(page)
	sealed, err := keys.Seal(page, slices.Concat([]byte("iglu-site-blob:"), site.Bytes[:], hash[:]))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO site_blobs (site_id, sha256, size, sealed) VALUES ($1, $2, $3, $4)`, site, hash[:], len(page), sealed); err != nil {
		t.Fatal(err)
	}
	return site, hash[:]
}

// archive is a starter of one file.
func archive(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	files := tar.NewWriter(zipped)
	if err := files.WriteHeader(&tar.Header{Name: "README.md", Mode: 0o644, Size: 2, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(files.Close(), zipped.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// A sealed column that rotate-keys forgets is lost with the old key, so every
// binary column says how it is dealt with.
func TestEveryBinaryColumnIsRotatedOrIsNotSealed(t *testing.T) {
	const own, hash, person, plain = "its package's Reseal", "a hash", "sealed with the person's own key, which is rotated", "not secret"
	known := map[string]string{
		"identities.refresh_token": own, "identities.access_token": own, "ado_push_links.refresh_token": own, "break_glass.totp_secret_enc": own,
		"internal_ca.key_sealed": own, "igloos.agent_control_sealed": own,
		"audit_events.actor_display_enc": person, "audit_events.ip_enc": person, "audit_events.user_agent_enc": person,
		"audit_events.actor_upn_hmac": hash, "site_blobs.sha256": hash,
		"idempotency_keys.body": plain, "config_signing_keys.public_key": plain, "config_imports.bundle": plain, "tutorial_images.data": plain, "live_relay.snapshot": plain,
		// Used within minutes of its sealing, by the same server.
		"restore_drill_samples.control_sealed": "erased when the drill ends",
		"template_publishes.control_sealed":    "erased when the copy is cleaned or its cleaning failed",
	}
	for _, c := range sealedColumns {
		known[c.table+"."+c.column] = "sealedColumns"
	}
	pool, err := store.Open(t.Context(), databaseWithToken(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	rows, err := pool.Query(t.Context(), `SELECT table_name || '.' || column_name FROM information_schema.columns WHERE table_schema = 'public' AND data_type = 'bytea'`)
	if err != nil {
		t.Fatal(err)
	}
	columns, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range columns {
		if known[c] == "" && !strings.HasSuffix(c, "hash") {
			t.Errorf("%s is a new binary column: if it is sealed with the keyring, add it to sealedColumns; if not, say so here", c)
		}
	}
}
