package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/pki"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// rotateKeys seals every stored secret that an older key sealed with the
// newest key (spec §3, §4). It is safe to run while the server runs and to
// run again.
func rotateKeys(ctx context.Context, getenv func(string) string, stdout, stderr io.Writer) int {
	say := func(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format+"\n", a...) }

	databaseURL, spec := getenv("IGLU_DATABASE_URL"), getenv("IGLU_ENC_KEYS")
	var keys *keyring.Keyring
	configured := true
	if databaseURL == "" {
		say(stderr, "IGLU_DATABASE_URL is not set (the Postgres connection URL)")
		configured = false
	}
	if spec == "" {
		say(stderr, "IGLU_ENC_KEYS is not set (the encryption keys, newest first)")
		configured = false
	} else if parsed, err := keyring.Parse(spec); err != nil {
		say(stderr, "IGLU_ENC_KEYS: %v", err)
		configured = false
	} else {
		keys = parsed
	}
	if !configured {
		return 2
	}

	pool, err := store.Open(ctx, databaseURL)
	if err != nil {
		say(stderr, "%v", err)
		return 1
	}
	defer pool.Close()
	// Only the server changes the schema. An older schema may lack columns
	// this version seals, so refuse instead of rotating half of them.
	if err := store.CheckMigrations(ctx, pool); err != nil {
		say(stderr, "%v\nStart this version of iglu-server once, so it upgrades the database, then run rotate-keys again.", err)
		return 1
	}

	// Rotation never reads the session timeouts.
	people := identity.New(pool, keys, func() (time.Duration, time.Duration) { return 0, 0 })
	done, failed, err := people.Reseal(ctx)
	if err != nil {
		say(stderr, "%v\nNothing was changed.", err)
		return 1
	}
	// The internal CA's key (spec §12.3).
	resealed, err := pki.Reseal(ctx, pool, keys)
	if err != nil {
		say(stderr, "%v", err)
		failed++
	} else if resealed {
		done++
	}
	// The tokens Iglu presents to igloo agents (spec §12.4).
	agentsDone, agentsFailed, err := igloos.ResealAgentControls(ctx, pool, keys)
	done, failed = done+agentsDone, failed+agentsFailed
	if err != nil {
		say(stderr, "%v", err)
		failed++
	}
	restDone, restFailed, err := resealColumns(ctx, pool, keys)
	done, failed = done+restDone, failed+restFailed
	if err != nil {
		say(stderr, "%v", err)
		failed++
	}
	if done == 0 && failed == 0 {
		say(stdout, "Nothing to do: every stored secret already uses the newest key.")
		return 0
	}
	if done > 0 {
		say(stdout, "Sealed %s again with the newest key.", count(done))
	}
	if failed > 0 {
		say(stderr, "Left %s unchanged, because no key in IGLU_ENC_KEYS opens what is stored: a key was removed, or the value is damaged.\n"+
			"If an old key was removed, put it back after the newest key and run rotate-keys again.", count(failed))
		return 1
	}
	return 0
}

// sealedColumns are the sealed columns whose packages have no Reseal of their
// own, each with the SQL for the context its package seals with.
// TestEveryBinaryColumnIsRotatedOrIsNotSealed fails when a new one is missing.
var sealedColumns = []struct{ table, column, context string }{
	{"user_data_keys", "key_enc", `convert_to('user_data_keys.key:' || user_id, 'UTF8')`},
	{"server_keys", "key_enc", `convert_to('server_keys.key:' || name, 'UTF8')`},
	{"personal_secrets", "value_enc", `convert_to('personal_secrets.value_enc:' || id, 'UTF8')`},
	{"data_credentials", "secret_enc", `convert_to('data_credentials.secret_enc:' || user_id || ':' || source_id, 'UTF8')`},
	{"data_session_credentials", "secret_enc", `convert_to('data_credentials.secret_enc:' || user_id || ':' || source_id, 'UTF8')`},
	{"repo_template_archives", "sealed", `convert_to('repo_template_archive:' || sha256, 'UTF8')`},
	{"config_signing_keys", "private_key_sealed", `convert_to('config_signing_keys.private_key', 'UTF8')`},
	{"user_settings_sync", "files_enc", `convert_to('user_settings_sync.files_enc:' || id, 'UTF8')`},
	{"vm_credentials", "secret_enc", `convert_to('vm_credentials.secret_enc:' || igloo_id, 'UTF8')`},
	{"installation", "values_enc", `convert_to('installation.values_enc', 'UTF8')`},
	{"installation", "https_key_enc", `convert_to('installation.https_key_enc', 'UTF8')`},
	{"installation", "backup_passphrase_enc", `convert_to('installation.backup_passphrase_enc', 'UTF8')`},
	{"site_blobs", "sealed", `convert_to('iglu-site-blob:', 'UTF8') || uuid_send(site_id) || sha256`},
}

// resealColumns seals every stale value of sealedColumns with the newest key.
func resealColumns(ctx context.Context, pool *pgxpool.Pool, keys *keyring.Keyring) (done, failed int, err error) {
	for _, c := range sealedColumns {
		d, f, err := resealColumn(ctx, pool, keys, c.table, c.column, c.context)
		done, failed = done+d, failed+f
		if err != nil {
			return done, failed, fmt.Errorf("%s.%s: %w", c.table, c.column, err)
		}
	}
	return done, failed, nil
}

// resealColumn reads one value at a time, since an archive or a published file
// is megabytes. A row the server changed meanwhile is looked at again.
func resealColumn(ctx context.Context, pool *pgxpool.Pool, keys *keyring.Keyring, table, column, sealContext string) (done, failed int, err error) {
	list := fmt.Sprintf(`SELECT ctid::text, substring(%s FROM 1 FOR 33) FROM %s WHERE length(%[1]s) > 0`, column, table)
	read := fmt.Sprintf(`SELECT %s, %s FROM %s WHERE ctid = $1::tid`, column, sealContext, table)
	write := fmt.Sprintf(`UPDATE %s SET %s = $1 WHERE ctid = $2::tid AND %[2]s = $3`, table, column)
	for {
		rows, err := pool.Query(ctx, list)
		if err != nil {
			return done, failed, err
		}
		var stale []string
		var at string
		var header []byte
		if _, err := pgx.ForEachRow(rows, []any{&at, &header}, func() error {
			if keys.Stale(header) {
				stale = append(stale, at)
			}
			return nil
		}); err != nil {
			return done, failed, err
		}
		failed = 0
		for _, at := range stale {
			var sealed, sealedFor []byte
			err := pool.QueryRow(ctx, read, at).Scan(&sealed, &sealedFor)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return done, failed, err
			}
			plain, err := keys.Open(sealed, sealedFor)
			if err != nil {
				failed++
				continue
			}
			again, err := keys.Seal(plain, sealedFor)
			if err != nil {
				return done, failed, err
			}
			tag, err := pool.Exec(ctx, write, again, at, sealed)
			if err != nil {
				return done, failed, err
			}
			done += int(tag.RowsAffected())
		}
		if len(stale) == failed {
			return done, failed, nil
		}
	}
}

func count(n int) string {
	if n == 1 {
		return "1 stored secret"
	}
	return fmt.Sprintf("%d stored secrets", n)
}
