package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// ListNamingRules lists the naming rule catalogue (spec §10.1).
func (s *Server) ListNamingRules(ctx context.Context, _ ListNamingRulesRequestObject) (ListNamingRulesResponseObject, error) {
	all, err := s.namingRules.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]NamingRule, len(all))
	for i, r := range all {
		out[i] = namingRuleRow(r)
	}
	return ListNamingRules200JSONResponse{Rules: out}, nil
}

// GetNamingRule returns one rule.
func (s *Server) GetNamingRule(ctx context.Context, request GetNamingRuleRequestObject) (GetNamingRuleResponseObject, error) {
	r, err := s.namingRules.Get(ctx, request.Rule)
	if ref, ok := namingRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetNamingRule200JSONResponse(namingRuleRow(r)), nil
}

// CreateNamingRule adds a rule.
func (s *Server) CreateNamingRule(ctx context.Context, request CreateNamingRuleRequestObject) (CreateNamingRuleResponseObject, error) {
	b := request.Body
	r, err := s.namingRules.Create(ctx, b.Id, namingDraft(NamingRuleDraft{Name: b.Name, Description: b.Description, AppliesTo: NamingRuleDraftAppliesTo(b.AppliesTo),
		Template: b.Template, AllowedPattern: b.AllowedPattern, MinLen: b.MinLen, MaxLen: b.MaxLen, Case: (*NamingRuleDraftCase)(b.Case),
		Separator: (*NamingRuleDraftSeparator)(b.Separator), ReservedWords: b.ReservedWords, Uniqueness: (*NamingRuleDraftUniqueness)(b.Uniqueness),
		UserEditable: (*NamingRuleDraftUserEditable)(b.UserEditable)}))
	if ref, ok := namingRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, namingEvent("naming_rule.create", r))
	return CreateNamingRule201JSONResponse(namingRuleRow(r)), nil
}

// ChangeNamingRule replaces a rule.
func (s *Server) ChangeNamingRule(ctx context.Context, request ChangeNamingRuleRequestObject) (ChangeNamingRuleResponseObject, error) {
	b := request.Body
	r, err := s.namingRules.Change(ctx, request.Rule, b.Version, namingDraft(NamingRuleDraft{Name: b.Name, Description: b.Description, AppliesTo: NamingRuleDraftAppliesTo(b.AppliesTo),
		Template: b.Template, AllowedPattern: b.AllowedPattern, MinLen: b.MinLen, MaxLen: b.MaxLen, Case: (*NamingRuleDraftCase)(b.Case),
		Separator: (*NamingRuleDraftSeparator)(b.Separator), ReservedWords: b.ReservedWords, Uniqueness: (*NamingRuleDraftUniqueness)(b.Uniqueness),
		UserEditable: (*NamingRuleDraftUserEditable)(b.UserEditable)}))
	if ref, ok := namingRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, namingEvent("naming_rule.change", r))
	return ChangeNamingRule200JSONResponse(namingRuleRow(r)), nil
}

// DeleteNamingRule removes a rule no policy names.
func (s *Server) DeleteNamingRule(ctx context.Context, request DeleteNamingRuleRequestObject) (DeleteNamingRuleResponseObject, error) {
	err := s.namingRules.Delete(ctx, request.Rule)
	if ref, ok := namingRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "naming_rule.delete", TargetType: "naming_rule", TargetID: request.Rule, Outcome: audit.Success})
	return DeleteNamingRule204Response{}, nil
}

// PreviewName renders a rule for the signed-in person and checks the name
// (spec §10.1 `POST /api/naming/preview`).
func (s *Server) PreviewName(ctx context.Context, request PreviewNameRequestObject) (PreviewNameResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return PreviewName401JSONResponse{unauthenticated}, nil
	}
	session, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	b := request.Body
	manager := held.Authorize("catalog.projects.manage", roles.Resource{}).Allowed
	person := session.UserID
	var rule naming.Rule
	switch {
	case b.Draft != nil:
		if !manager {
			return namingRefused(http.StatusForbidden, "forbidden", "Only those who manage projects may preview a draft rule."), nil
		}
		rule = namingDraft(*b.Draft).Rule
		if b.SampleUser != nil {
			person = b.SampleUser.String()
		}
	case b.Rule != nil:
		stored, err := s.namingRules.Get(ctx, *b.Rule)
		if ref, ok := namingRefusal(err); ok {
			return ref, nil
		}
		if err != nil {
			return nil, err
		}
		if (stored.AppliesTo == "repo" || stored.AppliesTo == "project") && !manager {
			ents, err := s.entitlements.For(ctx, session.UserID)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(entitled[[]string](ents, "projects.naming_rules"), stored.ID) {
				return namingRefused(http.StatusForbidden, "forbidden", "Your policies do not give you this naming rule."), nil
			}
		}
		rule = stored.Rule
	default:
		return namingRefused(http.StatusUnprocessableEntity, "invalid", "Name a rule, or send a draft."), nil
	}

	vars, groups, err := s.namingRules.Person(ctx, person)
	if ref, ok := namingRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	vars.Now = time.Now()
	vars.Seq = 1
	// {name} is the project's name unless one is sent, as at create.
	vars.Project, vars.Name = deref(b.Project), cmp.Or(deref(b.Name), deref(b.Project))
	if g, ok := pickGroup(groups, b.Group); ok {
		vars.Group = g.Name
		if vars.CostCentre == "" {
			vars.CostCentre = g.CostCentre
		}
	} else if b.Group != nil {
		return namingRefused(http.StatusUnprocessableEntity, "invalid", "You are not in that group."), nil
	}
	generated, err := naming.Render(rule.Template, vars)
	if err != nil {
		return namingRefused(http.StatusUnprocessableEntity, "invalid", "The rule's template cannot be used."), nil
	}
	provider := ""
	if b.Provider != nil {
		provider = string(*b.Provider)
	}
	var loc *projects.Location
	if b.Location != nil {
		l, refusal, err := s.previewLocation(ctx, session.UserID, manager, *b.Location)
		if refusal != nil || err != nil {
			if refusal != nil {
				return *refusal, nil
			}
			return nil, err
		}
		loc, provider = &l, l.Provider
	}
	out := PreviewName200JSONResponse{Name: generated, Generated: &generated, Editable: rule.UserEditable == naming.Editable,
		Prefix: naming.Prefix(rule.Template), Available: true}
	violations := rule.Check(generated, provider)
	if b.Edited != nil && *b.Edited != generated {
		out.Name = *b.Edited
		if next, ok := rule.Offered(vars, *b.Edited); ok {
			vars = next
			violations = rule.Check(*b.Edited, provider)
		} else {
			violations = rule.CheckEdited(*b.Edited, provider)
		}
	}
	out.Violations = make([]NameViolation, len(violations))
	for i, v := range violations {
		out.Violations[i] = NameViolation{Code: NameViolationCode(v.Code), Message: v.Message}
	}
	taken, err := s.namingRules.Taken(ctx, rule.AppliesTo, person, out.Name)
	if err != nil {
		return nil, err
	}
	if !taken {
		if taken, err = s.usedInIglu(ctx, rule, out.Name); err != nil {
			return nil, err
		}
	}
	if !taken && loc != nil {
		taken = s.providerHas(ctx, session.UserID, *loc, out.Name, &out)
	}
	if !taken {
		return out, nil
	}
	used := func(name string) (bool, error) {
		if taken, err := s.usedInIglu(ctx, rule, name); taken || err != nil {
			return taken, err
		}
		return s.namingRules.Taken(ctx, rule.AppliesTo, person, name)
	}
	if loc != nil {
		used = s.repoUsed(ctx, session.UserID, *loc, rule)
	}
	next, _, ok := freeAfter(rule, vars, provider, used)
	switch {
	case ok && b.Edited == nil && numbered(rule):
		// {seq} is the next free number, so this is the generated name.
		out.Name, out.Generated = next, &next
	case ok:
		out.Available, out.Suggestion = false, &next
	default:
		out.Available = false
	}
	return out, nil
}

// seqTries caps the walk for the next free number.
const seqTries = 100

func numbered(r naming.Rule) bool { return strings.Contains(r.Template, "{seq") }

// freeAfter walks the names naming.Suggest gives after vars' until used says
// one is free. It stops on an error, or a name that breaks the rule.
func freeAfter(rule naming.Rule, vars naming.Vars, provider string, used func(string) (bool, error)) (string, naming.Vars, bool) {
	for range seqTries - 1 {
		next, err := naming.Suggest(rule, vars)
		if err != nil || len(rule.Check(next, provider)) > 0 {
			break
		}
		vars.Seq++
		taken, err := used(next)
		if err != nil {
			break
		}
		if !taken {
			return next, vars, true
		}
	}
	return "", vars, false
}

// usedInIglu says whether a global repository rule's name is one Iglu has
// linked or made anywhere.
func (s *Server) usedInIglu(ctx context.Context, rule naming.Rule, name string) (bool, error) {
	if rule.AppliesTo != "repo" || rule.Uniqueness != "global" || s.projects == nil {
		return false, nil
	}
	return s.projects.RepoNameUsed(ctx, name)
}

// repoUsed says whether a repository name is in use at loc, asking the
// provider as the person. Names on their repository list (cached) need no
// request of their own.
func (s *Server) repoUsed(ctx context.Context, userID string, loc projects.Location, rule naming.Rule) func(string) (bool, error) {
	var listed map[string]bool
	return func(name string) (bool, error) {
		if taken, err := s.usedInIglu(ctx, rule, name); taken || err != nil {
			return taken, err
		}
		if s.source == nil {
			return false, nil
		}
		if listed == nil {
			listed = map[string]bool{}
			// A list that cannot be read only costs more requests.
			repos, _, err := s.source.Repos(ctx, userID, false)
			if err == nil {
				for _, r := range repos {
					if r.Provider == loc.Provider && strings.EqualFold(r.Org, loc.Org) && strings.EqualFold(r.Project, loc.ADOProject) {
						listed[strings.ToLower(r.Name)] = true
					}
				}
			}
		}
		if listed[strings.ToLower(name)] {
			return true, nil
		}
		return s.source.Exists(ctx, userID, loc.Provider, loc.Org, loc.ADOProject, name)
	}
}

// previewLocation is a repository location the person may create in, or
// any for a manager.
func (s *Server) previewLocation(ctx context.Context, userID string, manager bool, id string) (projects.Location, *refused, error) {
	if !manager {
		ents, err := s.entitlements.For(ctx, userID)
		if err != nil {
			return projects.Location{}, nil, err
		}
		if !slices.Contains(entitled[[]string](ents, "projects.repo_locations"), id) {
			r := namingRefused(http.StatusForbidden, "forbidden", "Your policies do not give you this repository location.")
			return projects.Location{}, &r, nil
		}
	}
	l, err := s.repoLocations.Get(ctx, id)
	if ref, ok := projectsRefusal(err); ok {
		return l, &ref, nil
	}
	return l, nil, err
}

// providerHas asks the provider, as the person, whether the name is taken
// in the location, and notes on out when it could not ask.
func (s *Server) providerHas(ctx context.Context, userID string, loc projects.Location, name string, out *PreviewName200JSONResponse) bool {
	checked := false
	out.ProviderChecked = &checked
	if s.source == nil {
		msg := "No source control provider is set up."
		out.ProviderMessage = &msg
		return false
	}
	taken, err := s.source.Exists(ctx, userID, loc.Provider, loc.Org, loc.ADOProject, name)
	if err != nil {
		msg := "Iglu could not check the provider just now; the name is checked again when you create."
		if errors.Is(err, source.ErrSignIn) {
			msg = "Sign in with this provider from your profile so Iglu can check the name there."
		}
		out.ProviderMessage = &msg
		return false
	}
	checked = true
	return taken
}

// pickGroup is the group asked for, when the person is in it, or their first.
func pickGroup(groups []naming.Group, want *openapi_types.UUID) (naming.Group, bool) {
	for _, g := range groups {
		if want == nil || g.ID == want.String() {
			return g, true
		}
	}
	return naming.Group{}, false
}

func namingDraft(b NamingRuleDraft) naming.Draft {
	d := naming.Draft{Name: b.Name, Description: deref(b.Description),
		Rule: naming.Rule{AppliesTo: string(b.AppliesTo), Template: b.Template, AllowedPattern: deref(b.AllowedPattern)}}
	if b.MinLen != nil {
		d.MinLen = *b.MinLen
	}
	if b.MaxLen != nil {
		d.MaxLen = *b.MaxLen
	}
	if b.Case != nil {
		d.Case = string(*b.Case)
	}
	if b.Separator != nil {
		d.Separator = string(*b.Separator)
	} else {
		d.Separator = "-"
	}
	if b.ReservedWords != nil {
		d.ReservedWords = *b.ReservedWords
	}
	if b.Uniqueness != nil {
		d.Uniqueness = string(*b.Uniqueness)
	}
	if b.UserEditable != nil {
		d.UserEditable = string(*b.UserEditable)
	}
	return d
}

func namingEvent(action string, r naming.Stored) audit.Event {
	return audit.Event{Action: action, TargetType: "naming_rule", TargetID: r.ID, Outcome: audit.Success,
		Details: map[string]any{"name": r.Name, "version": r.Version, "applies_to": r.AppliesTo, "template": r.Template,
			"allowed_pattern": r.AllowedPattern, "user_editable": r.UserEditable}}
}

// ruleOf is the rule that names a person's new object of a kind: the first of
// that kind that their policies list in field.
func (s *Server) ruleOf(ctx context.Context, ents map[string]entitlements.Field, field, kind string) *NamingRule {
	for _, id := range entitled[[]string](ents, field) {
		if r, err := s.namingRules.Get(ctx, id); err == nil && r.AppliesTo == kind {
			return new(namingRuleRow(r))
		}
	}
	return nil
}

func namingRuleRow(r naming.Stored) NamingRule {
	sep := NamingRuleSeparator(r.Separator)
	c, u, e := NamingRuleCase(r.Case), NamingRuleUniqueness(r.Uniqueness), NamingRuleUserEditable(r.UserEditable)
	words := r.ReservedWords
	return NamingRule{Id: r.ID, Name: r.Name, Description: &r.Description, AppliesTo: NamingRuleAppliesTo(r.AppliesTo),
		Template: r.Template, AllowedPattern: &r.AllowedPattern, MinLen: &r.MinLen, MaxLen: &r.MaxLen, Case: &c,
		Separator: &sep, ReservedWords: &words, Uniqueness: &u, UserEditable: &e, Version: r.Version,
		UpdatedAt: r.UpdatedAt, Prefix: naming.Prefix(r.Template)}
}

var namingRefusals = map[string]int{
	"not_found": http.StatusNotFound, "conflict": http.StatusConflict, "id_taken": http.StatusConflict,
	"name_taken": http.StatusConflict, "in_use": http.StatusConflict, "invalid": http.StatusUnprocessableEntity,
}

func namingRefusal(err error) (refused, bool) {
	var p *naming.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	code := p.Code
	if code == "conflict" {
		code = "stale"
	}
	r := refused{status: namingRefusals[p.Code], body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func namingRefused(status int, code, msg string) refused {
	return refused{status: status, body: Error{Error: code, Message: msg}}
}

func (r refused) VisitGetNamingRuleResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateNamingRuleResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeNamingRuleResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDeleteNamingRuleResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitPreviewNameResponse(w http.ResponseWriter) error      { return r.write(w) }
