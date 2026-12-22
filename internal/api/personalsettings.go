package api

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
)

// GetMySettingsSync shows the caller the editor settings Iglu keeps for them
// (spec §26.1, Profile → Editor settings). They see what is kept after they
// lose the feature too, to clear it.
func (s *Server) GetMySettingsSync(ctx context.Context, _ GetMySettingsSyncRequestObject) (GetMySettingsSyncResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetMySettingsSync401JSONResponse{unauthenticated}, nil
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	versions, err := s.igloos.SettingsVersions(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out := GetMySettingsSync200JSONResponse{Allowed: entitled[bool](ents, "sync.settings_sync"), CanDownload: entitled[string](ents, "features.file_download") == "on",
		Keeps: igloos.SettingsVersions, Versions: make([]EditorSettingsVersion, len(versions))}
	for i, v := range versions {
		row := EditorSettingsVersion{UpdatedAt: v.UpdatedAt, Igloo: optional(v.Igloo), Extensions: slices.Concat([]string{}, v.Extensions), Files: []EditorSettingsFile{}}
		if err := row.Id.UnmarshalText([]byte(v.ID)); err != nil {
			return nil, err
		}
		for _, name := range slices.Sorted(maps.Keys(v.Files)) {
			row.Files = append(row.Files, EditorSettingsFile{Name: name, Text: v.Files[name]})
		}
		out.Versions[i] = row
	}
	return out, nil
}

// UseMySettingsSync makes an earlier version the one new igloos start with.
func (s *Server) UseMySettingsSync(ctx context.Context, request UseMySettingsSyncRequestObject) (UseMySettingsSyncResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return UseMySettingsSync401JSONResponse{unauthenticated}, nil
	}
	if no, err := s.mustSync(ctx, session, "sync.settings_sync", "Your access does not include settings sync."); no != nil || err != nil {
		return no, err
	}
	id := request.Body.VersionId.String()
	found, err := s.igloos.UseSettings(ctx, session.UserID, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return UseMySettingsSync404JSONResponse{Error: "not_found", Message: "Iglu no longer keeps that version. Reload the page to see the ones it has."}, nil
	}
	s.record(ctx, audit.Event{Action: "settings_sync.restore", TargetType: "settings_sync", TargetID: id, Outcome: audit.Success})
	return UseMySettingsSync204Response{}, nil
}

// ClearMySettingsSync deletes what Iglu keeps. The person may always do that.
func (s *Server) ClearMySettingsSync(ctx context.Context, _ ClearMySettingsSyncRequestObject) (ClearMySettingsSyncResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ClearMySettingsSync401JSONResponse{unauthenticated}, nil
	}
	n, err := s.igloos.ClearSettings(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		s.record(ctx, audit.Event{Action: "settings_sync.clear", TargetType: "settings_sync", TargetID: session.UserID, Outcome: audit.Success, Details: map[string]any{"versions": n}})
	}
	return ClearMySettingsSync204Response{}, nil
}

// GetMyDotfiles shows the repository the caller's new igloos get their
// dotfiles from (spec §26.2, Profile → Dotfiles).
func (s *Server) GetMyDotfiles(ctx context.Context, _ GetMyDotfilesRequestObject) (GetMyDotfilesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetMyDotfiles401JSONResponse{unauthenticated}, nil
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	d, err := s.igloos.DotfilesOf(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out := GetMyDotfiles200JSONResponse{Allowed: entitled[bool](ents, "sync.dotfiles"), DefaultScript: igloos.DefaultScript}
	if d != nil {
		out.Dotfiles = &Dotfiles{Provider: SourceProvider(d.Provider), Repo: d.Repo, Script: d.Script, UpdatedAt: d.UpdatedAt}
	}
	return out, nil
}

// SetMyDotfiles keeps the caller's choice, for igloos made from now on.
func (s *Server) SetMyDotfiles(ctx context.Context, request SetMyDotfilesRequestObject) (SetMyDotfilesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return SetMyDotfiles401JSONResponse{unauthenticated}, nil
	}
	if no, err := s.mustSync(ctx, session, "sync.dotfiles", "Your access does not include dotfiles."); no != nil || err != nil {
		return no, err
	}
	b := request.Body
	d := igloos.Dotfiles{Provider: string(b.Provider), Repo: b.Repo, Script: deref(b.Script)}
	if d.Script == "" {
		d.Script = igloos.DefaultScript
	}
	err := s.igloos.SetDotfiles(ctx, session.UserID, d)
	if no, ok := errors.AsType[*igloos.Refusal](err); ok {
		// The service speaks of an igloo's owner, who is the reader here.
		field, message := "repo", no.Message
		switch no.Code {
		case "bad_script":
			field = "script"
		case "no_repo":
			message = b.Repo + " is not a repository you may clone. Refresh the list and choose another."
		case "sign_in":
			message = "Sign in with this provider again, then choose the repository."
		}
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: no.Code, Message: message}, details: map[string]any{"field": field}}, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "dotfiles.set", TargetType: "dotfiles", TargetID: session.UserID, Outcome: audit.Success,
		Details: map[string]any{"provider": d.Provider, "repo": d.Repo, "script": d.Script}})
	return SetMyDotfiles204Response{}, nil
}

// ClearMyDotfiles forgets the choice.
func (s *Server) ClearMyDotfiles(ctx context.Context, _ ClearMyDotfilesRequestObject) (ClearMyDotfilesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ClearMyDotfiles401JSONResponse{unauthenticated}, nil
	}
	had, err := s.igloos.ClearDotfiles(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	if had {
		s.record(ctx, audit.Event{Action: "dotfiles.clear", TargetType: "dotfiles", TargetID: session.UserID, Outcome: audit.Success})
	}
	return ClearMyDotfiles204Response{}, nil
}

// mustSync refuses a change by someone whose policies do not turn on key. The
// break-glass account has no igloos of its own to change this for.
func (s *Server) mustSync(ctx context.Context, session identity.Session, key, message string) (*refused, error) {
	if session.AuthProvider != identity.BreakGlass {
		ents, err := s.entitlements.For(ctx, session.UserID)
		if err != nil || entitled[bool](ents, key) {
			return nil, err
		}
	}
	return &refused{status: http.StatusForbidden, body: Error{Error: "not_entitled", Message: message + " Request access to " + key + "."}}, nil
}

func (r refused) VisitUseMySettingsSyncResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitSetMyDotfilesResponse(w http.ResponseWriter) error     { return r.write(w) }
