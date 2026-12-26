package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

const phrase = "correct horse battery"

func database(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := store.Open(t.Context(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func run(t *testing.T, pool *pgxpool.Pool, statements ...string) {
	t.Helper()
	for _, s := range statements {
		if _, err := pool.Exec(t.Context(), s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

func text(t *testing.T, pool *pgxpool.Pool, query string) (out string) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), query).Scan(&out); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return out
}

// full is a database with a row of each kind that is hard to copy.
func full(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := database(t)
	if err := store.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	run(t, pool,
		`INSERT INTO users (id, display_name) VALUES ('00000000-0000-0000-0000-0000000000a1', E'Zo\u00eb \\N \\.\n\t"tab"')`,
		`INSERT INTO igloos (id, owner_id, name) VALUES ('00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000a1', 'first')`,
		`INSERT INTO audit_events (ts, action, outcome, details_json, prev_hash, hash) VALUES (now(), 'test.one', 'success', '{"a": "\\N"}', sha256('a'), sha256('b')), (now(), 'test.two', 'success', '{}', sha256('b'), sha256('c'))`,
		`INSERT INTO settings (key, value_json) VALUES ('test.key', '"value"')`,
	)
	return pool
}

func written(t *testing.T, pool *pgxpool.Pool) ([]byte, Manifest) {
	t.Helper()
	var file bytes.Buffer
	m, err := Write(t.Context(), &file, phrase, Source{Pool: pool, Version: "v1.2.3", Home: true, Of: "Zoë", Keys: "k1:c2VjcmV0", Environment: map[string]string{"ROLE_MAP": "a=b"}})
	if err != nil {
		t.Fatal(err)
	}
	return file.Bytes(), m
}

// restored puts a file into a new database, as the first start does.
func restored(t *testing.T, file []byte) (*pgxpool.Pool, error) {
	t.Helper()
	f, err := Open(bytes.NewReader(file), phrase)
	if err != nil {
		return nil, err
	}
	pool := database(t)
	if err := store.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	other, err := store.Beside(t.Context(), pool, f.Manifest.Migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := pgx.BeginFunc(t.Context(), other, func(tx pgx.Tx) error { return f.Restore(t.Context(), tx) }); err != nil {
		return nil, err
	}
	if err := store.Migrate(t.Context(), other); err != nil {
		return nil, err
	}
	return pool, store.Swap(t.Context(), pool, func(context.Context, *store.Queries) error { return nil })
}

// sum is a fingerprint of every row of the tables that a backup holds.
func sum(t *testing.T, pool *pgxpool.Pool, of []Table) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, table := range of {
		out[table.Name] = text(t, pool, `SELECT count(*) || ' ' || coalesce(md5(string_agg(t::text, E'\n' ORDER BY t::text)), '') FROM `+pgx.Identifier{table.Name}.Sanitize()+` t`)
	}
	return out
}

func TestABackupPutsEverythingBack(t *testing.T) {
	pool := full(t)
	run(t, pool, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at) VALUES ('\x01', '00000000-0000-0000-0000-0000000000a1', 'home', '', now(), now(), now() + interval '1 day')`)
	file, m := written(t, pool)
	if bytes.Contains(file, []byte("first")) || bytes.Contains(file, []byte("c2VjcmV0")) {
		t.Error("the file can be read without its passphrase")
	}

	f, err := Open(bytes.NewReader(file), phrase)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Manifest; got.Version != "v1.2.3" || !got.Home || got.Of != "Zoë" || got.Igloos != 1 || !got.MadeAt.Equal(m.MadeAt) || f.Keys != "k1:c2VjcmV0" || f.Environment["ROLE_MAP"] != "a=b" {
		t.Errorf("it says %+v, with the keys %q and the environment %v", got, f.Keys, f.Environment)
	}

	back, err := restored(t, file)
	if err != nil {
		t.Fatal(err)
	}
	before, after := sum(t, pool, m.Tables), sum(t, back, m.Tables)
	for name := range before {
		if before[name] != after[name] {
			t.Errorf("%s was %s and is %s", name, before[name], after[name])
		}
	}
	if len(m.Tables) < 150 {
		t.Errorf("only %d tables are in it", len(m.Tables))
	}
	if got := text(t, back, "SELECT count(*)::text FROM sessions"); got != "0" {
		t.Errorf("%s sessions came back", got)
	}

	// The database works as before: numbers go on, and rules hold.
	run(t, back, `INSERT INTO audit_events (ts, action, outcome, prev_hash, hash) VALUES (now(), 'test.three', 'success', sha256('c'), sha256('d'))`)
	if got, want := text(t, back, `SELECT (max(id) - min(id))::text FROM audit_events WHERE action LIKE 'test.%'`), "2"; got != want {
		t.Errorf("the next audit event is %s after the first, want %s", got, want)
	}
	if _, err := back.Exec(t.Context(), `UPDATE audit_events SET action = 'changed'`); err == nil {
		t.Error("an audit event could be changed: the triggers are off")
	}
	if _, err := back.Exec(t.Context(), `DELETE FROM users`); err == nil {
		t.Error("the owner of an igloo could go: the foreign keys are off")
	}
	if err := store.CheckMigrations(t.Context(), back); err != nil {
		t.Error(err)
	}
	if constraints := `SELECT string_agg(conrelid::regclass || ' ' || conname || ' ' || pg_get_constraintdef(oid), E'\n' ORDER BY conrelid::regclass::text, conname) FROM pg_constraint WHERE connamespace = 'public'::regnamespace`; text(t, pool, constraints) != text(t, back, constraints) {
		t.Error("the constraints are not those of before")
	}
}

func TestAnOlderBackupIsBroughtUpToDate(t *testing.T) {
	all, err := store.Numbers()
	if err != nil {
		t.Fatal(err)
	}
	old := all[:len(all)-3]
	first := database(t)
	pool, err := store.Beside(t.Context(), first, old)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	run(t, pool, `INSERT INTO users (display_name) VALUES ('Old')`)
	file, m := written(t, pool)
	if !slices.Equal(m.Migrations, old) {
		t.Errorf("its migrations are %v, want %v", m.Migrations, old)
	}
	back, err := restored(t, file)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CheckMigrations(t.Context(), back); err != nil {
		t.Error(err)
	}
	if got := text(t, back, "SELECT display_name FROM users WHERE display_name LIKE 'O%'"); got != "Old" {
		t.Errorf("the user is %q", got)
	}
}

// A database that was brought up to date often got its columns in the order in
// which the releases had them, and not in that of the numbers.
func TestColumnsMayStandInAnotherOrder(t *testing.T) {
	all, err := store.Numbers()
	if err != nil {
		t.Fatal(err)
	}
	const first, before = 808, 702 // both give igloos a column, and they were released like this
	order := slices.DeleteFunc(slices.Clone(all), func(n int64) bool { return n == first })
	order = slices.Insert(order, slices.Index(order, before), first)
	pool, err := store.Beside(t.Context(), database(t), order)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	run(t, pool, `INSERT INTO users (id, display_name) VALUES ('00000000-0000-0000-0000-0000000000a1', 'Zoë')`,
		`INSERT INTO igloos (owner_id, name, archived_at) VALUES ('00000000-0000-0000-0000-0000000000a1', 'first', '2026-01-02 03:04:05Z')`)
	file, _ := written(t, pool)
	back, err := restored(t, file)
	if err != nil {
		t.Fatal(err)
	}
	const igloo = "SELECT name || ' ' || (archived_at AT TIME ZONE 'UTC')::date FROM igloos"
	if got, want := text(t, back, igloo), text(t, pool, igloo); got != want {
		t.Errorf("the igloo is %q, want %q", got, want)
	}
}

// Another copy of the file helps against a damaged one only.
func TestWhatPostgresRefusesTellsWhetherTheFileIsDamaged(t *testing.T) {
	for code, damaged := range map[string]bool{"22P02": true, "23503": true, "53100": false, "57P01": false} { // a wrong value, a missing row, a full disk, a stop
		if got := errors.Is(refused(&pgconn.PgError{Code: code}), ErrDamaged); got != damaged {
			t.Errorf("%s: damaged %v, want %v", code, got, damaged)
		}
	}
	if errors.Is(refused(io.ErrUnexpectedEOF), ErrDamaged) {
		t.Error("a lost connection is taken for a damaged file")
	}
}

func TestALargeTableIsInParts(t *testing.T) {
	pool := full(t)
	run(t, pool, `INSERT INTO audit_events (ts, action, outcome, prev_hash, hash, details_json) SELECT now(), 'test.big', 'success', sha256('a'), sha256(n::text::bytea), jsonb_build_object('n', n, 'text', repeat(md5(n::text), 300)) FROM generate_series(1, 2000) n`)
	file, m := written(t, pool)
	var parts int
	for name := range unpack(t, file) {
		if strings.HasPrefix(name, "tables/audit_events/") {
			parts++
		}
	}
	if parts < 3 {
		t.Errorf("audit_events is in %d parts", parts)
	}
	back, err := restored(t, file)
	if err != nil {
		t.Fatal(err)
	}
	if before, after := sum(t, pool, m.Tables), sum(t, back, m.Tables); before["audit_events"] != after["audit_events"] {
		t.Errorf("audit_events was %s and is %s", before["audit_events"], after["audit_events"])
	}
}

// unpack opens a backup with nothing but age, gzip and tar, as its owner could.
func unpack(t *testing.T, file []byte) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, f := range entries(t, file) {
		out[f.Name] = f.content
	}
	return out
}

type entry struct {
	tar.Header
	content []byte
}

func entries(t *testing.T, file []byte) (out []entry) {
	t.Helper()
	who, err := age.NewScryptIdentity(phrase)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := age.Decrypt(bytes.NewReader(file), who)
	if err != nil {
		t.Fatal(err)
	}
	unzipped, err := gzip.NewReader(plain)
	if err != nil {
		t.Fatal(err)
	}
	for r := tar.NewReader(unzipped); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, entry{*h, content})
	}
}

// pack is what somebody with the passphrase could make of the files.
func pack(t *testing.T, files []entry) []byte {
	t.Helper()
	var out bytes.Buffer
	to, err := age.NewScryptRecipient(phrase)
	if err != nil {
		t.Fatal(err)
	}
	to.SetWorkFactor(10)
	sealed, err := age.Encrypt(&out, to)
	if err != nil {
		t.Fatal(err)
	}
	zipped := gzip.NewWriter(sealed)
	w := tar.NewWriter(zipped)
	for _, f := range files {
		f.Size = int64(len(f.content))
		if err := w.WriteHeader(&f.Header); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(f.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), zipped.Close(), sealed.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// manifested changes the manifest of files.
func manifested(t *testing.T, files []entry, change func(*Manifest)) []entry {
	t.Helper()
	files = slices.Clone(files)
	var m Manifest
	if err := json.Unmarshal(files[0].content, &m); err != nil {
		t.Fatal(err)
	}
	change(&m)
	files[0].content, _ = json.Marshal(m)
	return files
}

func TestAFileThatIsNoBackupIsRefused(t *testing.T) {
	file, _ := written(t, full(t))
	files := entries(t, file)
	if _, err := Open(bytes.NewReader(file), "another passphrase"); !errors.Is(err, ErrPassphrase) {
		t.Errorf("with another passphrase = %v", err)
	}
	for name, other := range map[string][]byte{"nothing": {}, "a picture": []byte("\x89PNG\r\n\x1a\n and so on"), "an empty backup": pack(t, nil), "no manifest": pack(t, files[1:])} {
		if _, err := Open(bytes.NewReader(other), phrase); !errors.Is(err, ErrNotABackup) {
			t.Errorf("%s = %v, want ErrNotABackup", name, err)
		}
	}
	newer := pack(t, manifested(t, files, func(m *Manifest) { m.Migrations, m.Version = append(m.Migrations, 99999), "v9" }))
	if _, err := Open(bytes.NewReader(newer), phrase); err == nil || err.(*NewerError).Version != "v9" { //nolint:errorlint // Open returns it as it is
		t.Errorf("one of a newer Iglu = %v", err)
	}
	if _, err := Open(bytes.NewReader(pack(t, manifested(t, files, func(m *Manifest) { m.Format = 2 }))), phrase); err == nil || errors.Is(err, ErrNotABackup) {
		t.Errorf("one in a newer format = %v", err)
	}
	if _, err := Open(bytes.NewReader(pack(t, slices.Delete(slices.Clone(files), 1, 2))), phrase); !errors.Is(err, ErrDamaged) {
		t.Errorf("one without its keys = %v", err)
	}
}

func TestADamagedBackupChangesNothing(t *testing.T) {
	pool := full(t)
	file, _ := written(t, pool)
	files := entries(t, file)
	in := func(folder string) int {
		return slices.IndexFunc(files, func(f entry) bool { return strings.HasPrefix(f.Name, "tables/"+folder+"/") })
	}
	changed := func(i int, content string) []entry {
		out := slices.Clone(files)
		out[i].content = []byte(content)
		return out
	}
	flipped := bytes.Clone(file)
	flipped[len(flipped)-40] ^= 1
	target := database(t)
	if err := store.Migrate(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	run(t, target, `INSERT INTO settings (key, value_json) VALUES ('mine', 'true')`)
	users, igloos := in("users"), in("igloos")
	for name, bad := range map[string][]byte{
		"cut off":                    file[:len(file)-100],
		"a changed byte":             flipped,
		"something after it":         append(bytes.Clone(file), "more"...),
		"a row too few":              pack(t, slices.Delete(slices.Clone(files), users, users+1)),
		"a row that points nowhere":  pack(t, changed(igloos, strings.ReplaceAll(string(files[igloos].content), "0000000000a1", "0000000000a9"))),
		"a statement for a row":      pack(t, changed(users, "DROP TABLE users;\n")),
		"a table that nobody named":  pack(t, append(slices.Clone(files), entry{tar.Header{Name: "tables/x/000001.txt", Mode: 0o600}, []byte("1\n")})),
		"a table that Iglu lacks":    pack(t, manifested(t, files, func(m *Manifest) { m.Tables[0].Name = "pg_authid" })),
		"sessions":                   pack(t, manifested(t, files, func(m *Manifest) { m.Tables[0].Name = "sessions" })),
		"a column that Iglu lacks":   pack(t, manifested(t, files, func(m *Manifest) { m.Tables[0].Columns[0] = "id) FROM PROGRAM 'id' --" })),
		"a column fewer than it has": pack(t, manifested(t, files, func(m *Manifest) { m.Tables[0].Columns = m.Tables[0].Columns[1:] })),
	} {
		f, err := Open(bytes.NewReader(bad), phrase)
		if err == nil {
			err = pgx.BeginFunc(t.Context(), target, func(tx pgx.Tx) error { return f.Restore(t.Context(), tx) })
		}
		if !errors.Is(err, ErrDamaged) {
			t.Errorf("%s = %v, want ErrDamaged", name, err)
		}
	}
	if got := text(t, target, `SELECT string_agg(key, ',') || (SELECT count(*) FROM users) FROM settings WHERE key IN ('mine', 'test.key')`); got != "mine0" {
		t.Errorf("the database holds %q after it", got)
	}
}

// A table that stays out must not be one that a table in the backup needs.
func TestABackupHoldsWhatItsTablesPointAt(t *testing.T) {
	pool := database(t)
	if err := store.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		all, err := tables(t.Context(), tx)
		if err != nil {
			return err
		}
		out := slices.Clone(passing)
		for _, name := range passing {
			if !slices.ContainsFunc(all, func(i tableInfo) bool { return i.Name == name }) {
				t.Errorf("there is no table %s", name)
			}
		}
		for _, i := range all {
			if !i.logged {
				out = append(out, i.Name)
			}
		}
		rows, err := tx.Query(context.Background(), `SELECT conrelid::regclass::text, confrelid::regclass::text FROM pg_constraint WHERE contype = 'f' AND confrelid::regclass::text = ANY($1) AND NOT conrelid::regclass::text = ANY($1)`, out)
		if err != nil {
			return err
		}
		var from, to string
		_, err = pgx.ForEachRow(rows, []any{&from, &to}, func() error {
			t.Errorf("%s points at %s, which no backup holds", from, to)
			return nil
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAPassphraseIsLongEnough(t *testing.T) {
	for phrase, ok := range map[string]bool{"": false, "elevenchars": false, "twelve chars": true, strings.Repeat("x", 201): false} {
		if err := CheckPassphrase(phrase); (err == nil) != ok {
			t.Errorf("%q = %v", phrase, err)
		}
	}
}
