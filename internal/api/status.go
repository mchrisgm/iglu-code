package api

import (
	"context"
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
	out := StatusPage{Status: StatusState(st.State), UpdatedAt: st.UpdatedAt, Components: make([]struct {
		Id      string      `json:"id"`
		Message *string     `json:"message,omitempty"`
		Name    string      `json:"name"`
		State   StatusState `json:"state"`
	}, len(st.Components))}
	for i, c := range st.Components {
		out.Components[i].Id, out.Components[i].Name, out.Components[i].State = c.ID, c.Name, StatusState(c.State)
		if c.Message != "" {
			out.Components[i].Message = &c.Message
		}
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
