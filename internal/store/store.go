// Package store is Iglu's Postgres access layer: the connection pool, startup
// migrations, and the typed queries that sqlc generates from queries/*.sql.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/migrations"
)

//go:generate go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate -f ../../sqlc.yaml

// autoMigrateKey is the registry setting that lets operators apply migrations
// themselves (spec §27).
const autoMigrateKey = "system.auto_migrate"

// leastMaxConns is the least a pool may grow to. Each background pass (reconcile,
// jobs, metering, repository setup) holds one connection for its lock and
// takes others for its work. pgx allows four on a small server, and four
// passes that begin together would then wait for each other for ever.
const leastMaxConns = 20

// Open connects a pool to the database at databaseURL and checks that it
// answers. Errors never include the URL, which holds the password.
func Open(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		// pgx redacts the password in its message, but not every malformed URL is
		// recognised as holding one, so the cause is deliberately dropped.
		return nil, errors.New("store: the database URL is not valid")
	}
	cfg.MaxConns = max(cfg.MaxConns, leastMaxConns)
	// Postgres compiles a query it takes for a large one, each time it runs. For
	// the igloo list of the live console that took longer than the query.
	cfg.ConnConfig.RuntimeParams["jit"] = "off"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: connect to database: %w", err)
	}
	return pool, nil
}

// ErrReplica is Primary's answer for a database that only answers reads.
var ErrReplica = errors.New("store: the database is a replica, so nothing can be saved")

// Primary checks that the database answers and takes writes. With a
// high-availability Postgres, a server may be left on the side that was demoted
// (spec §15.3). It is the "database" readiness check (spec §19.1).
func Primary(ctx context.Context, pool *pgxpool.Pool) error {
	var replica bool
	if err := pool.QueryRow(ctx, "SELECT pg_is_in_recovery()").Scan(&replica); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	if replica {
		return ErrReplica
	}
	return nil
}

// Prepare brings the schema up to date with the migrations embedded in this
// binary. If the system.auto_migrate setting is off it applies nothing, and
// returns an error when the schema is behind. It is safe to call from several
// server instances at once.
func Prepare(ctx context.Context, pool *pgxpool.Pool) error {
	return prepare(ctx, pool, migrations.FS)
}

// CheckMigrations returns an error if the schema is behind the migrations
// embedded in this binary. It is the "migrations current" readiness check
// (spec §19.1) and changes nothing.
func CheckMigrations(ctx context.Context, pool *pgxpool.Pool) error {
	provider, closeDB, err := newProvider(pool, migrations.FS)
	if err != nil {
		return err
	}
	defer closeDB()
	return checkCurrent(ctx, provider)
}

func checkCurrent(ctx context.Context, provider *goose.Provider) error {
	pending, err := provider.HasPending(ctx)
	if err != nil {
		return fmt.Errorf("store: check migrations: %w", err)
	}
	if pending {
		return errors.New("store: the database schema is behind this version")
	}
	return nil
}

// newProvider loads the migrations in fsys. The returned func releases the
// database/sql view of the pool, not the pool itself.
func newProvider(pool *pgxpool.Pool, fsys fs.FS) (*goose.Provider, func(), error) {
	// Spec §15.4: migrations take a Postgres advisory lock.
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, nil, fmt.Errorf("store: migration lock: %w", err)
	}
	db := stdlib.OpenDBFromPool(pool)
	closeDB := func() { _ = db.Close() }
	provider, err := goose.NewProvider(goose.DialectPostgres, db, fsys, goose.WithSessionLocker(locker),
		// Slices built side by side number their migrations from separate ranges, so
		// one may land below a number already applied (D-200).
		goose.WithAllowOutofOrder(true))
	if err != nil {
		closeDB()
		return nil, nil, fmt.Errorf("store: load migrations: %w", err)
	}
	return provider, closeDB, nil
}

func prepare(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) error {
	provider, closeDB, err := newProvider(pool, fsys)
	if err != nil {
		return err
	}
	defer closeDB()

	auto, err := autoMigrate(ctx, pool)
	if err != nil {
		return err
	}
	if !auto {
		if err := checkCurrent(ctx, provider); err != nil {
			return fmt.Errorf("%w and %s is off; apply the migrations or turn the setting on", err, autoMigrateKey)
		}
		return nil
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("store: apply migrations: %w", err)
	}
	return nil
}

// autoMigrate reads system.auto_migrate, which defaults to on. A database with
// no settings table is new, so the default applies. A value that is not a JSON
// boolean is an error: Iglu fails closed instead of guessing.
func autoMigrate(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	var hasSettings bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('settings') IS NOT NULL").Scan(&hasSettings); err != nil {
		return false, fmt.Errorf("store: look for the settings table: %w", err)
	}
	if !hasSettings {
		return true, nil
	}
	row, err := New(pool).GetSetting(ctx, autoMigrateKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: read %s: %w", autoMigrateKey, err)
	}
	def, ok := registry.Lookup(autoMigrateKey)
	if !ok {
		return false, fmt.Errorf("store: %s is missing from the settings registry", autoMigrateKey)
	}
	if err := def.Validate(row.ValueJson); err != nil {
		return false, fmt.Errorf("store: %s %w", autoMigrateKey, err)
	}
	var auto bool
	if err := json.Unmarshal(row.ValueJson, &auto); err != nil {
		return false, fmt.Errorf("store: %s must be true or false", autoMigrateKey)
	}
	return auto, nil
}
