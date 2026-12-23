package api

import (
	"context"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/source"
)

func protectionFrom(id string, d BranchProtectionProfileDraft) projects.Protection {
	return projects.Protection{ID: id, Name: d.Name, Description: deref(d.Description), RequirePullRequests: d.RequirePullRequests,
		MinReviewers: d.MinReviewers, BlockForcePush: d.BlockForcePush, RequiredChecks: deref(d.RequiredChecks)}
}

func protectionRow(p projects.Protection) BranchProtectionProfile {
	return BranchProtectionProfile{Id: p.ID, Name: p.Name, Description: &p.Description, RequirePullRequests: p.RequirePullRequests,
		MinReviewers: p.MinReviewers, BlockForcePush: p.BlockForcePush, RequiredChecks: &p.RequiredChecks,
		Version: p.Version, UpdatedAt: p.UpdatedAt}
}

func protectionEvent(action string, p projects.Protection) audit.Event {
	return audit.Event{Action: action, TargetType: "branch_protection_profile", TargetID: p.ID, Outcome: audit.Success,
		Details: map[string]any{"name": p.Name, "version": p.Version, "require_pull_requests": p.RequirePullRequests,
			"min_reviewers": p.MinReviewers, "block_force_push": p.BlockForcePush, "required_checks": p.RequiredChecks}}
}

// ListBranchProtectionProfiles lists what new repositories' default
// branches can ask for, and where Iglu has an identity to do it with
// (spec §10.1).
func (s *Server) ListBranchProtectionProfiles(ctx context.Context, _ ListBranchProtectionProfilesRequestObject) (ListBranchProtectionProfilesResponseObject, error) {
	all, err := s.protections.List(ctx)
	if err != nil {
		return nil, err
	}
	out := ListBranchProtectionProfiles200JSONResponse{Profiles: make([]BranchProtectionProfile, len(all))}
	for i, p := range all {
		out.Profiles[i] = protectionRow(p)
	}
	if s.branchGuard != nil {
		if p := s.branchGuard.Providers[source.GitHub]; p != nil {
			out.Identities.Github = p.SetUp(ctx)
		}
		if p := s.branchGuard.Providers[source.AzureDevOps]; p != nil {
			out.Identities.AzureDevops = p.SetUp(ctx)
		}
	}
	return out, nil
}

// GetBranchProtectionProfile returns one profile.
func (s *Server) GetBranchProtectionProfile(ctx context.Context, request GetBranchProtectionProfileRequestObject) (GetBranchProtectionProfileResponseObject, error) {
	p, err := s.protections.Get(ctx, request.Profile)
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetBranchProtectionProfile200JSONResponse(protectionRow(p)), nil
}

// CreateBranchProtectionProfile adds a profile.
func (s *Server) CreateBranchProtectionProfile(ctx context.Context, request CreateBranchProtectionProfileRequestObject) (CreateBranchProtectionProfileResponseObject, error) {
	d, err := reread[BranchProtectionProfileDraft](request.Body)
	if err != nil {
		return nil, err
	}
	p, err := s.protections.Create(ctx, protectionFrom(request.Body.Id, d))
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, protectionEvent("branch_protection_profile.create", p))
	return CreateBranchProtectionProfile201JSONResponse(protectionRow(p)), nil
}

// ChangeBranchProtectionProfile replaces a profile. Repositories already
// protected keep the rules they got.
func (s *Server) ChangeBranchProtectionProfile(ctx context.Context, request ChangeBranchProtectionProfileRequestObject) (ChangeBranchProtectionProfileResponseObject, error) {
	d, err := reread[BranchProtectionProfileDraft](request.Body)
	if err != nil {
		return nil, err
	}
	p, err := s.protections.Change(ctx, protectionFrom(request.Profile, d), request.Body.Version)
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, protectionEvent("branch_protection_profile.change", p))
	return ChangeBranchProtectionProfile200JSONResponse(protectionRow(p)), nil
}

// DeleteBranchProtectionProfile removes a profile no location names.
func (s *Server) DeleteBranchProtectionProfile(ctx context.Context, request DeleteBranchProtectionProfileRequestObject) (DeleteBranchProtectionProfileResponseObject, error) {
	err := s.protections.Delete(ctx, request.Profile)
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "branch_protection_profile.delete", TargetType: "branch_protection_profile", TargetID: request.Profile, Outcome: audit.Success})
	return DeleteBranchProtectionProfile204Response{}, nil
}

func (r refused) VisitGetBranchProtectionProfileResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitCreateBranchProtectionProfileResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitChangeBranchProtectionProfileResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitDeleteBranchProtectionProfileResponse(w http.ResponseWriter) error {
	return r.write(w)
}
