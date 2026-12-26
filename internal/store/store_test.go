package store

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store/storetest"
	"github.com/mchrisgm/iglu-code/migrations"
)

func openTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := Open(context.Background(), storetest.NewEmptyDatabase(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Postgres would compile each larger query anew, which takes longer than running it.
func TestQueriesAreNotCompiled(t *testing.T) {
	var jit string
	if err := openTestPool(t).QueryRow(t.Context(), "SHOW jit").Scan(&jit); err != nil || jit != "off" {
		t.Errorf("jit = %q, %v", jit, err)
	}
}

// Who works at the firm is what the company sign-in says, whichever provider
// that is (spec §35.1). A query that names Microsoft is about Entra itself.
func TestOnlyQueriesAboutEntraNameMicrosoft(t *testing.T) {
	entra := map[string]int{"configio.sql": 1, "roles.sql": 2} // Entra groups that roles were given to
	files, err := filepath.Glob("queries/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		sql, err := os.ReadFile(f) //nolint:gosec // G304: a file of this package
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(sql), "'microsoft'"); n != entra[filepath.Base(f)] {
			t.Errorf("%s names 'microsoft' %d times, want %d: use company_provider() for a rule about the firm's people", f, n, entra[filepath.Base(f)])
		}
	}
}

// Background passes each hold a connection for their lock while they work
// through others. They must not be able to use up the pool between them.
func TestPassesThatBeginTogetherDoNotWaitForEachOther(t *testing.T) {
	dsn := storetest.NewEmptyDatabase(t)
	pool, err := Open(t.Context(), dsn+"&pool_max_conns=4")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	const passes = 8
	var holding, done sync.WaitGroup
	holding.Add(passes)
	for range passes {
		done.Go(func() {
			err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, "SELECT 1")
				holding.Done()
				holding.Wait()
				if err == nil {
					_, err = pool.Exec(ctx, "SELECT 1")
				}
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	done.Wait()
}

// withExtraMigration returns the real migrations plus one that a newer release
// might add, so tests can leave a database "behind".
func withExtraMigration(t *testing.T) fs.FS {
	t.Helper()
	out := fstest.MapFS{
		"99999_newer.sql": {Data: []byte("-- +goose Up\nCREATE TABLE newer (id int);\n")},
	}
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := fs.ReadFile(migrations.FS, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = &fstest.MapFile{Data: data}
	}
	return out
}

// A migration numbered below one already applied still runs: slices built side by
// side take numbers from separate ranges, so they land in any order (D-200).
func TestPrepareAppliesAMigrationNumberedBelowAnAppliedOne(t *testing.T) {
	pool := openTestPool(t)
	ctx := context.Background()
	fsys := withExtraMigration(t).(fstest.MapFS)
	if err := prepare(ctx, pool, fsys); err != nil {
		t.Fatal(err)
	}
	fsys["99998_older.sql"] = &fstest.MapFile{Data: []byte("-- +goose Up\nCREATE TABLE older (id int);\n")}
	provider, closeDB, err := newProvider(pool, fsys)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	if err := checkCurrent(ctx, provider); err == nil {
		t.Error("a schema missing an earlier-numbered migration was reported current")
	}
	if err := prepare(ctx, pool, fsys); err != nil {
		t.Fatalf("prepare with an earlier-numbered migration: %v", err)
	}
	if !tableExists(t, pool, "older") {
		t.Error("the earlier-numbered migration was not applied")
	}
}

func tableExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	var exists bool
	if err := pool.QueryRow(context.Background(), "SELECT to_regclass($1) IS NOT NULL", name).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	return exists
}

func TestPrepareMigratesAFreshDatabase(t *testing.T) {
	pool := openTestPool(t)
	ctx := context.Background()

	if err := Prepare(ctx, pool); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if !tableExists(t, pool, "settings") {
		t.Fatal("settings table missing after Prepare")
	}
	// The generated queries run against the migrated schema.
	if _, err := New(pool).GetSetting(ctx, "no.such.key"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetSetting(missing) error = %v, want pgx.ErrNoRows", err)
	}
}

func TestPrepareTwiceIsANoOp(t *testing.T) {
	pool := openTestPool(t)
	for i := range 2 {
		if err := Prepare(context.Background(), pool); err != nil {
			t.Fatalf("Prepare #%d: %v", i+1, err)
		}
	}
}

func TestConcurrentPreparesAllSucceed(t *testing.T) {
	// Two server instances starting together must not race (spec §15.4: migrations
	// take an advisory lock).
	pool := openTestPool(t)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() { errs[i] = Prepare(context.Background(), pool) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("Prepare #%d: %v", i+1, err)
		}
	}
}

func TestPrepareAppliesNewMigrationsByDefault(t *testing.T) {
	pool := openTestPool(t)
	ctx := context.Background()
	if err := Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := prepare(ctx, pool, withExtraMigration(t)); err != nil {
		t.Fatalf("prepare with a newer migration: %v", err)
	}
	if !tableExists(t, pool, "newer") {
		t.Error("newer migration was not applied although system.auto_migrate defaults to on")
	}
}

func TestPrepareRefusesToRunBehindWhenAutoMigrateIsOff(t *testing.T) {
	pool := openTestPool(t)
	ctx := context.Background()
	if err := Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('system.auto_migrate', 'false')`); err != nil {
		t.Fatal(err)
	}

	err := prepare(ctx, pool, withExtraMigration(t))
	if err == nil || !strings.Contains(err.Error(), "system.auto_migrate") {
		t.Fatalf("prepare error = %v, want one naming system.auto_migrate", err)
	}
	if tableExists(t, pool, "newer") {
		t.Error("migration was applied although system.auto_migrate is off")
	}
	// Up to date and off is fine: nothing is pending.
	if err := Prepare(ctx, pool); err != nil {
		t.Errorf("Prepare with nothing pending and auto_migrate off: %v", err)
	}
}

func TestPrepareFailsClosedOnAMalformedAutoMigrateValue(t *testing.T) {
	pool := openTestPool(t)
	ctx := context.Background()
	if err := Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('system.auto_migrate', '"yes"')`); err != nil {
		t.Fatal(err)
	}
	if err := prepare(ctx, pool, withExtraMigration(t)); err == nil {
		t.Fatal("prepare accepted a non-boolean system.auto_migrate")
	}
	if tableExists(t, pool, "newer") {
		t.Error("migration was applied on a malformed setting")
	}
}

func TestOpenErrorNeverContainsThePassword(t *testing.T) {
	// Port 1 refuses connections; the error is logged at startup (spec §31).
	_, err := Open(context.Background(), "postgres://iglu:s3cr3t-pw@127.0.0.1:1/iglu?sslmode=disable&connect_timeout=2")
	if err == nil {
		t.Fatal("Open succeeded against a closed port")
	}
	if strings.Contains(err.Error(), "s3cr3t-pw") {
		t.Errorf("error leaks the password: %v", err)
	}
	_, err = Open(context.Background(), "postgres://iglu:s3cr3t-pw@127.0.0.1:notaport/iglu")
	if err == nil {
		t.Fatal("Open accepted a malformed URL")
	}
	if strings.Contains(err.Error(), "s3cr3t-pw") {
		t.Errorf("parse error leaks the password: %v", err)
	}
}

func TestCheckMigrationsReportsABehindSchema(t *testing.T) {
	pool := openTestPool(t)
	ctx := context.Background()
	if err := CheckMigrations(ctx, pool); err == nil {
		t.Error("CheckMigrations passed on an unmigrated database")
	}
	if err := Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := CheckMigrations(ctx, pool); err != nil {
		t.Errorf("CheckMigrations after Prepare: %v", err)
	}
}
