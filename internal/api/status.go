package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/status"
)

// statusOpen reports whether the caller may see the status page: anyone
// while status.public_on_lan is on, otherwise signed-in people (spec §19.6).
// A setting that cannot be read keeps the page to signed-in people.
func (s *Server) statusOpen(ctx context.Context) bool {
	if _, ok := currentSession(ctx); ok {
		return true
	}
	open := false
	if s.settings != nil {
		if err := s.settings.Decode("status.public_on_lan", &open); err != nil {
			slog.ErrorContext(ctx, "cannot read a setting; the status page is for signed-in people", "event", "settings.read_failed", "key", "status.public_on_lan", "error", err.Error())
			open = false
		}
	}
	return open
}

var errNoStatus = errors.New("status page not configured")

func (s *Server) currentStatus(ctx context.Context) (status.Status, error) {
	if s.status == nil {
		return status.Status{}, errNoStatus
	}
	return s.status.Current(ctx)
}

// GetStatusPage serves /status (spec §19.6).
func (s *Server) GetStatusPage(ctx context.Context, _ GetStatusPageRequestObject) (GetStatusPageResponseObject, error) {
	x := ctx.Value(exchangeKey{}).(exchange)
	open := s.statusOpen(ctx)
	var st status.Status
	if open {
		var err error
		if st, err = s.currentStatus(ctx); err != nil {
			return nil, err
		}
	}
	h := x.w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", strings.Replace(contentSecurityPolicy, "style-src 'self'", "style-src "+status.StyleHash, 1))
	if open {
		x.w.WriteHeader(http.StatusOK)
	} else {
		x.w.WriteHeader(http.StatusUnauthorized)
	}
	if err := status.Render(x.w, st, !open); err != nil {
		slog.WarnContext(ctx, "status page not sent", "event", "status.write_failed", "error", err.Error())
	}
	return nil, nil
}

// GetStatus serves /status.json (spec §19.6).
func (s *Server) GetStatus(ctx context.Context, _ GetStatusRequestObject) (GetStatusResponseObject, error) {
	if !s.statusOpen(ctx) {
		return GetStatus401JSONResponse{unauthenticated}, nil
	}
	st, err := s.currentStatus(ctx)
	if err != nil {
		return nil, err
	}
	// The status package writes /status.json's shape, as the static copy
	// needs it; reading it back keeps the two the same.
	raw, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	var out StatusPage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return GetStatus200JSONResponse(out), nil
}

const statusMessageMax = 280

// SetStatusOverride sets a component's state by hand (spec §19.6).
func (s *Server) SetStatusOverride(ctx context.Context, request SetStatusOverrideRequestObject) (SetStatusOverrideResponseObject, error) {
	in := request.Body
	bad := func(msg string) (SetStatusOverrideResponseObject, error) {
		return SetStatusOverride400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: msg}}, nil
	}
	o := status.Override{Component: request.Component, State: status.State(in.State)}
	if !o.State.Valid() {
		return bad("The state must be operational, degraded, outage or maintenance.")
	}
	if in.Message != nil {
		o.Message = strings.TrimSpace(*in.Message)
	}
	if utf8.RuneCountInString(o.Message) > statusMessageMax || strings.ContainsFunc(o.Message, unicode.IsControl) {
		return bad("The message must be one line of at most 280 characters.")
	}
	if in.ExpiresAt != nil {
		if !in.ExpiresAt.After(time.Now()) {
			return bad("The end time must be in the future.")
		}
		o.ExpiresAt = *in.ExpiresAt
	}
	found, err := s.isStatusComponent(ctx, o.Component)
	if err != nil {
		return nil, err
	}
	if !found {
		return SetStatusOverride404JSONResponse{Error: "not_found", Message: "There is no component with that id."}, nil
	}
	session, _ := currentSession(ctx)
	if err := s.statusStore.Set(ctx, o, session.UserID); err != nil {
		return nil, err
	}
	s.status.Forget()
	details := map[string]any{"state": o.State, "message": o.Message}
	if !o.ExpiresAt.IsZero() {
		details["expires_at"] = o.ExpiresAt
	}
	s.record(ctx, audit.Event{Action: "status.override_set", TargetType: "status_component", TargetID: o.Component, Outcome: audit.Success, Details: details})
	return SetStatusOverride204Response{}, nil
}

// ClearStatusOverride goes back to the worked-out state.
func (s *Server) ClearStatusOverride(ctx context.Context, request ClearStatusOverrideRequestObject) (ClearStatusOverrideResponseObject, error) {
	if s.statusStore == nil {
		return nil, errNoStatus
	}
	err := s.statusStore.Clear(ctx, request.Component)
	switch {
	case errors.Is(err, status.ErrNoOverride):
		return ClearStatusOverride404JSONResponse{Error: "not_found", Message: "That component has no override."}, nil
	case err != nil:
		return nil, err
	}
	s.status.Forget()
	s.record(ctx, audit.Event{Action: "status.override_cleared", TargetType: "status_component", TargetID: request.Component, Outcome: audit.Success})
	return ClearStatusOverride204Response{}, nil
}

// isStatusComponent reports whether the page shows a component with id.
func (s *Server) isStatusComponent(ctx context.Context, id string) (bool, error) {
	if s.statusStore == nil {
		return false, errNoStatus
	}
	st, err := s.currentStatus(ctx)
	if err != nil {
		return false, err
	}
	for _, c := range st.Components {
		if c.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func incidentList(in []status.Incident) []StatusIncident {
	out := make([]StatusIncident, len(in))
	for i, inc := range in {
		out[i] = incidentOf(inc)
	}
	return out
}

func incidentOf(i status.Incident) StatusIncident {
	out := StatusIncident{Id: uuidOf(i.ID), Kind: StatusIncidentKind(i.Kind), Title: i.Title, Body: i.Body, Components: i.Components,
		Impact: StatusState(i.Impact), StartsAt: i.StartsAt, EndsAt: i.EndsAt, ResolvedAt: i.ResolvedAt,
		Version: i.Version, CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt}
	if out.Components == nil {
		out.Components = []string{}
	}
	out.Updates = make([]struct {
		At   time.Time `json:"at"`
		Body string    `json:"body"`
	}, len(i.Updates))
	for j, u := range i.Updates {
		out.Updates[j].At, out.Updates[j].Body = u.At, u.Body
	}
	return out
}

// ListStatusOverrides lists the overrides in force.
func (s *Server) ListStatusOverrides(ctx context.Context, _ ListStatusOverridesRequestObject) (ListStatusOverridesResponseObject, error) {
	if s.statusStore == nil {
		return nil, errNoStatus
	}
	found, err := s.statusStore.Overrides(ctx)
	if err != nil {
		return nil, err
	}
	out := ListStatusOverrides200JSONResponse{}
	out.Overrides = make([]struct {
		Component string      `json:"component"`
		ExpiresAt *time.Time  `json:"expires_at,omitempty"`
		Message   string      `json:"message"`
		State     StatusState `json:"state"`
	}, len(found))
	for i, o := range found {
		out.Overrides[i].Component, out.Overrides[i].Message, out.Overrides[i].State = o.Component, o.Message, StatusState(o.State)
		if !o.ExpiresAt.IsZero() {
			end := o.ExpiresAt
			out.Overrides[i].ExpiresAt = &end
		}
	}
	return out, nil
}

// ListStatusIncidents lists posts open, upcoming or from the last 90 days.
func (s *Server) ListStatusIncidents(ctx context.Context, _ ListStatusIncidentsRequestObject) (ListStatusIncidentsResponseObject, error) {
	if s.statusStore == nil {
		return nil, errNoStatus
	}
	found, err := s.statusStore.Incidents(ctx, time.Now().Add(-status.History))
	if err != nil {
		return nil, err
	}
	return ListStatusIncidents200JSONResponse{Incidents: incidentList(found)}, nil
}

// checkPost validates a post against the components the page shows now.
func (s *Server) checkPost(ctx context.Context, i *status.Incident) (field, problem string, err error) {
	st, err := s.currentStatus(ctx)
	if err != nil {
		return "", "", err
	}
	field, problem = i.Check(st.Components)
	return field, problem, nil
}

// CreateStatusIncident posts an incident or schedules maintenance.
func (s *Server) CreateStatusIncident(ctx context.Context, request CreateStatusIncidentRequestObject) (CreateStatusIncidentResponseObject, error) {
	if s.statusStore == nil {
		return nil, errNoStatus
	}
	in := request.Body
	inc := status.Incident{Kind: string(in.Kind), Title: in.Title, Impact: status.Degraded, StartsAt: time.Now(), EndsAt: in.EndsAt}
	if in.Kind != StatusIncidentDraftKindIncident && in.Kind != StatusIncidentDraftKindMaintenance {
		return CreateStatusIncident400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: "The kind is incident or maintenance.", Details: &map[string]any{"field": "kind"}}}, nil
	}
	if in.Body != nil {
		inc.Body = *in.Body
	}
	if in.Components != nil {
		inc.Components = *in.Components
	}
	if in.Impact != nil {
		inc.Impact = status.State(*in.Impact)
	}
	switch {
	case in.StartsAt != nil:
		inc.StartsAt = *in.StartsAt
	case inc.Kind == status.KindMaintenance:
		return CreateStatusIncident400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: "Scheduled maintenance needs a start time.", Details: &map[string]any{"field": "starts_at"}}}, nil
	}
	field, problem, err := s.checkPost(ctx, &inc)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		return CreateStatusIncident400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: problem, Details: &map[string]any{"field": field}}}, nil
	}
	session, _ := currentSession(ctx)
	var id string
	err = s.together(ctx, func(ctx context.Context) (err error) {
		if id, err = s.statusStore.CreateIncident(ctx, inc, session.UserID); err != nil {
			return err
		}
		s.record(ctx, audit.Event{Action: "status.incident_create", TargetType: "status_incident", TargetID: id, Outcome: audit.Success,
			Details: map[string]any{"kind": inc.Kind, "title": inc.Title, "components": inc.Components, "impact": inc.Impact}})
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.status.Forget()
	made, err := s.statusStore.Incident(ctx, id)
	if err != nil {
		return nil, err
	}
	return CreateStatusIncident201JSONResponse(incidentOf(made)), nil
}

// ChangeStatusIncident edits a post, adds an update, or resolves it.
func (s *Server) ChangeStatusIncident(ctx context.Context, request ChangeStatusIncidentRequestObject) (ChangeStatusIncidentResponseObject, error) {
	if s.statusStore == nil {
		return nil, errNoStatus
	}
	inc, err := s.statusStore.Incident(ctx, request.Incident.String())
	if errors.Is(err, status.ErrNoIncident) {
		return ChangeStatusIncident404JSONResponse{Error: "not_found", Message: "There is no incident with that id."}, nil
	} else if err != nil {
		return nil, err
	}
	in := request.Body
	bad := func(field, msg string) (ChangeStatusIncidentResponseObject, error) {
		return ChangeStatusIncident400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: msg, Details: &map[string]any{"field": field}}}, nil
	}
	changed := []string{}
	if in.Title != nil {
		inc.Title, changed = *in.Title, append(changed, "title")
	}
	if in.Body != nil {
		inc.Body, changed = *in.Body, append(changed, "body")
	}
	if in.Components != nil {
		inc.Components, changed = *in.Components, append(changed, "components")
	}
	if in.Impact != nil {
		inc.Impact, changed = status.State(*in.Impact), append(changed, "impact")
	}
	if in.StartsAt != nil {
		inc.StartsAt, changed = *in.StartsAt, append(changed, "starts_at")
	}
	if in.EndsAt != nil {
		inc.EndsAt, changed = in.EndsAt, append(changed, "ends_at")
	}
	note := ""
	if in.Update != nil {
		note = strings.TrimSpace(*in.Update)
		if utf8.RuneCountInString(note) > status.BodyMax {
			return bad("update", "An update can be at most 10,000 characters.")
		}
	}
	resolved := in.Resolve != nil && *in.Resolve
	if in.Resolve != nil && !*in.Resolve && inc.ResolvedAt != nil {
		return bad("resolve", "A resolved incident cannot be reopened. Post a new one.")
	}
	if resolved && inc.ResolvedAt == nil {
		now := time.Now()
		inc.ResolvedAt = &now
	}
	// Components it already had stay valid: the page leaves its nodes out
	// while Proxmox is away, which is when their post needs updates.
	if in.Components == nil {
		if field, problem := inc.Check(nil); problem != "" {
			return bad(field, problem)
		}
	} else if field, problem, err := s.checkPost(ctx, &inc); err != nil {
		return nil, err
	} else if problem != "" {
		return bad(field, problem)
	}
	session, _ := currentSession(ctx)
	err = s.recording(ctx, audit.Event{Action: "status.incident_change", TargetType: "status_incident", TargetID: inc.ID, Outcome: audit.Success,
		Details: map[string]any{"changed": changed, "update": note != "", "resolved": resolved}}, func(ctx context.Context) error {
		return s.statusStore.ChangeIncident(ctx, inc, in.Version, note, session.UserID)
	})
	switch {
	case errors.Is(err, status.ErrStale):
		return ChangeStatusIncident409JSONResponse{Error: "stale", Message: "Someone else changed this post. Reload it and make your change again."}, nil
	case err != nil:
		return nil, err
	}
	s.status.Forget()
	after, err := s.statusStore.Incident(ctx, inc.ID)
	if err != nil {
		return nil, err
	}
	return ChangeStatusIncident200JSONResponse(incidentOf(after)), nil
}

// GetStatusFeed serves /status/feed.atom (spec §19.6).
func (s *Server) GetStatusFeed(ctx context.Context, _ GetStatusFeedRequestObject) (GetStatusFeedResponseObject, error) {
	if !s.statusOpen(ctx) {
		return GetStatusFeed401JSONResponse{unauthenticated}, nil
	}
	st, err := s.currentStatus(ctx)
	if err != nil {
		return nil, err
	}
	x := ctx.Value(exchangeKey{}).(exchange)
	x.w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
	x.w.WriteHeader(http.StatusOK)
	if err := status.Feed(x.w, st, s.status.BaseURL()); err != nil {
		slog.WarnContext(ctx, "status feed not sent", "event", "status.write_failed", "error", err.Error())
	}
	return nil, nil
}
