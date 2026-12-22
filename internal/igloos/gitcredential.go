package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// GitCredentialsPerHour is how many git credentials one igloo may get an
// hour (spec §10).
const GitCredentialsPerHour = 60

// GitCredentialFor is the longest git is told a credential lasts (spec §10:
// at most 60 minutes), whatever the provider's own token allows.
const GitCredentialFor = 60 * time.Minute

// ErrNoIgloo means no igloo holds the token at the calling address.
var ErrNoIgloo = errors.New("igloos: no igloo has this token at this address")

// GitRequest is what an igloo's git credential helper asks for: git's own
// protocol, host and path, the igloo's agent token, and the calling address.
type GitRequest struct {
	Source                      netip.Addr
	Token, Protocol, Host, Path string
}

// GitCredential is what git gets back: a token that acts as the owner,
// which says whether git must send it as a bearer header.
type GitCredential struct {
	source.GitToken
	Provider, Repo string
	Write          bool
}

// GitCredential gives the igloo at r.Source a short-lived credential for
// the repository git asked about (spec §10, the credential broker). The
// igloo must be running and its owner active; the repository must be one
// the owner may clone; write access follows source.git_push. Every
// issuance and refusal is audited; refusals are a *Refusal.
func (s *Service) GitCredential(ctx context.Context, r GitRequest) (GitCredential, error) {
	q := store.New(s.pool)
	ig, err := q.GitCredentialIgloo(ctx, store.GitCredentialIglooParams{TokenHash: agentapi.Hash(r.Token), Ip: &r.Source})
	if errors.Is(err, pgx.ErrNoRows) {
		return GitCredential{}, ErrNoIgloo
	}
	if err != nil {
		return GitCredential{}, err
	}
	provider, repo := "", ""
	if r.Protocol == "https" {
		provider, repo = gitRepo(r.Host, r.Path)
	}
	ev := audit.Event{
		Actor: audit.Actor{UserID: ig.OwnerID.String(), IP: r.Source.String()}, Action: "igloo.git_credential",
		TargetType: "igloo", TargetID: ig.ID.String(), Details: map[string]any{"host": r.Host, "provider": provider, "repo": repo},
	}
	refuse := func(code, message string) (GitCredential, error) {
		ev.Outcome = audit.Denied
		ev.Details["reason"] = code
		if err := s.audit.Write(ctx, ev); err != nil {
			return GitCredential{}, err
		}
		return GitCredential{}, &Refusal{Code: code, Message: message}
	}
	switch {
	case ig.Status != "running":
		return refuse("not_running", "The igloo is not running, so it gets no git credentials.")
	case ig.OwnerStatus != "active":
		return refuse("owner_suspended", "The igloo's owner is suspended, so it gets no git credentials.")
	case provider == "":
		return refuse("not_provider", "Iglu gives credentials only for https://github.com and https://dev.azure.com repositories.")
	case s.Repos == nil:
		return refuse("no_repo", "No repository provider is set up.")
	}
	owner := ig.OwnerID.String()
	found, err := s.Repos.Repo(ctx, owner, provider, repo)
	switch {
	case errors.Is(err, source.ErrNoRepo):
		return refuse("no_repo", repo+" is not a repository the igloo's owner may use.")
	case errors.Is(err, source.ErrSignIn):
		return refuse("sign_in", "The igloo's owner must sign in with this provider again.")
	case err != nil:
		return GitCredential{}, err
	}
	write, err := s.mayPush(ctx, owner)
	if err != nil {
		return GitCredential{}, err
	}
	// Azure DevOps does not say who may push; it refuses them itself.
	write = write && (found.CanPush || found.Provider == source.AzureDevOps)
	taken := false
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockIglooForGit(ctx, ig.ID); err != nil {
			return err
		}
		taken, err = q.TakeGitCredential(ctx, store.TakeGitCredentialParams{IglooID: ig.ID, PerHour: GitCredentialsPerHour})
		return err
	}); err != nil {
		return GitCredential{}, err
	}
	if !taken {
		return refuse("rate_limited", "The igloo has had 60 git credentials in the last hour. Try again later.")
	}
	token, err := s.Repos.GitToken(ctx, owner, found, write)
	switch {
	case errors.Is(err, source.ErrSignIn):
		return refuse("sign_in", "The igloo's owner must sign in with this provider again.")
	case err != nil:
		return GitCredential{}, err
	}
	if limit := s.Now().Add(GitCredentialFor); token.Expires.IsZero() || token.Expires.After(limit) {
		token.Expires = limit
	}
	ev.Outcome = audit.Success
	ev.Details["write"] = write
	if err := s.audit.Write(ctx, ev); err != nil {
		return GitCredential{}, err
	}
	mode := "read"
	if write {
		mode = "write"
	}
	metrics.CredentialsIssued.WithLabelValues(provider, mode).Inc()
	return GitCredential{GitToken: token, Provider: provider, Repo: found.FullName, Write: write}, nil
}

// mayPush reads the owner's source.git_push.
func (s *Service) mayPush(ctx context.Context, owner string) (bool, error) {
	if s.Entitlements == nil {
		return false, nil
	}
	ents, err := s.Entitlements.For(ctx, owner)
	if err != nil {
		return false, err
	}
	var push bool
	if f, ok := ents["source.git_push"]; ok && len(f.Value) > 0 {
		if err := json.Unmarshal(f.Value, &push); err != nil {
			return false, err
		}
	}
	return push, nil
}

// gitRepo reads the provider and repository full name from git's host and
// path: github.com/<org>/<repo>[.git], and
// dev.azure.com/<org>/<project>/_git/<repo>, the clone URLs Iglu hands out
// (spec §10). Anything else gives "".
func gitRepo(host, p string) (provider, repo string) {
	p, err := url.PathUnescape(strings.Trim(p, "/"))
	if err != nil {
		return "", ""
	}
	parts := strings.Split(p, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", ""
		}
	}
	switch strings.ToLower(host) {
	case "github.com":
		if len(parts) == 2 {
			return source.GitHub, parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")
		}
	case "dev.azure.com":
		if len(parts) == 4 && parts[2] == "_git" {
			return source.AzureDevOps, parts[0] + "/" + parts[1] + "/" + parts[3]
		}
	}
	return "", ""
}
