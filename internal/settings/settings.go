// Package settings holds the global values of registry settings: it loads them
// from the database, keeps them current across server instances, and writes
// validated changes (spec §5.7). Definitions live in internal/registry.
package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Service serves global setting values from memory. It is safe for concurrent
// use.
type Service struct {
	pool    *pgxpool.Pool
	queries *store.Queries

	mu     sync.RWMutex
	values map[string]json.RawMessage // stored values that passed validation
	seeds  map[string]json.RawMessage // what the environment names as first-start values
}

// New returns a Service with no values loaded; call Load before reading.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, queries: store.New(pool)}
}

// Load replaces the in-memory values with what the database holds. A stored
// value that no longer passes its setting's validation, or whose key has left
// the registry, is logged and skipped, so the built-in default applies and a
// bad row never stops the server.
func (s *Service) Load(ctx context.Context) error {
	rows, err := s.queries.ListSettings(ctx)
	if err != nil {
		return fmt.Errorf("settings: load: %w", err)
	}
	values := make(map[string]json.RawMessage, len(rows))
	for _, row := range rows {
		def, ok := registry.Lookup(row.Key)
		if !ok {
			slog.WarnContext(ctx, "stored setting is not in the registry; ignored", "key", row.Key)
			continue
		}
		if err := def.Validate(row.ValueJson); err != nil {
			slog.ErrorContext(ctx, "stored setting is not valid; using the default", "key", row.Key, "error", err.Error())
			continue
		}
		values[row.Key] = row.ValueJson
	}
	s.mu.Lock()
	s.values = values
	s.mu.Unlock()
	return nil
}

// Run reloads the values every interval until ctx is cancelled, so a change
// made through another server instance takes effect here too. A failed reload
// is logged and the previous values stay in use.
func (s *Service) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Load(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "settings reload failed; keeping the previous values", "error", err.Error())
			}
		}
	}
}

// Decode writes the current global value of key, or its registry default, into
// the value that into points to. It fails for a key that is not registered.
func (s *Service) Decode(key string, into any) error {
	def, ok := registry.Lookup(key)
	if !ok {
		return fmt.Errorf("settings: %q is not in the registry", key)
	}
	s.mu.RLock()
	raw, stored := s.values[key]
	s.mu.RUnlock()
	if !stored {
		var err error
		if raw, err = json.Marshal(def.Default); err != nil {
			return fmt.Errorf("settings: default of %q: %w", key, err)
		}
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("settings: read %q: %w", key, err)
	}
	return nil
}

// Set validates raw against the setting's definition and stores it as the
// global value. It is the write primitive: callers must already have
// authorised the change and, for four-eyes settings, had it approved.
func (s *Service) Set(ctx context.Context, key string, raw json.RawMessage) error {
	def, ok := registry.Lookup(key)
	if !ok {
		return fmt.Errorf("settings: %q is not in the registry", key)
	}
	if !def.Global() {
		return fmt.Errorf("settings: %q has no value for everyone", key)
	}
	if err := def.Validate(raw); err != nil {
		return fmt.Errorf("settings: %s: %w", key, err)
	}
	if err := s.queries.UpsertSetting(ctx, store.UpsertSettingParams{Key: key, ValueJson: raw}); err != nil {
		return fmt.Errorf("settings: store %s: %w", key, err)
	}
	s.mu.Lock()
	if s.values == nil {
		s.values = make(map[string]json.RawMessage)
	}
	s.values[key] = raw
	s.mu.Unlock()
	return nil
}

// Seed stores first-start values from the environment (spec §5.7): for each
// setting with an environment name whose variable is set, the value is stored
// unless one already is. Call it before Load. It returns every problem found,
// so startup can refuse with the whole list; a bad seed is never skipped
// silently, because the operator believes it is in force.
func (s *Service) Seed(ctx context.Context, getenv func(string) string) []string {
	var problems []string
	for _, def := range registry.All() {
		if def.EnvSeed == "" {
			continue
		}
		text := getenv(def.EnvSeed)
		if text == "" {
			continue
		}
		raw, err := def.ParseSeed(text)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s (first-start value of %s): %s", def.EnvSeed, def.Key, err))
			continue
		}
		s.mu.Lock()
		if s.seeds == nil {
			s.seeds = make(map[string]json.RawMessage)
		}
		s.seeds[def.Key] = raw
		s.mu.Unlock()
		if err := s.queries.SeedSetting(ctx, store.SeedSettingParams{Key: def.Key, ValueJson: raw}); err != nil {
			problems = append(problems, fmt.Sprintf("%s: could not be stored: %s", def.EnvSeed, err))
		}
	}
	return problems
}
