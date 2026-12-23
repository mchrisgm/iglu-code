package projects

import (
	"slices"
	"strings"
	"testing"
)

func TestCheckProtection(t *testing.T) {
	got, err := checkProtection(Protection{Name: "Reviewed", RequirePullRequests: true, MinReviewers: 1, BlockForcePush: true,
		RequiredChecks: []string{" code quality ", "code quality", "build"}})
	if err != nil || !slices.Equal(got.RequiredChecks, []string{"code quality", "build"}) {
		t.Fatalf("checks = %q, %v", got.RequiredChecks, err)
	}
	for _, p := range []Protection{
		{Name: "No approvals", RequirePullRequests: true},
		{Name: "Most approvals", RequirePullRequests: true, MinReviewers: MaxReviewers},
		{Name: "Only force pushes", BlockForcePush: true},
		{Name: "Only checks", RequiredChecks: []string{"build"}},
	} {
		if _, err := checkProtection(p); err != nil {
			t.Errorf("%s: %v", p.Name, err)
		}
	}
	for want, p := range map[string]Protection{
		"name":                  {RequirePullRequests: true},
		"min_reviewers":         {Name: "x", RequirePullRequests: true, MinReviewers: MaxReviewers + 1},
		"require_pull_requests": {Name: "x"},
		"required_checks":       {Name: "x", RequiredChecks: []string{"two\nlines"}},
	} {
		if _, err := checkProtection(p); field(err) != want {
			t.Errorf("%+v: field %q, want %q", p, field(err), want)
		}
	}
	if _, err := checkProtection(Protection{Name: "x", BlockForcePush: true, MinReviewers: 1}); field(err) != "min_reviewers" {
		t.Errorf("reviewers without pull requests: %v", err)
	}
	if _, err := checkProtection(Protection{Name: "x", RequiredChecks: strings.Split("abcdefghijklmnopqrstu", "")}); field(err) != "required_checks" {
		t.Errorf("21 checks: %v", err)
	}
}

func TestAzureDevOpsBlocksForcePushesOnlyWithPullRequests(t *testing.T) {
	only := Protection{BlockForcePush: true}
	if only.unfit("github") != "" || only.unfit("azure_devops") == "" {
		t.Error("a profile that only blocks force pushes fits GitHub and not Azure DevOps")
	}
	for _, p := range []Protection{{BlockForcePush: true, RequirePullRequests: true}, {BlockForcePush: true, RequiredChecks: []string{"build"}}} {
		if msg := p.unfit("azure_devops"); msg != "" {
			t.Errorf("%+v: %s", p, msg)
		}
	}
}
