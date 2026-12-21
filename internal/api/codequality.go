package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/codequality"
)

// ListCodeQualityProfiles lists the code-quality profiles and the checks
// they can name (spec §12.21).
func (s *Server) ListCodeQualityProfiles(ctx context.Context, _ ListCodeQualityProfilesRequestObject) (ListCodeQualityProfilesResponseObject, error) {
	all, err := s.codeQuality.List(ctx)
	if err != nil {
		return nil, err
	}
	out := ListCodeQualityProfiles200JSONResponse{Profiles: make([]CodeQualityProfile, len(all)), Hooks: make([]CodeQualityHook, len(codequality.Hooks))}
	for i, p := range all {
		out.Profiles[i] = codeQualityRow(p)
	}
	for i, h := range codequality.Hooks {
		out.Hooks[i] = CodeQualityHook{Id: h.ID, Name: h.Name, Fix: h.Fix}
	}
	return out, nil
}

// GetCodeQualityProfile returns one profile.
func (s *Server) GetCodeQualityProfile(ctx context.Context, request GetCodeQualityProfileRequestObject) (GetCodeQualityProfileResponseObject, error) {
	p, err := s.codeQuality.Get(ctx, request.Profile)
	if ref, ok := codeQualityRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetCodeQualityProfile200JSONResponse(codeQualityRow(p)), nil
}

// CreateCodeQualityProfile adds a profile.
func (s *Server) CreateCodeQualityProfile(ctx context.Context, request CreateCodeQualityProfileRequestObject) (CreateCodeQualityProfileResponseObject, error) {
	b := request.Body
	p, err := s.codeQuality.Create(ctx, b.Id, codeQualityDraft(b.Name, b.Description, b.Hooks, b.MaxFileKb, b.RuffToml, b.Prettierrc))
	if ref, ok := codeQualityRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, codeQualityEvent("code_quality_profile.create", p))
	return CreateCodeQualityProfile201JSONResponse(codeQualityRow(p)), nil
}

// ChangeCodeQualityProfile replaces a profile.
func (s *Server) ChangeCodeQualityProfile(ctx context.Context, request ChangeCodeQualityProfileRequestObject) (ChangeCodeQualityProfileResponseObject, error) {
	b := request.Body
	p, err := s.codeQuality.Change(ctx, request.Profile, b.Version, codeQualityDraft(b.Name, b.Description, b.Hooks, b.MaxFileKb, b.RuffToml, b.Prettierrc))
	if ref, ok := codeQualityRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, codeQualityEvent("code_quality_profile.change", p))
	return ChangeCodeQualityProfile200JSONResponse(codeQualityRow(p)), nil
}

func codeQualityDraft(name string, description *string, hooks []string, maxKB *int, ruff, prettier *string) codequality.Draft {
	d := codequality.Draft{Name: name, Hooks: hooks}
	if description != nil {
		d.Description = *description
	}
	if maxKB != nil {
		d.MaxFileKB = *maxKB
	}
	if ruff != nil {
		d.RuffTOML = *ruff
	}
	if prettier != nil {
		d.Prettierrc = *prettier
	}
	return d
}

// codeQualityEvent records a profile as it now stands (spec §12.21: profile changes are audited).
func codeQualityEvent(action string, p codequality.Profile) audit.Event {
	return audit.Event{Action: action, TargetType: "code_quality_profile", TargetID: p.ID, Outcome: audit.Success,
		Details: map[string]any{"name": p.Name, "version": p.Version, "hooks": p.Hooks, "max_file_kb": p.MaxFileKB}}
}

func codeQualityRow(p codequality.Profile) CodeQualityProfile {
	return CodeQualityProfile{Id: p.ID, Name: p.Name, Description: p.Description, Hooks: p.Hooks, MaxFileKb: p.MaxFileKB,
		RuffToml: p.RuffTOML, Prettierrc: p.Prettierrc, PreCommitConfig: codequality.PreCommitConfig(p), Version: p.Version, UpdatedAt: p.UpdatedAt}
}

func codeQualityRefusal(err error) (refused, bool) {
	var p *codequality.Problem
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

func (r refused) VisitGetCodeQualityProfileResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitCreateCodeQualityProfileResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitChangeCodeQualityProfileResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// reportWeeks is how far back the blocked-commit report goes.
const reportWeeks = 12

// GetCodeQualityReport counts blocked commits by group and week, for the
// owners the caller's igloos.read_all reaches (spec §12.21).
func (s *Server) GetCodeQualityReport(ctx context.Context, _ GetCodeQualityReportRequestObject) (GetCodeQualityReportResponseObject, error) {
	me, _ := currentSession(ctx)
	held, err := s.roles.Effective(ctx, me.UserID, me.Admin())
	if err != nil {
		return nil, err
	}
	everywhere, costCentres, scopes := held.Reach("igloos.read_all")
	groupIDs, err := s.roles.GroupsIn(ctx, scopes)
	if err != nil {
		return nil, err
	}
	since := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -7*reportWeeks)
	rows, err := s.codeQuality.Blocks(ctx, since, everywhere, costCentres, groupIDs)
	if err != nil {
		return nil, err
	}
	out := GetCodeQualityReport200JSONResponse{Since: openapi_types.Date{Time: since}, Rows: make([]CodeQualityBlockCount, len(rows))}
	for i, r := range rows {
		out.Rows[i] = CodeQualityBlockCount{GroupId: r.GroupID.Bytes, GroupName: r.GroupName, Week: openapi_types.Date{Time: r.Week.Time}, Blocks: int(r.Blocks)}
	}
	return out, nil
}
