package entitlements

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Service works out a person's entitlements from what the database holds.
type Service struct {
	pool     *pgxpool.Pool
	queries  *store.Queries
	settings *settings.Service
	cache    cache
	// Changed, if set, hears what changed in the database, whichever server
	// did it (spec §15.3), and must not block: a table that entitlements are
	// made of, what the triggers of migration 00902 announce, or "" for
	// anything at all, once it begins to listen.
	Changed func(what string)
	// Listening, if set, hears whether the change listener is connected, as
	// its heartbeat (spec §19.1).
	Listening func(up bool)
}

// NewService returns a Service that reads policies through pool and global
// values and ceilings through settings.
func NewService(pool *pgxpool.Pool, s *settings.Service) *Service {
	return &Service{pool: pool, queries: store.New(store.Route(pool)), settings: s, cache: cache{entries: map[string]entry{}}}
}

// For returns a person's entitlements by field key (spec §5.3). While Run
// listens, results are cached until a related change, or the end of one of
// the person's memberships, of their override or of a temporary grant. Callers must not change what it returns.
func (s *Service) For(ctx context.Context, userID string) (map[string]Field, error) {
	now := time.Now()
	// Inside a caller's transaction (a change being tried) the answer may
	// hold changes nobody else sees yet: it neither comes from the cache nor goes in.
	tx := store.InTx(ctx)
	cached, gen, ok := s.cache.get(userID, now)
	if ok && !tx {
		return cached, nil
	}
	var person pgtype.UUID
	if err := person.Scan(userID); err != nil {
		return nil, fmt.Errorf("entitlements: user id: %w", err)
	}
	rows, err := s.queries.PolicySourcesOf(ctx, person)
	if err != nil {
		return nil, fmt.Errorf("entitlements: policies: %w", err)
	}
	override, err := s.queries.ActiveOverrideOf(ctx, person)
	var mine *Override
	switch {
	case err == nil:
		mine = &Override{Reason: override.Reason}
		if mine.Fields, err = valid(ctx, override.Fields, "override", slog.String("user_id", person.String())); err != nil {
			return nil, fmt.Errorf("entitlements: override: %w", err)
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, fmt.Errorf("entitlements: override: %w", err)
	}
	grants, err := s.queries.ActiveGrantsOf(ctx, person)
	if err != nil {
		return nil, fmt.Errorf("entitlements: temporary grants: %w", err)
	}
	until := now.Add(maxAge)
	var temporary []Temporary
	for _, g := range grants {
		// A grant whose value its field no longer accepts is left out, as a
		// stored policy's is.
		if def, ok := registry.Lookup(g.Field); ok && def.Validate(g.Value) == nil {
			temporary = append(temporary, Temporary{Field: g.Field, Value: g.Value, Reason: g.Justification})
		}
		if g.ExpiresAt.Time.Before(until) { // an ending fires no trigger
			until = g.ExpiresAt.Time
		}
	}
	fields, err := s.compute(ctx, rows, mine, temporary)
	if err != nil {
		return nil, err
	}
	if mine != nil && override.ExpiresAt.Valid && override.ExpiresAt.Time.Before(until) { // an ending fires no trigger either
		until = override.ExpiresAt.Time
	}
	end, err := s.queries.NextMembershipEnd(ctx, person)
	if err != nil {
		return nil, fmt.Errorf("entitlements: memberships: %w", err)
	}
	if end.Valid && end.Time.Before(until) {
		until = end.Time
	}
	if !tx {
		s.cache.put(userID, gen, entry{fields: fields, until: until})
	}
	return fields, nil
}

// ForGroup returns what a member of the group gets through it alone: its
// policies, those of every group above it and Everyone's (spec §5.7, a
// group's Effective settings). It is not cached.
func (s *Service) ForGroup(ctx context.Context, groupID string) (map[string]Field, error) {
	return s.ForGroups(ctx, []string{groupID})
}

// ForGroups returns what a member of exactly these groups gets, as ForGroup
// does for one: what an invited person will have (spec §4.2).
func (s *Service) ForGroups(ctx context.Context, groupIDs []string) (map[string]Field, error) {
	ids := make([]pgtype.UUID, len(groupIDs))
	for i, g := range groupIDs {
		if err := ids[i].Scan(g); err != nil {
			return nil, fmt.Errorf("entitlements: group id: %w", err)
		}
	}
	rows, err := s.queries.PolicySourcesOfGroups(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("entitlements: policies: %w", err)
	}
	same := make([]store.PolicySourcesOfRow, len(rows))
	for i, row := range rows {
		same[i] = store.PolicySourcesOfRow(row)
	}
	return s.compute(ctx, same, nil, nil)
}

// compute merges policy rows, a person's override and their temporary
// grants with the stored global values and ceilings.
func (s *Service) compute(ctx context.Context, rows []store.PolicySourcesOfRow, override *Override, temporary []Temporary) (map[string]Field, error) {
	var err error
	in := Input{Override: override, Temporary: temporary}
	for _, row := range rows {
		src := Source{Policy: row.Policy, PolicyID: row.PolicyID.String(), Version: int(row.Version), Group: row.GroupName, GroupID: row.GroupID.String(), Depth: int(row.Depth)}
		if src.Fields, err = valid(ctx, row.Fields, row.Kind, slog.String("policy_id", src.PolicyID)); err != nil {
			return nil, fmt.Errorf("entitlements: policy %s: %w", src.PolicyID, err)
		}
		if row.Kind == "restrict" {
			in.Restricts = append(in.Restricts, src)
		} else {
			in.Grants = append(in.Grants, src)
		}
	}
	values, err := s.settings.Values(ctx, "")
	if err != nil {
		return nil, err
	}
	in.Global = map[string]json.RawMessage{}
	for _, v := range values {
		if v.UpdatedAt != nil { // stored; otherwise the registry default applies
			in.Global[v.Key] = v.Value
		}
	}
	if in.Ceilings, err = s.settings.Ceilings(ctx); err != nil {
		return nil, err
	}
	if in.Flags, err = s.Flags(ctx); err != nil {
		return nil, err
	}
	return Compute(registry.All(), in)
}

// valid keeps the fields of a stored policy that still pass their field's
// check: a field that left the registry, or whose rules tightened since the
// policy was saved, is left out rather than stopping everyone's entitlements.
// Each is logged with its kind and owner: a restriction left out no longer
// applies.
func valid(ctx context.Context, raw []byte, kind string, owner slog.Attr) (map[string]json.RawMessage, error) {
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(stored))
	for key, v := range stored {
		if def, ok := registry.Lookup(key); ok && def.Validate(v) == nil {
			out[key] = v
		} else {
			slog.WarnContext(ctx, "stored policy field ignored", "event", "entitlements.field_ignored", "key", key, "kind", kind, owner)
		}
	}
	return out, nil
}
