// Package policies keeps policies: named, versioned bundles of policy-field
// values that grant or restrict (spec §5.1). Values are checked against the
// settings registry, so a policy can only hold what a field allows.
package policies

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Kind says whether a policy adds permissions or caps them.
type Kind string

// The two kinds of policy (spec §5.1).
const (
	Grant    Kind = "grant"
	Restrict Kind = "restrict"
)

// NoAccess is the built-in policy on Everyone: it grants nothing (spec §5.1).
const NoAccess = "no-access"

// Policy is one policy as it is stored.
type Policy struct {
	ID, Name, Description string
	Kind                  Kind
	// Fields holds only the fields the policy sets, by registry key.
	Fields    map[string]json.RawMessage
	Builtin   bool
	Version   int
	UpdatedAt time.Time
	// Attached counts the groups the policy is attached to.
	Attached int
}

// Draft is a policy as someone wants it to be.
type Draft struct {
	Name, Description string
	Kind              Kind
	Fields            map[string]json.RawMessage
}

// Problem is a refusal the caller can show: a code for programs, a sentence
// for people, and for a field the key it is about.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "policies: " + p.Code + ": " + p.Message }

var (
	errNotFound = &Problem{Code: "not_found", Message: "There is no policy with that id."}
	errBuiltin  = &Problem{Code: "builtin", Message: "Built-in policies cannot be changed or deleted."}
)

// Service reads and changes policies.
type Service struct{ pool *store.DB }

// New returns a Service on pool.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: store.Route(pool)} }

// Sync writes the built-in no-access policy the first time and attaches it
// to Everyone then; an admin who later takes it off Everyone keeps it off.
// Call it after groups.Sync.
func Sync(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("policies: sync: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	q := store.New(tx)
	id, err := q.InsertBuiltinPolicy(ctx, store.InsertBuiltinPolicyParams{
		Name: NoAccess, Description: "Grants nothing. Everyone has it, so a person gets only what their other groups grant.",
		Kind: string(Grant), Fields: []byte("{}"),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		row, err := q.GetPolicyByName(ctx, NoAccess)
		if err != nil {
			return fmt.Errorf("policies: sync: %w", err)
		}
		if !row.IsBuiltin {
			return fmt.Errorf("policies: a custom policy is named %q, which is the name of a built-in policy; rename it", NoAccess)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("policies: sync: %w", err)
	}
	everyone, err := q.GetBuiltinGroupID(ctx, groups.Everyone)
	if err != nil {
		return fmt.Errorf("policies: sync: find %s: %w", groups.Everyone, err)
	}
	if err := q.AttachPolicy(ctx, store.AttachPolicyParams{GroupID: everyone, PolicyID: id}); err != nil {
		return fmt.Errorf("policies: sync: %w", err)
	}
	return tx.Commit(ctx)
}

// List returns every policy: the built-in ones first, then by name.
func (s *Service) List(ctx context.Context) ([]Policy, error) {
	rows, err := store.New(s.pool).ListPolicies(ctx)
	if err != nil {
		return nil, fmt.Errorf("policies: %w", err)
	}
	out := make([]Policy, 0, len(rows))
	for _, r := range rows {
		p := Policy{ID: r.ID.String(), Name: r.Name, Description: r.Description, Kind: Kind(r.Kind),
			Builtin: r.IsBuiltin, Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time, Attached: int(r.Attached)}
		if err := json.Unmarshal(r.Fields, &p.Fields); err != nil {
			return nil, fmt.Errorf("policies: fields of %s: %w", p.Name, err)
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Policy) int {
		if a.Builtin != b.Builtin {
			if a.Builtin {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// Get returns one policy.
func (s *Service) Get(ctx context.Context, id string) (Policy, error) {
	all, err := s.List(ctx)
	if err != nil {
		return Policy{}, err
	}
	for _, p := range all {
		if p.ID == id {
			return p, nil
		}
	}
	return Policy{}, errNotFound
}

// Create stores a new custom policy.
func (s *Service) Create(ctx context.Context, d Draft) (Policy, error) {
	name, fields, err := check(d)
	if err != nil {
		return Policy{}, err
	}
	id, err := store.New(s.pool).CreatePolicy(ctx, store.CreatePolicyParams{
		Name: name, Description: strings.TrimSpace(d.Description), Kind: string(d.Kind), Fields: fields})
	if err != nil {
		return Policy{}, taken(err, name)
	}
	return s.Get(ctx, id.String())
}

// Change replaces a custom policy with d. version is the one the caller
// read, so a change made in between is not written over.
func (s *Service) Change(ctx context.Context, id string, version int, d Draft) (Policy, error) {
	now, err := s.Get(ctx, id)
	switch {
	case err != nil:
		return Policy{}, err
	case now.Builtin:
		return Policy{}, errBuiltin
	}
	name, fields, err := check(d)
	if err != nil {
		return Policy{}, err
	}
	var key pgtype.UUID
	_ = key.Scan(id) // a stored id
	n, err := store.New(s.pool).UpdatePolicy(ctx, store.UpdatePolicyParams{
		ID: key, Name: name, Description: strings.TrimSpace(d.Description), Kind: string(d.Kind), Fields: fields,
		ReadVersion: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if err != nil {
		return Policy{}, taken(err, name)
	}
	if n == 0 {
		return Policy{}, &Problem{Code: "conflict", Message: "Someone else changed this policy. Reload it and make your change again."}
	}
	return s.Get(ctx, id)
}

// Delete removes a custom policy that no group has attached.
func (s *Service) Delete(ctx context.Context, id string) error {
	p, err := s.Get(ctx, id)
	switch {
	case err != nil:
		return err
	case p.Builtin:
		return errBuiltin
	}
	var key pgtype.UUID
	_ = key.Scan(id) // a stored id
	n, err := store.New(s.pool).DeletePolicy(ctx, key)
	if err != nil {
		return fmt.Errorf("policies: %w", err)
	}
	if n == 0 { // the query deletes only a policy no group has attached
		return &Problem{Code: "attached", Message: fmt.Sprintf("%s is attached to groups. Take it off them first.", p.Name)}
	}
	return nil
}

// taken turns the unique-name violation into a refusal.
func taken(err error, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already a policy named %q.", name), Field: "name"}
	}
	return fmt.Errorf("policies: %w", err)
}

// check returns the draft's trimmed name and its fields as stored JSON, or
// the first thing wrong with it.
func check(d Draft) (string, []byte, error) {
	name := strings.TrimSpace(d.Name)
	switch {
	case name == "" || utf8.RuneCountInString(name) > 80 || strings.ContainsFunc(name, unicode.IsControl):
		return "", nil, &Problem{Code: "invalid", Message: "A policy's name is 1 to 80 characters on one line.", Field: "name"}
	case utf8.RuneCountInString(strings.TrimSpace(d.Description)) > 500:
		return "", nil, &Problem{Code: "invalid", Message: "A policy's description is at most 500 characters.", Field: "description"}
	case d.Kind != Grant && d.Kind != Restrict:
		return "", nil, &Problem{Code: "invalid", Message: "A policy grants or restricts."}
	}
	keys := make([]string, 0, len(d.Fields))
	for key := range d.Fields {
		keys = append(keys, key)
	}
	slices.Sort(keys) // the same draft always gets the same answer
	for _, key := range keys {
		def, ok := registry.Lookup(key)
		if !ok || !slices.Contains(def.Scopes, registry.ScopePolicy) {
			return "", nil, &Problem{Code: "invalid_field", Field: key, Message: fmt.Sprintf("%s is not something a policy can set.", key)}
		}
		if err := def.Validate(d.Fields[key]); err != nil {
			return "", nil, &Problem{Code: "invalid_field", Field: key, Message: fmt.Sprintf("%s: %s.", def.Label, err)}
		}
		if !fits(def, d.Kind) {
			return "", nil, &Problem{Code: "wrong_kind", Field: key, Message: fmt.Sprintf("%s cannot be set in a %s policy.", def.Label, d.Kind)}
		}
	}
	fields := d.Fields
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return "", nil, fmt.Errorf("policies: %w", err)
	}
	return name, raw, nil
}

// fits reports whether a field belongs in a policy of kind. A restrict policy
// caps values, so it holds no suggestions and no grant rules; data access
// limits exist only in restrict policies (spec §8.3).
func fits(def registry.Definition, kind Kind) bool {
	switch def.Key {
	case "data.data_access_restrict":
		return kind == Restrict
	case "data.data_access", "defaults.dialog", "defaults.pr_size":
		return kind == Grant
	}
	return kind == Grant || def.Merge != registry.MergePreference
}

var errNoGroup = &Problem{Code: "group_not_found", Message: "There is no group with that id."}

// group parses id as a stored group's id.
func (s *Service) group(ctx context.Context, id string) (pgtype.UUID, error) {
	var key pgtype.UUID
	if key.Scan(id) != nil {
		return key, errNoGroup
	}
	ok, err := store.New(s.pool).GroupExists(ctx, key)
	if err != nil {
		return key, fmt.Errorf("policies: %w", err)
	}
	if !ok {
		return key, errNoGroup
	}
	return key, nil
}

// Attach puts a policy on a group, so it reaches the group's members and
// the members of every group below it. Attaching it again changes nothing.
func (s *Service) Attach(ctx context.Context, groupID, policyID string) error {
	group, err := s.group(ctx, groupID)
	if err != nil {
		return err
	}
	if _, err := s.Get(ctx, policyID); err != nil {
		return err
	}
	var policy pgtype.UUID
	_ = policy.Scan(policyID) // a stored id
	err = store.New(s.pool).AttachPolicy(ctx, store.AttachPolicyParams{GroupID: group, PolicyID: policy})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23503" { // the group or policy was deleted in between
		return errNotFound
	}
	if err != nil {
		return fmt.Errorf("policies: %w", err)
	}
	return nil
}

// Detach takes a policy off a group.
func (s *Service) Detach(ctx context.Context, groupID, policyID string) error {
	group, err := s.group(ctx, groupID)
	if err != nil {
		return err
	}
	var policy pgtype.UUID
	if policy.Scan(policyID) != nil {
		return errNotFound
	}
	n, err := store.New(s.pool).DetachPolicy(ctx, store.DetachPolicyParams{GroupID: group, PolicyID: policy})
	if err != nil {
		return fmt.Errorf("policies: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "not_attached", Message: "That policy is not attached to this group."}
	}
	return nil
}

// OfGroup returns the policies attached to a group itself (not those it gets
// from groups above it), in List's order.
func (s *Service) OfGroup(ctx context.Context, groupID string) ([]Policy, error) {
	group, err := s.group(ctx, groupID)
	if err != nil {
		return nil, err
	}
	ids, err := store.New(s.pool).PolicyIDsOfGroup(ctx, group)
	if err != nil {
		return nil, fmt.Errorf("policies: %w", err)
	}
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(p Policy) bool {
		return !slices.ContainsFunc(ids, func(id pgtype.UUID) bool { return id.String() == p.ID })
	}), nil
}

// Use is one group's value for a policy field, through a policy attached to
// the group itself.
type Use struct {
	GroupID, Group   string
	PolicyID, Policy string
	Kind             Kind
	Version          int
	Value            json.RawMessage
	// Users counts the active people the policy reaches through the group.
	Users int
}

// Usage lists the groups that set a policy field and whom each reaches, by
// group name (spec §5.7, Per-group values).
func (s *Service) Usage(ctx context.Context, key string) ([]Use, error) {
	if def, ok := registry.Lookup(key); !ok || !slices.Contains(def.Scopes, registry.ScopePolicy) {
		return nil, &Problem{Code: "unknown_setting", Message: fmt.Sprintf("%s is not something a policy can set.", key)}
	}
	q := store.New(s.pool)
	rows, err := q.SettingUsage(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("policies: %w", err)
	}
	out := make([]Use, len(rows))
	reached := map[pgtype.UUID]int{} // a group with two policies is counted once
	for i, r := range rows {
		n, ok := reached[r.GroupID]
		if !ok {
			count, err := q.UsersReachedBy(ctx, r.GroupID)
			if err != nil {
				return nil, fmt.Errorf("policies: %w", err)
			}
			n = int(count)
			reached[r.GroupID] = n
		}
		out[i] = Use{GroupID: r.GroupID.String(), Group: r.GroupName, PolicyID: r.PolicyID.String(), Policy: r.Policy,
			Kind: Kind(r.Kind), Version: int(r.Version), Value: r.Value, Users: n}
	}
	return out, nil
}

// SetForGroup gives a group its own value for a policy field (spec §5.7, Add
// a value for a group). With policyID it changes that policy, which must be
// attached to the group, from the version the caller read. Without, it makes
// a policy named "<group> · <setting>" holding only the value and attaches
// it, both or neither.
func (s *Service) SetForGroup(ctx context.Context, groupID, key string, value json.RawMessage, policyID string, version int) (Policy, error) {
	group, err := s.group(ctx, groupID)
	if err != nil {
		return Policy{}, err
	}
	if policyID != "" {
		p, err := s.Get(ctx, policyID)
		if err != nil {
			return Policy{}, err
		}
		on, err := store.New(s.pool).PolicyIDsOfGroup(ctx, group)
		if err != nil {
			return Policy{}, fmt.Errorf("policies: %w", err)
		}
		if !slices.ContainsFunc(on, func(id pgtype.UUID) bool { return id.String() == p.ID }) {
			return Policy{}, &Problem{Code: "not_attached", Message: "That policy is not attached to this group."}
		}
		changed := maps.Clone(p.Fields)
		changed[key] = value
		return s.Change(ctx, p.ID, version, Draft{Name: p.Name, Description: p.Description, Kind: p.Kind, Fields: changed})
	}
	kind := Grant
	if def, ok := registry.Lookup(key); ok && !fits(def, Grant) {
		kind = Restrict
	}
	var id pgtype.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		groupName, err := q.GroupName(ctx, group)
		if err != nil {
			return fmt.Errorf("policies: %w", err)
		}
		label := key
		if def, ok := registry.Lookup(key); ok {
			label = def.Label
		}
		name := groupName + " · " + label
		if r := []rune(name); len(r) > 80 { // a long group name would make the name too long to store
			name = string(r[:80])
		}
		d := Draft{Name: name, Kind: kind, Fields: map[string]json.RawMessage{key: value}}
		name, fields, err := check(d)
		if err != nil {
			return err
		}
		if id, err = q.CreatePolicy(ctx, store.CreatePolicyParams{Name: name, Kind: string(kind), Fields: fields}); err != nil {
			return taken(err, name)
		}
		return q.AttachPolicy(ctx, store.AttachPolicyParams{GroupID: group, PolicyID: id})
	})
	if err != nil {
		return Policy{}, err
	}
	return s.Get(ctx, id.String())
}
