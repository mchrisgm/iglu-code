package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/backup"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// restore puts a backup in the place of the unused database (home spec §49.4),
// with a home at address, and by in the audit log. All of it is made ready
// beside that database, so a backup that does not fit changes nothing. lost says
// that the Proxmox server of the backup cannot be used from here.
func (f *firstStart) restore(ctx context.Context, file *backup.File, address string, by audit.Event) (lost bool, err error) {
	spec := f.getenv("IGLU_ENC_KEYS")
	other := !holds(spec, file.Keys)
	if other {
		if f.keysSet {
			return false, &home.WrongError{Page: "restore", Message: "This server's IGLU_ENC_KEYS are not the keys of this backup. Remove IGLU_ENC_KEYS from its environment, start Iglu again, and restore then."}
		}
		spec = file.Keys
	}
	keys, err := keyring.Parse(spec)
	if err != nil {
		return false, fmt.Errorf("%w: its keys: %w", backup.ErrDamaged, err)
	}
	if err := unused(ctx, store.New(f.pool)); err != nil {
		return false, err
	}
	fresh, err := store.Beside(ctx, f.pool, file.Manifest.Migrations)
	if err != nil {
		return false, err
	}
	defer func() {
		fresh.Close()
		if err := store.Leave(context.WithoutCancel(ctx), f.pool); err != nil {
			slog.ErrorContext(ctx, "what is left of a backup stays in the database", "event", "server.restore_left", "error", err.Error())
		}
	}()
	if err := pgx.BeginFunc(ctx, fresh, func(tx pgx.Tx) error { return file.Restore(ctx, tx) }); err != nil {
		return false, err
	}
	if err := store.Migrate(ctx, fresh); err != nil {
		return false, err
	}
	log := audit.New(fresh, keys)
	if err := log.InTx(ctx, func(ctx context.Context) (err error) {
		if lost, err = f.settle(ctx, fresh, home.New(fresh, keys), file.Environment, address); err != nil {
			return err
		}
		return log.Write(ctx, by)
	}); err != nil {
		return false, err
	}
	// From here on a browser that hangs up changes nothing.
	return lost, f.swap(context.WithoutCancel(ctx), spec, other)
}

// settle fits a configuration from another server to this one.
func (f *firstStart) settle(ctx context.Context, pool *pgxpool.Pool, svc *home.Service, environment map[string]string, address string) (lost bool, err error) {
	if err := svc.Arrive(ctx, environment, address); err != nil {
		return false, err
	}
	now, err := svc.Installation(ctx)
	if err != nil {
		return false, err
	}
	unfit := func(problem string) error {
		return &home.WrongError{Page: "restore", Message: "Iglu cannot start with the configuration of this backup. " + problem + "."}
	}
	cfg, problems := loadConfig(now.Home, home.With(f.getenv, now.Values))
	if len(problems) > 0 {
		return false, unfit(problems[0])
	}
	config := settings.New(pool)
	for _, def := range registry.All() {
		// What the environment of this server says is about this server, such as
		// its Proxmox.
		text := ""
		if def.EnvSeed != "" {
			text = f.getenv(def.EnvSeed)
		}
		if text == "" {
			continue
		}
		raw, err := def.ParseSeed(text)
		if err != nil {
			return false, unfit(def.EnvSeed + ": " + err.Error())
		}
		if err := config.Set(ctx, def.Key, raw); err != nil {
			return false, err
		}
	}
	if err := config.Load(ctx); err != nil {
		return false, err
	}
	if err := sameKind(cfg, config.Decode); err != nil {
		return false, unfit(err.Error())
	}
	pve, err := connectProxmox(ctx, cfg.mock, cfg.pveTokenSecret, cfg.pveCA, config.Decode)
	if err == nil && pve != nil && !cfg.mock {
		err = iglooNetwork(config.Decode)
	}
	if err == nil {
		return false, nil
	}
	// Iglu would not start with it.
	slog.WarnContext(ctx, "the Proxmox server of the backup cannot be used from here", "event", "server.restore_without_proxmox", "error", err.Error())
	return true, config.Set(ctx, "cluster.pve_url", json.RawMessage(`""`))
}

// swap puts what was made ready into use, with its keys.
func (f *firstStart) swap(ctx context.Context, keys string, other bool) error {
	undo := func() error { return nil }
	err := store.Swap(ctx, f.pool, func(ctx context.Context, q *store.Queries) (err error) {
		if err = unused(ctx, q); err == nil && other {
			undo, err = home.ReplaceKeys(f.getenv, keys)
		}
		return err
	})
	if err == nil {
		return nil
	}
	// The database may have done it, and only its answer got lost.
	if used, asked := home.New(f.pool, nil).InUse(ctx); asked == nil && !used {
		err = errors.Join(err, undo())
	}
	return err
}

// unused returns home.ErrSetUp for a database that somebody has used.
func unused(ctx context.Context, q *store.Queries) error {
	used, err := q.DatabaseInUse(ctx)
	if err == nil && used.Bool {
		err = home.ErrSetUp
	}
	return err
}

// holds says whether all of the keys in wanted are in have. Both have the form
// of IGLU_ENC_KEYS.
func holds(have, wanted string) bool {
	entries := func(spec string) []string {
		out := strings.Split(spec, ",")
		for i := range out {
			out[i] = strings.TrimSpace(out[i])
		}
		return out
	}
	mine := entries(have)
	return !slices.ContainsFunc(entries(wanted), func(key string) bool { return !slices.Contains(mine, key) })
}
