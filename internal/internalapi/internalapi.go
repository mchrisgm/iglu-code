// Package internalapi serves the internal listener igloos call (spec §12.3,
// §28): `:8788` on the igloo subnet only, HTTPS with Iglu's internal CA. Its
// routes are the ones tagged internal in api/openapi.yaml.
package internalapi

//go:generate go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0 -config oapi-codegen.yaml ../../api/openapi.yaml

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/api"
	"github.com/mchrisgm/iglu-code/internal/commandaudit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/jobs"
)

// RatePerMinute is the limit per igloo address (spec §31: the internal API is
// rate-limited per igloo).
const RatePerMinute = 60

// Server answers the internal routes.
type Server struct {
	igloos *igloos.Service
	routes []string
	// Artifact is the runtime store path of an artifact igloos may install,
	// by SHA-256, or "" (spec §12.22); nil serves none.
	Artifact func(ctx context.Context, sha256 string) (string, error)
	// Release is the same for the agents that came with this Iglu (spec
	// §15.4); nil serves none.
	Release func(ctx context.Context, sha256 string) (string, error)
	// Job takes an agent's report on a run of its igloo (spec §23.3); nil
	// takes none.
	Job func(ctx context.Context, igloo string, e agentapi.JobEvent) error
	// Commands takes the commands typed in an igloo (spec §12.13); nil takes
	// none.
	Commands func(ctx context.Context, igloo string, b agentapi.CommandEvents) error
}

type bearerKey struct{}

// withBearer keeps the request's bearer token for the handlers, which see
// only the parameters api/openapi.yaml declares.
func withBearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), bearerKey{}, token)))
	})
}

// New returns the internal listener's handler, with the main API's request
// IDs, access log, recovery, headers, body limit and a per-address rate limit.
func New(svc *igloos.Service) (*Server, http.Handler) {
	s := &Server{igloos: svc}
	mux := http.NewServeMux()
	strict := NewStrictHandlerWithOptions(s, nil, StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, _ error) {
			api.WriteError(w, http.StatusBadRequest, "bad_request", "The request could not be read.", nil)
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.ErrorContext(r.Context(), "internal handler failed", "event", "internal.handler_failed", "path", r.URL.Path, "error", err.Error())
			api.WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
		},
	})
	HandlerWithOptions(strict, StdHTTPServerOptions{BaseRouter: recorder{s, mux}})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		api.WriteError(w, http.StatusNotFound, "not_found", "There is nothing at this address.", nil)
	})
	return s, api.Internal(withBearer(mux), RatePerMinute)
}

type recorder struct {
	s   *Server
	mux *http.ServeMux
}

func (r recorder) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	r.s.routes = append(r.s.routes, pattern)
	r.mux.HandleFunc(pattern, h)
}

func (r recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) { r.mux.ServeHTTP(w, req) }

// EnrolIgloo implements StrictServerInterface.
func (s *Server) EnrolIgloo(ctx context.Context, req EnrolIglooRequestObject) (EnrolIglooResponseObject, error) {
	b := req.Body
	if b == nil || s.igloos == nil {
		return EnrolIgloo403JSONResponse{Error: "refused", Message: "Enrolment refused."}, nil
	}
	creds, err := s.igloos.Enrol(ctx, igloos.Enrolment{
		Source: api.ClientIP(ctx), MAC: b.Mac, Key: b.EnrolKey, BuildID: b.TemplateBuildId,
		CertSHA256: strings.ToLower(b.CertSha256), Again: b.Again != nil && *b.Again,
	})
	if errors.Is(err, igloos.ErrEnrolRefused) {
		return EnrolIgloo403JSONResponse{Error: "refused", Message: "Enrolment refused."}, nil
	}
	if err != nil {
		return nil, err
	}
	return EnrolIgloo200JSONResponse{Token: creds.Token, ControlToken: creds.Control}, nil
}

// GetServerAddresses implements StrictServerInterface.
func (s *Server) GetServerAddresses(context.Context, GetServerAddressesRequestObject) (GetServerAddressesResponseObject, error) {
	out := GetServerAddresses200JSONResponse{Addresses: []string{}}
	if s.igloos != nil && s.igloos.Internal.IsValid() {
		out.Addresses = append(out.Addresses, s.igloos.Internal.String())
		for _, a := range s.igloos.Servers {
			out.Addresses = append(out.Addresses, a.String())
		}
	}
	return out, nil
}

// GitCredential implements StrictServerInterface: the credential broker
// (spec §10). The token is never logged; refusals say why in words the
// helper shows git's user.
func (s *Server) GitCredential(ctx context.Context, req GitCredentialRequestObject) (GitCredentialResponseObject, error) {
	token, ok := strings.CutPrefix(req.Params.Authorization, "Bearer ")
	if !ok || token == "" || req.Body == nil || s.igloos == nil {
		return GitCredential401JSONResponse{Error: "unauthorized", Message: "Send the igloo's token."}, nil
	}
	got, err := s.igloos.GitCredential(ctx, igloos.GitRequest{
		Source: api.ClientIP(ctx), Token: token, Protocol: req.Body.Protocol, Host: req.Body.Host, Path: req.Body.Path,
	})
	var refused *igloos.Refusal
	switch {
	case errors.Is(err, igloos.ErrNoIgloo):
		return GitCredential401JSONResponse{Error: "unauthorized", Message: "No igloo has this token at this address."}, nil
	case errors.As(err, &refused) && refused.Code == "rate_limited":
		return GitCredential429JSONResponse{Error: refused.Code, Message: refused.Message}, nil
	case errors.As(err, &refused):
		return GitCredential403JSONResponse{Error: refused.Code, Message: refused.Message}, nil
	case err != nil:
		return nil, err
	}
	return GitCredential200JSONResponse{Username: got.Username, Password: got.Password, ExpiresAt: got.Expires}, nil
}

// GetRuntimeArtifact implements StrictServerInterface: an enrolled agent
// downloads a runtime artifact from the store (spec §12.22).
func (s *Server) GetRuntimeArtifact(ctx context.Context, req GetRuntimeArtifactRequestObject) (GetRuntimeArtifactResponseObject, error) {
	f, size, err := s.program(ctx, "runtime", req.Sha256, s.Artifact)
	switch {
	case errors.Is(err, errRefused):
		return GetRuntimeArtifact403JSONResponse{Error: "refused", Message: "Refused."}, nil
	case errors.Is(err, os.ErrNotExist):
		return GetRuntimeArtifact404JSONResponse{Error: "not_found", Message: "No runtime igloos may install has this checksum."}, nil
	case err != nil:
		return nil, err
	}
	return GetRuntimeArtifact200ApplicationoctetStreamResponse{Body: f, ContentLength: size}, nil
}

// GetReleaseProgram implements StrictServerInterface: an enrolled agent
// downloads the agent it is to become (spec §15.4).
func (s *Server) GetReleaseProgram(ctx context.Context, req GetReleaseProgramRequestObject) (GetReleaseProgramResponseObject, error) {
	f, size, err := s.program(ctx, "release", req.Sha256, s.Release)
	switch {
	case errors.Is(err, errRefused):
		return GetReleaseProgram403JSONResponse{Error: "refused", Message: "Refused."}, nil
	case errors.Is(err, os.ErrNotExist):
		return GetReleaseProgram404JSONResponse{Error: "not_found", Message: "This Iglu came with no agent that has this checksum."}, nil
	case err != nil:
		return nil, err
	}
	return GetReleaseProgram200ApplicationoctetStreamResponse{Body: f, ContentLength: size}, nil
}

var errRefused = errors.New("refused")

// program opens the file an enrolled agent asks for by its checksum. kind
// names it in the log; find gives its path, or "" when igloos may not have it.
func (s *Server) program(ctx context.Context, kind, sum string, find func(context.Context, string) (string, error)) (*os.File, int64, error) {
	token, _ := ctx.Value(bearerKey{}).(string)
	if s.igloos == nil || find == nil {
		return nil, 0, errRefused
	}
	igloo, err := s.igloos.AgentAt(ctx, api.ClientIP(ctx), token)
	if err != nil {
		return nil, 0, err
	}
	if igloo == "" {
		slog.WarnContext(ctx, kind+" download refused", "event", kind+".download_refused", "source", api.ClientIP(ctx).String())
		return nil, 0, errRefused
	}
	path, err := find(ctx, sum)
	if err != nil {
		return nil, 0, err
	}
	if path == "" {
		return nil, 0, os.ErrNotExist
	}
	f, err := os.Open(path) //nolint:gosec // a file the server chose by its SHA-256
	if errors.Is(err, os.ErrNotExist) {
		slog.ErrorContext(ctx, "a "+kind+" file that igloos may have is missing", "event", kind+".missing", "sha256", sum)
	}
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	slog.InfoContext(ctx, kind+" downloaded", "event", kind+".download", "igloo_id", igloo, "sha256", sum)
	return f, info.Size(), nil
}

// IssueDataCredential implements StrictServerInterface: the data broker
// (spec §8.6), for the agent on behalf of the igloo's iglu-data helpers.
func (s *Server) IssueDataCredential(ctx context.Context, req IssueDataCredentialRequestObject) (IssueDataCredentialResponseObject, error) {
	token, _ := ctx.Value(bearerKey{}).(string)
	refused := IssueDataCredential403JSONResponse{Error: "refused", Message: "Refused."}
	if s.igloos == nil || req.Body == nil {
		return refused, nil
	}
	igloo, err := s.igloos.AgentAt(ctx, api.ClientIP(ctx), token)
	if err != nil {
		return nil, err
	}
	if igloo == "" {
		slog.WarnContext(ctx, "data credential refused to an unknown caller", "event", "data.credential_refused", "source", api.ClientIP(ctx).String())
		return refused, nil
	}
	got, err := s.igloos.DataCredential(ctx, igloo, req.Body.Source, req.Body.Purpose)
	var p *datasources.Problem
	if errors.As(err, &p) {
		switch p.Code {
		case "rate_limited":
			return IssueDataCredential429JSONResponse{Error: p.Code, Message: p.Message}, nil
		case "invalid":
			return IssueDataCredential400JSONResponse{ErrorJSONResponse{Error: p.Code, Message: p.Message}}, nil
		}
		return IssueDataCredential403JSONResponse{Error: p.Code, Message: p.Message}, nil
	}
	if errors.Is(err, igloos.ErrNotFound) {
		return refused, nil
	}
	if err != nil {
		return nil, err
	}
	opt := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	return IssueDataCredential200JSONResponse{Source: got.Source, Type: DataSourceType(got.Type), Mode: DataCredentialIssueMode(got.Mode),
		AuthMode: DataAuthMode(got.AuthMode), Username: opt(got.Username), Password: opt(got.Password), Token: opt(got.Token),
		AccessKeyId: opt(got.AccessKeyID), SecretAccessKey: opt(got.SecretKey), SessionToken: opt(got.SessionToken), ExpiresAt: got.Expires}, nil
}

// GetStarter implements StrictServerInterface: an igloo's agent downloads
// the starter its project's initial commit needs (spec §10.1).
func (s *Server) GetStarter(ctx context.Context, _ GetStarterRequestObject) (GetStarterResponseObject, error) {
	token, _ := ctx.Value(bearerKey{}).(string)
	if s.igloos == nil {
		return GetStarter403JSONResponse{ErrorJSONResponse{Error: "refused", Message: "Refused."}}, nil
	}
	archive, err := s.igloos.Starter(ctx, api.ClientIP(ctx), token)
	switch {
	case errors.Is(err, igloos.ErrNoIgloo):
		slog.WarnContext(ctx, "starter download refused", "event", "project.starter_refused", "source", api.ClientIP(ctx).String())
		return GetStarter403JSONResponse{ErrorJSONResponse{Error: "refused", Message: "Refused."}}, nil
	case errors.Is(err, igloos.ErrNoStarter):
		return GetStarter404JSONResponse{Error: "not_found", Message: "This igloo's project owes no initial commit."}, nil
	case err != nil:
		return nil, err
	}
	return GetStarter200ApplicationgzipResponse{Body: bytes.NewReader(archive), ContentLength: int64(len(archive))}, nil
}

// ReportTutorialEvent implements StrictServerInterface: the agent reports a
// step of an in-workspace tutorial for the igloo's owner (spec §29.3).
func (s *Server) ReportTutorialEvent(ctx context.Context, req ReportTutorialEventRequestObject) (ReportTutorialEventResponseObject, error) {
	token, _ := ctx.Value(bearerKey{}).(string)
	refused := ReportTutorialEvent403JSONResponse{Error: "refused", Message: "Refused."}
	if s.igloos == nil || req.Body == nil {
		return refused, nil
	}
	igloo, err := s.igloos.AgentAt(ctx, api.ClientIP(ctx), token)
	if err != nil {
		return nil, err
	}
	if igloo == "" {
		slog.WarnContext(ctx, "tutorial event refused to an unknown caller", "event", "tutorial.event_refused", "source", api.ClientIP(ctx).String())
		return refused, nil
	}
	err = s.igloos.TutorialStep(ctx, igloo, req.Body.Walkthrough, req.Body.Step)
	var no *igloos.Refusal
	if errors.As(err, &no) {
		return ReportTutorialEvent400JSONResponse{ErrorJSONResponse{Error: no.Code, Message: no.Message}}, nil
	}
	if err != nil {
		return nil, err
	}
	return ReportTutorialEvent204Response{}, nil
}

// ReportJobEvent implements StrictServerInterface: the agent reports on a
// job's run (spec §23.3).
func (s *Server) ReportJobEvent(ctx context.Context, req ReportJobEventRequestObject) (ReportJobEventResponseObject, error) {
	token, _ := ctx.Value(bearerKey{}).(string)
	refused := ReportJobEvent403JSONResponse{Error: "refused", Message: "Refused."}
	if s.igloos == nil || s.Job == nil || req.Body == nil {
		return refused, nil
	}
	igloo, err := s.igloos.AgentAt(ctx, api.ClientIP(ctx), token)
	if err != nil {
		return nil, err
	}
	if igloo == "" {
		slog.WarnContext(ctx, "job event refused to an unknown caller", "event", "job.event_refused", "source", api.ClientIP(ctx).String())
		return refused, nil
	}
	b := req.Body
	e := agentapi.JobEvent{Run: b.RunId.String(), Event: string(b.Event), ExitCode: b.ExitCode}
	if b.Result != nil {
		e.Result = string(*b.Result)
	}
	if b.Reason != nil {
		e.Reason = *b.Reason
	}
	if b.Outputs != nil {
		for _, f := range *b.Outputs {
			e.Outputs = append(e.Outputs, agentapi.JobFile{Path: f.Path, Bytes: f.Bytes})
		}
	}
	if msg := badJobEvent(e); msg != "" {
		return ReportJobEvent400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: msg}}, nil
	}
	switch err := s.Job(ctx, igloo, e); {
	case errors.Is(err, jobs.ErrNotFound):
		return ReportJobEvent404JSONResponse{Error: "not_found", Message: "This igloo has no such run."}, nil
	case errors.Is(err, jobs.ErrOver):
		return ReportJobEvent410JSONResponse{Error: "over", Message: "The run is over: stop it."}, nil
	case err != nil:
		return nil, err
	}
	return ReportJobEvent204Response{}, nil
}

// ReportCommandEvents implements StrictServerInterface: the agent reports the
// commands typed in its igloo's terminals (spec §12.13).
func (s *Server) ReportCommandEvents(ctx context.Context, req ReportCommandEventsRequestObject) (ReportCommandEventsResponseObject, error) {
	token, _ := ctx.Value(bearerKey{}).(string)
	refused := ReportCommandEvents403JSONResponse{Error: "refused", Message: "Refused."}
	if s.igloos == nil || s.Commands == nil || req.Body == nil {
		return refused, nil
	}
	igloo, err := s.igloos.AgentAt(ctx, api.ClientIP(ctx), token)
	if err != nil {
		return nil, err
	}
	if igloo == "" {
		slog.WarnContext(ctx, "command report refused to an unknown caller", "event", "command_audit.refused", "source", api.ClientIP(ctx).String())
		return refused, nil
	}
	b := agentapi.CommandEvents{Events: make([]agentapi.CommandEvent, len(req.Body.Events))}
	for i, e := range req.Body.Events {
		b.Events[i] = agentapi.CommandEvent{ID: e.Id.String(), At: e.At, TTY: e.Tty, Dir: e.Cwd, ExitCode: e.ExitCode, Command: e.Command}
		if e.SessionUser != nil {
			b.Events[i].SessionUser = e.SessionUser.String()
		}
	}
	if req.Body.Lost != nil {
		b.Lost = *req.Body.Lost
	}
	var why commandaudit.Invalid
	switch err := s.Commands(ctx, igloo, b); {
	case errors.As(err, &why):
		return ReportCommandEvents400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: why.Error()}}, nil
	case errors.Is(err, commandaudit.ErrOff):
		return ReportCommandEvents409JSONResponse{Error: "off", Message: "Command audit is off for this igloo."}, nil
	case errors.Is(err, commandaudit.ErrTooMany):
		return ReportCommandEvents429JSONResponse{Error: "too_many", Message: "This igloo sent too many commands in the last hour."}, nil
	case err != nil:
		return nil, err
	}
	return ReportCommandEvents204Response{}, nil
}

// badJobEvent checks what the generated server does not: an igloo's owner
// has root in some igloos, so a report is not to be trusted.
func badJobEvent(e agentapi.JobEvent) string {
	switch {
	case e.Event != agentapi.JobStarted && e.Event != agentapi.JobHeartbeat && e.Event != agentapi.JobEnded:
		return "event is started, heartbeat or ended."
	case e.Event == agentapi.JobEnded && !slices.Contains([]string{"succeeded", "failed", "timed_out", "cancelled"}, e.Result):
		return "An ended run succeeded, failed, timed_out or was cancelled."
	case e.ExitCode != nil && (*e.ExitCode < 0 || *e.ExitCode > 255):
		return "An exit code is 0 to 255."
	case !clean(e.Reason, 500):
		return "The reason is at most 500 characters of plain text."
	case len(e.Outputs) > agentapi.MaxJobOutputs:
		return "A run lists at most 200 files."
	}
	for _, f := range e.Outputs {
		if f.Bytes < 0 || !clean(f.Path, 4096) || !filepath.IsLocal(f.Path) {
			return "An output file is a path inside the work folder and its size."
		}
	}
	return ""
}

// clean reports text of at most most bytes without control characters.
func clean(text string, most int) bool {
	return len(text) <= most && utf8.ValidString(text) && !strings.ContainsFunc(text, unicode.IsControl)
}
