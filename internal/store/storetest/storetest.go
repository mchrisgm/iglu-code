// Package storetest gives tests a real Postgres database of their own (spec §3:
// one SQL dialect everywhere, including tests).
package storetest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib" // the database/sql driver that goose needs
	"github.com/pressly/goose/v3"

	"github.com/mchrisgm/iglu-code/migrations"
)

// EnvURL names the variable holding the URL of a Postgres server on which tests
// may create and drop databases. `make test` sets it.
const EnvURL = "IGLU_TEST_DATABASE_URL"

// templateLock is the Postgres advisory lock under which a template is made:
// `go test` runs each package in a process of its own.
const templateLock = 7_231_900_001

// NewDatabase creates a database for one test, with every migration applied and
// nothing else in it, and returns its URL. It is a copy of a template, since the
// migrations take most of the time of a test that runs them. The database is
// dropped when the test ends. The test fails if no server is configured, so a
// missing database can never look like a pass.
func NewDatabase(t *testing.T) string {
	t.Helper()
	server, conn := connectServer(t)
	name := templateName(migrations.FS)
	if err := makeTemplate(t.Context(), conn, server, name, migrations.FS); err != nil {
		t.Fatalf("make the template of the test databases: %v", err)
	}
	return newDatabase(t, server, conn, name)
}

// NewEmptyDatabase is NewDatabase before the first migration, for tests of the
// migrations and of what an installation does on its first start.
func NewEmptyDatabase(t *testing.T) string {
	t.Helper()
	server, conn := connectServer(t)
	return newDatabase(t, server, conn, "template1") // what Postgres itself copies
}

// connectServer connects to the test server for as long as the test runs.
func connectServer(t *testing.T) (url.URL, *pgx.Conn) {
	t.Helper()
	admin := os.Getenv(EnvURL)
	if admin == "" {
		t.Fatalf("%s is not set; run the tests with `make test`", EnvURL)
	}
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatalf("%s is not a URL", EnvURL) // the value may hold a password
	}
	conn, err := pgx.Connect(context.Background(), admin)
	if err != nil {
		t.Fatalf("connect to the test Postgres: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return *u, conn
}

// newDatabase copies a template for one test.
func newDatabase(t *testing.T, server url.URL, conn *pgx.Conn, template string) string {
	t.Helper()
	suffix := make([]byte, 8)
	_, _ = rand.Read(suffix) // never fails (crypto/rand)
	name := "iglu_test_" + hex.EncodeToString(suffix)
	ctx := context.Background()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+template); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})
	server.Path = "/" + name
	return server.String()
}

// templateName names the template of these migrations: changed ones get another.
// `make db-down` takes those of before away.
func templateName(fsys fs.FS) string {
	sum := sha256.New()
	_ = fs.WalkDir(fsys, ".", func(path string, _ fs.DirEntry, _ error) error {
		data, _ := fs.ReadFile(fsys, path) // a folder has none
		_, _ = fmt.Fprintf(sum, "%s %d\n%s", path, len(data), data)
		return nil
	})
	return "iglu_template_" + hex.EncodeToString(sum.Sum(nil)[:8])
}

// makeTemplate makes the template called name, unless it is there already.
func makeTemplate(ctx context.Context, conn *pgx.Conn, server url.URL, name string, fsys fs.FS) error {
	// Marked as a template only once it is whole.
	whole := func() (is bool, err error) {
		err = conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1 AND datistemplate)", name).Scan(&is)
		return is, err
	}
	if done, err := whole(); done || err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(templateLock)); err != nil {
		return err
	}
	defer func() { _, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", int64(templateLock)) }()
	if done, err := whole(); done || err != nil {
		return err
	}
	for _, statement := range []string{"DROP DATABASE IF EXISTS " + name + " WITH (FORCE)", "CREATE DATABASE " + name} {
		if _, err := conn.Exec(ctx, statement); err != nil {
			return err
		}
	}
	server.Path = "/" + name
	if err := migrate(ctx, server.String(), fsys); err != nil {
		return err
	}
	// Postgres copies no database that somebody is connected to.
	_, err := conn.Exec(ctx, "ALTER DATABASE "+name+" IS_TEMPLATE true ALLOW_CONNECTIONS false")
	return err
}

// migrate does what store.Prepare does. Package store's own tests use this
// package, so it cannot be asked.
func migrate(ctx context.Context, url string, fsys fs.FS) (err error) {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, fsys)
	if err != nil {
		return err
	}
	_, err = provider.Up(ctx)
	return err
}
