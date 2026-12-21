package projects

import (
	"errors"
	"slices"
	"testing"
)

func field(err error) string {
	var p *Problem
	if errors.As(err, &p) {
		return p.Field
	}
	return ""
}

func TestCheckLocation(t *testing.T) {
	ok := Location{Name: "Quant Research", Provider: "azure_devops", Org: "firm", ADOProject: "QuantResearch"}
	got, err := checkLocation(ok)
	if err != nil || got.DefaultVisibility != "private" || !slices.Equal(got.AllowedVisibilities, []string{"private"}) || got.DefaultBranch != "main" {
		t.Fatalf("defaults = %+v, %v", got, err)
	}
	cases := map[string]Location{
		"ado_project":          {Name: "x", Provider: "azure_devops", Org: "firm"},
		"github_team_slug":     {Name: "x", Provider: "azure_devops", Org: "firm", ADOProject: "P", GitHubTeam: "t"},
		"provider":             {Name: "x", Provider: "gitlab", Org: "firm"},
		"org":                  {Name: "x", Provider: "github", Org: "a/b"},
		"default_visibility":   {Name: "x", Provider: "github", Org: "firm-ds", DefaultVisibility: "internal", AllowedVisibilities: []string{"private"}},
		"allowed_visibilities": {Name: "x", Provider: "github", Org: "firm-ds", AllowedVisibilities: []string{"public"}},
		"default_branch":       {Name: "x", Provider: "github", Org: "firm-ds", DefaultBranch: "a..b"},
	}
	for want, l := range cases {
		if _, err := checkLocation(l); field(err) != want {
			t.Errorf("%+v: field %q, want %q", l, field(err), want)
		}
	}
	gh := Location{Name: "Data Science", Provider: "github", Org: "firm-ds", GitHubTeam: "data-science", AllowedVisibilities: []string{"internal", "private", "private"}}
	if got, err := checkLocation(gh); err != nil || !slices.Equal(got.AllowedVisibilities, []string{"internal", "private"}) {
		t.Errorf("github location = %+v, %v", got, err)
	}
}

func TestCheckTemplate(t *testing.T) {
	if _, err := checkTemplate(Template{Name: "Svc", Source: "template_repo", Ref: "firm/service-template", Placeholders: []string{"project"}}); err != nil {
		t.Errorf("GitHub template repo: %v", err)
	}
	if _, err := checkTemplate(Template{Name: "Svc", Source: "template_repo", Ref: "firm/Quant Research/starter"}); err != nil {
		t.Errorf("Azure DevOps template repo: %v", err)
	}
	for want, tpl := range map[string]Template{
		"ref":                      {Name: "x", Source: "template_repo", Ref: "just-one"},
		"placeholders":             {Name: "x", Source: "builtin", Placeholders: []string{"Bad Name"}},
		"suggested_igloo_template": {Name: "x", Source: "builtin", SuggestedIglooTemplate: "Not An Id"},
		"name":                     {Source: "builtin"},
	} {
		if _, err := checkTemplate(tpl); field(err) != want {
			t.Errorf("%+v: field %q, want %q", tpl, field(err), want)
		}
	}
}
