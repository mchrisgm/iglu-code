package igloos

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/source"
)

func (d *dialled) InitRepo(_ context.Context, req agentapi.InitRepoRequest) error {
	d.inits = append(d.inits, req)
	return d.initErr
}

// owedStarters owes firm/app a starter until a step is recorded.
type owedStarters struct{ step, problem string }

func (o *owedStarters) OwedStarter(context.Context, string) (projects.Owed, bool, error) {
	if o.step == projects.StepDone {
		return projects.Owed{}, false, nil
	}
	return projects.Owed{ProjectID: "11111111-1111-1111-1111-111111111111", Provider: source.GitHub, Repo: "firm/app", Branch: "main",
		TemplateID: "blank", Source: "builtin", Ref: "blank", Values: map[string]string{"project": "App"},
		AuthorName: "Alice", AuthorEmail: "alice@firm.example", Message: "Start from the Blank starter"}, true, nil
}

func (o *owedStarters) StarterArchive(_ context.Context, ow projects.Owed) ([]byte, error) {
	return projects.BuiltinArchive(ow.Ref)
}

func (o *owedStarters) SetCommitStep(_ context.Context, _, step, problem string) error {
	o.step, o.problem = step, problem
	return nil
}

func TestTheFirstRunningIglooMakesTheProjectsInitialCommit(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	f.Repos = repos{}
	owed := &owedStarters{}
	f.Starters = owed
	f.Entitlements = ents{"source.git_push": "true"}
	d := &dialled{initErr: errors.New("git push: remote rejected")}
	id := f.built(t, d)

	// The repository is cloned for the starter, and a failed push is shown
	// on the project, the igloo still running.
	if len(d.cloned) != 1 || d.cloned[0].Dir != "app" || len(d.inits) != 1 {
		t.Fatalf("cloned %+v, inits %+v", d.cloned, d.inits)
	}
	if got := d.inits[0]; got.Dir != "app" || got.Branch != "main" || got.AuthorEmail != "alice@firm.example" || got.Values["project"] != "App" {
		t.Errorf("init-repo = %+v", got)
	}
	if owed.step != projects.StepFailed || !strings.HasPrefix(owed.problem, "Repository created; initial commit failed: ") {
		t.Errorf("step = %q, %q", owed.step, owed.problem)
	}
	if ig, _ := f.Get(ctx, id.String()); ig.Status != "running" {
		t.Errorf("status = %q, want running", ig.Status)
	}

	// Retry from the project runs it again in that igloo.
	d.initErr = nil
	if err := f.InitStarter(ctx, id.String()); err != nil {
		t.Fatal(err)
	}
	if owed.step != projects.StepDone || owed.problem != "" || len(d.inits) != 2 {
		t.Errorf("after retry: step %q, problem %q, inits %d", owed.step, owed.problem, len(d.inits))
	}
}

func TestNoStarterIsPushedWithoutGitPush(t *testing.T) {
	f := newFixture(t, 20100, 20199)
	f.Repos = repos{}
	f.Entitlements = ents{}
	owed := &owedStarters{}
	f.Starters = owed
	d := &dialled{}
	f.built(t, d)
	if len(d.inits) != 0 || owed.step != projects.StepFailed || !strings.Contains(owed.problem, "push") {
		t.Errorf("inits %d, step %q, problem %q", len(d.inits), owed.step, owed.problem)
	}
}

func TestBuiltinStartersArePacked(t *testing.T) {
	for _, ref := range []string{"blank", "python-package", "data-analysis", "streamlit-app", "fastapi-service", "react-vite"} {
		if b, err := projects.BuiltinArchive(ref); err != nil || len(b) < 100 {
			t.Errorf("%s: %d bytes, %v", ref, len(b), err)
		}
	}
	for _, ref := range []string{"nope", "../projects", ""} {
		if _, err := projects.BuiltinArchive(ref); err == nil {
			t.Errorf("%q was packed", ref)
		}
	}
}

func TestTheStarterArchiveHoldsTheFirmsCodeQualityFiles(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	f.Starters = &owedStarters{}
	f.withGitToken(t)
	archive, err := f.Starter(ctx, gitSource, gitToken)
	if err != nil {
		t.Fatal(err)
	}
	files := untar(t, archive)
	for _, name := range []string{".iglu/code-quality/pre-commit-config.yaml", ".iglu/code-quality/ruff.toml",
		".iglu/code-quality/prettierrc.json", ".iglu/code-quality/gitleaks.toml", ".pre-commit-config.yaml", "ruff.toml", ".prettierrc", "README.md"} {
		if files[name] == "" {
			t.Errorf("the starter has no %s", name)
		}
	}
	root := files[".pre-commit-config.yaml"]
	if !strings.Contains(root, "repo: local") || strings.Contains(root, "/etc/iglu") || strings.Contains(root, "https://") {
		t.Errorf("root config:\n%s", root)
	}
}

func untar(t *testing.T, archive []byte) map[string]string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for tr := tar.NewReader(zr); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out[h.Name] = string(body)
	}
}
