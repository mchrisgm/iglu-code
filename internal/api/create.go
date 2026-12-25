package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/secrets"
)

// GetIglooChoices gives the new-igloo dialog what it draws (spec §6).
func (s *Server) GetIglooChoices(ctx context.Context, _ GetIglooChoicesRequestObject) (GetIglooChoicesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetIglooChoices401JSONResponse{unauthenticated}, nil
	}
	defs := definitions(func(d registry.Definition) bool { return slices.Contains(d.Scopes, registry.ScopeIgloo) })
	out := GetIglooChoices200JSONResponse{Categories: defs.Categories, Fields: defs.Settings, Templates: []TemplateChoice{}, EgressSets: []EgressSetChoice{}, PackageProfiles: []PackageProfileChoice{}, Languages: []LanguageChoice{}, WindowsLanguages: []LanguageChoice{}, Secrets: []SecretChoice{}}
	if s.igloos == nil {
		return out, nil
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out.NamingRule = s.ruleOf(ctx, ents, "igloos.naming_rule", "igloo")
	templates, err := s.igloos.Templates(ctx)
	if err != nil {
		return nil, err
	}
	mine, err := s.igloos.TemplatesFor(ctx, session.UserID, templateRights(ents))
	if err != nil {
		return nil, err
	}
	teams, err := s.origins(ctx)
	if err != nil {
		return nil, err
	}
	var team []TemplateChoice // after the official ones
	for _, t := range templates {
		may := slices.ContainsFunc(mine, func(l igloos.LatestTemplate) bool { return l.ID == t.ID })
		if t.Scope == "team" && !may {
			continue // someone else's
		}
		choice := TemplateChoice{Id: t.ID, Version: t.Version, Name: t.Name, Description: t.Description, Flavour: t.Flavour,
			ForAnalysts: t.Scope != "team" && (t.Flavour == "python-data" || t.Flavour == "data-plus"),
			Status:      TemplateChoiceStatus(t.Status), Kind: WorkspaceKind(t.Kind), Allowed: t.Status != "blocked" && may && mayHave(ents, t.Kind), GpuDriver: t.GpuDriver, Apps: []TemplateChoiceApps{}, Team: teams[[2]string{t.ID, t.Version}]}
		for _, a := range t.Apps {
			choice.Apps = append(choice.Apps, TemplateChoiceApps(a))
		}
		var scan igloos.ScanSummary
		if t.ScannedAt.Valid && json.Unmarshal(t.VulnSummaryJson, &scan) == nil {
			counts := severityCounts(scan.Counts)
			choice.Vulnerabilities = &counts
		}
		if t.Scope == "team" {
			team = append(team, choice)
		} else {
			out.Templates = append(out.Templates, choice)
		}
	}
	out.Templates = append(out.Templates, team...)
	if s.egressSets != nil {
		sets, err := s.egressSets.List(ctx)
		if err != nil {
			return nil, err
		}
		mine := entitled[[]string](ents, "network.egress_sets")
		for _, set := range sets {
			if slices.Contains(mine, set.ID) {
				out.EgressSets = append(out.EgressSets, EgressSetChoice{Id: set.ID, Name: set.Name, Description: set.Description})
			}
		}
	}
	if s.profiles != nil {
		profiles, err := s.profiles.List(ctx)
		if err != nil {
			return nil, err
		}
		mine := entitled[[]string](ents, "packages.package_profiles")
		locked, err := s.igloos.LockedProfiles(ctx, mine, entitled[[]string](ents, "secrets.secret_names"))
		if err != nil {
			return nil, err
		}
		for _, p := range profiles {
			if slices.Contains(mine, p.ID) {
				c := PackageProfileChoice{Id: p.ID, Name: p.Name, Description: p.Description}
				if names := locked[p.ID]; names != nil {
					c.Unavailable = new(lockedReason(names))
				}
				out.PackageProfiles = append(out.PackageProfiles, c)
			}
		}
	}
	ai, acked, err := s.aiChoosable(ctx, session.UserID, ents)
	if err != nil {
		return nil, err
	}
	out.AiProviders = make([]AIProviderChoice, len(ai))
	for i, p := range ai {
		out.AiProviders[i] = AIProviderChoice{Id: p.ID, Name: p.Name, Description: p.Description, EgressDomains: p.EgressDomains,
			ViaGateway: p.ViaGateway, DataTermsUrl: p.DataTermsURL, Acknowledged: slices.Contains(acked, p.ID)}
	}
	if err := errors.Join(s.settings.Decode("ai.usage_ack_text", &out.AiAckText), s.settings.Decode("privacy.retention_command_events_days", &out.CommandsKeptDays),
		s.settings.Decode("privacy.retention_recordings_days", &out.RecordingsKeptDays)); err != nil {
		return nil, err
	}
	if s.secretsCatalog != nil {
		all, err := s.secretsCatalog.List(ctx)
		if err != nil {
			return nil, err
		}
		mine := entitled[[]string](ents, "secrets.secret_names")
		for _, c := range all {
			if secrets.Matches(mine, c.ID) {
				out.Secrets = append(out.Secrets, SecretChoice{Id: c.ID, Name: c.Name, Description: c.Description})
			}
		}
	}
	for kind, into := range map[string]*[]LanguageChoice{igloos.KindContainer: &out.Languages, igloos.KindWindowsVM: &out.WindowsLanguages} {
		offers, err := s.runtimeOffers(ctx, ents["runtimes.allowed"].Value, ents, kind)
		if err != nil {
			return nil, err
		}
		for _, o := range offers {
			choice := LanguageChoice{Lang: o.Lang, Versions: make([]LanguageVersion, len(o.Versions))}
			if o.Default != "" {
				choice.Default = &o.Default
			}
			for i, v := range o.Versions {
				choice.Versions[i] = LanguageVersion{Version: v.Version, Status: RuntimeStatus(v.Status)}
				if v.EolDate.Valid {
					choice.Versions[i].EolDate = &openapi_types.Date{Time: v.EolDate.Time}
				}
			}
			*into = append(*into, choice)
		}
	}
	count, err := s.igloos.Count(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out.Counts.Igloos, out.Counts.Running = int(count.Total), int(count.Running)
	out.Counts.MaxIgloos, out.Counts.MaxRunning = entitled[int](ents, "igloos.max_igloos"), entitled[int](ents, "igloos.max_running_igloos")
	if out.Pr, err = s.prChoices(ents, count.Prs); err != nil {
		return nil, err
	}
	billing, err := s.billingChoices(ctx, session.UserID, ents)
	if err != nil {
		return nil, err
	}
	out.Billing = &billing
	if billing.Default != nil {
		team, err := s.quotas.TightestCores(ctx, billing.Default.Id.String())
		if err != nil {
			return nil, err
		}
		if team != nil {
			out.Team = &struct {
				CoresLimit int      `json:"cores_limit"`
				CoresUsed  int      `json:"cores_used"`
				Group      NamedRef `json:"group"`
			}{CoresLimit: team.Limit, CoresUsed: team.CoresUsed, Group: NamedRef{Id: mustUUID(team.Group), Name: team.GroupName}}
		}
	}
	return out, nil
}

// addRForRStudio gives an igloo that will run RStudio an R version, the
// policy's default or else the newest allowed, since RStudio cannot start
// without one (spec §12.15). With none offered the dialog says so.
func (s *Server) addRForRStudio(ctx context.Context, n *igloos.NewIgloo, offers []runtimes.Offer) error {
	i := slices.IndexFunc(offers, func(o runtimes.Offer) bool { return o.Lang == "r" })
	if _, has := n.Runtimes["r"]; has || i < 0 {
		return nil
	}
	templates, err := s.igloos.Templates(ctx)
	if err != nil {
		return err
	}
	settings, err := json.Marshal(n.Settings)
	if err != nil {
		return err
	}
	for _, t := range templates {
		if t.ID == n.Template && slices.Contains(igloos.AppsOf(settings, t.Apps), "rstudio") {
			if n.Runtimes == nil {
				n.Runtimes = map[string]runtimes.Choice{}
			}
			n.Runtimes["r"] = runtimes.Choice{Version: cmp.Or(offers[i].Default, offers[i].Versions[0].Version), Source: "policy"}
		}
	}
	return nil
}

// runtimeOffers are the versions an igloo of a kind may be given under allowed
// (an igloo's or a person's runtimes.allowed), with the person's defaults
// (spec §12.22); none without a catalogue.
func (s *Server) runtimeOffers(ctx context.Context, allowed json.RawMessage, ents map[string]entitlements.Field, kind string) ([]runtimes.Offer, error) {
	if s.runtimes == nil {
		return nil, nil
	}
	all, err := s.runtimes.Installable(ctx, kind == igloos.KindWindowsVM)
	if err != nil {
		return nil, err
	}
	var patterns map[string][]string
	_ = json.Unmarshal(allowed, &patterns) // a value it cannot decode allows nothing
	return runtimes.Offers(all, patterns, entitled[map[string]string](ents, "runtimes.defaults")), nil
}

// entitled decodes a person's entitlement for a field; a value it cannot
// decode grants nothing.
func entitled[T any](ents map[string]entitlements.Field, key string) T {
	var v T
	_ = json.Unmarshal(ents[key].Value, &v)
	return v
}

// workspaceKinds are what igloos of each kind are called.
var workspaceKinds = map[string]string{igloos.KindContainer: "containers", igloos.KindLinuxVM: "Linux virtual machines", igloos.KindWindowsVM: "Windows virtual machines"}

// mayHave says whether a person may have igloos of a kind (spec §12.18).
func mayHave(ents map[string]entitlements.Field, kind string) bool {
	return slices.Contains(entitled[[]string](ents, "workspace.kinds"), kind)
}

// forTemplate is ents as an igloo made from the template is held to: a virtual
// machine has size ceilings of its own.
func (s *Server) forTemplate(ctx context.Context, ents map[string]entitlements.Field, template string) (map[string]entitlements.Field, igloos.LatestTemplate, error) {
	if s.igloos == nil || template == "" {
		return ents, igloos.LatestTemplate{}, nil
	}
	all, err := s.igloos.Templates(ctx)
	if err != nil {
		return nil, igloos.LatestTemplate{}, err
	}
	for _, t := range all {
		if t.ID == template {
			return entitlements.ForKind(ents, t.Kind), t, nil
		}
	}
	return ents, igloos.LatestTemplate{}, nil
}

// CreateIgloo makes an igloo from the new-igloo dialog (spec §6): the
// settings checked again, as a request may not come from the dialog.
func (s *Server) CreateIgloo(ctx context.Context, request CreateIglooRequestObject) (CreateIglooResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return refusedAnswer(refused{status: http.StatusUnauthorized, body: Error(unauthenticated)})
	}
	b := request.Body
	var repos []CloneRequest
	if b != nil && b.Repos != nil {
		repos = *b.Repos
	}
	if b == nil || b.Settings == nil || len(b.Settings) > 200 || len(repos) > 10 || len(b.TemplateId) > 63 {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request",
			Message: "Send a name, a template, at most 10 repositories and the settings as an object of at most 200 entries."}})
	}
	n := igloos.NewIgloo{Owner: session.UserID, Name: b.Name, Template: b.TemplateId, BillingGroup: text(b.BillingGroup)}
	if b.Description != nil {
		n.Description = *b.Description
	}
	for _, r := range repos {
		if !r.Provider.Valid() || r.Repo == "" || len(r.Repo) > 400 || (r.Branch != nil && len(*r.Branch) > 250) {
			return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request",
				Message: "Send each repository's provider and full name, as the repository list gives them."}})
		}
		ref := igloos.RepoRef{Provider: string(r.Provider), Repo: r.Repo}
		if r.Branch != nil {
			ref.Branch = *r.Branch
		}
		if r.Shallow != nil {
			ref.Shallow = *r.Shallow
		}
		if r.Ref != nil {
			ref.Ref = *r.Ref
		}
		n.Repos = append(n.Repos, ref)
	}
	if b.Project != nil {
		p, err := s.projects.Get(ctx, b.Project.String())
		acc := projects.Access{}
		if err == nil {
			acc, err = s.projects.AccessOf(ctx, p, session.UserID)
		}
		if err == nil && acc.Member {
			// A collaborator across a barrier from the owner has no access (spec §5.9).
			stop, berr := s.barrierStop(ctx, session, p.OwnerID, barriers.Membership, barriers.Resource{Kind: barriers.Project, ID: p.ID})
			if berr != nil {
				return nil, berr
			}
			if stop != nil {
				acc = projects.Access{}
			}
		}
		if _, ok := projectsRefusal(err); !ok && err != nil {
			return nil, err
		}
		if !acc.See || p.ArchivedAt != nil {
			return refusedAnswer(refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid",
				Message: "Choose one of your projects that is not archived."}, details: map[string]any{"field": "project"}})
		}
		n.Project = p.ID
	}
	if b.Pr != nil && (len(repos) > 0 || !b.Pr.Provider.Valid() || b.Pr.Repo == "" || len(b.Pr.Repo) > 300 || b.Pr.Number < 1 || b.Pr.Number > math.MaxInt32) {
		return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_request",
			Message: "Send the pull request's provider, repository and number, and no other repositories."}})
	}
	var asked map[string]string
	if b.Runtimes != nil {
		asked = *b.Runtimes
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	return s.once(ctx, session.UserID, request.Params.IdempotencyKey, "create", "sha256:"+hex.EncodeToString(sum[:]), func() (int, []byte, error) {
		var data []IglooDataChoice
		if b.Data != nil {
			data = *b.Data
		}
		if b.Pr != nil {
			no, err := s.openPR(ctx, &n, *b.Pr, b.Settings)
			if err != nil {
				return 0, nil, err
			}
			if no == nil && n.PR.Fork != "" && b.RepoConfig != nil { // which anyone may have written
				no = &refused{status: http.StatusConflict, body: Error{Error: "repo_config_untrusted", Message: "Iglu does not use the settings file of a pull request from another repository."}}
			}
			if no != nil {
				a, err := refusedAnswer(*no)
				return a.status, a.body, err
			}
		}
		if b.RepoConfig != nil {
			v, no, err := s.repoSetupFor(ctx, n, b.RepoConfig.Sha256)
			if err != nil {
				return 0, nil, err
			}
			if no != nil {
				a, err := refusedAnswer(*no)
				return a.status, a.body, err
			}
			n.Setup = v
		}
		a, err := s.createIgloo(ctx, n, b.Settings, asked, data)
		return a.status, a.body, err
	})
}

// createIgloo checks and queues n with the settings, language versions and
// data sources asked for; nil runtimes means every default. A moved igloo
// takes the old one's data that may still be attached and leaves the rest.
func (s *Server) createIgloo(ctx context.Context, n igloos.NewIgloo, asked map[string]any, runtimesAsked map[string]string, data []IglooDataChoice) (answer, error) {
	if s.igloos == nil {
		return refusedAnswer(refused{status: http.StatusConflict, body: Error{Error: "no_cluster", Message: "Iglu has no cluster to make igloos on."}})
	}
	session, _ := currentSession(ctx)
	ents, err := s.entitlements.For(ctx, n.Owner)
	if err != nil {
		return answer{}, err
	}
	if ents, err = s.personaApp(ctx, n.Owner, ents); err != nil {
		return answer{}, err
	}
	ents, template, err := s.forTemplate(ctx, ents, n.Template)
	if err != nil {
		return answer{}, err
	}
	// A move copies what Iglu stored, which may be above today's rights: it is
	// cut back to them, and nothing left over was typed by anyone.
	moved := n.MovedFrom != ""
	if moved {
		if asked, err = withinRights(ents, asked); err != nil {
			return answer{}, err
		}
	}
	typed := func(string) bool { return !moved }
	if n.Copy != nil || n.Import != nil { // what was not sent is the source's, cut back likewise
		sent := asked
		typed = func(field string) bool { _, ok := sent[field]; return ok }
		if asked, err = withinRights(ents, stored(n.Settings)); err != nil {
			return answer{}, err
		}
		maps.Copy(asked, sent)
	}
	var wrong []entitlements.Violation
	may, err := s.mayUseTemplate(ctx, n.Owner, ents, n.Template)
	if err != nil {
		return answer{}, err
	}
	if !may {
		field := "igloos.allowed_templates"
		if template.Kind == igloos.KindWindowsVM {
			field = "workspace.windows_templates"
		}
		wrong = append(wrong, entitlements.Violation{Field: "template_id", Code: "not_entitled", Message: "You may not use this template.", Allowed: ents[field].Value})
	} else if template.ID != "" && !mayHave(ents, template.Kind) {
		wrong = append(wrong, entitlements.Violation{Field: "template_id", Code: "not_entitled", Message: "You may not have " + workspaceKinds[template.Kind] + ", which this template makes.", Allowed: ents["workspace.kinds"].Value})
	}
	// Versions are checked against the igloo's own runtimes.allowed, which
	// is within the entitlement; the setting itself is checked below.
	allowedRaw, _ := json.Marshal(asked["runtimes.allowed"])
	if _, ok := asked["runtimes.allowed"]; !ok {
		allowedRaw = ents["runtimes.allowed"].Value
	}
	offers, err := s.runtimeOffers(ctx, allowedRaw, ents, template.Kind)
	if err != nil {
		return answer{}, err
	}
	n.Runtimes, err = runtimes.Choose(offers, runtimesAsked)
	var notOffered *runtimes.Refusal
	if errors.As(err, &notOffered) {
		wrong = append(wrong, entitlements.Violation{Field: "runtimes", Code: notOffered.Code, Message: notOffered.Message})
	} else if err != nil {
		return answer{}, err
	}
	normalised, refusal, err := s.checkSettings(ctx, n.Owner, ents, asked, typed, wrong...)
	if refusal != nil || err != nil {
		return *refusal, err
	}
	n.Settings = normalised
	if err := s.addRForRStudio(ctx, &n, offers); err != nil {
		return answer{}, err
	}
	// The person's igloo naming rules (spec §10.1); a practice igloo is
	// named by Iglu.
	if n.Practice == "" && s.namingRules != nil {
		why, err := s.namingRules.Problem(ctx, entitled[[]string](ents, "igloos.naming_rule"), "igloo", n.Owner, n.Name, time.Now())
		if err != nil {
			return answer{}, err
		}
		if why != "" {
			return refusedAnswer(refused{status: http.StatusBadRequest, body: Error{Error: "bad_name", Message: why}})
		}
	}
	use, data, refusal, err := s.checkData(ctx, n, data)
	if refusal != nil || err != nil {
		return *refusal, err
	}
	n.MaxIgloos, n.MaxRunning = entitled[int](ents, "igloos.max_igloos"), entitled[int](ents, "igloos.max_running_igloos")
	group, not, err := s.pickBilling(ctx, n.Owner, ents, n.BillingGroup)
	if not != nil && moved { // left that team since, or may no longer choose
		group, not, err = s.pickBilling(ctx, n.Owner, ents, "")
	}
	if err != nil {
		return answer{}, err
	} else if not != nil {
		return refusedAnswer(*not)
	}
	n.BillingGroup = group
	ig, err := s.igloos.Create(ctx, audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)}, n)
	var busy *igloos.Busy
	if errors.As(err, &busy) { // the igloo that a copy is made from
		return refusedAnswer(copyBusy(busy))
	}
	var no *igloos.Refusal
	if errors.As(err, &no) {
		status := map[string]int{"bad_name": http.StatusBadRequest, "bad_description": http.StatusBadRequest, "bad_clone": http.StatusBadRequest,
			"no_repo": http.StatusNotFound, "no_template": http.StatusNotFound}[no.Code]
		if status == 0 {
			status = http.StatusConflict
		}
		return refusedAnswer(refused{status: status, body: Error{Error: no.Code, Message: no.Message}})
	}
	if err != nil {
		return answer{}, err
	}
	use.IglooID = ig.ID.String()
	for _, d := range data {
		if _, err := s.attach(ctx, use, d.Source, string(d.Mode)); err != nil && !errors.As(err, new(refusedErr)) {
			return answer{}, err
		}
	}
	body, err := json.Marshal(igloo(ig))
	return answer{http.StatusAccepted, body}, err
}

// checkData checks the data sources asked for a new igloo, once each, and
// returns those to attach once it is made (spec §8.4).
func (s *Server) checkData(ctx context.Context, n igloos.NewIgloo, data []IglooDataChoice) (dataUse, []IglooDataChoice, *answer, error) {
	if len(data) == 0 {
		return dataUse{}, nil, nil, nil
	}
	use, err := s.dataUseOf(ctx, n.Owner, "", n.Template, n.Settings)
	if err != nil {
		return use, nil, &answer{}, err
	}
	var keep []IglooDataChoice
	var bad []map[string]any
	for _, d := range data {
		if slices.ContainsFunc(keep, func(k IglooDataChoice) bool { return k.Source == d.Source }) {
			continue
		}
		_, _, no, err := s.choose(ctx, use, d.Source, string(d.Mode))
		if err != nil {
			return use, nil, &answer{}, err
		}
		switch {
		case no == nil:
			keep = append(keep, d)
		case n.MovedFrom == "":
			bad = append(bad, map[string]any{"source": d.Source, "code": no.Code, "unmet": no.Unmet})
		}
	}
	if len(bad) > 0 {
		a, err := refusedAnswer(refused{status: http.StatusUnprocessableEntity,
			body:    Error{Error: "data_not_allowed", Message: "Some data sources cannot be attached to this igloo as set up."},
			details: map[string]any{"sources": bad}})
		return use, nil, &a, err
	}
	return use, keep, nil, nil
}

// billingGroup is the group whose policy granted the most cores (spec
// §14.2), the first such grant on a tie; empty when no group's grant set
// them.
func billingGroup(cores entitlements.Field) string {
	group, most := "", -1
	for _, st := range cores.Steps {
		var n int
		if st.Layer != entitlements.LayerGrant || st.GroupID == "" || json.Unmarshal(st.Value, &n) != nil {
			continue
		}
		if n > most {
			group, most = st.GroupID, n
		}
	}
	return group
}

// billingFor is the group user's new igloo counts against: the one whose
// grant gave the most cores, else one of their own groups.
func (s *Server) billingFor(ctx context.Context, user string, ents map[string]entitlements.Field) (string, error) {
	if group := billingGroup(ents["igloos.cores"]); group != "" || s.quotas == nil {
		return group, nil
	}
	return s.quotas.FallbackBillingGroup(ctx, user)
}

// checkSettings checks settings asked for against the owner's entitlements,
// with any other violations found, and normalises them (spec §6). A
// violation answers 422 and, if the request itself held that field (typed),
// records settings.tamper: the dialog never offers one, so the request was
// changed on the way.
func (s *Server) checkSettings(ctx context.Context, owner string, ents map[string]entitlements.Field, asked map[string]any,
	typed func(field string) bool, wrong ...entitlements.Violation) (map[string]json.RawMessage, *answer, error) {
	settings := make(map[string]json.RawMessage, len(asked))
	for key, v := range asked {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, &answer{}, err
		}
		settings[key] = raw
	}
	normalised, violations, err := entitlements.ValidateSettings(registry.All(), ents, settings)
	if err != nil {
		return nil, &answer{}, err
	}
	violations = append(violations, wrong...)
	if len(violations) == 0 {
		var chosen []string
		_ = json.Unmarshal(normalised["ai.ai_providers"], &chosen)
		ai, err := s.aiViolations(ctx, owner, ents, chosen)
		if err != nil {
			return nil, &answer{}, err
		}
		violations = append(violations, ai...)
	}
	if s.igloos != nil && len(violations) == 0 {
		// A profile is entitled but may still need a registry secret the
		// owner may not use (spec §12.10); the dialog shows it locked.
		var picked []string
		_ = json.Unmarshal(normalised["packages.package_profiles"], &picked)
		locked, err := s.igloos.LockedProfiles(ctx, picked, entitled[[]string](ents, "secrets.secret_names"))
		if err != nil {
			return nil, &answer{}, err
		}
		for _, id := range picked {
			if names := locked[id]; names != nil {
				violations = append(violations, entitlements.Violation{Field: "packages.package_profiles", Code: "not_entitled", Message: lockedReason(names)})
			}
		}
	}
	if len(violations) == 0 {
		return normalised, nil, nil
	}
	fields := make([]string, len(violations))
	for i, v := range violations {
		fields[i] = v.Field
	}
	if slices.ContainsFunc(fields, typed) {
		s.record(ctx, audit.Event{Action: "settings.tamper", TargetType: "user", TargetID: owner, Outcome: audit.Denied,
			Details: map[string]any{"fields": fields}})
	}
	a, err := refusedAnswer(refused{status: http.StatusUnprocessableEntity,
		body:    Error{Error: "settings_not_allowed", Message: "Some settings are beyond what you may choose."},
		details: map[string]any{"violations": violationsOut(violations)}})
	return nil, &a, err
}

// stored is an igloo's settings as withinRights takes them.
func stored(raw map[string]json.RawMessage) map[string]any {
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	return out
}

// withinRights cuts settings Iglu stored back to what the owner may have
// now, as the reconcile loop does for a running igloo (spec §5.4).
func withinRights(ents map[string]entitlements.Field, stored map[string]any) (map[string]any, error) {
	raws := make(map[string]json.RawMessage, len(stored))
	for key, v := range stored {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		raws[key] = raw
	}
	held, _, err := entitlements.ValidateSettings(registry.All(), ents, raws)
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(held))
	for key, raw := range held {
		out[key] = raw
	}
	return out, nil
}

// lockedReason says why a profile cannot be picked.
func lockedReason(registries []string) string {
	return "Needs credentials for " + strings.Join(registries, ", ") + ", which you may not use."
}

func violationsOut(vs []entitlements.Violation) []SettingViolation {
	out := make([]SettingViolation, len(vs))
	for i, v := range vs {
		out[i] = SettingViolation{Field: v.Field, Code: SettingViolationCode(v.Code), Message: v.Message}
		if v.Allowed != nil {
			out[i].Allowed = v.Allowed
		}
	}
	return out
}

func (a answer) VisitCreateIglooResponse(w http.ResponseWriter) error { return a.write(w) }

// personaApp is ents with an analyst's default app made JupyterLab, when no
// layer set one and they may run it (spec §29.1).
func (s *Server) personaApp(ctx context.Context, userID string, ents map[string]entitlements.Field) (map[string]entitlements.Field, error) {
	f := ents["workspace.default_app"]
	if s.pending == nil || len(f.Steps) != 1 || // only the registry default: no layer set one
		!slices.Contains(entitled[[]string](ents, "workspace.apps"), "jupyterlab") {
		return ents, nil
	}
	day, err := s.pending.FirstDayOfUser(ctx, userID)
	if err != nil || day.Persona != "analyst" {
		return ents, err
	}
	f.Value = json.RawMessage(`"jupyterlab"`)
	out := maps.Clone(ents)
	out["workspace.default_app"] = f
	return out, nil
}
