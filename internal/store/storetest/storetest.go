// Package storetest gives tests a real, empty Postgres database (spec §3: one
// SQL dialect everywhere, including tests).
package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

// EnvURL names the variable holding the URL of a Postgres server on which tests
// may create and drop databases. `make test` sets it.
const EnvURL = "IGLU_TEST_DATABASE_URL"

// NewDatabase creates an empty database for one test and returns its URL. The
// database is dropped when the test ends. The test fails if no server is
// configured, so a missing database can never look like a pass.
func NewDatabase(t *testing.T) string {
	t.Helper()
	admin := os.Getenv(EnvURL)
	if admin == "" {
		t.Fatalf("%s is not set; run the tests with `make test`", EnvURL)
	}
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatalf("%s is not a URL", EnvURL) // the value may hold a password
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("connect to the test Postgres: %v", err)
	}

	suffix := make([]byte, 8)
	_, _ = rand.Read(suffix) // never fails (crypto/rand)
	name := "iglu_test_" + hex.EncodeToString(suffix)
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
		_ = conn.Close(ctx)
	})

	u.Path = "/" + name
	return u.String()
}
