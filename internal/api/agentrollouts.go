package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
)

// ListAgentRollouts shows which agents igloos run and how their rollouts go
// (spec §15.4).
func (s *Server) ListAgentRollouts(ctx context.Context, _ ListAgentRolloutsRequestObject) (ListAgentRolloutsResponseObject, error) {
	out := ListAgentRollouts200JSONResponse{Agents: []AgentInUse{}, Rollouts: []AgentRollout{}, Failures: []AgentRolloutFailure{}}
	if s.igloos == nil {
		return out, nil
	}
	st, err := s.igloos.AgentStatus(ctx)
	if err != nil {
		return nil, err
	}
	out.Version, out.Hold = st.Version, st.Hold
	for _, a := range st.Agents {
		out.Agents = append(out.Agents, AgentInUse{Version: a.AgentVersion, Protocol: int(a.AgentProtocol), Supported: agentapi.Supported(int(a.AgentProtocol)), Igloos: int(a.Igloos)})
	}
	for _, r := range st.Rollouts {
		out.Rollouts = append(out.Rollouts, s.agentRollout(r))
	}
	for _, f := range st.Failures {
		out.Failures = append(out.Failures, AgentRolloutFailure{IglooId: f.ID.Bytes, Name: f.Name, Owner: f.OwnerName, At: f.At.Time, Error: f.Error})
	}
	return out, nil
}

func (s *Server) agentRollout(r igloos.AgentRollout) AgentRollout {
	out := AgentRollout{Version: r.Version, Stage: AgentRolloutStage(r.Stage), StartedAt: r.StartedAt.Time, StartedBy: r.StartedBy, StageAt: r.StageAt.Time,
		PausedReason: r.PausedReason, PausedByIglu: r.PausedAt.Valid, Updated: int(r.Updated), Failed: int(r.Failed), Waiting: int(r.Waiting)}
	if r.CompletedAt.Valid {
		out.CompletedAt = &r.CompletedAt.Time
	}
	if !r.CompletedAt.Valid && r.PausedReason == "" && r.Stage < 100 && r.Updated > 0 {
		since := r.StageAt.Time
		if r.FirstAt.Valid {
			since = r.FirstAt.Time
		}
		var hours int
		if err := s.settings.Decode("upgrades.rollout_stage_hours", &hours); err == nil {
			next := since.Add(time.Duration(hours) * time.Hour)
			out.NextStageAt = &next
		}
	}
	return out
}

// StartAgentRollout starts the rollout of the agent this Iglu came with.
func (s *Server) StartAgentRollout(ctx context.Context, _ StartAgentRolloutRequestObject) (StartAgentRolloutResponseObject, error) {
	if s.igloos == nil {
		return s.agentRolloutChange(ctx, "", "", igloos.AgentRollout{}, igloos.ErrNoAgent)
	}
	session, _ := currentSession(ctx)
	var by pgtype.UUID
	if err := by.Scan(session.UserID); err != nil {
		return nil, err
	}
	r, err := s.igloos.StartAgentRollout(ctx, by)
	return s.agentRolloutChange(ctx, "agent.rollout.start", "", r, err)
}

// PauseAgentRollout stops a rollout reaching more igloos.
func (s *Server) PauseAgentRollout(ctx context.Context, request PauseAgentRolloutRequestObject) (PauseAgentRolloutResponseObject, error) {
	if s.igloos == nil {
		return s.agentRolloutChange(ctx, "", "", igloos.AgentRollout{}, igloos.ErrRolloutNotFound)
	}
	reason := "Paused by an admin."
	if request.Body != nil && request.Body.Reason != nil && strings.TrimSpace(*request.Body.Reason) != "" {
		reason = strings.TrimSpace(*request.Body.Reason)
	}
	r, err := s.igloos.PauseAgentRollout(ctx, request.Version, reason)
	return s.agentRolloutChange(ctx, "agent.rollout.pause", reason, r, err)
}

// ResumeAgentRollout restarts a paused rollout.
func (s *Server) ResumeAgentRollout(ctx context.Context, request ResumeAgentRolloutRequestObject) (ResumeAgentRolloutResponseObject, error) {
	if s.igloos == nil {
		return s.agentRolloutChange(ctx, "", "", igloos.AgentRollout{}, igloos.ErrRolloutNotFound)
	}
	r, err := s.igloos.ResumeAgentRollout(ctx, request.Version)
	return s.agentRolloutChange(ctx, "agent.rollout.resume", "", r, err)
}

type agentRolloutResponse interface {
	StartAgentRolloutResponseObject
	PauseAgentRolloutResponseObject
	ResumeAgentRolloutResponseObject
}

func (s *Server) agentRolloutChange(ctx context.Context, action, reason string, r igloos.AgentRollout, err error) (agentRolloutResponse, error) {
	var no *igloos.Refusal
	if errors.As(err, &no) {
		code := http.StatusConflict
		if no.Code == "not_found" {
			code = http.StatusNotFound
		}
		return refused{status: code, body: Error{Error: no.Code, Message: no.Message}}, nil
	}
	if err != nil {
		return nil, err
	}
	details := map[string]any{"stage": r.Stage}
	if reason != "" {
		details["reason"] = reason
	}
	s.record(ctx, audit.Event{Action: action, TargetType: "agent", TargetID: r.Version, Outcome: audit.Success, Details: details})
	return agentRolloutAnswer(s.agentRollout(r)), nil
}

// agentRolloutAnswer is the one shape that starting, pausing and resuming answer with.
type agentRolloutAnswer AgentRollout

func (r agentRolloutAnswer) VisitStartAgentRolloutResponse(w http.ResponseWriter) error {
	return StartAgentRollout200JSONResponse(r).VisitStartAgentRolloutResponse(w)
}

func (r agentRolloutAnswer) VisitPauseAgentRolloutResponse(w http.ResponseWriter) error {
	return PauseAgentRollout200JSONResponse(r).VisitPauseAgentRolloutResponse(w)
}

func (r agentRolloutAnswer) VisitResumeAgentRolloutResponse(w http.ResponseWriter) error {
	return ResumeAgentRollout200JSONResponse(r).VisitResumeAgentRolloutResponse(w)
}

func (r refused) VisitStartAgentRolloutResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r refused) VisitPauseAgentRolloutResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r refused) VisitResumeAgentRolloutResponse(w http.ResponseWriter) error { return r.write(w) }
