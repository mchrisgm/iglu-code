package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// dataView is what a person's rules give them over the catalogue (§8.3).
type dataView = datasources.View

// dataViewOf works out userID's data options and grants now.
func (s *Server) dataViewOf(ctx context.Context, userID string) (dataView, error) {
	return s.dataCheck.View(ctx, userID)
}

// ListMyDataSources lists the sources the person may use or ask for.
func (s *Server) ListMyDataSources(ctx context.Context, _ ListMyDataSourcesRequestObject) (ListMyDataSourcesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMyDataSources401JSONResponse{unauthenticated}, nil
	}
	v, err := s.dataViewOf(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	mine, err := s.dataAccess.Mine(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	pending := map[string]string{}
	for _, r := range mine {
		if r.Status == "pending" {
			pending[r.Source] = r.ID
		}
	}
	var owners []string
	for _, src := range v.Sources {
		owners = append(owners, src.Owners...)
	}
	names, err := s.dataAccess.Names(ctx, owners)
	if err != nil {
		return nil, err
	}
	out := []MyDataSource{}
	gates := []string{}
	for _, src := range v.Sources {
		if v.Barred[src.Slug] {
			continue
		}
		opts := v.Options[src.Slug]
		for _, o := range opts {
			for _, c := range o.All {
				for _, t := range c.RequireTutorials {
					if !slices.Contains(gates, t) {
						gates = append(gates, t)
					}
				}
			}
		}
		g, granted := datasources.Strongest(v.Grants[src.Slug])
		needsMicrosoft := v.NeedsMicrosoft[src.Slug]
		if !src.Enabled || (len(opts) == 0 && !granted && !needsMicrosoft && !src.Discoverable) {
			continue
		}
		row := MyDataSource{Slug: src.Slug, Name: src.Name, Description: src.Description, Type: DataSourceType(src.Type), Environment: src.Environment,
			Classification: src.Classification, Owners: people(src.Owners, names), Tags: src.Tags, DocsUrl: src.DocsURL, Options: []DataOption{}, NeedsMicrosoft: needsMicrosoft}
		for _, o := range opts {
			if len(o.Subpaths) == 0 { // then it opens these
				o.Subpaths = src.Config.SubpathsAllowed
			}
			row.Options = append(row.Options, dataOption(o))
		}
		if granted {
			if len(g.Subpaths) == 0 {
				g.Subpaths = src.Config.SubpathsAllowed
			}
			row.Grant = &DataGrant{Id: uuidOf(g.ID), Source: g.Source, Mode: DataGrantMode(g.Mode), AuthMode: DataAuthMode(g.AuthMode),
				Subpaths: nonNil(g.Subpaths), ApprovedAt: g.ApprovedAt, ExpiresAt: g.ExpiresAt}
		}
		if id, ok := pending[src.Slug]; ok {
			u := uuidOf(id)
			row.PendingRequest = &u
		}
		out = append(out, row)
	}
	tutorials, err := s.gateTutorials(ctx, session.UserID, gates)
	if err != nil {
		return nil, err
	}
	return ListMyDataSources200JSONResponse{Sources: out, Tutorials: tutorials}, nil
}

func dataOption(o datasources.Option) DataOption {
	out := DataOption{Mode: DataOptionMode(o.Mode), AuthMode: DataAuthMode(o.AuthMode), RequiresApproval: DataOptionRequiresApproval(o.RequiresApproval),
		MaxGrantDays: o.MaxGrantDays, AutoAttach: o.AutoAttach, Subpaths: nonNil(o.Subpaths), Applied: nonNil(o.Applied),
		Rule:       DataRuleOrigin{Policy: o.From.Policy, PolicyId: optional(o.From.PolicyID), Group: optional(o.From.Group), Version: o.From.Version},
		Conditions: []DataConditions{}}
	for _, c := range o.All {
		out.Conditions = append(out.Conditions, dataConditions(c))
	}
	return out
}

func dataConditions(c datasources.Conditions) DataConditions {
	out := DataConditions{Templates: optionalList(c.Templates), Hours: optional(c.Hours), RequireTutorials: optionalList(c.RequireTutorials)}
	if c.MaxFileDownload != "" {
		v := DataConditionsMaxFileDownload(c.MaxFileDownload)
		out.MaxFileDownload = &v
	}
	if c.MaxSiteExposure != "" {
		v := DataConditionsMaxSiteExposure(c.MaxSiteExposure)
		out.MaxSiteExposure = &v
	}
	if len(c.NetworkModes) > 0 {
		modes := make([]DataConditionsNetworkModes, len(c.NetworkModes))
		for i, m := range c.NetworkModes {
			modes[i] = DataConditionsNetworkModes(m)
		}
		out.NetworkModes = &modes
	}
	if c.RequireCommandAudit {
		out.RequireCommandAudit = &c.RequireCommandAudit
	}
	if c.MaxAttachedIgloos > 0 {
		out.MaxAttachedIgloos = &c.MaxAttachedIgloos
	}
	return out
}

func optionalList(l []string) *[]string {
	if len(l) == 0 {
		return nil
	}
	return &l
}

func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

func people(ids []string, names map[string]string) []PersonRef {
	out := make([]PersonRef, 0, len(ids))
	for _, id := range ids {
		out = append(out, PersonRef{Id: uuidOf(id), Name: names[id]})
	}
	return out
}

func person(id string, names map[string]string) *PersonRef {
	if id == "" {
		return nil
	}
	return &PersonRef{Id: uuidOf(id), Name: names[id]}
}

// ListDataAccessRequests lists the person's requests and those waiting for them.
func (s *Server) ListDataAccessRequests(ctx context.Context, _ ListDataAccessRequestsRequestObject) (ListDataAccessRequestsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListDataAccessRequests401JSONResponse{unauthenticated}, nil
	}
	mine, err := s.dataAccess.Mine(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	queue, err := s.dataToDecide(ctx, session)
	if err != nil {
		return nil, err
	}
	a, err := s.dataRequests(ctx, mine)
	if err != nil {
		return nil, err
	}
	b, err := s.dataRequests(ctx, queue)
	if err != nil {
		return nil, err
	}
	for i := range b {
		if b[i].Context, err = s.dataRequestContext(ctx, queue[i]); err != nil {
			return nil, err
		}
	}
	return ListDataAccessRequests200JSONResponse{Mine: a, ToDecide: b}, err
}

// dataRequestContext is what an approver weighs a request by (spec §8.4):
// the requester's groups, the target igloos' settings and the conditions that
// will apply.
func (s *Server) dataRequestContext(ctx context.Context, r datasources.Request) (*DataRequestContext, error) {
	groups, err := s.dataAccess.Groups(ctx, r.UserID)
	if err != nil {
		return nil, err
	}
	v, err := s.dataViewOf(ctx, r.UserID)
	if err != nil {
		return nil, err
	}
	out := &DataRequestContext{Groups: nonNil(groups), Conditions: []DataConditions{}}
	i := slices.IndexFunc(v.Options[r.Source], func(o datasources.Option) bool {
		return o.Mode == r.Mode && o.RequiresApproval != "none" && o.From.Policy == r.Rule.Policy
	})
	if i >= 0 {
		out.Conditions = dataOption(v.Options[r.Source][i]).Conditions
	}
	out.Igloos = []struct {
		CommandAudit bool   `json:"command_audit"`
		FileDownload string `json:"file_download"`
		Name         string `json:"name"`
		NetworkMode  string `json:"network_mode"`
	}{}
	for _, id := range r.Igloos {
		if s.igloos == nil {
			break
		}
		ig, err := s.igloos.Get(ctx, id)
		if errors.Is(err, igloos.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		set := struct {
			Network  string `json:"network.network_mode"`
			Download string `json:"features.file_download"`
			Audit    string `json:"audit.command_audit"`
		}{Network: "none", Download: "off"}
		if err := json.Unmarshal(ig.SettingsJson, &set); err != nil {
			return nil, fmt.Errorf("igloo %s settings: %w", id, err)
		}
		out.Igloos = append(out.Igloos, struct {
			CommandAudit bool   `json:"command_audit"`
			FileDownload string `json:"file_download"`
			Name         string `json:"name"`
			NetworkMode  string `json:"network_mode"`
		}{set.Audit == "commands", set.Download, ig.Name, set.Network})
	}
	return out, nil
}

// dataRequests shows requests with the names of the people in them.
func (s *Server) dataRequests(ctx context.Context, rs []datasources.Request) ([]DataAccessRequest, error) {
	var ids []string
	for _, r := range rs {
		ids = append(ids, r.UserID, r.ManagerID, r.OwnerDecidedBy, r.ManagerDecidedBy)
	}
	names, err := s.dataAccess.Names(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]DataAccessRequest, 0, len(rs))
	for _, r := range rs {
		igloos := make([]openapi_types.UUID, len(r.Igloos))
		for i, id := range r.Igloos {
			igloos[i] = uuidOf(id)
		}
		out = append(out, DataAccessRequest{Id: uuidOf(r.ID), Requester: *person(r.UserID, names), Source: r.Source, SourceName: r.SourceName,
			Mode: DataAccessRequestMode(r.Mode), AuthMode: DataAuthMode(r.AuthMode), Subpaths: nonNil(r.Subpaths), Justification: r.Justification,
			Days: r.Days, Igloos: igloos, Approval: DataAccessRequestApproval(r.Approval), Manager: person(r.ManagerID, names),
			Rule:   DataRuleOrigin{Policy: r.Rule.Policy, PolicyId: optional(r.Rule.PolicyID), Group: optional(r.Rule.Group), Version: r.Rule.Version},
			Status: DataAccessRequestStatus(r.Status), OwnerDecidedBy: person(r.OwnerDecidedBy, names), ManagerDecidedBy: person(r.ManagerDecidedBy, names),
			DecidedAt: r.DecidedAt, Note: r.Note, CreatedAt: r.CreatedAt})
	}
	err = withTickets(ctx, s, ticketing.DataAccessRequest, out, func(r *DataAccessRequest) (openapi_types.UUID, **RequestTicket) { return r.Id, &r.Ticket })
	return out, err
}

// CreateDataAccessRequest asks for access to a source.
func (s *Server) CreateDataAccessRequest(ctx context.Context, request CreateDataAccessRequestRequestObject) (CreateDataAccessRequestResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return CreateDataAccessRequest401JSONResponse{unauthenticated}, nil
	}
	b := request.Body
	v, err := s.dataViewOf(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	var src *datasources.Source
	for i := range v.Sources {
		if v.Sources[i].Slug == b.Source && v.Sources[i].Enabled {
			src = &v.Sources[i]
		}
	}
	if src == nil {
		return dataRefused(http.StatusNotFound, "not_found", "There is no such data source.", ""), nil
	}
	d := datasources.RequestDraft{Source: b.Source, Mode: string(b.Mode), Justification: b.Justification}
	if b.Subpaths != nil {
		d.Subpaths = *b.Subpaths
	}
	if b.Days != nil {
		d.Days = *b.Days
	}
	if b.Igloos != nil {
		for _, id := range *b.Igloos {
			if s.igloos == nil {
				return dataRefused(http.StatusUnprocessableEntity, "invalid", "Choose igloos of your own.", "igloos"), nil
			}
			ig, err := s.igloos.Get(ctx, id.String())
			if errors.Is(err, igloos.ErrNotFound) || (err == nil && ig.OwnerID.String() != session.UserID) {
				return dataRefused(http.StatusUnprocessableEntity, "invalid", "Choose igloos of your own.", "igloos"), nil
			}
			if err != nil {
				return nil, err
			}
			d.Igloos = append(d.Igloos, id.String())
		}
	}
	r, err := s.dataAccess.Request(ctx, session.UserID, d, *src, v.Options[src.Slug])
	if ref, ok := dataRequestRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "data_request.create", TargetType: "data_access_request", TargetID: r.ID, Outcome: audit.Success,
		Details: map[string]any{"source": r.Source, "mode": r.Mode, "days": r.Days, "approval": r.Approval, "rule": r.Rule, "justification": r.Justification}})
	deciders := src.Owners
	if r.ManagerID != "" {
		deciders = append(deciders, r.ManagerID)
	}
	if deciders, err = s.sameSide(ctx, session.UserID, without(deciders, session.UserID)); err != nil {
		return nil, err
	}
	s.tell(ctx, deciders, notify.Notice{Kind: notify.DataRequestPending, Link: "/requests", Asks: ticketing.DataAccessRequest,
		Title: session.DisplayName + " asked for " + src.Name,
		Body:  fmt.Sprintf("%s access for %d days. %s", modeWords[r.Mode], r.Days, r.Justification)})
	out, err := s.dataRequests(ctx, []datasources.Request{r})
	if err != nil {
		return nil, err
	}
	return CreateDataAccessRequest201JSONResponse(out[0]), nil
}

// dataToDecide is the open data requests the caller may decide: never one
// from across an information barrier (spec §5.9).
func (s *Server) dataToDecide(ctx context.Context, session identity.Session) ([]datasources.Request, error) {
	queue, err := s.dataAccess.ToDecide(ctx, session.UserID)
	if err != nil || len(queue) == 0 {
		return queue, err
	}
	barred, err := s.barred(ctx, session)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(queue, func(r datasources.Request) bool { return barred[r.UserID] }), nil
}

// sameSide leaves out of approvers those a barrier keeps requester from,
// unless the approver is exempt: a request is never routed across one (spec
// §5.9).
func (s *Server) sameSide(ctx context.Context, requester string, approvers []string) ([]string, error) {
	if s.barriers == nil {
		return approvers, nil
	}
	var out []string
	for _, a := range approvers {
		stop, err := s.barriers.Check(ctx, a, requester)
		if err != nil {
			return nil, err
		}
		if stop != nil && s.roles != nil {
			held, err := s.roles.Effective(ctx, a, true)
			if err != nil {
				return nil, err
			}
			if slices.Contains(held.Names(), "barriers.exempt") {
				stop = nil
			}
		}
		if stop == nil {
			out = append(out, a)
		}
	}
	return out, nil
}

var modeWords = map[string]string{"read": "Read", "read_write": "Read-write"}

func without(ids []string, id string) []string {
	out := make([]string, 0, len(ids))
	for _, x := range ids {
		if x != id {
			out = append(out, x)
		}
	}
	return out
}

// WithdrawDataAccessRequest closes the person's own open request.
func (s *Server) WithdrawDataAccessRequest(ctx context.Context, request WithdrawDataAccessRequestRequestObject) (WithdrawDataAccessRequestResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return WithdrawDataAccessRequest401JSONResponse{unauthenticated}, nil
	}
	err := s.dataAccess.Withdraw(ctx, session.UserID, request.Id.String())
	if ref, ok := dataRequestRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "data_request.withdraw", TargetType: "data_access_request", TargetID: request.Id.String(), Outcome: audit.Success})
	return WithdrawDataAccessRequest204Response{}, nil
}

// DecideDataAccessRequest records an owner's or the manager's decision.
func (s *Server) DecideDataAccessRequest(ctx context.Context, request DecideDataAccessRequestRequestObject) (DecideDataAccessRequestResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return DecideDataAccessRequest401JSONResponse{unauthenticated}, nil
	}
	// A decision gives someone data access: a change, so a recent sign-in.
	if time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return stepUpRequired, nil
	}
	if no, err := s.inTicket(ctx, ticketing.DataAccessRequest, request.Id.String()); no != nil || err != nil {
		return no, err
	}
	// Approvers are not fixed when a request is made, and a barrier may stand
	// since: nobody decides across one (spec §5.9).
	queue, err := s.dataAccess.ToDecide(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, q := range queue {
		if q.ID != request.Id.String() {
			continue
		}
		stop, err := s.barrierStop(ctx, session, q.UserID, barriers.Approve)
		if err != nil {
			return nil, err
		}
		if stop != nil {
			return refused{status: http.StatusForbidden, body: Error{Error: "forbidden",
				Message: "An information barrier stands between you and this person, so their request is not yours to decide."}}, nil
		}
	}
	r, g, err := s.dataAccess.Decide(ctx, request.Id.String(), session.UserID, request.Body.Approve, deref(request.Body.Note))
	if ref, ok := dataRequestRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	if err := s.dataDecided(ctx, r, g, session.DisplayName); err != nil {
		return nil, err
	}
	out, err := s.dataRequests(ctx, []datasources.Request{r})
	if err != nil {
		return nil, err
	}
	return DecideDataAccessRequest200JSONResponse(out[0]), nil
}

// dataDecided is what follows a decision by someone.
func (s *Server) dataDecided(ctx context.Context, r datasources.Request, g *datasources.Grant, by string) error {
	details := map[string]any{"status": r.Status, "source": r.Source, "mode": r.Mode, "days": r.Days, "note": r.Note}
	if g != nil {
		details["grant_id"], details["grant_expires_at"] = g.ID, g.ExpiresAt
	}
	s.record(ctx, audit.Event{Action: "data_request.decide", TargetType: "data_access_request", TargetID: r.ID, Outcome: audit.Success, Details: details})
	if r.Status == "approved" {
		if err := s.attachApproved(ctx, r); err != nil {
			return err
		}
	}
	if r.Status != "pending" {
		n := notify.Notice{Kind: notify.DataRequestDecided, Link: "/requests", Body: r.SourceName}
		if r.Status == "approved" {
			n.Title = "Your data access request was approved"
		} else {
			n.Title, n.Severity = "Your data access request was denied", "warning"
		}
		if r.Note != "" {
			n.Body += ". " + by + " wrote: " + r.Note
		}
		s.tell(ctx, []string{r.UserID}, n)
	}
	return nil
}

var dataRequestStatus = map[string]int{
	"not_found": http.StatusNotFound, "forbidden": http.StatusForbidden, "decided": http.StatusConflict, "pending": http.StatusConflict,
	"not_needed": http.StatusConflict, "not_entitled": http.StatusUnprocessableEntity, "no_manager": http.StatusUnprocessableEntity,
	"invalid": http.StatusUnprocessableEntity, "barred": http.StatusForbidden,
}

func dataRefused(status int, code, message, field string) refused {
	r := refused{status: status, body: Error{Error: code, Message: message}}
	if field != "" {
		r.details = map[string]any{"field": field}
	}
	return r
}

func dataRequestRefusal(err error) (refused, bool) {
	var p *datasources.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	return dataRefused(dataRequestStatus[p.Code], p.Code, p.Message, p.Field), true
}

func (r refused) VisitCreateDataAccessRequestResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitWithdrawDataAccessRequestResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitDecideDataAccessRequestResponse(w http.ResponseWriter) error { return r.write(w) }

// attachApproved attaches an approved request's source to the igloos it
// named that are still the requester's, each checked as any attachment is
// (spec §8.4). One the igloo's settings block stays off; the Data tab says why.
func (s *Server) attachApproved(ctx context.Context, r datasources.Request) error {
	if s.igloos == nil {
		return nil
	}
	for _, id := range r.Igloos {
		ig, err := s.igloos.Get(ctx, id)
		if errors.Is(err, igloos.ErrNotFound) || (err == nil && ig.OwnerID.String() != r.UserID) {
			continue
		}
		if err != nil {
			return err
		}
		var settings map[string]json.RawMessage
		_ = json.Unmarshal(ig.SettingsJson, &settings)
		u, err := s.dataUseOf(ctx, r.UserID, id, ig.TemplateID, settings)
		if err != nil {
			return err
		}
		if _, err := s.attach(ctx, u, r.Source, r.Mode); err != nil && !errors.As(err, new(refusedErr)) {
			return err
		}
	}
	return nil
}

// gateTutorials says, for each tutorial a data condition names, its title
// and whether the person's pass counts now (spec §29.3).
func (s *Server) gateTutorials(ctx context.Context, userID string, ids []string) ([]GateTutorial, error) {
	out := []GateTutorial{}
	if len(ids) == 0 {
		return out, nil
	}
	cat, err := s.learning.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	var passed []string
	if s.dataCheck != nil && s.dataCheck.Passed != nil {
		if passed, err = s.dataCheck.Passed(ctx, userID); err != nil {
			return nil, err
		}
	}
	for _, id := range ids {
		title := id
		if t, ok := cat[id]; ok {
			title = t.Title
		}
		out = append(out, GateTutorial{Id: id, Title: title, Passed: slices.Contains(passed, id)})
	}
	return out, nil
}
