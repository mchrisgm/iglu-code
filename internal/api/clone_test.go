package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// oneRepo lets every owner clone firm/app from GitHub.
type oneRepo struct{}

func (oneRepo) Repo(_ context.Context, _, provider, fullName string) (source.Repo, error) {
	if provider != source.GitHub || fullName != "firm/app" {
		return source.Repo{}, source.ErrNoRepo
	}
	return source.Repo{Provider: provider, Name: "app", FullName: fullName, CloneURL: "https://github.com/firm/app.git"}, nil
}

func (r oneRepo) Pull(ctx context.Context, user, provider, fullName string, number int) (source.Repo, source.PullRequest, error) {
	repo, err := r.Repo(ctx, user, provider, fullName)
	return repo, source.PullRequest{Number: number, State: source.Open}, err
}

func (oneRepo) Authorization(context.Context, string, string) (string, error) { return "Basic x", nil }

func (oneRepo) GitToken(context.Context, string, source.Repo, bool) (source.GitToken, error) {
	return source.GitToken{}, nil
}

func TestCloningIntoAnIglooIsForItsOwnerAlone(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave") // no role
	jane := signIn(t, s, "microsoft", "jane") // helpdesk: igloos.control
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.igloos.Repos = oneRepo{}
	var id string
	if err := pool.QueryRow(t.Context(), `INSERT INTO igloos (owner_id, name, status)
		SELECT id, 'alpha', 'running' FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	clone := "/api/igloos/" + id + "/clone"
	body := `{"provider":"github","repo":"firm/app","branch":"main","shallow":true}`

	if rec := sendJSONKeyed(s, clone, "", body, dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave cloning = %d %s", rec.Code, rec.Body)
	}
	// An admin who controls igloos still cannot clone with the owner's access.
	if rec := sendJSONKeyed(s, clone, "", body, jane); rec.Code != http.StatusForbidden {
		t.Errorf("Jane cloning = %d %s", rec.Code, rec.Body)
	}
	if rec := sendJSONKeyed(s, clone, "", `{"provider":"github"}`, alice); rec.Code != http.StatusBadRequest {
		t.Errorf("no repo = %d %s", rec.Code, rec.Body)
	}
	if rec := sendJSONKeyed(s, clone, "", `{"provider":"github","repo":"firm/secret"}`, alice); rec.Code != http.StatusNotFound {
		t.Errorf("a repository Alice may not clone = %d %s", rec.Code, rec.Body)
	}
	if rec := sendJSONKeyed(s, clone, "", `{"provider":"github","repo":"firm/app","branch":"-x"}`, alice); rec.Code != http.StatusBadRequest {
		t.Errorf("an option as a branch = %d %s", rec.Code, rec.Body)
	}
	rec := sendJSONKeyed(s, clone, "clone-1", body, alice)
	if rec.Code != http.StatusAccepted || decode[Igloo](t, rec).Status != IglooStatusCloning {
		t.Fatalf("Alice cloning = %d %s", rec.Code, rec.Body)
	}
	settled(t, pool, id, "cloning") // this igloo has no agent, so the work ends at once
}
