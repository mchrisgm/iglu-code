package api

import (
	"context"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
)

// GetIglooLanguages lists the languages an igloo uses by default and the
// upgrades it may take (spec §12.22), to whoever may control it.
func (s *Server) GetIglooLanguages(ctx context.Context, request GetIglooLanguagesRequestObject) (GetIglooLanguagesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetIglooLanguages401JSONResponse{unauthenticated}, nil
	}
	if s.igloos == nil {
		return GetIglooLanguages404JSONResponse(noIgloo.body), nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return GetIglooLanguages404JSONResponse(noIgloo.body), nil
	}
	langs, err := s.igloos.Languages(ctx, ig)
	if err != nil {
		return nil, err
	}
	out := GetIglooLanguages200JSONResponse{Languages: make([]IglooLanguage, len(langs))}
	for i, l := range langs {
		out.Languages[i] = IglooLanguage{Lang: l.Lang, Version: l.Version, Source: IglooLanguageSource(l.Source), Status: RuntimeStatus(l.Status), Upgrades: l.Upgrades}
		if l.EOL.Valid {
			out.Languages[i].EolDate = &openapi_types.Date{Time: l.EOL.Time}
		}
	}
	return out, nil
}

// UpgradeIglooLanguage moves a running igloo to a newer release line of a
// language, after a save point (spec §12.22).
func (s *Server) UpgradeIglooLanguage(ctx context.Context, request UpgradeIglooLanguageRequestObject) (UpgradeIglooLanguageResponseObject, error) {
	var version string
	anyway := false
	if b := request.Body; b != nil {
		version = b.Version
		anyway = b.UpgradeAnyway != nil && *b.UpgradeAnyway
	}
	if !runtimes.ValidName(request.Lang, version) {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Name a language and one of its upgrades, as the igloo's languages list them."}})
	}
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "runtime.upgrade", func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		return s.igloos.UpgradeRuntime(ctx, id, request.Lang, version, anyway, by)
	})
}

// SetIglooRuntimes changes the languages of a running igloo (spec §12.22).
func (s *Server) SetIglooRuntimes(ctx context.Context, request SetIglooRuntimesRequestObject) (SetIglooRuntimesResponseObject, error) {
	var asked map[string]string
	if b := request.Body; b != nil {
		asked = b.Runtimes
	}
	for lang, version := range asked {
		if !runtimes.ValidName(lang, version) {
			return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Give each language one of the versions you are offered."}})
		}
	}
	if asked == nil {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Send runtimes, a language to version map."}})
	}
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "runtime.set", func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		return s.igloos.SetLanguages(ctx, id, asked, by)
	})
}

func (a answer) VisitSetIglooRuntimesResponse(w http.ResponseWriter) error { return a.write(w) }

// RefreshIglooLanguages honours a running igloo's repository pins again
// (spec §12.22).
func (s *Server) RefreshIglooLanguages(ctx context.Context, request RefreshIglooLanguagesRequestObject) (RefreshIglooLanguagesResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "refresh_languages", s.igloos.RefreshPins)
}

func (a answer) VisitRefreshIglooLanguagesResponse(w http.ResponseWriter) error { return a.write(w) }

func (a answer) VisitUpgradeIglooLanguageResponse(w http.ResponseWriter) error { return a.write(w) }
