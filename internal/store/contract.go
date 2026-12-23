package store

import (
	"context"
	"fmt"
	"io/fs"
	"regexp"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"

	"github.com/mchrisgm/iglu-code/migrations"
)

// Migration is one migration of this binary.
type Migration struct {
	Name string `json:"name"`
	// Needs is the oldest release that works with what the migration leaves,
	// for one that takes something away (spec §15.4 "contract"); "" for the
	// others, which every release works with.
	Needs   string `json:"needs,omitempty"`
	Applied bool   `json:"-"`
}

// needs is how a migration that takes something away says which release stopped
// using it.
var needs = regexp.MustCompile(`(?m)^-- contract: (v\d+\.\d+\.\d+)$`)

// Migrations lists the migrations of this binary and which of them the
// database has. It changes nothing.
func Migrations(ctx context.Context, pool *pgxpool.Pool) ([]Migration, error) {
	return listMigrations(ctx, pool, migrations.FS)
}

func listMigrations(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) ([]Migration, error) {
	provider, closeDB, err := newProvider(pool, fsys)
	if err != nil {
		return nil, err
	}
	defer closeDB()
	all, err := provider.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("store: check migrations: %w", err)
	}
	out := make([]Migration, len(all))
	for i, m := range all {
		sql, err := fs.ReadFile(fsys, m.Source.Path)
		if err != nil {
			return nil, fmt.Errorf("store: %w", err)
		}
		out[i] = Migration{Name: m.Source.Path, Applied: m.State == goose.StateApplied}
		if found := needs.FindSubmatch(sql); found != nil {
			out[i].Needs = string(found[1])
		}
	}
	return out, nil
}

// AutoMigrate says whether a server applies migrations as it starts.
func AutoMigrate(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	return autoMigrate(ctx, pool)
}
