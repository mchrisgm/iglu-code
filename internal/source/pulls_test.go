package source

import (
	"context"
	"errors"
	"testing"
)

func TestOnePullRequestSaysItsStateAndItsFork(t *testing.T) {
	ctx := context.Background()
	gh := NewGitHub(GitHubConfig{APIURL: server(t, map[string][2]string{
		"/repos/firm/app/pulls/1": {"application/json", `{"number":1,"state":"open","head":{"ref":"fix","sha":"a1","repo":{"full_name":"mallory/app"}},"base":{"ref":"main"}}`},
		"/repos/firm/app/pulls/2": {"application/json", `{"number":2,"state":"closed","merged_at":null,"head":{"ref":"fix","sha":"a2","repo":{"full_name":"firm/app"}},"base":{"ref":"main"}}`},
		"/repos/firm/app/pulls/3": {"application/json", `{"number":3,"state":"closed","merged_at":"2026-12-22T10:00:00Z","head":{"ref":"fix","sha":"a3","repo":null},"base":{"ref":"main"}}`},
	})})
	ado := NewAzureDevOps(AzureDevOpsConfig{APIURL: server(t, map[string][2]string{
		"/firm/Quant/_apis/git/repositories/app/pullrequests/1?api-version=7.1": {"application/json", `{"pullRequestId":1,"status":"active","sourceRefName":"refs/heads/fix","lastMergeSourceCommit":{"commitId":"a1"},"forkSource":{"repository":{"name":"app-fork","project":{"name":"Other"}}}}`},
		"/firm/Quant/_apis/git/repositories/app/pullrequests/2?api-version=7.1": {"application/json", `{"pullRequestId":2,"status":"abandoned","sourceRefName":"refs/heads/fix","lastMergeSourceCommit":{"commitId":"a2"}}`},
		"/firm/Quant/_apis/git/repositories/app/pullrequests/3?api-version=7.1": {"application/json", `{"pullRequestId":3,"status":"completed","sourceRefName":"refs/heads/fix","lastMergeSourceCommit":{"commitId":"a3"},"forkSource":{}}`},
	})})
	for _, c := range []struct {
		name string
		p    Provider
		repo Repo
		fork string
	}{
		{"github", gh, Repo{Org: "firm", Name: "app", FullName: "firm/app"}, "mallory/app"},
		{"azure devops", ado, Repo{Org: "firm", Project: "Quant", Name: "app", FullName: "firm/Quant/app"}, "firm/Other/app-fork"},
	} {
		for i, want := range []PullRequest{{Head: "a1", State: Open, Fork: c.fork}, {Head: "a2", State: Closed}, {Head: "a3", State: Merged, Fork: GoneFork}} {
			got, err := c.p.PullRequest(ctx, "tok", c.repo, i+1)
			if err != nil || got.Number != i+1 || got.Source != "fix" || got.Head != want.Head || got.State != want.State || got.Fork != want.Fork {
				t.Errorf("%s: pull request %d = %+v, %v; want %+v", c.name, i+1, got, err, want)
			}
		}
		if _, err := c.p.PullRequest(ctx, "tok", c.repo, 4); !errors.Is(err, ErrNoPull) {
			t.Errorf("%s: a missing pull request = %v", c.name, err)
		}
	}
}

func TestMockPullRequestsCloseAndMoveOn(t *testing.T) {
	ctx := context.Background()
	pulls := &MockPulls{}
	m := MockProvider{Name: GitHub, Prefix: "tok", Pulls: pulls}
	repo := Repo{Name: "risk-dashboard", FullName: "firm/risk-dashboard"}
	before, err := m.PullRequest(ctx, "tok", repo, 12)
	if err != nil || before.State != Open || before.Head == "" {
		t.Fatalf("before = %+v, %v", before, err)
	}
	pulls.Push("firm/risk-dashboard", 12)
	pulls.Set("firm/risk-dashboard", 12, Merged)
	after, err := m.PullRequest(ctx, "tok", repo, 12)
	if err != nil || after.State != Merged || after.Head == before.Head {
		t.Errorf("after = %+v, %v", after, err)
	}
	if open, err := m.PullRequests(ctx, "tok", repo); err != nil || len(open) != 2 {
		t.Errorf("open = %+v, %v", open, err)
	}
}
