package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/sshgate"
)

func sshKeyRow(k sshgate.Key, now time.Time) (SshKey, error) {
	row := SshKey{Label: k.Label, Type: k.Type, Fingerprint: k.Fingerprint, CreatedAt: k.CreatedAt, ExpiresAt: k.ExpiresAt, Expired: !k.ExpiresAt.After(now)}
	if !k.LastUsedAt.IsZero() {
		row.LastUsedAt = &k.LastUsedAt
	}
	return row, row.Id.UnmarshalText([]byte(k.ID))
}

// localIDE says whether a person's policies let their own editor in over the
// SSH gateway (spec §26.3).
func (s *Server) localIDE(ctx context.Context, user string) (bool, error) {
	ents, err := s.entitlements.For(ctx, user)
	return entitled[string](ents, "sync.local_ide") == sshgate.Allowed, err
}

// ListMySshKeys lists the caller's SSH keys (spec §26.3, Profile → SSH keys).
func (s *Server) ListMySshKeys(ctx context.Context, _ ListMySshKeysRequestObject) (ListMySshKeysResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMySshKeys401JSONResponse{unauthenticated}, nil
	}
	out := ListMySshKeys200JSONResponse{Keys: []SshKey{}, Max: sshgate.MaxKeys, MaxDays: sshgate.MaxDays}
	if s.sshKeys == nil {
		return out, nil
	}
	var err error
	if out.Allowed, err = s.localIDE(ctx, session.UserID); err != nil {
		return nil, err
	}
	keys, err := s.sshKeys.Of(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		row, err := sshKeyRow(k, time.Now())
		if err != nil {
			return nil, err
		}
		out.Keys = append(out.Keys, row)
	}
	if out.Allowed && s.sshGateway != nil {
		if out.Gateway, err = s.sshGatewayFor(ctx, session.UserID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// sshGatewayFor is how a person's own SSH programs reach the igloos of theirs
// that take them.
func (s *Server) sshGatewayFor(ctx context.Context, user string) (*SshGateway, error) {
	mine, err := s.igloos.Of(ctx, user)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, ig := range mine {
		on, err := igloos.LocalEditor(ig.SettingsJson)
		if err != nil {
			return nil, err
		}
		if on {
			names = append(names, ig.Name)
		}
	}
	slices.Sort(names)
	g := s.sshGateway
	return &SshGateway{Host: g.Host, Port: g.Port, Fingerprint: ssh.FingerprintSHA256(g.Key), KnownHost: g.KnownHost(), Igloos: names, Config: g.Config(names)}, nil
}

// AddMySshKey registers a public key for the caller. A key outlives the
// session that adds it, so that session's sign-in must be recent. GitHub has
// no way to ask for one, so its sessions add a key without.
func (s *Server) AddMySshKey(ctx context.Context, request AddMySshKeyRequestObject) (AddMySshKeyResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return AddMySshKey401JSONResponse{unauthenticated}, nil
	}
	allowed := false
	if s.sshKeys != nil && session.AuthProvider != identity.BreakGlass {
		var err error
		if allowed, err = s.localIDE(ctx, session.UserID); err != nil {
			return nil, err
		}
	}
	if !allowed {
		return refused{status: http.StatusForbidden, body: Error{Error: "not_entitled", Message: "Your access does not include your own editor. Request access to sync.local_ide."}}, nil
	}
	if session.AuthProvider == identity.Microsoft && time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return stepUpRequired, nil
	}
	b := request.Body
	k, err := s.sshKeys.Add(ctx, session.UserID, deref(b.Label), b.PublicKey, b.ExpiresInDays)
	if p, ok := errors.AsType[*sshgate.Problem](err); ok {
		r := refused{status: http.StatusConflict, body: Error{Error: p.Code, Message: p.Message}}
		if p.Code == "invalid" {
			r.status = http.StatusUnprocessableEntity
		}
		if p.Field != "" {
			r.details = map[string]any{"field": p.Field}
		}
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, sshKeyEvent("ssh_key.add", k))
	row, err := sshKeyRow(k, time.Now())
	return AddMySshKey201JSONResponse(row), err
}

// RemoveMySshKey removes one of the caller's keys.
func (s *Server) RemoveMySshKey(ctx context.Context, request RemoveMySshKeyRequestObject) (RemoveMySshKeyResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return RemoveMySshKey401JSONResponse{unauthenticated}, nil
	}
	if s.sshKeys != nil {
		k, found, err := s.sshKeys.Remove(ctx, session.UserID, request.Id.String())
		if err != nil {
			return nil, err
		}
		if found {
			s.record(ctx, sshKeyEvent("ssh_key.remove", k))
			return RemoveMySshKey204Response{}, nil
		}
	}
	return RemoveMySshKey404JSONResponse{Error: "not_found", Message: "That key is removed already."}, nil
}

func sshKeyEvent(action string, k sshgate.Key) audit.Event {
	return audit.Event{Action: action, TargetType: "ssh_key", TargetID: k.ID, Outcome: audit.Success,
		Details: map[string]any{"fingerprint": k.Fingerprint, "type": k.Type, "expires_at": k.ExpiresAt.UTC().Format(time.RFC3339)}}
}

func (r refused) VisitAddMySshKeyResponse(w http.ResponseWriter) error { return r.write(w) }
