package api

import (
	"context"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
)

// "Export as YAML" (spec §13.4): one route per object type, the §28
// `GET /api/admin/{type}/{slug}/export`, since a single {type} route would
// be ambiguous beside `/api/admin/history/{kind}/{object}` (D-220).

// exportObject answers with one object's file.
func (s *Server) exportObject(ctx context.Context, kind, slug string, o configio.ObjectOptions) (exportAnswer, error) {
	session, _ := currentSession(ctx)
	var err error
	if o.Within, _, err = s.exportScope(ctx, session); err != nil {
		return exportAnswer{}, err
	}
	name, body, err := s.export.Object(ctx, kind, slug, o)
	if r, ok := exportRefusal(err); ok {
		return exportAnswer{r}, nil
	}
	if err != nil {
		return exportAnswer{}, err
	}
	s.record(ctx, audit.Event{Action: "config.export_object", Outcome: audit.Success, Details: map[string]any{
		"kind": kind, "slug": slug, "format": o.Format, "group_members": o.GroupMembers, "entitlements": o.Entitlements,
		"scoped": o.Within != nil, "sha256": hashOf(body)}})
	return exportAnswer{objectFile{format: o.Format, name: name, body: body}}, nil
}

// formatOf is the format asked for, YAML when none.
func formatOf[T ~string](f *T) string {
	if f == nil {
		return "yaml"
	}
	return string(*f)
}

// exportAnswer is a file or a refusal, for every export route.
type exportAnswer struct {
	answer interface {
		write(http.ResponseWriter) error
	}
}

// ExportSettingsCategory exports a settings category as YAML.
func (s *Server) ExportSettingsCategory(ctx context.Context, r ExportSettingsCategoryRequestObject) (ExportSettingsCategoryResponseObject, error) {
	return s.exportObject(ctx, "settings", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportSettingsCategoryResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportPolicy exports a policy as YAML.
func (s *Server) ExportPolicy(ctx context.Context, r ExportPolicyRequestObject) (ExportPolicyResponseObject, error) {
	return s.exportObject(ctx, "policies", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format), PolicyVersions: r.Params.PolicyVersions != nil && *r.Params.PolicyVersions == ExportPolicyParamsPolicyVersionsAll})
}

func (a exportAnswer) VisitExportPolicyResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportGroup exports a group as YAML.
func (s *Server) ExportGroup(ctx context.Context, r ExportGroupRequestObject) (ExportGroupResponseObject, error) {
	return s.exportObject(ctx, "groups", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format), GroupMembers: deref(r.Params.GroupMembers), Entitlements: deref(r.Params.Entitlements)})
}

func (a exportAnswer) VisitExportGroupResponse(w http.ResponseWriter) error { return a.answer.write(w) }

// ExportRole exports a role as YAML.
func (s *Server) ExportRole(ctx context.Context, r ExportRoleRequestObject) (ExportRoleResponseObject, error) {
	return s.exportObject(ctx, "roles", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportRoleResponse(w http.ResponseWriter) error { return a.answer.write(w) }

// ExportRoleAssignments exports a role's assignments as YAML.
func (s *Server) ExportRoleAssignments(ctx context.Context, r ExportRoleAssignmentsRequestObject) (ExportRoleAssignmentsResponseObject, error) {
	return s.exportObject(ctx, "role_assignments", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportRoleAssignmentsResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportEgressSet exports an egress set as YAML.
func (s *Server) ExportEgressSet(ctx context.Context, r ExportEgressSetRequestObject) (ExportEgressSetResponseObject, error) {
	return s.exportObject(ctx, "egress_sets", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportEgressSetResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportDataSource exports a data source as YAML.
func (s *Server) ExportDataSource(ctx context.Context, r ExportDataSourceRequestObject) (ExportDataSourceResponseObject, error) {
	return s.exportObject(ctx, "data_sources", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportDataSourceResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportPackageRegistry exports a package registry as YAML.
func (s *Server) ExportPackageRegistry(ctx context.Context, r ExportPackageRegistryRequestObject) (ExportPackageRegistryResponseObject, error) {
	return s.exportObject(ctx, "package_registries", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportPackageRegistryResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportPackageProfile exports a registry profile as YAML.
func (s *Server) ExportPackageProfile(ctx context.Context, r ExportPackageProfileRequestObject) (ExportPackageProfileResponseObject, error) {
	return s.exportObject(ctx, "package_profiles", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportPackageProfileResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportCodeQualityProfile exports a code-quality profile as YAML.
func (s *Server) ExportCodeQualityProfile(ctx context.Context, r ExportCodeQualityProfileRequestObject) (ExportCodeQualityProfileResponseObject, error) {
	return s.exportObject(ctx, "code_quality_profiles", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportCodeQualityProfileResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportAIProvider exports an AI provider as YAML.
func (s *Server) ExportAIProvider(ctx context.Context, r ExportAIProviderRequestObject) (ExportAIProviderResponseObject, error) {
	return s.exportObject(ctx, "ai_providers", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportAIProviderResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportCABundle exports a CA bundle as YAML.
func (s *Server) ExportCABundle(ctx context.Context, r ExportCABundleRequestObject) (ExportCABundleResponseObject, error) {
	return s.exportObject(ctx, "ca_bundles", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportCABundleResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportCatalogSecret exports a secrets catalogue entry as YAML.
func (s *Server) ExportCatalogSecret(ctx context.Context, r ExportCatalogSecretRequestObject) (ExportCatalogSecretResponseObject, error) {
	return s.exportObject(ctx, "secrets", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportCatalogSecretResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportTemplate exports a template's metadata as YAML.
func (s *Server) ExportTemplate(ctx context.Context, r ExportTemplateRequestObject) (ExportTemplateResponseObject, error) {
	return s.exportObject(ctx, "templates", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportTemplateResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportAccessReview exports an access review definition as YAML.
func (s *Server) ExportAccessReview(ctx context.Context, r ExportAccessReviewRequestObject) (ExportAccessReviewResponseObject, error) {
	return s.exportObject(ctx, "access_reviews", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportAccessReviewResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportNamingRule exports a naming rule as YAML.
func (s *Server) ExportNamingRule(ctx context.Context, r ExportNamingRuleRequestObject) (ExportNamingRuleResponseObject, error) {
	return s.exportObject(ctx, "naming_rules", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportNamingRuleResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportBranchProtectionProfile exports a branch protection profile as YAML.
func (s *Server) ExportBranchProtectionProfile(ctx context.Context, r ExportBranchProtectionProfileRequestObject) (ExportBranchProtectionProfileResponseObject, error) {
	return s.exportObject(ctx, "branch_protection_profiles", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportBranchProtectionProfileResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportRepoLocation exports a repository location as YAML.
func (s *Server) ExportRepoLocation(ctx context.Context, r ExportRepoLocationRequestObject) (ExportRepoLocationResponseObject, error) {
	return s.exportObject(ctx, "repo_locations", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportRepoLocationResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportRepoTemplate exports a repository template as YAML.
func (s *Server) ExportRepoTemplate(ctx context.Context, r ExportRepoTemplateRequestObject) (ExportRepoTemplateResponseObject, error) {
	return s.exportObject(ctx, "repo_templates", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportRepoTemplateResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportTutorial exports a custom tutorial as YAML.
func (s *Server) ExportTutorial(ctx context.Context, r ExportTutorialRequestObject) (ExportTutorialResponseObject, error) {
	return s.exportObject(ctx, "tutorials", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportTutorialResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportPendingUser exports an invitation as YAML.
func (s *Server) ExportPendingUser(ctx context.Context, r ExportPendingUserRequestObject) (ExportPendingUserResponseObject, error) {
	return s.exportObject(ctx, "pending_users", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportPendingUserResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}
