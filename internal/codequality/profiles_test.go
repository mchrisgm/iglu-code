package codequality

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func profilesDB(t *testing.T) *Profiles {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return NewProfiles(pool)
}

func problem(t *testing.T, err error, code, field string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Code != code || p.Field != field {
		t.Errorf("got %v, want %s on %q", err, code, field)
	}
}

func TestProfilesAreKeptAndChecked(t *testing.T) {
	p := profilesDB(t)
	ctx := context.Background()

	firm, err := p.Get(ctx, "")
	if err != nil || firm.ID != Default || len(firm.Hooks) != len(Hooks) || firm.MaxFileKB != 5120 {
		t.Fatalf("firm default %+v, %v", firm, err)
	}

	d := Draft{Name: "Analysts", Hooks: []string{"nbstripout", "ruff-check", "ruff-check"}, RuffTOML: "line-length = 120\n"}
	got, err := p.Create(ctx, "analysts", d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Hooks, ",") != "nbstripout,ruff-check" || got.MaxFileKB != 5120 || got.Prettierrc != "{}\n" || got.Version != 1 {
		t.Errorf("created %+v", got)
	}
	_, err = p.Create(ctx, "analysts", d)
	problem(t, err, "id_taken", "id")
	_, err = p.Create(ctx, "other", Draft{Name: "ANALYSTS"})
	problem(t, err, "name_taken", "name")

	for field, bad := range map[string]Draft{
		"name":        {Name: " "},
		"hooks":       {Name: "A", Hooks: []string{"curl-a-script"}},
		"max_file_kb": {Name: "A", MaxFileKB: -1},
		"ruff_toml":   {Name: "A", RuffTOML: "a\x00b"},
		"prettierrc":  {Name: "A", Prettierrc: "[1, 2]"},
	} {
		_, err := p.Create(ctx, "bad", bad)
		problem(t, err, "invalid", field)
	}
	_, err = p.Create(ctx, "Bad_ID", Draft{Name: "A"})
	problem(t, err, "invalid", "id")

	d.MaxFileKB = 1024
	changed, err := p.Change(ctx, "analysts", 1, d)
	if err != nil || changed.Version != 2 || changed.MaxFileKB != 1024 {
		t.Errorf("changed %+v, %v", changed, err)
	}
	_, err = p.Change(ctx, "analysts", 1, d)
	problem(t, err, "conflict", "")
	_, err = p.Get(ctx, "missing")
	problem(t, err, "not_found", "")
	if all, err := p.List(ctx); err != nil || len(all) != 2 || all[0].ID != "analysts" {
		t.Errorf("list %+v, %v", all, err)
	}
}

func TestTheConfigHoldsOnlyLocalSystemHooks(t *testing.T) {
	cfg := PreCommitConfig(Profile{Hooks: []string{"check-added-large-files", "gitleaks", "ruff-check"}, MaxFileKB: 2048})
	var doc struct {
		Repos []struct {
			Repo  string `yaml:"repo"`
			Hooks []struct {
				ID, Entry, Language string
				PassFilenames       *bool `yaml:"pass_filenames"`
			} `yaml:"hooks"`
		} `yaml:"repos"`
	}
	if err := yaml.Unmarshal([]byte(cfg), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Repos) != 1 || doc.Repos[0].Repo != "local" || len(doc.Repos[0].Hooks) != 3 {
		t.Fatalf("config %s", cfg)
	}
	h := doc.Repos[0].Hooks
	// Catalogue order, whatever the profile's order.
	if h[0].ID != "ruff-check" || h[1].ID != "gitleaks" || h[2].ID != "check-added-large-files" {
		t.Errorf("order %+v", h)
	}
	for _, one := range h {
		if one.Language != "system" {
			t.Errorf("%s runs as %s", one.ID, one.Language)
		}
	}
	if h[2].Entry != "check-added-large-files --maxkb=2048" || h[1].PassFilenames == nil || *h[1].PassFilenames {
		t.Errorf("hooks %+v", h)
	}
	if !strings.Contains(h[0].Entry, "/etc/iglu/code-quality/ruff.toml") {
		t.Errorf("ruff reads %s", h[0].Entry)
	}
}
