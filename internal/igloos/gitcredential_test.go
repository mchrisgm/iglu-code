package igloos

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/source"
)

const gitToken = "igloo-agent-token-0123456789abcdef" //nolint:gosec // G101: a test token

var gitSource = netip.MustParseAddr("10.77.0.9")

// withGitToken adds a running igloo that holds gitToken at gitSource.
func (f *fixture) withGitToken(t *testing.T) pgtype.UUID {
	t.Helper()
	id := f.igloo(t, "broker", "running", 0, 0)
	if _, err := f.pool.Exec(context.Background(), "UPDATE igloos SET agent_token_hash = $1, ip = $2 WHERE id = $3", agentapi.Hash(gitToken), gitSource.String(), id); err != nil {
		t.Fatal(err)
	}
	return id
}

func gitAsk(host, path string) GitRequest {
	return GitRequest{Source: gitSource, Token: gitToken, Protocol: "https", Host: host, Path: path}
}

func refusedWith(t *testing.T, err error, code string) {
	t.Helper()
	var r *Refusal
	if !errors.As(err, &r) || r.Code != code {
		t.Errorf("got %v, want the refusal %s", err, code)
	}
}

func TestTheBrokerGivesARunningIglooAShortLivedCredentialForAnAllowedRepo(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	f.Entitlements = ents{"source.git_push": "true"}
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	f.Now = func() time.Time { return now }
	f.withGitToken(t)

	issued := metrics.Sum(metrics.CredentialsIssued, "provider", "github", "mode", "write")
	got, err := f.GitCredential(ctx, gitAsk("github.com", "firm/app.git"))
	if err != nil {
		t.Fatal(err)
	}
	// The provider's token lasts longer; git is told it ends within the hour.
	if got.Username != "x-access-token" || got.Password != "write-token" || !got.Expires.Equal(now.Add(GitCredentialFor)) {
		t.Errorf("credential = %+v", got)
	}
	if got.Provider != source.GitHub || got.Repo != "firm/app" || !got.Write {
		t.Errorf("credential is for %s %s write=%v", got.Provider, got.Repo, got.Write)
	}
	if f.audits(t, "igloo.git_credential", "success") != 1 {
		t.Error("the issuance is not audited")
	}
	if n := metrics.Sum(metrics.CredentialsIssued, "provider", "github", "mode", "write") - issued; n != 1 {
		t.Errorf("iglu_credential_issued_total went up by %v, want 1", n)
	}

	// Without source.git_push the credential only reads.
	f.Entitlements = ents{}
	if got, err := f.GitCredential(ctx, gitAsk("github.com", "firm/app")); err != nil || got.Write || got.Password != "read-token" {
		t.Errorf("read-only = %+v, %v", got, err)
	}
}

// Azure DevOps never says who may push, so the policy decides and Azure
// DevOps itself refuses the rest.
func TestTheBrokerAsksForAnAzureDevOpsPushTokenByPolicy(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	f.withGitToken(t)
	for push, want := range map[string]string{"true": "write-token", "false": "read-token"} {
		f.Entitlements = ents{"source.git_push": push}
		got, err := f.GitCredential(ctx, gitAsk("dev.azure.com", "firm/proj/_git/models"))
		if err != nil || got.Password != want || got.Write != (push == "true") {
			t.Errorf("git_push=%s: %+v, %v", push, got, err)
		}
	}
}

func TestTheBrokerRefusesWhatItMustNot(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	id := f.withGitToken(t)

	// An unknown token, or the right token from another address, is no igloo.
	for _, r := range []GitRequest{{Source: gitSource, Token: "nope", Protocol: "https", Host: "github.com", Path: "firm/app"},
		{Source: netip.MustParseAddr("10.77.0.10"), Token: gitToken, Protocol: "https", Host: "github.com", Path: "firm/app"}} {
		if _, err := f.GitCredential(ctx, r); !errors.Is(err, ErrNoIgloo) {
			t.Errorf("%v from %s: %v", r.Token, r.Source, err)
		}
	}
	refusedWith(t, mustFail(f.GitCredential(ctx, gitAsk("gitlab.example", "firm/app"))), "not_provider")
	refusedWith(t, mustFail(f.GitCredential(ctx, GitRequest{Source: gitSource, Token: gitToken, Protocol: "http", Host: "github.com", Path: "firm/app"})), "not_provider")
	refusedWith(t, mustFail(f.GitCredential(ctx, gitAsk("github.com", "firm/other"))), "no_repo")
	refusedWith(t, mustFail(f.GitCredential(ctx, gitAsk("github.com", ""))), "not_provider")
	f.Repos = repos{signedOut: true}
	refusedWith(t, mustFail(f.GitCredential(ctx, gitAsk("github.com", "firm/app"))), "sign_in")
	f.Repos = repos{}

	if _, err := f.pool.Exec(ctx, "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1", f.owner); err != nil {
		t.Fatal(err)
	}
	refusedWith(t, mustFail(f.GitCredential(ctx, gitAsk("github.com", "firm/app"))), "owner_suspended")
	if _, err := f.pool.Exec(ctx, "UPDATE users SET status = 'active', suspended_reason = NULL WHERE id = $1", f.owner); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"quarantined", "stopped", "configuring"} {
		if _, err := f.pool.Exec(ctx, "UPDATE igloos SET status = $1 WHERE id = $2", status, id); err != nil {
			t.Fatal(err)
		}
		refusedWith(t, mustFail(f.GitCredential(ctx, gitAsk("github.com", "firm/app"))), "not_running")
	}
	if f.audits(t, "igloo.git_credential", "denied") == 0 || f.audits(t, "igloo.git_credential", "success") != 0 {
		t.Error("refusals are not audited as denied")
	}
}

func TestTheBrokerIssuesAtMostSixtyAnHourPerIgloo(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	id := f.withGitToken(t)
	for i := range GitCredentialsPerHour {
		if _, err := f.GitCredential(ctx, gitAsk("github.com", "firm/app")); err != nil {
			t.Fatalf("issuance %d: %v", i+1, err)
		}
	}
	refusedWith(t, mustFail(f.GitCredential(ctx, gitAsk("github.com", "firm/app"))), "rate_limited")
	// An hour on, the oldest have aged out.
	if _, err := f.pool.Exec(ctx, "UPDATE git_credential_issues SET issued_at = issued_at - interval '61 minutes' WHERE igloo_id = $1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.GitCredential(ctx, gitAsk("github.com", "firm/app")); err != nil {
		t.Errorf("after an hour: %v", err)
	}
}

func TestGitPathsNameTheRepository(t *testing.T) {
	for _, c := range []struct{ host, path, provider, repo string }{
		{"github.com", "firm/app.git", source.GitHub, "firm/app"},
		{"github.com", "firm/app", source.GitHub, "firm/app"},
		{"GitHub.com", "/firm/app.git/", source.GitHub, "firm/app"},
		{"dev.azure.com", "firm/Quant%20Research/_git/models", source.AzureDevOps, "firm/Quant Research/models"},
		{"dev.azure.com", "firm/proj/_git/models.git", source.AzureDevOps, "firm/proj/models.git"},
		{"github.com", "firm/app/extra", "", ""},
		{"github.com", "firm", "", ""},
		{"dev.azure.com", "firm/proj/models", "", ""},
		{"github.com", "../app", "", ""},
	} {
		p, r := gitRepo(c.host, c.path)
		if p != c.provider || r != c.repo {
			t.Errorf("%s %s = %q %q, want %q %q", c.host, c.path, p, r, c.provider, c.repo)
		}
	}
}

func mustFail(_ GitCredential, err error) error { return err }
