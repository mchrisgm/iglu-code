package igloos

import (
	"context"
	"encoding/json"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// MaxPresets is how many new-igloo presets a person may keep (spec §6).
const MaxPresets = 5

// Preset is a named set of new-igloo choices a person saved for reuse. Its
// settings are kept as chosen; the dialog checks them again when used.
type Preset struct {
	ID       string
	Name     string
	Template string
	Settings map[string]json.RawMessage
	Updated  time.Time
}

func preset(p store.IglooPreset) (Preset, error) {
	out := Preset{ID: p.ID.String(), Name: p.Name, Template: p.TemplateID, Updated: p.UpdatedAt.Time}
	return out, json.Unmarshal(p.Settings, &out.Settings)
}

// Presets are the person's presets, by name.
func (s *Service) Presets(ctx context.Context, owner string) ([]Preset, error) {
	var id pgtype.UUID
	if err := id.Scan(owner); err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).PresetsOf(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]Preset, 0, len(rows))
	for _, r := range rows {
		p, err := preset(r)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// SavePreset keeps p under its name, replacing a preset of the same name.
// The caller checks the settings against the person's entitlements.
func (s *Service) SavePreset(ctx context.Context, owner string, p Preset) (Preset, error) {
	var id pgtype.UUID
	if err := id.Scan(owner); err != nil {
		return Preset{}, err
	}
	if n := utf8.RuneCountInString(p.Name); n < 1 || n > 60 {
		return Preset{}, &Refusal{Code: "bad_name", Message: "Give the preset a name of 1 to 60 characters."}
	}
	settings, err := json.Marshal(p.Settings)
	if err != nil {
		return Preset{}, err
	}
	var saved store.IglooPreset
	// Inside a change request's transaction when there is one (an import).
	err = pgx.BeginFunc(ctx, store.Route(s.pool), func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockPresetsOf(ctx, owner); err != nil {
			return err
		}
		others, err := q.CountPresetsOtherThan(ctx, store.CountPresetsOtherThanParams{UserID: id, Name: p.Name})
		if err != nil {
			return err
		}
		if others >= MaxPresets {
			return &Refusal{Code: "preset_limit", Message: "You have 5 presets. Delete one, or save over one of the same name."}
		}
		saved, err = q.UpsertPreset(ctx, store.UpsertPresetParams{UserID: id, Name: p.Name, TemplateID: p.Template, Settings: settings})
		return err
	})
	if err != nil {
		return Preset{}, err
	}
	return preset(saved)
}

// DeletePreset deletes one of the person's presets.
func (s *Service) DeletePreset(ctx context.Context, owner, presetID string) error {
	var uid, pid pgtype.UUID
	if err := uid.Scan(owner); err != nil {
		return err
	}
	if pid.Scan(presetID) != nil {
		return &Refusal{Code: "no_preset", Message: "There is no such preset."}
	}
	n, err := store.New(s.pool).DeletePreset(ctx, store.DeletePresetParams{ID: pid, UserID: uid})
	if err == nil && n == 0 {
		return &Refusal{Code: "no_preset", Message: "There is no such preset."}
	}
	return err
}
