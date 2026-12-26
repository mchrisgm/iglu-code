package storetest

import (
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
)

func connect(t *testing.T, url string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(t.Context()) })
	return conn
}

func has(t *testing.T, conn *pgx.Conn, table string) bool {
	t.Helper()
	var found bool
	if err := conn.QueryRow(t.Context(), "SELECT to_regclass($1) IS NOT NULL", table).Scan(&found); err != nil {
		t.Fatal(err)
	}
	return found
}

func TestADatabaseHasEveryMigrationAndIsTheTestsOwn(t *testing.T) {
	one, two := connect(t, NewDatabase(t)), connect(t, NewDatabase(t))
	if _, err := one.Exec(t.Context(), "CREATE TABLE mine ()"); err != nil {
		t.Fatal(err)
	}
	if !has(t, one, "settings") || !has(t, two, "settings") {
		t.Error("a new database lacks the schema")
	}
	if has(t, two, "mine") || has(t, connect(t, NewDatabase(t)), "mine") {
		t.Error("what one test made is in another's database")
	}
}

func TestAnEmptyDatabaseHasNothing(t *testing.T) {
	var tables int
	if err := connect(t, NewEmptyDatabase(t)).QueryRow(t.Context(), "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public'").Scan(&tables); err != nil || tables != 0 {
		t.Errorf("%d tables, %v", tables, err)
	}
}

// A run that is stopped while it migrates leaves a database that lacks some of
// the schema. The next run must not copy that one.
func TestATemplateLeftHalfMadeIsMadeAgain(t *testing.T) {
	server, conn := connectServer(t)
	fsys := fstest.MapFS{"00001_whole.sql": {Data: []byte("-- +goose Up\nCREATE TABLE whole ();\n")}}
	name := templateName(fsys)
	drop := func() {
		_, _ = conn.Exec(t.Context(), "ALTER DATABASE "+name+" IS_TEMPLATE false") // refused when there is none
		if _, err := conn.Exec(t.Context(), "DROP DATABASE IF EXISTS "+name); err != nil {
			t.Error(err)
		}
	}
	drop()
	if _, err := conn.Exec(t.Context(), "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer drop()

	for range 2 { // the second time it is only looked up
		if err := makeTemplate(t.Context(), conn, server, name, fsys); err != nil {
			t.Fatal(err)
		}
	}
	if !has(t, connect(t, newDatabase(t, server, conn, name)), "whole") {
		t.Error("the half-made template was copied")
	}
}
