package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// Team templates (spec §12.16): who may publish one, what its approvers see, and
// who looks after it. internal/igloos holds the rules of the templates
// themselves; the policies are read here.

const manageTemplates roles.Permission = "catalog.templates.manage"

// mayUseTemplate reports whether a person with these rights may make igloos from
// a template, official or a team's.
func (s *Server) mayUseTemplate(ctx context.Context, user string, ents map[string]entitlements.Field, id string) (bool, error) {
	return s.igloos.MayUseTemplate(ctx, user, templateRights(ents), id)
}

func templateRights(ents map[string]entitlements.Field) igloos.TemplateRights {
	return igloos.TemplateRights{Allowed: entitled[[]string](ents, "igloos.allowed_templates"), Windows: entitled[[]string](ents, "workspace.windows_templates")}
}

// managesTemplates reports whether the session may look after every template.
func (s *Server) managesTemplates(ctx context.Context, session identity.Session) (bool, error) {
	if s.roles == nil || !session.Admin() {
		return false, nil
	}
	held, err := s.roles.Effective(ctx, session.UserID, true)
	return err == nil && held.Authorize(manageTemplates, roles.Resource{}).Allowed, err
}

// templateRefusalStatus maps a refusal's code; what it doesn't name is a 409.
var templateRefusalStatus = map[string]int{
	"off": http.StatusForbidden, "tutorials": http.StatusForbidden, "not_yours": http.StatusForbidden, "blocked": http.StatusForbidden,
	"not_found": http.StatusNotFound,
	"name":      http.StatusUnprocessableEntity, "bad_name": http.StatusUnprocessableEntity, "too_long": http.StatusUnprocessableEntity, "reason_needed": http.StatusUnprocessableEntity,
}

func teamTemplateRefusal(err error) (refused, bool) {
	if busy, ok := errors.AsType[*igloos.Busy](err); ok {
		return refused{status: http.StatusConflict, body: Error{Error: "busy", Message: "The igloo is " + busy.Status + " just now. Save it first."}}, true
	}
	if errors.Is(err, igloos.ErrNoPublishing) {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such team template to look at."}}, true
	}
	no, ok := errors.AsType[*igloos.Refusal](err)
	if !ok {
		return refused{}, false
	}
	status := templateRefusalStatus[no.Code]
	if status == 0 {
		status = http.StatusConflict
	}
	return refused{status: status, body: Error{Error: no.Code, Message: no.Message}}, true
}

// publishing is what an igloo's owner may do about a team template of it now.
type publishing struct {
	ents   map[string]entitlements.Field
	mode   string
	locked []GateTutorial
	data   bool // firm data is attached
	base   store.TemplateBaseRow
	// no is why nothing can be published, nil when it can.
	no *igloos.Refusal
}

// publishingOf reads the owner's rights and the igloo's state.
func (s *Server) publishingOf(ctx context.Context, ig igloos.Igloo) (p publishing, err error) {
	owner := ig.OwnerID.String()
	if p.ents, err = s.entitlements.For(ctx, owner); err != nil {
		return p, err
	}
	if p.mode = entitled[string](p.ents, "templates.publish_team"); p.mode != "owner_approval" && p.mode != "auto" {
		p.mode = "off"
	}
	gates, err := s.gateTutorials(ctx, owner, entitled[[]string](p.ents, "templates.require_tutorials"))
	if err != nil {
		return p, err
	}
	p.locked = slices.DeleteFunc(gates, func(t GateTutorial) bool { return t.Passed })
	if s.dataAccess != nil {
		attached, err := s.dataAccess.Attachments(ctx, ig.ID.String())
		if err != nil {
			return p, err
		}
		p.data = len(attached) > 0
	}
	p.base, err = s.igloos.TemplateSource(ctx, ig)
	switch busy, isBusy := errors.AsType[*igloos.Busy](err); {
	case p.mode == "off":
		p.no, err = &igloos.Refusal{Code: "off", Message: "Your policies don't let you publish team templates."}, nil
	case len(p.locked) > 0:
		p.no, err = &igloos.Refusal{Code: "tutorials", Message: "Pass the tutorials your policies ask for first."}, nil
	case isBusy:
		p.no, err = &igloos.Refusal{Code: "busy", Message: "The igloo is " + busy.Status + " just now. Save it first."}, nil
	case errors.As(err, &p.no):
		err = nil
	}
	return p, err
}

// myIgloo is the igloo with the id if it is the session's own.
func (s *Server) myIgloo(ctx context.Context, id string) (igloos.Igloo, identity.Session, *refused, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return igloos.Igloo{}, session, &notSignedIn, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, id, "igloos.control")
	if err == nil && (!see || ig.OwnerID.String() != session.UserID) {
		return ig, session, &noIgloo, nil
	}
	return ig, session, nil, err
}

// GetPublishTemplateChoices gives the Save as team template dialog what it
// starts from.
func (s *Server) GetPublishTemplateChoices(ctx context.Context, request GetPublishTemplateChoicesRequestObject) (GetPublishTemplateChoicesResponseObject, error) {
	ig, session, no, err := s.myIgloo(ctx, request.Id.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	p, err := s.publishingOf(ctx, ig)
	if err != nil {
		return nil, err
	}
	out := GetPublishTemplateChoices200JSONResponse{Mode: PublishTemplateChoicesMode(p.mode), Groups: []NamedRef{}, Templates: []NextTemplateChoice{}, MayKeepWork: !p.data,
		BasedOn: ig.TemplateID + " " + ig.TemplateVersion, LockedTutorials: p.locked, Max: entitled[int](p.ents, "templates.max_team_templates")}
	if p.base.ID != "" {
		out.BasedOn = p.base.ID + " " + p.base.Version
	}
	if out.LockedTutorials == nil {
		out.LockedTutorials = []GateTutorial{}
	}
	out.NamingRule = s.ruleOf(ctx, p.ents, "templates.naming_rule", "template")
	if out.Used, err = s.igloos.TemplatesPublished(ctx, session.UserID); err != nil {
		return nil, err
	}
	groups, err := s.igloos.ShareableGroups(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		out.Groups = append(out.Groups, NamedRef{Id: g.ID.Bytes, Name: g.Name})
	}
	all, err := s.igloos.TeamTemplates(ctx)
	if err != nil {
		return nil, err
	}
	_, across, err := s.igloos.TeamTemplateReach(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for i, t := range all {
		if i > 0 && all[i-1].ID == t.ID || across[t.ID] || !slices.ContainsFunc(groups, func(g store.ShareableGroupsRow) bool { return g.ID == t.OwnerGroupID }) {
			continue // only the newest version, of a group they are in, on their side
		}
		out.Templates = append(out.Templates, NextTemplateChoice{Id: t.ID, Name: t.Name, Group: t.OwnerGroupName, Groups: namesOf(t.Groups), Version: t.Version})
	}
	open, err := s.igloos.Publishes(ctx, session.UserID, false)
	if err != nil {
		return nil, err
	}
	for _, x := range open {
		if x.IglooID == ig.ID && !x.EndedAt.Valid {
			row := publishRow(x, session, false)
			out.Publish = &row
			p.no = &igloos.Refusal{Code: "publishing", Message: "This igloo is being saved as a team template already."}
		}
	}
	if p.no == nil && len(out.Groups) == 0 {
		p.no = &igloos.Refusal{Code: "no_groups", Message: "You are in no group that a team template could be shared with."}
	}
	if out.May = p.no == nil; !out.May {
		out.Code, out.Why = new(PublishTemplateChoicesCode(p.no.Code)), &p.no.Message
	}
	return out, nil
}

func namesOf(groups []store.ShareableGroupsRow) []string {
	out := make([]string, len(groups))
	for i, g := range groups {
		out[i] = g.Name
	}
	return out
}

// PublishTemplate begins to make a team template of the caller's igloo.
func (s *Server) PublishTemplate(ctx context.Context, request PublishTemplateRequestObject) (PublishTemplateResponseObject, error) {
	ig, session, no, err := s.myIgloo(ctx, request.Id.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	p, err := s.publishingOf(ctx, ig)
	if err != nil {
		return nil, err
	}
	b := request.Body
	d := igloos.TemplateDraft{Template: deref(b.Template), Name: deref(b.Name), Description: deref(b.Description), Note: deref(b.Note), KeepWork: deref(b.KeepWork),
		Mode: p.mode, Most: entitled[int](p.ents, "templates.max_team_templates")}
	if b.Group != nil {
		d.OwnerGroup = b.Group.String()
	}
	for _, g := range deref(b.Groups) {
		d.Groups = append(d.Groups, g.String())
	}
	if p.no == nil && d.Template == "" {
		if p.no, err = s.badTemplateName(ctx, session.UserID, p.ents, d.Name); err != nil {
			return nil, err
		}
	}
	if p.no != nil {
		r, _ := teamTemplateRefusal(p.no)
		return r, nil
	}
	x, err := s.igloos.SaveAsTemplate(ctx, ig, d, s.adminEvent(ctx))
	if r, ok := teamTemplateRefusal(err); ok {
		return r, nil
	}
	return PublishTemplate202JSONResponse(publishRow(x, session, false)), err
}

// badTemplateName is what the naming rules of someone with these rights have
// against a team template's name, nil for nothing.
func (s *Server) badTemplateName(ctx context.Context, user string, ents map[string]entitlements.Field, name string) (*igloos.Refusal, error) {
	if s.namingRules == nil {
		return nil, nil
	}
	why, err := s.namingRules.Problem(ctx, entitled[[]string](ents, "templates.naming_rule"), "template", user, name, time.Now())
	if err != nil || why == "" {
		return nil, err
	}
	return &igloos.Refusal{Code: "bad_name", Message: why}, nil
}

// publishRow is a publishing as the session sees it.
func publishRow(x igloos.Publishing, session identity.Session, manager bool) TemplatePublish {
	out := TemplatePublish{Id: x.ID.Bytes, Template: x.TemplateID, Name: x.Name, Description: x.Description, Note: x.VersionNote, NextVersion: x.NextVersion,
		Version: optional(x.Version), Status: TemplatePublishStatus(x.Status), StatusAt: x.StatusAt.Time, Detail: optional(x.Detail), CreatedAt: x.CreatedAt.Time,
		Author: x.By, Igloo: x.IglooName, KeepWork: x.KeepWork, BasedOn: x.BasedOnTemplateID + " " + x.BasedOnVersion, Group: optional(x.OwnerGroup),
		Groups: make([]TemplatePublishGroup, len(x.Groups)), MayDecide: len(x.AnswerFor(session.UserID, manager)) > 0,
		MayWithdraw: x.RequestedBy.String() == session.UserID && !x.EndedAt.Valid, ScanProblem: optional(x.ScanProblem)}
	for i, g := range x.Groups {
		row := TemplatePublishGroup{Name: g.Name, Decision: TemplatePublishGroupDecision(g.Decision), DecidedBy: optional(g.DecidedByName), Reason: optional(g.Reason)}
		if g.Decision == "" {
			row.Decision = TemplatePublishGroupDecisionNone
		}
		if g.DecidedAt.Valid {
			row.DecidedAt = &g.DecidedAt.Time
		}
		for _, o := range g.Owners {
			if o != x.RequestedBy {
				row.Owners++
			}
		}
		out.Groups[i] = row
	}
	var scan igloos.ScanSummary
	if x.VulnSummaryJson != nil && json.Unmarshal(x.VulnSummaryJson, &scan) == nil {
		out.Vulnerabilities = vulnerabilities(scan)
	}
	return out
}

// publishFor is a publishing the session may see, or a refusal.
func (s *Server) publishFor(ctx context.Context, id string) (x igloos.Publishing, session identity.Session, manager bool, no *refused, err error) {
	session, ok := currentSession(ctx)
	if !ok {
		return x, session, false, &notSignedIn, nil
	}
	missing, _ := teamTemplateRefusal(igloos.ErrNoPublishing)
	if s.igloos == nil {
		return x, session, false, &missing, nil
	}
	if x, err = s.igloos.Publishing(ctx, id); errors.Is(err, igloos.ErrNoPublishing) {
		return x, session, false, &missing, nil
	} else if err != nil {
		return x, session, false, nil, err
	}
	if manager, err = s.managesTemplates(ctx, session); err != nil {
		return x, session, false, nil, err
	}
	owns := slices.ContainsFunc(x.Groups, func(g store.PublishGroupsRow) bool {
		return slices.ContainsFunc(g.Owners, func(o pgtype.UUID) bool { return o.String() == session.UserID })
	})
	if x.RequestedBy.String() != session.UserID && !owns && !manager {
		return x, session, manager, &missing, nil
	}
	return x, session, manager, nil, nil
}

// publishDetail is publishRow with what an approver looks at.
func (s *Server) publishDetail(ctx context.Context, x igloos.Publishing, session identity.Session, manager bool) (TemplatePublish, error) {
	out := publishRow(x, session, manager)
	var report agentapi.SanitiseReport
	if x.CleanJson != nil {
		if err := json.Unmarshal(x.CleanJson, &report); err != nil {
			return out, err
		}
		cleaned := make([]CleanedFiles, len(report.Items))
		for i, item := range report.Items {
			cleaned[i] = CleanedFiles{Kind: CleanedFilesKind(item.What), Files: item.Files, Bytes: item.Bytes}
		}
		out.Cleaned = &cleaned
	}
	changes, listed, err := s.igloos.PackageChanges(ctx, x)
	if err != nil || !listed {
		return out, err
	}
	rows := make([]PackageChange, len(changes))
	for i, c := range changes {
		rows[i] = PackageChange{From: PackageChangeFrom(c.From), Name: c.Name, Was: optional(c.Was), Now: optional(c.Now)}
	}
	out.Packages = &rows
	return out, nil
}

// GetTemplatePublish is one publishing with what its approvers look at.
func (s *Server) GetTemplatePublish(ctx context.Context, request GetTemplatePublishRequestObject) (GetTemplatePublishResponseObject, error) {
	x, session, manager, no, err := s.publishFor(ctx, request.Publish.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	out, err := s.publishDetail(ctx, x, session, manager)
	if err != nil {
		return nil, err
	}
	out, err = withTicket(ctx, s, ticketing.TeamTemplate, out, publishTicket)
	return GetTemplatePublish200JSONResponse(out), err
}

// DecideTemplatePublish answers for the groups the caller may answer for.
func (s *Server) DecideTemplatePublish(ctx context.Context, request DecideTemplatePublishRequestObject) (DecideTemplatePublishResponseObject, error) {
	x, session, manager, no, err := s.publishFor(ctx, request.Publish.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	if no, err = s.inTicket(ctx, ticketing.TeamTemplate, x.ID.String()); no != nil || err != nil {
		return no, err
	}
	x, err = s.igloos.DecidePublishing(ctx, x.ID.String(), request.Body.Approve, deref(request.Body.Reason), manager, s.adminEvent(ctx))
	if r, ok := teamTemplateRefusal(err); ok {
		return r, nil
	} else if err != nil {
		return nil, err
	}
	out, err := s.publishDetail(ctx, x, session, manager)
	return DecideTemplatePublish200JSONResponse(out), err
}

// WithdrawTemplatePublish ends a publishing of the caller's.
func (s *Server) WithdrawTemplatePublish(ctx context.Context, request WithdrawTemplatePublishRequestObject) (WithdrawTemplatePublishResponseObject, error) {
	x, session, manager, no, err := s.publishFor(ctx, request.Publish.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	if x.RequestedBy.String() != session.UserID {
		return refused{status: http.StatusForbidden, body: Error{Error: "not_yours", Message: "Only " + x.By + " can withdraw this."}}, nil
	}
	x, err = s.igloos.WithdrawPublishing(ctx, x.ID.String(), s.adminEvent(ctx))
	if r, ok := teamTemplateRefusal(err); ok {
		return r, nil
	} else if err != nil {
		return nil, err
	}
	return WithdrawTemplatePublish200JSONResponse(publishRow(x, session, manager)), nil
}

// teamTemplates are those the session may see: shared with a group they are in,
// or of a group they own.
func (s *Server) teamTemplates(ctx context.Context, session identity.Session) ([]TeamTemplate, error) {
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	all, err := s.igloos.TeamTemplates(ctx)
	if err != nil {
		return nil, err
	}
	shared, across, err := s.igloos.TeamTemplateReach(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	usable, err := s.igloos.TemplatesFor(ctx, session.UserID, templateRights(ents))
	if err != nil {
		return nil, err
	}
	me := igloos.TemplateManager{Person: session.UserID}
	out := []TeamTemplate{}
	for _, t := range all {
		manages := me.Manages(t) && !across[t.ID]
		if !manages && !shared[t.ID] {
			continue
		}
		if len(out) == 0 || out[len(out)-1].Id != t.ID {
			row := TeamTemplate{Id: t.ID, Name: t.Name, Description: t.Description, Groups: make([]NamedRef, len(t.Groups)), MayManage: manages,
				MayUse: slices.ContainsFunc(usable, func(l igloos.LatestTemplate) bool { return l.ID == t.ID && l.Status != "blocked" }), Versions: []TeamTemplateVersion{}}
			if t.OwnerGroupID.Valid {
				row.Group = &NamedRef{Id: t.OwnerGroupID.Bytes, Name: t.OwnerGroupName}
			}
			for i, g := range t.Groups {
				row.Groups[i] = NamedRef{Id: g.ID.Bytes, Name: g.Name}
			}
			out = append(out, row)
		}
		v := TeamTemplateVersion{Version: t.Version, Status: TemplateStatus(t.Status), BuiltAt: t.BuiltAt.Time, Origin: templateOrigin(t), BaseBlocked: t.BaseBlocked, Igloos: int(t.Igloos)}
		var scan igloos.ScanSummary
		if t.ScannedAt.Valid && json.Unmarshal(t.VulnSummaryJson, &scan) == nil {
			v.ScannedAt, v.Vulnerabilities = &t.ScannedAt.Time, vulnerabilities(scan)
		}
		last := &out[len(out)-1]
		last.Versions = append(last.Versions, v)
	}
	return out, nil
}

func templateOrigin(t igloos.TeamTemplate) TeamTemplateOrigin {
	return TeamTemplateOrigin{Group: t.OwnerGroupName, Author: t.AuthorName, BasedOn: t.BasedOnTemplateID + " " + t.BasedOnVersion,
		MinDiskGb: int(t.DiskGb), Note: optional(t.VersionNote), StatusNote: optional(t.StatusNote)}
}

// seesTeamTemplates reports whether the Team templates page has anything for
// the session.
func (s *Server) seesTeamTemplates(ctx context.Context, session identity.Session) (bool, error) {
	publishes, err := s.igloos.Publishes(ctx, session.UserID, false)
	if err != nil || len(publishes) > 0 {
		return len(publishes) > 0, err
	}
	shared, across, err := s.igloos.TeamTemplateReach(ctx, session.UserID)
	if err != nil || len(shared) == 0 || slices.Contains(slices.Collect(maps.Values(shared)), true) {
		return len(shared) > 0, err
	}
	// The owner of a group need not be in it.
	all, err := s.igloos.TeamTemplates(ctx)
	me := igloos.TemplateManager{Person: session.UserID}
	return slices.ContainsFunc(all, func(t igloos.TeamTemplate) bool { return me.Manages(t) && !across[t.ID] }), err
}

// origins are the origins of the team templates, by id and version.
func (s *Server) origins(ctx context.Context) (map[[2]string]*TeamTemplateOrigin, error) {
	all, err := s.igloos.TeamTemplates(ctx)
	out := make(map[[2]string]*TeamTemplateOrigin, len(all))
	for _, t := range all {
		out[[2]string{t.ID, t.Version}] = new(templateOrigin(t))
	}
	return out, err
}

// ListTeamTemplates lists what the session sees of team templates.
func (s *Server) ListTeamTemplates(ctx context.Context, _ ListTeamTemplatesRequestObject) (ListTeamTemplatesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListTeamTemplates401JSONResponse{unauthenticated}, nil
	}
	out := ListTeamTemplates200JSONResponse{Templates: []TeamTemplate{}, Publishes: []TemplatePublish{}}
	if s.igloos == nil {
		return out, nil
	}
	var err error
	if out.Templates, err = s.teamTemplates(ctx, session); err != nil {
		return nil, err
	}
	manager, err := s.managesTemplates(ctx, session)
	if err != nil {
		return nil, err
	}
	publishes, err := s.igloos.Publishes(ctx, session.UserID, manager)
	for _, x := range publishes {
		out.Publishes = append(out.Publishes, publishRow(x, session, manager))
	}
	if err != nil {
		return nil, err
	}
	return out, withTickets(ctx, s, ticketing.TeamTemplate, out.Publishes, publishTicket)
}

// afterTemplate is a team template as it stands once err, from a change of it,
// is none; ok is false when it isn't.
func (s *Server) afterTemplate(ctx context.Context, session identity.Session, id string, err error) (TeamTemplate, *refused, error) {
	if r, ok := teamTemplateRefusal(err); ok {
		return TeamTemplate{}, &r, nil
	} else if err != nil {
		return TeamTemplate{}, nil, err
	}
	all, err := s.teamTemplates(ctx, session)
	for _, t := range all {
		if t.Id == id {
			return t, nil, err
		}
	}
	return TeamTemplate{}, nil, errors.Join(err, errors.New("api: the team template went away"))
}

// noTeamTemplates refuses whoever may not look after any team template here.
func (s *Server) noTeamTemplates(session identity.Session, signedIn bool) *refused {
	switch {
	case !signedIn:
		return &notSignedIn
	case s.igloos == nil:
		r, _ := teamTemplateRefusal(&igloos.Refusal{Code: "not_found", Message: "There is no such team template."})
		return &r
	}
	return nil
}

// ChangeTeamTemplate changes what a team template is called and who gets it.
func (s *Server) ChangeTeamTemplate(ctx context.Context, request ChangeTeamTemplateRequestObject) (ChangeTeamTemplateResponseObject, error) {
	session, ok := currentSession(ctx)
	if no := s.noTeamTemplates(session, ok); no != nil {
		return *no, nil
	}
	d := igloos.TemplateDetails{Name: request.Body.Name, Description: request.Body.Description}
	if request.Body.Groups != nil {
		d.Groups = []string{}
		for _, g := range *request.Body.Groups {
			d.Groups = append(d.Groups, g.String())
		}
	}
	mine, err := s.teamTemplates(ctx, session)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(mine, func(t TeamTemplate) bool { return t.Id == request.Template && t.MayManage && t.Name != d.Name }) {
		ents, err := s.entitlements.For(ctx, session.UserID)
		if err != nil {
			return nil, err
		}
		no, err := s.badTemplateName(ctx, session.UserID, ents, d.Name)
		if err != nil {
			return nil, err
		} else if no != nil {
			r, _ := teamTemplateRefusal(no)
			return r, nil
		}
	}
	_, err = s.igloos.EditTeamTemplate(ctx, request.Template, d, igloos.TemplateManager{Person: session.UserID}, s.adminEvent(ctx))
	t, no, err := s.afterTemplate(ctx, session, request.Template, err)
	if no != nil {
		return *no, nil
	}
	return ChangeTeamTemplate200JSONResponse(t), err
}

// SetTeamTemplateStatus marks a version for the owners of its group.
func (s *Server) SetTeamTemplateStatus(ctx context.Context, request SetTeamTemplateStatusRequestObject) (SetTeamTemplateStatusResponseObject, error) {
	session, ok := currentSession(ctx)
	if no := s.noTeamTemplates(session, ok); no != nil {
		return *no, nil
	}
	_, err := s.igloos.ChangeTeamTemplate(ctx, request.Template, request.Version, string(request.Body.Status), igloos.TemplateManager{Person: session.UserID}, s.adminEvent(ctx))
	t, no, err := s.afterTemplate(ctx, session, request.Template, err)
	if no != nil {
		return *no, nil
	}
	return SetTeamTemplateStatus200JSONResponse(t), err
}

// DeleteTeamTemplateVersion deletes a version for the owners of its group.
func (s *Server) DeleteTeamTemplateVersion(ctx context.Context, request DeleteTeamTemplateVersionRequestObject) (DeleteTeamTemplateVersionResponseObject, error) {
	session, ok := currentSession(ctx)
	if no := s.noTeamTemplates(session, ok); no != nil {
		return *no, nil
	}
	err := s.igloos.DeleteTeamTemplate(ctx, request.Template, request.Version, igloos.TemplateManager{Person: session.UserID}, s.adminEvent(ctx))
	if r, ok := teamTemplateRefusal(err); ok {
		return r, nil
	}
	return DeleteTeamTemplateVersion204Response{}, err
}

// DeleteAnyTeamTemplateVersion deletes a version for a manager of templates.
func (s *Server) DeleteAnyTeamTemplateVersion(ctx context.Context, request DeleteAnyTeamTemplateVersionRequestObject) (DeleteAnyTeamTemplateVersionResponseObject, error) {
	session, ok := currentSession(ctx)
	if no := s.noTeamTemplates(session, ok); no != nil {
		return *no, nil
	}
	err := s.igloos.DeleteTeamTemplate(ctx, request.Template, request.Version, igloos.TemplateManager{Person: session.UserID, All: true}, s.adminEvent(ctx))
	if r, ok := teamTemplateRefusal(err); ok {
		return r, nil
	}
	return DeleteAnyTeamTemplateVersion204Response{}, err
}

func (r refused) VisitGetPublishTemplateChoicesResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitPublishTemplateResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r refused) VisitGetTemplatePublishResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitDecideTemplatePublishResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitWithdrawTemplatePublishResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeTeamTemplateResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitSetTeamTemplateStatusResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitDeleteTeamTemplateVersionResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitDeleteAnyTeamTemplateVersionResponse(w http.ResponseWriter) error {
	return r.write(w)
}
