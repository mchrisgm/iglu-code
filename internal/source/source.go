// Package source lists the repositories a person may clone into an igloo
// (spec §10): what the provider already lets them see, held to their
// entitled providers and repository patterns.
package source

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
)

// Provider names, as the source.providers policy field spells them.
const (
	GitHub      = "github"
	AzureDevOps = "azure_devops"
)

// Repo is one repository a person can see at a provider.
type Repo struct {
	Provider string
	// Org, Project (Azure DevOps only) and Name locate it; FullName joins
	// them with "/", which is what repository patterns match.
	Org, Project, Name, FullName string
	CloneURL, WebURL             string
	DefaultBranch                string
	Private                      bool
	// CanPush says the provider lets the person push; Iglu's own
	// source.git_push decides whether an igloo may.
	CanPush bool
}

// Provider lists repositories and branches with the person's own access
// token, so they see only what the provider already lets them see.
type Provider interface {
	Repos(ctx context.Context, token string) ([]Repo, error)
	Branches(ctx context.Context, token string, repo Repo) ([]string, error)
	PullRequests(ctx context.Context, token string, repo Repo) ([]PullRequest, error)
	// PullRequest is one of them, open or not; ErrNoPull when there is none.
	PullRequest(ctx context.Context, token string, repo Repo, number int) (PullRequest, error)
	// ReadFile is the file at path on a ref; ErrNoFile when there is none.
	ReadFile(ctx context.Context, token string, repo Repo, ref, path string) ([]byte, error)
}

// Tokens gives an access token that acts as the person at a provider.
// ErrSignIn (wrapped) means they must sign in with it first.
type Tokens func(ctx context.Context, userID, provider string) (string, error)

// ErrSignIn means Iglu holds no way to act as the person at the provider:
// they have not signed in with it, or must sign in again.
var ErrSignIn = errors.New("source: sign in with the provider first")

// ErrNoRepo means the repository is not one the person may use.
var ErrNoRepo = errors.New("source: no such repository")

// Entitlements gives a person's entitlements.
type Entitlements interface {
	For(ctx context.Context, userID string) (map[string]entitlements.Field, error)
}

// CacheFor is how long a person's repository list is kept (spec §10).
const CacheFor = 5 * time.Minute

// Problem is a provider whose repositories could not be listed.
type Problem struct{ Provider, Message string }

// Service lists repositories through the configured providers.
type Service struct {
	providers map[string]Provider
	tokens    Tokens
	ents      Entitlements
	// PushTokens gives a token that can push to Azure DevOps as the person,
	// from the push app (D-169, 5c); ErrSignIn when they have not linked
	// it. Nil when the push app is not configured.
	PushTokens Tokens
	// ManageTokens gives a token that can create Azure DevOps repositories
	// as the person, or ErrSignIn when their link does not carry that.
	ManageTokens Tokens
	Now          func() time.Time

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	repos []Repo
	at    time.Time
}

// New returns a Service over the providers that are configured.
func New(providers map[string]Provider, tokens Tokens, ents Entitlements) *Service {
	return &Service{providers: providers, tokens: tokens, ents: ents, Now: time.Now, cache: map[string]cached{}}
}

// rules are what a person's entitlements say about repositories.
type rules struct {
	providers []string
	patterns  []string
}

func (s *Service) rules(ctx context.Context, userID string) (rules, error) {
	ents, err := s.ents.For(ctx, userID)
	if err != nil {
		return rules{}, err
	}
	var r rules
	for key, into := range map[string]*[]string{"source.providers": &r.providers, "source.repo_allow_patterns": &r.patterns} {
		if f, ok := ents[key]; ok && len(f.Value) > 0 {
			if err := json.Unmarshal(f.Value, into); err != nil {
				return rules{}, fmt.Errorf("source: %s: %w", key, err)
			}
		}
	}
	return r, nil
}

// MayPush says whether the person's policies give them provider and
// source.git_push (spec §10).
func (s *Service) MayPush(ctx context.Context, userID, provider string) (bool, error) {
	r, err := s.rules(ctx, userID)
	if err != nil || !slices.Contains(r.providers, provider) {
		return false, err
	}
	ents, err := s.ents.For(ctx, userID)
	if err != nil {
		return false, err
	}
	var push bool
	if f, ok := ents["source.git_push"]; ok && len(f.Value) > 0 {
		if err := json.Unmarshal(f.Value, &push); err != nil {
			return false, fmt.Errorf("source: source.git_push: %w", err)
		}
	}
	return push, nil
}

// allowed says whether the patterns let the repository through; no
// patterns let every repository through (spec §5.2: empty means all).
func (r rules) allowed(repo Repo) bool {
	return len(r.patterns) == 0 || Matches(r.patterns, repo)
}

// Matches says whether one of patterns, globs over the full name, names repo.
func Matches(patterns []string, repo Repo) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(strings.ToLower(p), strings.ToLower(repo.FullName)); ok {
			return true
		}
	}
	return false
}

// Repos lists the repositories the person may clone, from every entitled
// and configured provider, cached for CacheFor unless fresh is set. A
// provider that fails is named in problems; the others still list.
func (s *Service) Repos(ctx context.Context, userID string, fresh bool) (repos []Repo, problems []Problem, err error) {
	r, err := s.rules(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	repos = []Repo{}
	for _, name := range r.providers {
		p, ok := s.providers[name]
		if !ok {
			continue
		}
		got, err := s.list(ctx, userID, name, p, fresh)
		if err != nil {
			msg := "The repositories could not be listed just now. Try again in a minute."
			if errors.Is(err, ErrSignIn) {
				msg = "Sign in with this provider from your profile to see its repositories."
			}
			problems = append(problems, Problem{Provider: name, Message: msg})
			continue
		}
		for _, repo := range got {
			if r.allowed(repo) {
				repos = append(repos, repo)
			}
		}
	}
	slices.SortFunc(repos, func(a, b Repo) int { return strings.Compare(a.Provider+"/"+a.FullName, b.Provider+"/"+b.FullName) })
	return repos, problems, nil
}

func (s *Service) list(ctx context.Context, userID, name string, p Provider, fresh bool) ([]Repo, error) {
	key := userID + "/" + name
	s.mu.Lock()
	c, ok := s.cache[key]
	s.mu.Unlock()
	if ok && !fresh && s.Now().Sub(c.at) < CacheFor {
		return c.repos, nil
	}
	token, err := s.tokens(ctx, userID, name)
	if err != nil {
		return nil, err
	}
	repos, err := p.Repos(ctx, token)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cache[key] = cached{repos: repos, at: s.Now()}
	s.mu.Unlock()
	return repos, nil
}

// Cached is Repos from the lists already read for the person: it asks no
// provider, so an old or missing list adds nothing.
func (s *Service) Cached(ctx context.Context, userID string) ([]Repo, error) {
	r, err := s.rules(ctx, userID)
	if err != nil {
		return nil, err
	}
	var repos []Repo
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, name := range r.providers {
		if c, ok := s.cache[userID+"/"+name]; ok && s.Now().Sub(c.at) < CacheFor {
			for _, repo := range c.repos {
				if r.allowed(repo) {
					repos = append(repos, repo)
				}
			}
		}
	}
	return repos, nil
}

// Repo returns one repository the person may clone, by provider and full
// name, or ErrNoRepo. A provider that does not list them is another error:
// the repository may well be there.
func (s *Service) Repo(ctx context.Context, userID, provider, fullName string) (Repo, error) {
	r, err := s.rules(ctx, userID)
	if err != nil {
		return Repo{}, err
	}
	p, ok := s.providers[provider]
	if !ok || !slices.Contains(r.providers, provider) {
		return Repo{}, ErrNoRepo
	}
	repos, err := s.list(ctx, userID, provider, p, false)
	if err != nil {
		return Repo{}, err
	}
	for _, repo := range repos {
		if strings.EqualFold(repo.FullName, fullName) && r.allowed(repo) {
			return repo, nil
		}
	}
	return Repo{}, ErrNoRepo
}

// Branches lists a repository's branches, if the person may clone it.
func (s *Service) Branches(ctx context.Context, userID, provider, fullName string) ([]string, error) {
	repo, err := s.Repo(ctx, userID, provider, fullName)
	if err != nil {
		return nil, err
	}
	token, err := s.tokens(ctx, userID, provider)
	if err != nil {
		return nil, err
	}
	branches, err := s.providers[provider].Branches(ctx, token, repo)
	if err != nil {
		return nil, err
	}
	slices.Sort(branches)
	return branches, nil
}

// FirstFile reads the first of paths that is there in a repository the person
// may clone, at ref or on its default branch; ErrNoFile when none is.
func (s *Service) FirstFile(ctx context.Context, userID, provider, fullName, ref string, paths []string) (repo Repo, path string, data []byte, err error) {
	if repo, err = s.Repo(ctx, userID, provider, fullName); err != nil {
		return repo, "", nil, err
	}
	token, err := s.tokens(ctx, userID, provider)
	if err != nil {
		return repo, "", nil, err
	}
	for _, path = range paths {
		data, err = s.providers[provider].ReadFile(ctx, token, repo, cmp.Or(ref, repo.DefaultBranch), path)
		if !errors.Is(err, ErrNoFile) {
			return repo, path, data, err
		}
	}
	return repo, "", nil, ErrNoFile
}

// GitToken is a credential git sends to a provider as the user name and
// password of basic authentication. Expires is when it stops working; zero
// if the provider does not say.
type GitToken struct {
	Username, Password string
	Expires            time.Time
}

// GitToken is a token git can use for repo as the person (spec §10, the
// credential broker). Azure DevOps takes the person's Entra token as the
// password, as Microsoft's Git Credential Manager sends it; GitHub takes the
// person's token with the user name x-access-token. A GitHub user token
// cannot be limited to reading, so write only matters where the provider
// can tell the two apart (D-169, 5b: chosen over repo-scoped app tokens).
// Azure DevOps sign-in tokens carry vso.code and only read; a write
// credential comes from the push app when the person has linked it, and is
// otherwise the read token, so fetching works and a push fails at Azure
// DevOps (D-169, 5c).
func (s *Service) GitToken(ctx context.Context, userID string, repo Repo, write bool) (GitToken, error) {
	if repo.Provider == AzureDevOps && write && s.PushTokens != nil {
		token, err := s.PushTokens(ctx, userID, AzureDevOps)
		if err == nil {
			return GitToken{Username: "iglu", Password: token}, nil
		}
		if !errors.Is(err, ErrSignIn) {
			return GitToken{}, err
		}
	}
	token, err := s.tokens(ctx, userID, repo.Provider)
	if err != nil {
		return GitToken{}, err
	}
	if repo.Provider == AzureDevOps {
		return GitToken{Username: "iglu", Password: token}, nil
	}
	return GitToken{Username: "x-access-token", Password: token}, nil
}

// Authorization is the HTTP Authorization header git sends to clone as the
// person. GitHub takes the token as the password with the user name
// x-access-token, as it documents for app tokens; Azure DevOps takes a
// bearer header, as Microsoft documents for Entra tokens with git.
func (s *Service) Authorization(ctx context.Context, userID, provider string) (string, error) {
	token, err := s.tokens(ctx, userID, provider)
	if err != nil {
		return "", err
	}
	if provider == AzureDevOps {
		return "bearer " + token, nil
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)), nil
}
