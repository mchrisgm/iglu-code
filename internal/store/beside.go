package store

import (
	"context"
	"fmt"
	"io/fs"
	"maps"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"

	"github.com/mchrisgm/iglu-code/migrations"
)

// Numbers are those of the migrations of this binary, in order.
func Numbers() ([]int64, error) {
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	out := make([]int64, len(files))
	for i, name := range files {
		if out[i], err = goose.NumericComponent(name); err != nil {
			return nil, fmt.Errorf("store: %w", err)
		}
	}
	return out, nil
}

// beside is the schema in which a backup is put back before it takes the place
// of the one in use.
const beside = "iglu_restore"

// Beside makes a second, empty Iglu in the database of pool, for a backup from
// one that had the migrations with those numbers (extension spec §49.4). Nobody
// sees it until Swap, and Leave throws it away. The caller closes the pool on it.
func Beside(ctx context.Context, pool *pgxpool.Pool, numbers []int64) (*pgxpool.Pool, error) {
	if err := Leave(ctx, pool); err != nil { // one that a crash left
		return nil, err
	}
	var current string
	if err := pool.QueryRow(ctx, "SELECT current_schema()").Scan(&current); err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+beside); err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	cfg := pool.Config()
	cfg.ConnConfig.RuntimeParams = maps.Clone(cfg.ConnConfig.RuntimeParams)
	// The extensions are in the current schema.
	cfg.ConnConfig.RuntimeParams["search_path"] = beside + "," + pgx.Identifier{current}.Sanitize()
	other, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: create pool: %w", err)
	}
	if err := apply(ctx, other, numbers); err != nil {
		other.Close()
		return nil, err
	}
	return other, nil
}

func apply(ctx context.Context, pool *pgxpool.Pool, numbers []int64) error {
	provider, closeDB, err := newProvider(pool, migrations.FS)
	if err != nil {
		return err
	}
	defer closeDB()
	for _, n := range numbers {
		if _, err := provider.ApplyVersion(ctx, n, true); err != nil {
			return fmt.Errorf("store: apply migration %d: %w", n, err)
		}
	}
	return nil
}

// Migrate applies the migrations that the database lacks, whatever its setting
// system.auto_migrate says.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	provider, closeDB, err := newProvider(pool, migrations.FS)
	if err != nil {
		return err
	}
	defer closeDB()
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("store: apply migrations: %w", err)
	}
	return nil
}

// Leave throws away what Beside made.
func Leave(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+beside+" CASCADE"); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}

// Swap puts what Beside made in the place of all that the database of pool
// holds, in one step, if last agrees once nobody can write there any more.
func Swap(ctx context.Context, pool *pgxpool.Pool, last func(ctx context.Context, q *Queries) error) error {
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "LOCK TABLE installation"); err != nil {
			return err
		}
		if err := last(ctx, New(tx)); err != nil {
			return err
		}
		var current string
		if err := tx.QueryRow(ctx, "SELECT current_schema()").Scan(&current); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT extname FROM pg_extension WHERE extnamespace = current_schema()::regnamespace")
		if err != nil {
			return err
		}
		extensions, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		current = pgx.Identifier{current}.Sanitize()
		var steps []string
		for _, name := range extensions { // which the indexes of the new one need
			steps = append(steps, "ALTER EXTENSION "+pgx.Identifier{name}.Sanitize()+" SET SCHEMA "+beside)
		}
		steps = append(steps, "DROP SCHEMA "+current+" CASCADE", "ALTER SCHEMA "+beside+" RENAME TO "+current)
		for _, step := range steps {
			if _, err := tx.Exec(ctx, step); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: put a backup in place: %w", err)
	}
	pool.Reset() // its connections know the tables that are gone
	return nil
}
