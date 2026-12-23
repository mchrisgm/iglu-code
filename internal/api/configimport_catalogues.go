package api

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/accessreviews"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/overrides"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/quotas"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// catalogueRoutes are where each catalogue kind is created and changed, and
// how to read an entry's version, which a change must name.
type catalogueRoute struct {
	folder, create, change string
	version                func(im *importer, id string) (int, error)
	key                    string // the body's id field, "id" when empty
	// changeMethod is the change's HTTP method, PUT when empty.
	changeMethod string
}

var catalogueRoutes = map[string]catalogueRoute{
	"ca_bundles": {"ca-bundles", "CreateCABundle", "ChangeCABundle", func(im *importer, id string) (int, error) {
		b, err := im.s.caBundles.Get(im.ctx, id)
		return b.Version, err
	}, "", ""},
	"package_registries": {"package-registries", "CreatePackageRegistry", "ChangePackageRegistry", func(im *importer, id string) (int, error) {
		r, err := im.s.registries.Get(im.ctx, id)
		return r.Version, err
	}, "", ""},
	"package_profiles": {"package-profiles", "CreatePackageProfile", "ChangePackageProfile", func(im *importer, id string) (int, error) {
		p, err := im.s.profiles.Get(im.ctx, id)
		return p.Version, err
	}, "", ""},
	"code_quality_profiles": {"code-quality-profiles", "CreateCodeQualityProfile", "ChangeCodeQualityProfile", func(im *importer, id string) (int, error) {
		p, err := im.s.codeQuality.Get(im.ctx, id)
		return p.Version, err
	}, "", http.MethodPatch},
	"naming_rules": {"naming-rules", "CreateNamingRule", "ChangeNamingRule", func(im *importer, id string) (int, error) {
		r, err := im.s.namingRules.Get(im.ctx, id)
		return r.Version, err
	}, "", ""},
	"branch_protection_profiles": {"branch-protection-profiles", "CreateBranchProtectionProfile", "ChangeBranchProtectionProfile", func(im *importer, id string) (int, error) {
		p, err := im.s.protections.Get(im.ctx, id)
		return p.Version, err
	}, "", ""},
	"repo_locations": {"repo-locations", "CreateRepoLocation", "ChangeRepoLocation", func(im *importer, id string) (int, error) {
		l, err := im.s.repoLocations.Get(im.ctx, id)
		return l.Version, err
	}, "", ""},
	"repo_templates": {"repo-templates", "CreateRepoTemplate", "ChangeRepoTemplate", func(im *importer, id string) (int, error) {
		t, err := im.s.repoTemplates.Get(im.ctx, id)
		return t.Version, err
	}, "", ""},
	"ai_providers": {"ai-providers", "CreateAIProvider", "ChangeAIProvider", func(im *importer, id string) (int, error) {
		p, err := im.s.aiProviders.Get(im.ctx, id)
		return p.Version, err
	}, "", http.MethodPatch},
	"dlp_patterns": {"dlp-patterns", "CreateDLPPattern", "ChangeDLPPattern", func(im *importer, id string) (int, error) {
		p, err := im.s.dlpPatterns.Get(im.ctx, id)
		return p.Version, err
	}, "", http.MethodPatch},
	"anomaly_rules": {"anomaly-rules", "CreateAnomalyRule", "ChangeAnomalyRule", func(im *importer, id string) (int, error) {
		r, err := im.s.alerts.Rule(im.ctx, id)
		return r.Version, err
	}, "", ""},
	"egress_sets": {"egress-sets", "CreateEgressSet", "ChangeEgressSet", func(im *importer, id string) (int, error) {
		e, err := im.s.egressSets.Get(im.ctx, id)
		return e.Version, err
	}, "", ""},
	"secrets": {"secrets", "CreateCatalogSecret", "ChangeCatalogSecret", func(im *importer, id string) (int, error) {
		c, err := im.s.secretsCatalog.Get(im.ctx, id)
		return c.Version, err
	}, "", ""},
	"data_sources": {"data-sources", "CreateDataSource", "ChangeDataSource", func(im *importer, slug string) (int, error) {
		d, err := im.s.dataSources.Get(im.ctx, slug)
		return d.Version, err
	}, "slug", ""},
	"ticket_integrations": {"integrations/ticketing", "CreateTicketConnection", "ChangeTicketConnection", func(im *importer, id string) (int, error) {
		c, err := im.s.tickets.Connection(im.ctx, id)
		return c.Version, err
	}, "", http.MethodPatch},
}

// catalogueID follows an entry kept beside Iglu's under a new id.
func (im *importer) catalogueID(kind, id string) string {
	if to, ok := im.renamed[kind][id]; ok {
		return to
	}
	return id
}

// catalogueBody is a create request for one catalogue file, in Iglu's terms.
func (im *importer) catalogueBody(o configio.Object) any {
	switch f := o.Value.(type) {
	case *configio.CABundleFile:
		return CreateCABundleJSONRequestBody{Id: f.ID, Name: f.Name, Notes: &f.Notes, Pem: f.PEM}
	case *configio.RegistryFile:
		auth := PackageRegistryAuth(f.Auth)
		b := CreatePackageRegistryJSONRequestBody{Id: f.ID, Name: f.Name, Ecosystem: PackageEcosystem(f.Ecosystem), Url: f.URL, Auth: &auth,
			SecretName: &f.SecretName, TrustedHost: &f.TrustedHost, PublicUpstream: &f.Public, Enabled: &f.Enabled, Notes: &f.Notes}
		if f.CABundle != "" {
			bundle := im.catalogueID("ca_bundles", f.CABundle)
			b.CaBundle = &bundle
		}
		return b
	case *configio.ProfileFile:
		// shortcut: npm scope options still name the original registries, not a
		// kept copy; remap them if keep-both copies must work unedited.
		entries := PackageProfileEntries{}
		for eco, ids := range f.Entries {
			for _, id := range ids {
				entries[eco] = append(entries[eco], im.catalogueID("package_registries", id))
			}
		}
		b := CreatePackageProfileJSONRequestBody{Id: f.ID, Name: f.Name, Description: &f.Description, Entries: entries}
		if len(f.Options) > 0 {
			options := PackageProfileOptions(f.Options)
			b.Options = &options
		}
		return b
	case *configio.CodeQualityFile:
		return CreateCodeQualityProfileJSONRequestBody{Id: f.ID, Name: f.Name, Description: &f.Description, Hooks: f.Hooks,
			MaxFileKb: &f.MaxFileKB, RuffToml: &f.RuffTOML, Prettierrc: &f.Prettierrc}
	case *configio.AIProviderFile:
		return CreateAIProviderJSONRequestBody{Id: f.ID, Name: f.Name, Description: &f.Description, EgressDomains: f.EgressDomains,
			ExtensionIds: &f.ExtensionIDs, ViaGateway: f.ViaGateway, DataTermsUrl: &f.DataTermsURL, Enabled: f.Enabled}
	case *configio.DLPPatternFile:
		return CreateDLPPatternJSONRequestBody{Id: f.ID, Name: f.Name, Description: &f.Description, Regex: f.Regex}
	case *configio.AnomalyRuleFile:
		// A group with no match here stays as written, so the rule is refused:
		// without it the rule would be about other people than it was.
		groups := func(slugs []string) []string {
			ids := make([]string, len(slugs))
			for i, slug := range slugs {
				ids[i] = cmpOr(im.id("groups", slug), slug)
			}
			return ids
		}
		return map[string]any{"id": f.ID, "name": f.Name, "description": f.Description, "signal": f.Signal, "condition": f.Condition, "window_minutes": f.WindowMinutes,
			"threshold": f.Threshold, "severity": f.Severity, "scope_groups": groups(f.Scope), "exempt_groups": groups(f.Exempt), "actions": f.Actions,
			"cooldown_minutes": f.CooldownMinutes, "enabled": f.Enabled}
	case *configio.EgressSetFile:
		b := CreateEgressSetJSONRequestBody{Id: f.ID, Name: f.Name, Description: &f.Description, Domains: f.Domains,
			Owner: mustUUID(im.owners([]string{f.Owner})[0])}
		if due, err := time.Parse(time.DateOnly, f.ReviewDue); err == nil {
			b.ReviewDue = openapi_types.Date{Time: due}
		}
		return b
	case *configio.DataSourceFile:
		config := maps.Clone(f.Config)
		if b, _ := config["ca_bundle"].(string); b != "" {
			config["ca_bundle"] = im.catalogueID("ca_bundles", b)
		}
		b := map[string]any{"slug": f.Slug, "name": f.Name, "description": f.Description, "type": f.Type, "environment": f.Environment,
			"classification": f.Classification, "owners": im.owners(f.Owners), "config": config, "auth_modes": f.AuthModes,
			"secrets": map[string]string{"read": f.Secrets.Read, "read_write": f.Secrets.ReadWrite}, "discoverable": f.Discoverable,
			"barrier_side": f.BarrierSide, "tags": f.Tags, "docs_url": f.DocsURL, "owner_can_grant": f.OwnerCanGrant, "enabled": f.Enabled}
		if f.BarrierSide != "" {
			// One with no group here stays as written, so the catalogue refuses
			// it rather than bringing the source in with no side.
			b["barrier_side"] = cmpOr(im.id("groups", f.BarrierSide), f.BarrierSide)
		}
		if f.Steward != "" {
			b["steward"] = im.id("groups", f.Steward)
		}
		if due, err := time.Parse(time.DateOnly, f.ReviewDue); err == nil {
			b["review_due"] = due
		}
		return b
	case *configio.RepoLocationFile:
		b := *f
		b.ProtectionID = im.catalogueID("branch_protection_profiles", f.ProtectionID)
		return &b
	case *configio.NamingRuleFile, *configio.ProtectionFile, *configio.RepoTemplateFile, *configio.TicketIntegrationFile:
		// Named as the create bodies; see configio.
		return f
	case *configio.SecretFile:
		classification := SecretClassification(f.Classification)
		b := CreateCatalogSecretJSONRequestBody{Id: f.ID, Name: f.Name, Description: &f.Description, KeyvaultSecretName: f.VaultName,
			EnvVar: f.EnvVar, Classification: &classification}
		if id, ok := im.person(f.Owner); ok {
			b.Owner = &id
		}
		return b
	}
	return nil
}

// catalogues applies one catalogue kind's files. Entries are named by id,
// so a copy kept beside Iglu's gets "-imported" on its id and
// " (imported)" on its name.
func (im *importer) catalogues(kind string) func([]configio.Object) error {
	route := catalogueRoutes[kind]
	return func(objects []configio.Object) error {
		for _, o := range objects {
			action := im.decide(o.Path)
			if action == "" {
				continue
			}
			raw, err := json.Marshal(im.catalogueBody(o))
			if err != nil {
				return err
			}
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				return err
			}
			key := route.key
			if key == "" {
				key = "id"
			}
			id, _ := body[key].(string)
			switch action {
			case ImportResultAppliedActionUpdate:
				v, err := route.version(im, id)
				if err != nil {
					return err
				}
				delete(body, key)
				body["version"] = v
				method := route.changeMethod
				if method == "" {
					method = http.MethodPut
				}
				if _, err := im.call(o.Path, route.change, method, "/api/admin/"+route.folder+"/"+id, body); err != nil {
					return err
				}
			default:
				if action == ImportResultAppliedActionKeepBoth {
					if im.renamed[kind] == nil {
						im.renamed[kind] = map[string]string{}
					}
					im.renamed[kind][id] = id + "-imported"
					body[key], body["name"] = id+"-imported", body["name"].(string)+" (imported)"
				}
				if _, err := im.call(o.Path, route.create, http.MethodPost, "/api/admin/"+route.folder, body); err != nil {
					return err
				}
			}
			im.note(o.Path, action)
		}
		return nil
	}
}

// templates sets the status of each template version this Iglu has built;
// a template is a built image, so an import neither creates nor copies one,
// and a version built only elsewhere is passed over (validation warns).
func (im *importer) templates(objects []configio.Object) error {
	var have map[string]string // template + "\x00" + version → status
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		if im.s.igloos == nil {
			im.note(o.Path, ImportResultAppliedActionSkip)
			continue
		}
		if have == nil {
			all, err := im.s.igloos.TemplateVersions(im.ctx)
			if err != nil {
				return err
			}
			have = map[string]string{}
			for _, t := range all {
				if t.Scope != "team" { // a team's own, which no bundle carries
					have[t.ID+"\x00"+t.Version] = t.Status
				}
			}
		}
		f := o.Value.(*configio.TemplateFile)
		changed := false
		for _, v := range f.Versions {
			status, ok := have[f.ID+"\x00"+v.Version]
			if !ok || status == v.Status {
				continue
			}
			target := "/api/admin/templates/" + url.PathEscape(f.ID) + "/versions/" + url.PathEscape(v.Version) + "/status"
			if _, err := im.call(o.Path, "SetTemplateStatus", http.MethodPut, target, SetTemplateStatusJSONRequestBody{Status: TemplateStatus(v.Status)}); err != nil {
				return err
			}
			changed = true
		}
		if !changed {
			im.note(o.Path, ImportResultAppliedActionSkip)
			continue
		}
		im.note(o.Path, ImportResultAppliedActionUpdate)
	}
	return nil
}

// runtimes adds the catalogue versions Iglu lacks, unpublished and without
// their artifacts; a version already here keeps what it has (spec §13.4).
func (im *importer) runtimes(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		if im.s.runtimes == nil {
			im.note(o.Path, ImportResultAppliedActionSkip)
			continue
		}
		f := o.Value.(*configio.RuntimesFile)
		have, err := im.s.runtimes.List(im.ctx)
		if err != nil {
			return err
		}
		added := false
		for _, v := range f.Versions {
			if slices.ContainsFunc(have, func(r runtimes.Runtime) bool { return r.Lang == f.Lang && r.Version == v.Version }) {
				continue
			}
			body := AddRuntimeMetadataJSONRequestBody{Lang: f.Lang, Version: v.Version, Sha256: v.Sha256}
			if v.Notes != "" {
				body.Notes = &v.Notes
			}
			if v.EOLDate != "" {
				at, err := time.Parse(time.DateOnly, v.EOLDate)
				if err != nil {
					return &stepRefused{o.Path, "Version " + v.Version + " has an end-of-life date that is not YYYY-MM-DD."}
				}
				body.EolDate = &openapi_types.Date{Time: at}
			}
			if _, err := im.call(o.Path, "AddRuntimeMetadata", http.MethodPost, "/api/admin/runtimes", body); err != nil {
				return err
			}
			added = true
		}
		if !added {
			im.note(o.Path, ImportResultAppliedActionSkip)
			continue
		}
		im.note(o.Path, ImportResultAppliedActionCreate)
	}
	return nil
}

// accessReviews creates the review definitions Iglu lacks. A review is a
// record once created: Iglu has no route to change or delete one, so an
// import passes over a review it already holds.
func (im *importer) accessReviews(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		if action == ImportResultAppliedActionUpdate {
			im.note(o.Path, ImportResultAppliedActionSkip)
			continue
		}
		f := o.Value.(*configio.AccessReviewFile)
		// Its removals would leave under a week to answer, so it cannot be
		// started again; the rest of the bundle still imports.
		if f.AutoAction == "remove" && accessreviews.TooSoonToRemove(f.StartAt, f.DueAt, time.Now()) {
			im.note(o.Path, ImportResultAppliedActionSkip)
			continue
		}
		draft := AccessReviewDraft{Name: f.Name, ReviewerRule: AccessReviewDraftReviewerRule(f.ReviewerRule), Cadence: AccessReviewDraftCadence(f.Cadence),
			StartAt: f.StartAt, DueAt: f.DueAt, AutoActionOnNoResponse: AccessReviewDraftAutoActionOnNoResponse(f.AutoAction)}
		if action == ImportResultAppliedActionKeepBoth {
			draft.Name += " (imported)"
		}
		if len(f.Groups) > 0 {
			var groups []string
			for _, g := range f.Groups {
				groups = append(groups, im.id("groups", g))
			}
			draft.GroupIds = uuidsOf(groups)
		}
		var reviewers []string
		for _, upn := range f.Reviewers {
			if id, ok := im.person(upn); ok {
				reviewers = append(reviewers, id)
			}
		}
		if len(reviewers) > 0 {
			draft.ReviewerIds = uuidsOf(reviewers)
		}
		if _, err := im.call(o.Path, "CreateAccessReview", http.MethodPost, "/api/admin/access-reviews", draft); err != nil {
			return err
		}
		im.note(o.Path, action)
	}
	return nil
}

// trimmed is s cut to n runes.
func trimmed(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// igloos keeps each igloo configuration as a saved definition for its
// owner (spec §13.4): an import builds nothing and never touches an igloo,
// so an igloo Iglu already has is left as it is. Overwrite replaces a saved
// definition of the same name; keep both saves "<name>-imported".
func (im *importer) igloos(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		f := o.Value.(*configio.IglooFile)
		owner, ok := im.person(f.Owner)
		if !ok || im.s.igloos == nil {
			im.note(o.Path, ImportResultAppliedActionSkip) // its owner was left out
			continue
		}
		settings, err := f.SavedSettings()
		if err != nil {
			return err
		}
		d := igloos.Definition{Owner: owner, Name: f.Name, Description: f.Description, Template: f.Template, Settings: settings,
			Data: definitionData(f), Sites: definitionSites(f), Jobs: f.Jobs}
		if action == ImportResultAppliedActionKeepBoth {
			d.Name = strings.TrimRight(trimmed(f.Name, 64-len("-imported")), "-") + "-imported"
		}
		if _, err := im.s.igloos.SaveDefinition(im.ctx, im.rp.session.UserID, d); err != nil {
			var no *igloos.Refusal
			if errors.As(err, &no) {
				return &stepRefused{o.Path, no.Message}
			}
			return err
		}
		im.note(o.Path, action)
	}
	return nil
}

// presets saves each preset for its owner, replacing one of the same name;
// keep both saves "<name> (imported)". Presets are checked again when used.
func (im *importer) presets(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		f := o.Value.(*configio.PresetFile)
		owner, ok := im.person(f.Owner)
		if !ok || im.s.igloos == nil {
			im.note(o.Path, ImportResultAppliedActionSkip)
			continue
		}
		settings, err := f.SavedSettings()
		if err != nil {
			return err
		}
		p := igloos.Preset{Name: f.Name, Template: f.Template, Settings: settings}
		if action == ImportResultAppliedActionKeepBoth {
			p.Name = trimmed(f.Name, 60-len(" (imported)")) + " (imported)"
		}
		if _, err := im.s.igloos.SavePreset(im.ctx, owner, p); err != nil {
			var no *igloos.Refusal
			if errors.As(err, &no) {
				return &stepRefused{o.Path, no.Message}
			}
			return err
		}
		im.note(o.Path, action)
	}
	return nil
}

// pendingUsers sets up the bundle's invitations through the invitation
// routes, so every check, the directory lookup and change approval apply
// (spec §4.2, §13.4). One already open for the email is changed; keep both
// has nothing to keep beside it, since an email has one open invitation.
func (im *importer) pendingUsers(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		f := o.Value.(*configio.PendingFile)
		d := PendingUserDraft{Email: f.Email, GithubLogin: &f.GitHubLogin, WelcomeNote: &f.WelcomeNote, Note: &f.Note, ExpiresAt: f.ExpiresAt}
		if f.Persona != "" {
			persona := PendingUserDraftPersona(f.Persona)
			d.Persona = &persona
		}
		if f.ActiveFrom != "" {
			day, err := time.Parse(time.DateOnly, f.ActiveFrom)
			if err != nil {
				return &stepRefused{o.Path, "active_from is not a date (YYYY-MM-DD)."}
			}
			d.ActiveFrom = &openapi_types.Date{Time: day}
		}
		groups := []PendingMembership{}
		for _, g := range f.Groups {
			if id := im.id("groups", g.Group); id != "" {
				groups = append(groups, PendingMembership{GroupId: uuidOf(id), ExpiresAt: g.ExpiresAt})
			}
		}
		roles := []PendingRole{}
		for _, r := range f.Roles {
			role := im.id("roles", r.Role)
			if role == "" {
				continue
			}
			scope := AssignmentScope{Type: AssignmentScopeType(r.Scope.Type)}
			var scoped []string
			for _, g := range r.Scope.Groups {
				scoped = append(scoped, im.id("groups", g))
			}
			if len(scoped) > 0 {
				scope.GroupIds = uuidsOf(scoped)
			}
			if len(r.Scope.CostCentres) > 0 {
				scope.Values = &r.Scope.CostCentres
			}
			if r.Scope.IncludeDescendants {
				scope.IncludeDescendants = &r.Scope.IncludeDescendants
			}
			roles = append(roles, PendingRole{RoleId: uuidOf(role), Scope: scope})
		}
		d.Groups, d.Roles = &groups, &roles
		open, ok, err := im.s.pending.OpenFor(im.ctx, f.Email)
		if err != nil {
			return err
		}
		if ok {
			body := map[string]any{"version": open.Version}
			raw, _ := json.Marshal(d) // our own type
			_ = json.Unmarshal(raw, &body)
			body["version"] = open.Version
			if _, err := im.call(o.Path, "ChangePendingUser", http.MethodPatch, "/api/admin/pending-users/"+open.ID, body); err != nil {
				return err
			}
			im.note(o.Path, ImportResultAppliedActionUpdate)
			continue
		}
		if _, err := im.call(o.Path, "CreatePendingUser", http.MethodPost, "/api/admin/pending-users", d); err != nil {
			return err
		}
		im.note(o.Path, ImportResultAppliedActionCreate)
	}
	return nil
}

// projects restores project records (spec §13.4). No route makes a project
// for another person, so this writes them directly, inside an approved import.
func (im *importer) projects(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		f := o.Value.(*configio.ProjectFile)
		owner, ok := im.person(f.Owner)
		if !ok {
			im.note(o.Path, ImportResultAppliedActionSkip)
			continue
		}
		r := projects.Record{Slug: f.Slug, OwnerID: owner, Draft: projects.Draft{Name: f.Name, Description: f.Description, GroupID: im.id("groups", f.Group)}}
		for _, upn := range f.Collaborators {
			id, ok := im.person(upn)
			if !ok {
				continue
			}
			if im.s.barriers != nil {
				stop, err := im.s.barriers.Check(im.ctx, owner, id)
				if err != nil {
					return err
				}
				if stop != nil {
					return &stepRefused{o.Path, "An information barrier (" + stop.Name + ") keeps " + upn + " from the project."}
				}
			}
			r.Members = append(r.Members, id)
		}
		for _, x := range f.Repos {
			r.Repos = append(r.Repos, projects.Repo{Provider: x.Provider, FullName: x.FullName, WebURL: x.WebURL, CloneURL: x.CloneURL, Created: x.Created})
		}
		id, err := im.s.projects.Restore(im.ctx, r, action == ImportResultAppliedActionKeepBoth, im.rp.session.UserID)
		var p *projects.Problem
		if errors.As(err, &p) {
			return &stepRefused{o.Path, p.Message}
		}
		if err != nil {
			return err
		}
		im.s.record(im.ctx, audit.Event{Action: "project.import", TargetType: "project", TargetID: id, Outcome: audit.Success,
			Details: map[string]any{"name": f.Name, "owner": f.Owner}})
		im.note(o.Path, action)
	}
	return nil
}

// ticketMappings writes what each kind of request becomes through their route.
// A kind has one mapping, so there is none to keep beside it.
func (im *importer) ticketMappings(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		f := o.Value.(*configio.TicketMappingFile)
		m, err := im.s.tickets.Mapping(im.ctx, f.Kind)
		if p := (*ticketing.Problem)(nil); errors.As(err, &p) {
			return &stepRefused{o.Path, p.Message}
		}
		if err != nil {
			return err
		}
		if m.Version > 0 {
			action = ImportResultAppliedActionUpdate
		}
		body := PutTicketMappingJSONRequestBody{CreateTicket: f.CreateTicket, Connection: im.catalogueID("ticket_integrations", f.Connection), Target: f.Target,
			Category: &f.Category, Fields: f.Fields, ApprovalSource: PutTicketMappingJSONBodyApprovalSource(f.ApprovalSource), StateField: &f.StateField,
			ApprovedStates: &f.ApprovedStates, RejectedStates: &f.RejectedStates, ClosedState: &f.ClosedState, CloseFields: &f.CloseFields, Version: m.Version}
		if _, err := im.call(o.Path, "PutTicketMapping", http.MethodPut, "/api/admin/integrations/ticketing/mappings/"+url.PathEscape(f.Kind), body); err != nil {
			return err
		}
		im.note(o.Path, action)
	}
	return nil
}

// statusOverrides sets the status page's overrides through their route. One
// whose end has passed is left out.
func (im *importer) statusOverrides(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		f := o.Value.(*configio.StatusFile)
		if f.ExpiresAt != nil && !f.ExpiresAt.After(time.Now()) {
			im.note(o.Path, ImportResultAppliedActionSkip)
			continue
		}
		if action == ImportResultAppliedActionKeepBoth {
			action = ImportResultAppliedActionUpdate // a component has one state
		}
		body := SetStatusOverrideJSONRequestBody{State: StatusState(f.State), Message: &f.Message, ExpiresAt: f.ExpiresAt}
		if _, err := im.call(o.Path, "SetStatusOverride", http.MethodPut, "/api/admin/status/components/"+url.PathEscape(f.Component)+"/override", body); err != nil {
			return err
		}
		im.note(o.Path, action)
	}
	return nil
}

// starterPacks stores the uploaded starters' archives, before the templates
// that name them, each checked as an upload is.
func (im *importer) starterPacks(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		ref := path.Base(o.Path)
		archive, err := o.Value.(*configio.StarterPackFile).Archive(ref)
		if err != nil {
			return &stepRefused{o.Path, err.Error()}
		}
		if im.s.repoTemplates.Archives == nil {
			return &stepRefused{o.Path, "Uploaded starters are not available."}
		}
		got, err := im.s.repoTemplates.Archives.Save(im.ctx, archive, im.rp.session.UserID)
		var p *projects.Problem
		if errors.As(err, &p) {
			return &stepRefused{o.Path, p.Message}
		}
		if err != nil {
			return err
		}
		im.s.record(im.ctx, audit.Event{Action: "repo_template.archive_upload", Outcome: audit.Success,
			Details: map[string]any{"ref": got.Ref, "bytes": got.Bytes, "files": got.Files}})
		im.note(o.Path, action)
	}
	return nil
}

// groupQuotas sets a group's pooled quotas as its file has them. A file
// from before they travelled, or a merge that brings none, leaves them.
func (im *importer) groupQuotas(path, id string, f *configio.GroupFile, replace bool) error {
	if f.Quotas == nil || im.s.quotas == nil {
		return nil
	}
	now, err := im.s.quotas.Get(im.ctx, id)
	if err != nil {
		return err
	}
	want := quotas.Limits(*f.Quotas)
	if reflect.DeepEqual(now.Limits, want) || (!replace && reflect.DeepEqual(want, quotas.Limits{})) {
		return nil
	}
	_, err = im.call(path, "PutGroupQuotas", http.MethodPut, "/api/admin/groups/"+id+"/quotas", PutGroupQuotasJSONBody{
		RunningCores: want.RunningCores, RunningMemoryGb: want.RunningMemoryGB, RunningIgloos: want.RunningIgloos,
		TotalDiskGb: want.TotalDiskGB, Gpus: want.GPUs, TeamTemplates: want.TeamTemplates, Sites: want.Sites, Version: now.Version})
	return err
}

// barriers creates each barrier, or changes the one of the same name.
func (im *importer) barriers(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		if im.s.barriers == nil {
			return &stepRefused{o.Path, "Information barriers are not available."}
		}
		f := o.Value.(*configio.BarrierFile)
		owner, ok := im.person(f.Owner)
		if !ok {
			owner = im.rp.session.UserID // a barrier needs someone to decide its crossings
		}
		sides := func(slugs []string) []openapi_types.UUID {
			var ids []string
			for _, slug := range slugs {
				if id := im.id("groups", slug); id != "" {
					ids = append(ids, id)
				}
			}
			return *uuidsOf(ids)
		}
		d := BarrierDraft{Name: f.Name, Description: &f.Description, Mode: BarrierDraftMode(f.Mode), Owner: uuidOf(owner),
			Enabled: f.Enabled, SideA: sides(f.SideA), SideB: sides(f.SideB)}
		have, err := im.s.barriers.List(im.ctx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(have, func(b barriers.Barrier) bool { return strings.EqualFold(b.Name, f.Name) })
		if i < 0 {
			if _, err := im.call(o.Path, "CreateBarrier", http.MethodPost, "/api/admin/barriers", d); err != nil {
				return err
			}
		} else {
			raw, _ := json.Marshal(d) // our own type
			body := map[string]any{}
			_ = json.Unmarshal(raw, &body)
			body["version"] = have[i].Version
			if _, err := im.call(o.Path, "ChangeBarrier", http.MethodPatch, "/api/admin/barriers/"+have[i].ID, body); err != nil {
				return err
			}
			action = ImportResultAppliedActionUpdate // two barriers cannot share a name
		}
		im.note(o.Path, action)
	}
	return nil
}

// overrides puts each person's override through its route. One that has
// ended is passed over, as is one whose person the mapping leaves out.
func (im *importer) overrides(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		f := o.Value.(*configio.OverrideFile)
		user, ok := im.person(f.User)
		if !ok || im.s.overrides == nil || (f.ExpiresAt != nil && !f.ExpiresAt.After(time.Now())) {
			im.note(o.Path, ImportResultAppliedActionSkip)
			continue
		}
		version := 0
		now, err := im.s.overrides.Get(im.ctx, user)
		var p *overrides.Problem
		switch {
		case err == nil:
			version = now.Version
			action = ImportResultAppliedActionUpdate // a person has one
		case !errors.As(err, &p) || p.Code != "not_found":
			return err
		}
		fields := map[string]any{}
		for key, v := range f.Fields {
			if v == configio.Redacted {
				if v = im.values[key]; v == nil {
					continue
				}
			}
			fields[key] = v
		}
		if _, err := im.call(o.Path, "PutOverride", http.MethodPut, "/api/admin/overrides/"+user,
			PutOverrideJSONRequestBody{Fields: fields, Reason: f.Reason, ExpiresAt: f.ExpiresAt, Version: version}); err != nil {
			return err
		}
		im.note(o.Path, action)
	}
	return nil
}

// overrideHeld is the person whose override a bundle would name slug.
func (im *importer) overrideHeld(slug string) (string, error) {
	list, err := im.s.overrides.List(im.ctx)
	if err != nil {
		return "", err
	}
	for upn, id := range im.ids["user"] {
		if configio.Slug(upn) == slug && slices.ContainsFunc(list, func(o overrides.Override) bool { return o.UserID == id }) {
			return id, nil
		}
	}
	return "", &stepRefused{"overrides/" + slug, "This override is no longer here."}
}
