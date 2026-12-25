package source

import (
	"context"
	"strings"
)

// MockProvider stands in for GitHub and Azure DevOps in mock mode (spec
// §30): every person sees the same few repositories, and may push to the
// ones in their own org.
type MockProvider struct {
	// Name is the provider it stands in for.
	Name string
	// Prefix starts every access token it accepts.
	Prefix string
	// Made, when set, keeps the repositories Create makes.
	Made *MockMade
	// Pulls, when set, changes its pull requests.
	Pulls *MockPulls
	// Owner, when set, has all the repositories: a person at home.
	Owner string
}

// Repos implements Provider.
func (m MockProvider) Repos(_ context.Context, token string) ([]Repo, error) {
	if !strings.HasPrefix(token, m.Prefix) {
		return nil, ErrSignIn
	}
	repo := func(org, project, name string, push bool) Repo {
		full := org + "/" + name
		if project != "" {
			full = org + "/" + project + "/" + name
		}
		return Repo{
			Provider: m.Name, Org: org, Project: project, Name: name, FullName: full,
			CloneURL: "https://git.mock.invalid/" + full + ".git", WebURL: "https://git.mock.invalid/" + full,
			DefaultBranch: "main", Private: true, CanPush: push,
		}
	}
	if m.Name == AzureDevOps {
		return append([]Repo{repo("firm", "QuantResearch", "risk-models", true), repo("firm", "QuantResearch", "pricing", false)}, m.made()...), nil
	}
	if m.Owner != "" {
		return append([]Repo{repo(m.Owner, "", "iglu-demo", true), repo(m.Owner, "", "home-dashboard", true), repo(m.Owner, "", "notebooks", true)}, m.made()...), nil
	}
	return append([]Repo{repo("firm", "", "iglu-demo", true), repo("firm", "", "risk-dashboard", true), repo("firm-ds", "", "notebooks", false)}, m.made()...), nil
}

// Branches implements Provider.
func (m MockProvider) Branches(context.Context, string, Repo) ([]string, error) {
	return []string{"develop", "main"}, nil
}
