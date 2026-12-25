package api

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// Connections changes what a home is connected to, from Home settings (home
// spec §46.3).
type Connections struct {
	// Managed is true when the environment holds the secret of the Proxmox
	// server: it wins over what is saved here.
	Managed bool
	// Look tries a server, as Wizard.Look.
	Look func(ctx context.Context, server home.Server, trusted string) (proxmox.Found, error)
	// SaveProxmox tries a server and saves it in the transaction of ctx. One
	// that cannot be used is a home.WrongError.
	SaveProxmox func(ctx context.Context, server home.Server, trusted string) error
	// Restart starts Iglu again, once it has answered the requests it has.
	Restart func()
	// GitHub returns whose a personal access token is. The error wraps
	// identity.ErrRevoked when GitHub does not take it.
	GitHub func(ctx context.Context, token string) (identity.Profile, error)
}

// startedAt is when this server started.
var startedAt = time.Now().UTC()

// LookAtHomeProxmox tries a Proxmox server.
func (s *Server) LookAtHomeProxmox(ctx context.Context, request LookAtHomeProxmoxRequestObject) (LookAtHomeProxmoxResponseObject, error) {
	if s.home == nil {
		return LookAtHomeProxmox404JSONResponse(notHome), nil
	}
	b := request.Body
	out, wrong := lookAt(ctx, s.connections.Look, home.Server{Address: deref(b.Address), TokenID: deref(b.TokenId), Secret: deref(b.Secret)}, deref(b.Fingerprint))
	if wrong != nil {
		return LookAtHomeProxmox400JSONResponse{*wrong}, nil
	}
	return LookAtHomeProxmox200JSONResponse(out), nil
}

// SetHomeProxmox saves another Proxmox server and starts Iglu again with it.
func (s *Server) SetHomeProxmox(ctx context.Context, request SetHomeProxmoxRequestObject) (SetHomeProxmoxResponseObject, error) {
	if s.home == nil {
		return SetHomeProxmox404JSONResponse(notHome), nil
	}
	if s.connections.Managed {
		return SetHomeProxmox409JSONResponse{Error: "managed", Message: "The environment of the server sets this. Change IGLU_PVE_TOKEN_SECRET there."}, nil
	}
	server := request.Body.server()
	if !tokenID.MatchString(server.TokenID) {
		return SetHomeProxmox400JSONResponse{badTokenID}, nil
	}
	err := s.recording(ctx, audit.Event{Action: "home.proxmox", TargetType: "home", Outcome: audit.Success, Details: map[string]any{"address": server.Address, "storage": server.Storage}},
		func(ctx context.Context) error {
			return s.connections.SaveProxmox(ctx, server, deref(request.Body.Fingerprint))
		})
	if wrong, ok := errors.AsType[*home.WrongError](err); ok {
		return SetHomeProxmox400JSONResponse{ErrorJSONResponse{Error: "wrong_server", Message: wrong.Message}}, nil
	}
	if err != nil {
		return nil, err
	}
	s.connections.Restart()
	return SetHomeProxmox204Response{}, nil
}

// GitHubProblem says why a personal access token cannot be used.
func GitHubProblem(err error) (code, message string) {
	if errors.Is(err, identity.ErrRevoked) {
		return "token_refused", "GitHub does not accept this token. Copy it again, or make a new one if it has expired."
	}
	return "unreachable", "Iglu cannot reach GitHub. Check that Iglu's server may connect to api.github.com, and try again."
}

// SetHomeGithub connects the GitHub account that a personal access token is for.
func (s *Server) SetHomeGithub(ctx context.Context, request SetHomeGithubRequestObject) (SetHomeGithubResponseObject, error) {
	if s.home == nil {
		return SetHomeGithub404JSONResponse(notHome), nil
	}
	profile, err := s.connections.GitHub(ctx, strings.TrimSpace(request.Body.Token))
	if err != nil {
		slog.WarnContext(ctx, "a GitHub token was tried in vain", "event", "home.github_failed", "error", err.Error())
		code, message := GitHubProblem(err)
		return SetHomeGithub400JSONResponse{ErrorJSONResponse{Error: code, Message: message}}, nil
	}
	err = s.recording(ctx, audit.Event{Action: "home.github", TargetType: "home", Outcome: audit.Success, Details: map[string]any{"login": profile.Login}},
		func(ctx context.Context) error { return s.home.ConnectGitHub(ctx, s.identity, profile) })
	if err != nil {
		return nil, err
	}
	return SetHomeGithub200JSONResponse{Login: profile.Login}, nil
}

// RemoveHomeGithub forgets the GitHub account and its token.
func (s *Server) RemoveHomeGithub(ctx context.Context, _ RemoveHomeGithubRequestObject) (RemoveHomeGithubResponseObject, error) {
	if s.home == nil {
		return RemoveHomeGithub404JSONResponse(notHome), nil
	}
	err := s.recording(ctx, audit.Event{Action: "home.github_removed", TargetType: "home", Outcome: audit.Success},
		func(ctx context.Context) error { return s.home.DisconnectGitHub(ctx, s.identity) })
	if err != nil {
		return nil, err
	}
	return RemoveHomeGithub204Response{}, nil
}
