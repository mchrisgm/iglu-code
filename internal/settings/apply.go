package settings

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Change is one setting to give a new global value, or to put back to its
// built-in default. With Ceiling it is about the setting's global ceiling
// instead, and Reset takes the ceiling away.
type Change struct {
	Key     string
	Value   json.RawMessage
	Reset   bool
	Ceiling bool
}

// Invalid says which changes were refused and why, by key. The key "" holds a
// problem with the request as a whole.
type Invalid struct{ Problems map[string]string }

func (e *Invalid) Error() string { return "settings: the changes are not valid" }

// Apply stores every change as the person actorID, or none of them: one wrong
// change refuses the lot, so a reviewed set is never half in force. Like Set,
// it is a write primitive; the caller has authorised the change.
func (s *Service) Apply(ctx context.Context, actorID string, changes []Change) error {
	var actor pgtype.UUID
	_ = actor.Scan(actorID) // not a person's id: stored as no author
	problems := map[string]string{}
	if len(changes) == 0 {
		problems[""] = "There is nothing to change."
	}
	type target struct {
		key     string
		ceiling bool
	}
	seen := map[target]bool{}
	for _, c := range changes {
		once := target{c.Key, c.Ceiling}
		def, ok := registry.Lookup(c.Key)
		switch {
		case !ok:
			problems[c.Key] = "There is no such setting."
		case !def.Global():
			problems[c.Key] = "This is set only in policies."
		case c.Ceiling && !def.HasCeiling():
			problems[c.Key] = "This setting has no ceiling."
		case seen[once]:
			problems[c.Key] = "The setting is named twice."
		case c.Reset && c.Value != nil:
			problems[c.Key] = "Give a value or reset the setting, not both."
		case c.Reset:
		case c.Value == nil:
			problems[c.Key] = "A value is needed."
		default:
			if err := def.Validate(c.Value); err != nil {
				problems[c.Key] = err.Error()
			}
		}
		seen[once] = true
	}
	if len(problems) > 0 {
		return &Invalid{problems}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("settings: apply: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	q := store.New(tx)
	for _, c := range changes {
		switch {
		case c.Ceiling && c.Reset:
			err = q.DeleteCeiling(ctx, c.Key)
		case c.Ceiling:
			err = q.UpsertCeiling(ctx, store.UpsertCeilingParams{Key: c.Key, ValueJson: c.Value, UpdatedBy: actor})
		case c.Reset:
			err = q.DeleteSetting(ctx, c.Key)
		default:
			err = q.UpsertSetting(ctx, store.UpsertSettingParams{Key: c.Key, ValueJson: c.Value, UpdatedBy: actor})
		}
		if err != nil {
			return fmt.Errorf("settings: apply %s: %w", c.Key, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("settings: apply: %w", err)
	}
	if store.InTx(ctx) {
		// The caller's transaction is still open and may roll back; the
		// caller runs Load once it has committed.
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values == nil {
		s.values = make(map[string]json.RawMessage)
	}
	for _, c := range changes {
		switch {
		case c.Ceiling: // read from the database by Ceilings
		case c.Reset:
			delete(s.values, c.Key)
		default:
			s.values[c.Key] = c.Value
		}
	}
	return nil
}
