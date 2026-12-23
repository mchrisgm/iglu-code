package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/registry"
)

func presetOut(p igloos.Preset) (IglooPreset, error) {
	out := IglooPreset{Name: p.Name, TemplateId: p.Template, UpdatedAt: p.Updated, Settings: make(map[string]any, len(p.Settings))}
	id, err := uuid.Parse(p.ID)
	out.Id = id
	for k, v := range p.Settings {
		out.Settings[k] = v
	}
	return out, err
}

// ListIglooPresets gives the person's new-igloo presets (spec §6).
func (s *Server) ListIglooPresets(ctx context.Context, _ ListIglooPresetsRequestObject) (ListIglooPresetsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListIglooPresets401JSONResponse{unauthenticated}, nil
	}
	out := ListIglooPresets200JSONResponse{Presets: []IglooPreset{}}
	if s.igloos == nil {
		return out, nil
	}
	all, err := s.igloos.Presets(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		o, err := presetOut(p)
		if err != nil {
			return nil, err
		}
		out.Presets = append(out.Presets, o)
	}
	return out, nil
}

// SaveIglooPreset keeps the dialog's choices under a name, once they are
// within the person's entitlements (spec §6).
func (s *Server) SaveIglooPreset(ctx context.Context, request SaveIglooPresetRequestObject) (SaveIglooPresetResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return SaveIglooPreset401JSONResponse(unauthenticated), nil
	}
	b := request.Body
	if b == nil || b.Settings == nil || len(b.Settings) > 200 || (b.TemplateId != nil && len(*b.TemplateId) > 63) {
		return SaveIglooPreset400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: "Send a name and the settings as an object of at most 200 entries."}}, nil
	}
	if s.igloos == nil {
		return SaveIglooPreset409JSONResponse{Error: "no_cluster", Message: "Iglu has no cluster to make igloos on."}, nil
	}
	settings := make(map[string]json.RawMessage, len(b.Settings))
	for key, v := range b.Settings {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		settings[key] = raw
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	if ents, _, err = s.forTemplate(ctx, ents, deref(b.TemplateId)); err != nil {
		return nil, err
	}
	if _, violations, err := entitlements.ValidateSettings(registry.All(), ents, settings); err != nil {
		return nil, err
	} else if len(violations) > 0 {
		details := map[string]any{"violations": violationsOut(violations)}
		return SaveIglooPreset422JSONResponse{Error: "settings_not_allowed", Message: "Some settings are beyond what you may choose.", Details: &details}, nil
	}
	p := igloos.Preset{Name: b.Name, Settings: settings}
	if b.TemplateId != nil {
		p.Template = *b.TemplateId
	}
	saved, err := s.igloos.SavePreset(ctx, session.UserID, p)
	var no *igloos.Refusal
	switch {
	case errors.As(err, &no) && no.Code == "bad_name":
		return SaveIglooPreset400JSONResponse{ErrorJSONResponse{Error: no.Code, Message: no.Message}}, nil
	case errors.As(err, &no):
		return SaveIglooPreset409JSONResponse{Error: no.Code, Message: no.Message}, nil
	case err != nil:
		return nil, err
	}
	out, err := presetOut(saved)
	return SaveIglooPreset200JSONResponse(out), err
}

// DeleteIglooPreset deletes one of the person's presets.
func (s *Server) DeleteIglooPreset(ctx context.Context, request DeleteIglooPresetRequestObject) (DeleteIglooPresetResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return DeleteIglooPreset401JSONResponse{unauthenticated}, nil
	}
	missing := DeleteIglooPreset404JSONResponse{Error: "no_preset", Message: "There is no such preset."}
	if s.igloos == nil {
		return missing, nil
	}
	err := s.igloos.DeletePreset(ctx, session.UserID, request.Id.String())
	var no *igloos.Refusal
	if errors.As(err, &no) {
		return missing, nil
	}
	if err != nil {
		return nil, err
	}
	return DeleteIglooPreset204Response{}, nil
}
