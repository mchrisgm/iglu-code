package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
)

// ListRuntimeRollouts lists the staged patch rollouts (spec §12.22).
func (s *Server) ListRuntimeRollouts(ctx context.Context, _ ListRuntimeRolloutsRequestObject) (ListRuntimeRolloutsResponseObject, error) {
	out := ListRuntimeRollouts200JSONResponse{Rollouts: []RuntimeRollout{}}
	if s.runtimes == nil {
		return out, nil
	}
	all, err := s.runtimes.Rollouts(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		out.Rollouts = append(out.Rollouts, s.rollout(r))
	}
	return out, nil
}

func (s *Server) rollout(r runtimes.Rollout) RuntimeRollout {
	out := RuntimeRollout{Lang: r.Lang, Version: r.Version, Stage: RuntimeRolloutStage(r.Stage), StartedAt: r.StartedAt.Time, StageAt: r.StageAt.Time,
		PausedReason: r.PausedReason, Updated: int(r.Updated), Failed: int(r.Failed)}
	if r.CompletedAt.Valid {
		out.CompletedAt = &r.CompletedAt.Time
	}
	if !r.CompletedAt.Valid && r.PausedReason == "" && r.Stage < 100 {
		var hours int
		if err := s.settings.Decode("runtimes.rollout_stage_hours", &hours); err == nil {
			next := r.StageAt.Time.Add(time.Duration(hours) * time.Hour)
			out.NextStageAt = &next
		}
	}
	return out
}

// PauseRuntimeRollout stops a rollout reaching more igloos.
func (s *Server) PauseRuntimeRollout(ctx context.Context, request PauseRuntimeRolloutRequestObject) (PauseRuntimeRolloutResponseObject, error) {
	reason := "Paused by an admin."
	if request.Body != nil && request.Body.Reason != nil && strings.TrimSpace(*request.Body.Reason) != "" {
		reason = strings.TrimSpace(*request.Body.Reason)
	}
	return s.rolloutChange(ctx, "runtime.rollout.pause", request.Lang, request.Version, reason, func() (runtimes.Rollout, error) {
		return s.runtimes.Pause(ctx, request.Lang, request.Version, reason)
	})
}

// ResumeRuntimeRollout restarts a paused rollout.
func (s *Server) ResumeRuntimeRollout(ctx context.Context, request ResumeRuntimeRolloutRequestObject) (ResumeRuntimeRolloutResponseObject, error) {
	return s.rolloutChange(ctx, "runtime.rollout.resume", request.Lang, request.Version, "", func() (runtimes.Rollout, error) {
		return s.runtimes.Resume(ctx, request.Lang, request.Version)
	})
}

// rolloutAnswer is the one shape both pause and resume answer with.
type rolloutAnswer RuntimeRollout

func (r rolloutAnswer) VisitPauseRuntimeRolloutResponse(w http.ResponseWriter) error {
	return PauseRuntimeRollout200JSONResponse(r).VisitPauseRuntimeRolloutResponse(w)
}

func (r rolloutAnswer) VisitResumeRuntimeRolloutResponse(w http.ResponseWriter) error {
	return ResumeRuntimeRollout200JSONResponse(r).VisitResumeRuntimeRolloutResponse(w)
}

type rolloutResponse interface {
	PauseRuntimeRolloutResponseObject
	ResumeRuntimeRolloutResponseObject
}

func (s *Server) rolloutChange(ctx context.Context, action, lang, version, reason string, change func() (runtimes.Rollout, error)) (rolloutResponse, error) {
	if s.runtimes == nil {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "Iglu has no runtime catalogue."}}, nil
	}
	r, err := change()
	var no *runtimes.Refusal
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
	s.record(ctx, audit.Event{Action: action, TargetType: "runtime", TargetID: lang + " " + version, Outcome: audit.Success, Details: details})
	return rolloutAnswer(s.rollout(r)), nil
}

func (r refused) VisitPauseRuntimeRolloutResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r refused) VisitResumeRuntimeRolloutResponse(w http.ResponseWriter) error { return r.write(w) }
