// Package backup writes all that Iglu itself knows into one encrypted file,
// and puts such a file back into an unused database (home spec §49).
//
// The file is a tar.gz that age encrypts with a passphrase, so its owner can
// open it without Iglu: age --decrypt iglu-backup.tar.gz.age | tar xz.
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
	"time"
	"unicode/utf8"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// format is the version of the file's layout.
const format = 1

// The files in it, before those of the tables.
const (
	manifestFile    = "manifest.json"
	keysFile        = "enc-keys"
	environmentFile = "environment.json"
)

// workFactor is how hard a passphrase is to try: 2^18 rounds of scrypt take a
// second and 256 MB. The program age takes the same.
const workFactor = 18

// passing are the tables whose rows mean nothing on another server: who is
// signed in, and what the servers tell each other. Unlogged tables are left out
// too, because what they hold may be in no backup (spec §8.6).
var passing = []string{"data_session_credentials", "device_codes", "goose_db_version", "idempotency_keys", "live_relay", "rate_limits",
	"server_instances", "sessions", "site_sessions", "site_tickets", "workspace_sessions", "workspace_tickets"}

// Manifest is what a backup says about itself.
type Manifest struct {
	Format  int       `json:"format"`
	Version string    `json:"version"` // of the Iglu that made it
	MadeAt  time.Time `json:"made_at"`
	Home    bool      `json:"home"`
	Of      string    `json:"of"` // the owner of a home, or a company's address
	Igloos  int64     `json:"igloos"`
	// Migrations are the numbers of those that its database had.
	Migrations []int64 `json:"migrations"`
	Tables     []Table `json:"tables"`
}

// Table is one table of a Manifest.
type Table struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	Rows    int64    `json:"rows"`
}

// Source is what Write backs up.
type Source struct {
	Pool    *pgxpool.Pool
	Version string
	Home    bool
	Of      string
	// Keys open the secrets in the database, in the form of IGLU_ENC_KEYS.
	Keys string
	// Environment is what configures an Iglu that its environment configures.
	Environment map[string]string
}

// CheckPassphrase says why a passphrase is not one for a backup.
func CheckPassphrase(passphrase string) error {
	if n := utf8.RuneCountInString(passphrase); n < 12 || n > 200 {
		return errors.New("use a passphrase of at least 12 characters")
	}
	return nil
}

// Write writes a backup of one moment to w.
func Write(ctx context.Context, w io.Writer, passphrase string, src Source) (Manifest, error) {
	m := Manifest{Format: format, Version: src.Version, MadeAt: time.Now().UTC().Truncate(time.Second), Home: src.Home, Of: src.Of}
	to, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return m, fmt.Errorf("backup: %w", err)
	}
	to.SetWorkFactor(workFactor)
	err = pgx.BeginTxFunc(ctx, src.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := m.look(ctx, tx); err != nil {
			return err
		}
		sealed, err := age.Encrypt(w, to)
		if err != nil {
			return err
		}
		zipped := gzip.NewWriter(sealed)
		out := &archive{Writer: tar.NewWriter(zipped), at: m.MadeAt}
		if err := out.write(ctx, tx, m, src); err != nil {
			return err
		}
		return errors.Join(out.Close(), zipped.Close(), sealed.Close())
	})
	if err != nil {
		return m, fmt.Errorf("backup: %w", err)
	}
	return m, nil
}

// look fills in what the database says.
func (m *Manifest) look(ctx context.Context, tx pgx.Tx) error {
	if err := plain(ctx, tx); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, "SELECT array_agg(version_id ORDER BY version_id) FROM goose_db_version WHERE is_applied AND version_id > 0").Scan(&m.Migrations); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM igloos WHERE status <> 'deleted'").Scan(&m.Igloos); err != nil {
		return err
	}
	all, err := tables(ctx, tx)
	if err != nil {
		return err
	}
	for _, t := range all {
		if slices.Contains(passing, t.Name) || !t.logged {
			continue
		}
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{t.Name}.Sanitize()).Scan(&t.Rows); err != nil {
			return err
		}
		m.Tables = append(m.Tables, t.Table)
	}
	return nil
}

// plain has the server write and read every value in the same way, whatever its
// settings.
func plain(ctx context.Context, tx pgx.Tx) error {
	for _, set := range []string{"DateStyle = 'ISO, YMD'", "IntervalStyle = 'postgres'", "TimeZone = 'UTC'", "extra_float_digits = 1", "bytea_output = 'hex'"} {
		if _, err := tx.Exec(ctx, "SET LOCAL "+set); err != nil {
			return err
		}
	}
	return nil
}

type tableInfo struct {
	Table
	logged bool
}

// tables are those of the schema, with the columns that take a value.
func tables(ctx context.Context, tx pgx.Tx) ([]tableInfo, error) {
	rows, err := tx.Query(ctx, `SELECT c.relname, c.relpersistence = 'p', array_agg(a.attname::text ORDER BY a.attnum) FILTER (WHERE a.attgenerated = '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = current_schema()
JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
WHERE c.relkind = 'r'
GROUP BY c.relname, c.relpersistence
ORDER BY c.relname`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (t tableInfo, err error) {
		return t, row.Scan(&t.Name, &t.logged, &t.Columns)
	})
}

// copied is the table and its columns, for COPY.
func (t Table) copied() string {
	out := pgx.Identifier{t.Name}.Sanitize() + " ("
	for i, c := range t.Columns {
		if i > 0 {
			out += ", "
		}
		out += pgx.Identifier{c}.Sanitize()
	}
	return out + ")"
}

type archive struct {
	*tar.Writer
	at time.Time
}

func (a *archive) file(name string, content []byte) error {
	if err := a.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(content)), ModTime: a.at}); err != nil {
		return err
	}
	_, err := a.Write(content)
	return err
}

func (a *archive) write(ctx context.Context, tx pgx.Tx, m Manifest, src Source) error {
	about, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := errors.Join(a.file(manifestFile, about), a.file(keysFile, []byte(src.Keys))); err != nil {
		return err
	}
	if len(src.Environment) > 0 {
		values, err := json.MarshalIndent(src.Environment, "", "  ")
		if err != nil {
			return err
		}
		if err := a.file(environmentFile, values); err != nil {
			return err
		}
	}
	for _, t := range m.Tables {
		p := &parts{to: a, table: t.Name}
		tag, err := tx.Conn().PgConn().CopyTo(ctx, p, "COPY "+t.copied()+" TO STDOUT")
		if err == nil {
			err = p.flush()
		}
		if err != nil {
			return fmt.Errorf("%s: %w", t.Name, err)
		}
		if tag.RowsAffected() != t.Rows {
			return fmt.Errorf("%s: %d rows instead of %d", t.Name, tag.RowsAffected(), t.Rows)
		}
	}
	return nil
}

// partSize is how much of a table is in one file. A tar file says how long each
// of its files is before it comes, and a table may be larger than the memory.
const partSize = 8 << 20

// parts writes a table as files that are one text when put together.
type parts struct {
	to    *archive
	table string
	n     int
	buf   []byte
}

func folder(table string) string { return "tables/" + table + "/" }

func (p *parts) Write(b []byte) (int, error) {
	p.buf = append(p.buf, b...)
	if len(p.buf) < partSize {
		return len(b), nil
	}
	return len(b), p.flush()
}

func (p *parts) flush() error {
	if len(p.buf) == 0 {
		return nil
	}
	p.n++
	err := p.to.file(fmt.Sprintf("%s%06d.txt", folder(p.table), p.n), p.buf)
	p.buf = p.buf[:0]
	return err
}
