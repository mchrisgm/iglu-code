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
// built-in default.
type Change struct {
	Key   string
	Value json.RawMessage
	Reset bool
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
	seen := map[string]bool{}
	for _, c := range changes {
		def, ok := registry.Lookup(c.Key)
		switch {
		case !ok:
			problems[c.Key] = "There is no such setting."
		case !def.Global():
			problems[c.Key] = "This is set only in policies."
		case seen[c.Key]:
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
		seen[c.Key] = true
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
		if c.Reset {
			err = q.DeleteSetting(ctx, c.Key)
		} else {
			err = q.UpsertSetting(ctx, store.UpsertSettingParams{Key: c.Key, ValueJson: c.Value, UpdatedBy: actor})
		}
		if err != nil {
			return fmt.Errorf("settings: apply %s: %w", c.Key, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("settings: apply: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values == nil {
		s.values = make(map[string]json.RawMessage)
	}
	for _, c := range changes {
		if c.Reset {
			delete(s.values, c.Key)
		} else {
			s.values[c.Key] = c.Value
		}
	}
	return nil
}
