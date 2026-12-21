package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/downloads"
)

// ListDLPPatterns lists the DLP pattern library (spec §16.1, §5.7 category 14).
func (s *Server) ListDLPPatterns(ctx context.Context, _ ListDLPPatternsRequestObject) (ListDLPPatternsResponseObject, error) {
	all, err := s.dlpPatterns.List(ctx)
	if err != nil {
		return nil, err
	}
	out := ListDLPPatterns200JSONResponse{Patterns: make([]DLPPattern, len(all))}
	for i, p := range all {
		out.Patterns[i] = dlpRow(p)
	}
	return out, nil
}

// GetDLPPattern returns one pattern.
func (s *Server) GetDLPPattern(ctx context.Context, request GetDLPPatternRequestObject) (GetDLPPatternResponseObject, error) {
	p, err := s.dlpPatterns.Get(ctx, request.Pattern)
	if ref, ok := dlpRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetDLPPattern200JSONResponse(dlpRow(p)), nil
}

// CreateDLPPattern adds a pattern.
func (s *Server) CreateDLPPattern(ctx context.Context, request CreateDLPPatternRequestObject) (CreateDLPPatternResponseObject, error) {
	b := request.Body
	p, err := s.dlpPatterns.Create(ctx, b.Id, downloads.PatternDraft{Name: b.Name, Description: deref(b.Description), Regex: b.Regex})
	if ref, ok := dlpRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, dlpEvent("dlp_pattern.create", p))
	return CreateDLPPattern201JSONResponse(dlpRow(p)), nil
}

// ChangeDLPPattern replaces a pattern.
func (s *Server) ChangeDLPPattern(ctx context.Context, request ChangeDLPPatternRequestObject) (ChangeDLPPatternResponseObject, error) {
	b := request.Body
	p, err := s.dlpPatterns.Change(ctx, request.Pattern, b.Version, downloads.PatternDraft{Name: b.Name, Description: deref(b.Description), Regex: b.Regex})
	if ref, ok := dlpRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, dlpEvent("dlp_pattern.change", p))
	return ChangeDLPPattern200JSONResponse(dlpRow(p)), nil
}

// ExportDLPPattern exports a pattern as YAML.
func (s *Server) ExportDLPPattern(ctx context.Context, r ExportDLPPatternRequestObject) (ExportDLPPatternResponseObject, error) {
	return s.exportObject(ctx, "dlp_patterns", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportDLPPatternResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

func dlpEvent(action string, p downloads.Pattern) audit.Event {
	return audit.Event{Action: action, TargetType: "dlp_pattern", TargetID: p.ID, Outcome: audit.Success,
		Details: map[string]any{"name": p.Name, "version": p.Version, "regex": p.Regex}}
}

func dlpRow(p downloads.Pattern) DLPPattern {
	return DLPPattern{Id: p.ID, Name: p.Name, Description: p.Description, Regex: p.Regex, Version: p.Version, UpdatedAt: p.UpdatedAt}
}

func dlpRefusal(err error) (refused, bool) {
	var p *downloads.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	code := p.Code
	if code == "conflict" {
		code = "stale"
	}
	r := refused{status: packageRefusals[p.Code], body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func (r refused) VisitGetDLPPatternResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateDLPPatternResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeDLPPatternResponse(w http.ResponseWriter) error { return r.write(w) }
