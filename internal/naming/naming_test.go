package naming

import (
	"slices"
	"testing"
	"time"
)

var day = time.Date(2026, 3, 9, 10, 0, 0, 0, time.UTC)

func TestRenderSpecExamples(t *testing.T) {
	cases := []struct {
		template string
		vars     Vars
		want     string
	}{
		{"{group|kebab}-{project|kebab}", Vars{Group: "Quant Research", Project: "Risk Dashboard"}, "quant-research-risk-dashboard"},
		{"ops-{yyyy}-{project|kebab|trunc:30}", Vars{Project: "Recon Tool", Now: day}, "ops-2026-recon-tool"},
		{"{user}-{name}", Vars{User: "cioannidis", Name: "myriskapp"}, "cioannidis-myriskapp"},
		{"{project|snake}-{yy}{mm}", Vars{Project: "Risk Dashboard", Now: day}, "risk_dashboard-2603"},
		{"{project|upper}", Vars{Project: "abc"}, "ABC"},
		{"{project|ascii|kebab}", Vars{Project: "Café Crème"}, "cafe-creme"},
		{"tool-{seq:3}", Vars{Seq: 7}, "tool-007"},
		{"tool-{seq}", Vars{Seq: 12}, "tool-12"},
		{"{costcentre|lower}", Vars{CostCentre: "CC42"}, "cc42"},
		{"{project|trunc:4}", Vars{Project: "abcdefgh"}, "abcd"},
	}
	for _, c := range cases {
		got, err := Render(c.template, c.vars)
		if err != nil || got != c.want {
			t.Errorf("Render(%q) = %q, %v; want %q", c.template, got, err, c.want)
		}
	}
}

func TestRenderRejectsBadTemplates(t *testing.T) {
	for _, tpl := range []string{"{nope}", "{project|shout}", "{project|trunc:x}", "{project", "{seq:0}", "{project|trunc:0}"} {
		if _, err := Render(tpl, Vars{Project: "a"}); err == nil {
			t.Errorf("Render(%q) gave no error", tpl)
		}
	}
}

func TestPrefixIsLiteralLeadingText(t *testing.T) {
	for tpl, want := range map[string]string{"ops-{yyyy}-{project}": "ops-", "{user}-{name}": "", "fixed": "fixed"} {
		if got := Prefix(tpl); got != want {
			t.Errorf("Prefix(%q) = %q, want %q", tpl, got, want)
		}
	}
}

func codes(vs []Violation) []string {
	var out []string
	for _, v := range vs {
		out = append(out, v.Code)
	}
	return out
}

func TestCheck(t *testing.T) {
	r := Rule{Template: "ops-{project|kebab}", MinLen: 3, MaxLen: 20, Case: "lower", ReservedWords: []string{"admin"}}
	cases := map[string][]string{
		"ops-recon":                 nil,
		"ops-Recon":                 {"pattern", "case"},
		"ops-admin-tool":            {"reserved"},
		"op":                        {"pattern", "too_short"},
		"ops-a-very-long-name-here": {"too_long"},
		"-ops":                      {"pattern"},
	}
	for name, want := range cases {
		got := codes(r.Check(name, ""))
		if !slices.Equal(got, want) {
			t.Errorf("Check(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestCheckProviderRules(t *testing.T) {
	r := Rule{AllowedPattern: ".*", MaxLen: 200, Case: "any"}
	cases := []struct {
		name, provider string
		want           []string
	}{
		{"_hidden", "azure_devops", []string{"provider"}},
		{"has#hash", "azure_devops", []string{"provider"}},
		{"ends.", "azure_devops", []string{"provider"}},
		{"CON", "azure_devops", []string{"provider"}},
		{"ok.name_1", "azure_devops", nil},
		{"has space", "github", []string{"provider"}},
		{"ok.name_1", "github", nil},
		{"..", "github", []string{"provider"}},
	}
	for _, c := range cases {
		if got := codes(r.Check(c.name, c.provider)); !slices.Equal(got, c.want) {
			t.Errorf("Check(%q, %s) = %v, want %v", c.name, c.provider, got, c.want)
		}
	}
	long := Rule{AllowedPattern: ".*", MaxLen: 200}
	if got := codes(long.Check(string(make([]byte, 0))+repeat("a", 65), "azure_devops")); !slices.Equal(got, []string{"provider"}) {
		t.Errorf("65 chars on Azure DevOps = %v", got)
	}
}

func repeat(s string, n int) string {
	out := ""
	for range n {
		out += s
	}
	return out
}

func TestCheckEdited(t *testing.T) {
	r := Rule{Template: "ops-{project|kebab}", UserEditable: Editable}
	if v := r.CheckEdited("ops-other", ""); v != nil {
		t.Errorf("edit keeping prefix: %v", v)
	}
	if got := codes(r.CheckEdited("other", "")); !slices.Equal(got, []string{"prefix"}) {
		t.Errorf("edit losing prefix = %v", got)
	}
	locked := Rule{Template: "ops-{project|kebab}", UserEditable: Locked}
	if got := codes(locked.CheckEdited("ops-other", "")); !slices.Equal(got, []string{"locked"}) {
		t.Errorf("edit of locked rule = %v", got)
	}
}

func TestSuggest(t *testing.T) {
	if got, _ := Suggest(Rule{Template: "tool-{seq:2}"}, Vars{Seq: 1}); got != "tool-02" {
		t.Errorf("Suggest with seq = %q", got)
	}
	if got, _ := Suggest(Rule{Template: "{project|kebab}"}, Vars{Project: "Risk"}); got != "risk-2" {
		t.Errorf("Suggest without seq = %q", got)
	}
}

func TestShortUser(t *testing.T) {
	for in, want := range map[[3]string]string{
		{"C.Ioannidis@firm.com", "x", "y"}: "cioannidis",
		{"", "maya-k", "Maya"}:             "mayak",
		{"", "", "Zoë Ng"}:                 "zoeng",
	} {
		if got := ShortUser(in[0], in[1], in[2]); got != want {
			t.Errorf("ShortUser(%v) = %q, want %q", in, got, want)
		}
	}
}
