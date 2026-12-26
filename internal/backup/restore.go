package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mchrisgm/iglu-code/internal/store"
)

var (
	// ErrPassphrase means that a backup has another passphrase.
	ErrPassphrase = errors.New("backup: that is not its passphrase")
	// ErrNotABackup means that a file is something else.
	ErrNotABackup = errors.New("backup: the file is not a backup of Iglu")
	// ErrDamaged means that a part of a backup is missing or changed.
	ErrDamaged = errors.New("backup: the file is damaged")
)

// NewerError is about a backup of a later Iglu than this one.
type NewerError struct{ Version string }

func (e *NewerError) Error() string { return "backup: made by a newer Iglu, " + e.Version }

// File is a backup that is being read.
type File struct {
	Manifest Manifest
	// Keys are the encryption keys of its secrets, in the form of IGLU_ENC_KEYS.
	Keys string
	// Environment is what configured it, if that was its environment.
	Environment map[string]string

	plain  io.Reader // what age decrypted
	zipped *gzip.Reader
	tar    *tar.Reader
	next   *tar.Header // the first file that was not read yet, nil at the end
}

// aboutSize is more than a manifest or an environment needs.
const aboutSize = 16 << 20

// Open begins to read a backup.
func Open(r io.Reader, passphrase string) (*File, error) {
	who, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, ErrPassphrase
	}
	who.SetMaxWorkFactor(workFactor)
	f := &File{}
	if f.plain, err = age.Decrypt(r, who); errors.Is(err, age.ErrIncorrectIdentity) {
		return nil, ErrPassphrase
	} else if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotABackup, err)
	}
	if f.zipped, err = gzip.NewReader(f.plain); errors.Is(err, gzip.ErrHeader) {
		return nil, ErrNotABackup
	} else if err != nil {
		return nil, broken(err)
	}
	f.tar = tar.NewReader(f.zipped)
	if err := f.advance(); err != nil {
		return nil, err
	}
	about, err := f.whole(manifestFile)
	if err != nil {
		return nil, err
	}
	if about == nil || json.Unmarshal(about, &f.Manifest) != nil || f.Manifest.Format < 1 {
		return nil, ErrNotABackup
	}
	known, err := store.Numbers()
	if err != nil {
		return nil, err
	}
	newer := func(n int64) bool { return !slices.Contains(known, n) }
	if f.Manifest.Format > format || slices.ContainsFunc(f.Manifest.Migrations, newer) {
		return nil, &NewerError{Version: f.Manifest.Version}
	}
	keys, err := f.whole(keysFile)
	if err != nil {
		return nil, err
	}
	if f.Keys = strings.TrimSpace(string(keys)); f.Keys == "" {
		return nil, ErrDamaged
	}
	values, err := f.whole(environmentFile)
	if err != nil {
		return nil, err
	}
	if values != nil && json.Unmarshal(values, &f.Environment) != nil {
		return nil, ErrDamaged
	}
	return f, nil
}

func (f *File) advance() (err error) {
	f.next, err = f.tar.Next()
	if errors.Is(err, io.EOF) {
		f.next = nil
		return nil
	}
	return broken(err)
}

// broken says that reading the file failed, and why.
func broken(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrDamaged, err)
}

// refused is what Postgres said to the rows of the file. Only a wrong value
// (class 22) or a broken rule (23) is about them: a full disk is not.
func refused(err error) error {
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && (strings.HasPrefix(pg.Code, "22") || strings.HasPrefix(pg.Code, "23")) {
		return broken(err)
	}
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	return nil
}

// whole reads the next file if it has that name, and returns nil otherwise.
func (f *File) whole(name string) ([]byte, error) {
	if f.next == nil || f.next.Name != name {
		return nil, nil
	}
	content, err := io.ReadAll(io.LimitReader(f.tar, aboutSize))
	if err != nil {
		return nil, broken(err)
	}
	return content, f.advance()
}

// table reads the parts of a table as one text.
type table struct {
	f      *File
	folder string
	failed error // which Postgres would only quote
}

func (t *table) Read(b []byte) (int, error) {
	for t.f.next != nil && strings.HasPrefix(t.f.next.Name, t.folder) {
		n, err := t.f.tar.Read(b)
		if errors.Is(err, io.EOF) {
			err = t.f.advance()
		} else {
			err = broken(err)
		}
		if n > 0 || err != nil {
			t.failed = err
			return n, err
		}
	}
	return 0, io.EOF
}

// end reads what is left, which has to be nothing. Only then is it certain that
// nothing was cut off or changed.
func (f *File) end() error {
	if f.next != nil {
		return fmt.Errorf("%w: %q has no place in it", ErrDamaged, f.next.Name)
	}
	for _, r := range []io.Reader{f.zipped, f.plain} {
		if n, err := io.Copy(io.Discard, r); err != nil {
			return broken(err)
		} else if r == f.plain && n > 0 {
			return fmt.Errorf("%w: something follows it", ErrDamaged)
		}
	}
	return nil
}

// Restore puts the backup into the database of tx, in place of all that it
// holds. The database has the schema of Manifest.Migrations. The file is data:
// nothing in it is run, and it fills only tables and columns that the schema
// has.
func (f *File) Restore(ctx context.Context, tx pgx.Tx) error {
	if err := plain(ctx, tx); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	here, err := tables(ctx, tx)
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	here = slices.DeleteFunc(here, func(t tableInfo) bool { return t.Name == "goose_db_version" })
	back, err := loosen(ctx, tx, here)
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	for _, t := range f.Manifest.Tables {
		i := slices.IndexFunc(here, func(h tableInfo) bool { return h.Name == t.Name })
		if i < 0 || !here[i].logged || slices.Contains(passing, t.Name) || !slices.Equal(slices.Sorted(slices.Values(t.Columns)), slices.Sorted(slices.Values(here[i].Columns))) {
			return fmt.Errorf("%w: the table %q is not one of Iglu's", ErrDamaged, t.Name)
		}
		from := &table{f: f, folder: folder(t.Name)}
		tag, err := tx.Conn().PgConn().CopyFrom(ctx, from, "COPY "+t.copied()+" FROM STDIN") // in the file's order
		if from.failed != nil {
			return from.failed
		}
		if err != nil {
			return fmt.Errorf("%s: %w", t.Name, refused(err))
		}
		if tag.RowsAffected() != t.Rows {
			return fmt.Errorf("%w: %s has %d rows instead of %d", ErrDamaged, t.Name, tag.RowsAffected(), t.Rows)
		}
	}
	if err := f.end(); err != nil {
		return err
	}
	return refused(back())
}

// loosen empties the tables, and has them take rows in any order and without
// their triggers, which ran when the rows were new. back ends that: it checks
// the rows against each other, and has new ones numbered from there on.
func loosen(ctx context.Context, tx pgx.Tx, all []tableInfo) (back func() error, err error) {
	run := func(statements []string) error {
		for _, s := range statements {
			if _, err := tx.Exec(ctx, s); err != nil {
				return err
			}
		}
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT c.conrelid::regclass::text, quote_ident(c.conname), pg_get_constraintdef(c.oid)
FROM pg_constraint c JOIN pg_namespace n ON n.oid = c.connamespace AND n.nspname = current_schema()
WHERE c.contype = 'f' ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	var before, after, names []string
	var table, name, definition string
	if _, err := pgx.ForEachRow(rows, []any{&table, &name, &definition}, func() error {
		before = append(before, "ALTER TABLE "+table+" DROP CONSTRAINT "+name)
		after = append(after, "ALTER TABLE "+table+" ADD CONSTRAINT "+name+" "+definition)
		return nil
	}); err != nil {
		return nil, err
	}
	for _, t := range all {
		quoted := pgx.Identifier{t.Name}.Sanitize()
		names = append(names, quoted)
		before = append(before, "ALTER TABLE "+quoted+" DISABLE TRIGGER USER")
		after = append(after, "ALTER TABLE "+quoted+" ENABLE TRIGGER USER")
	}
	before = append(before, "TRUNCATE "+strings.Join(names, ", "))
	rows, err = tx.Query(ctx, `SELECT format('SELECT setval(%L, max(%I)) FROM %s', pg_get_serial_sequence(quote_ident(c.relname), a.attname), a.attname, quote_ident(c.relname))
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = current_schema()
JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
WHERE c.relkind = 'r' AND c.relname <> 'goose_db_version' AND pg_get_serial_sequence(quote_ident(c.relname), a.attname) IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	numbered, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	after = append(after, numbered...)
	return func() error { return run(after) }, run(before)
}
