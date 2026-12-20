package api

import (
	"context"
	"net/http"
	"path"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/packages"
)

// ListPackageProfiles lists the registry profiles (spec §9.2).
func (s *Server) ListPackageProfiles(ctx context.Context, _ ListPackageProfilesRequestObject) (ListPackageProfilesResponseObject, error) {
	all, err := s.profiles.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PackageProfile, len(all))
	for i, p := range all {
		out[i] = profileRow(p)
	}
	return ListPackageProfiles200JSONResponse{Profiles: out}, nil
}

// GetPackageProfile returns one profile.
func (s *Server) GetPackageProfile(ctx context.Context, request GetPackageProfileRequestObject) (GetPackageProfileResponseObject, error) {
	p, err := s.profiles.Get(ctx, request.Profile)
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetPackageProfile200JSONResponse(profileRow(p)), nil
}

// CreatePackageProfile adds a profile.
func (s *Server) CreatePackageProfile(ctx context.Context, request CreatePackageProfileRequestObject) (CreatePackageProfileResponseObject, error) {
	b := request.Body
	p, err := s.profiles.Create(ctx, b.Id, profileDraft(b.Name, b.Description, b.Entries, b.Options))
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, profileEvent("package_profile.create", p))
	return CreatePackageProfile201JSONResponse(profileRow(p)), nil
}

// ChangePackageProfile replaces a profile.
func (s *Server) ChangePackageProfile(ctx context.Context, request ChangePackageProfileRequestObject) (ChangePackageProfileResponseObject, error) {
	b := request.Body
	p, err := s.profiles.Change(ctx, request.Profile, b.Version, profileDraft(b.Name, b.Description, b.Entries, b.Options))
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, profileEvent("package_profile.change", p))
	return ChangePackageProfile200JSONResponse(profileRow(p)), nil
}

// DeletePackageProfile removes a profile nothing names.
func (s *Server) DeletePackageProfile(ctx context.Context, request DeletePackageProfileRequestObject) (DeletePackageProfileResponseObject, error) {
	err := s.profiles.Delete(ctx, request.Profile)
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "package_profile.delete", TargetType: "package_profile", TargetID: request.Profile, Outcome: audit.Success})
	return DeletePackageProfile204Response{}, nil
}

func profileDraft(name string, description *string, entries PackageProfileEntries, options *PackageProfileOptions) packages.ProfileDraft {
	d := packages.ProfileDraft{Name: name, Entries: entries}
	if description != nil {
		d.Description = *description
	}
	if options != nil {
		d.Options = *options
	}
	return d
}

// profileEvent records a profile as it now stands.
func profileEvent(action string, p packages.Profile) audit.Event {
	return audit.Event{Action: action, TargetType: "package_profile", TargetID: p.ID, Outcome: audit.Success,
		Details: map[string]any{"name": p.Name, "version": p.Version, "entries": p.Entries, "options": p.Options}}
}

func profileRow(p packages.Profile) PackageProfile {
	return PackageProfile{Id: p.ID, Name: p.Name, Description: p.Description, Entries: p.Entries, Options: p.Options,
		Version: p.Version, UpdatedAt: p.UpdatedAt}
}

func (r refused) VisitGetPackageProfileResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreatePackageProfileResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangePackageProfileResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDeletePackageProfileResponse(w http.ResponseWriter) error { return r.write(w) }

// GetPackageProfileFiles previews what a profile writes into an igloo,
// credential files included with their secrets masked (spec §9.3).
func (s *Server) GetPackageProfileFiles(ctx context.Context, request GetPackageProfileFilesRequestObject) (GetPackageProfileFilesResponseObject, error) {
	p, err := s.profiles.Get(ctx, request.Profile)
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	regs, err := s.registries.List(ctx)
	if err != nil {
		return nil, err
	}
	bundles, err := s.caBundles.List(ctx)
	if err != nil {
		return nil, err
	}
	out := GetPackageProfileFiles200JSONResponse{Files: []PackageFile{}}
	for _, f := range packages.Generate([]packages.Profile{p}, regs, bundles) {
		if f.Link != "" {
			// shortcut: the link shows as a sentence in the content, not a field, while one UI reads it.
			f.Content = "A link to " + f.Link + ", which holds these settings with their credentials (below).\n"
		}
		out.Files = append(out.Files, PackageFile{Path: f.Path, Content: f.Content})
	}
	for _, c := range packages.MaskedCredentials([]packages.Profile{p}, regs) {
		out.Files = append(out.Files, PackageFile{Path: path.Join(agentapi.CredsDir, c.Name), Content: c.Content})
	}
	return out, nil
}

func (r refused) VisitGetPackageProfileFilesResponse(w http.ResponseWriter) error { return r.write(w) }
