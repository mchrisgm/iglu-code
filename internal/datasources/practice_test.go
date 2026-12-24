package datasources

import "testing"

// Spec §29.3: the demo source is for practice igloos only, and a practice
// igloo reaches it and nothing else, for every person.
func TestTheDemoSourceIsForPracticeIgloosOnly(t *testing.T) {
	sources := []Source{
		{Slug: DemoSource, Enabled: true, AuthModes: []string{"service"}, Environment: "dev"},
		{Slug: "trades", Enabled: true, AuthModes: []string{"service"}, Environment: "prod"},
	}
	view := func() View {
		return View{Sources: sources,
			Options: map[string][]Option{DemoSource: {{Rule: Rule{Source: DemoSource, Mode: "read_write"}}}, "trades": {{Rule: Rule{Source: "trades", Mode: "read"}}}},
			Grants:  map[string][]Grant{"trades": {{Source: "trades", Mode: "read"}}}}
	}

	normal := view()
	practiceView(&normal, false, Guardrails{})
	if _, ok := normal.Options[DemoSource]; ok || len(normal.Options["trades"]) != 1 || len(normal.Grants) != 1 {
		t.Errorf("a normal igloo: options %v grants %v", normal.Options, normal.Grants)
	}

	practice := view()
	practiceView(&practice, true, Guardrails{})
	if len(practice.Options) != 1 || len(practice.Grants) != 0 {
		t.Fatalf("a practice igloo: options %v grants %v", practice.Options, practice.Grants)
	}
	o := practice.Options[DemoSource]
	if len(o) != 1 || o[0].Mode != "read" || o[0].AuthMode != "service" || o[0].RequiresApproval != "none" {
		t.Errorf("demo option %+v", o)
	}
	if _, no := Choose(sources[0], "read", o, nil, Guardrails{}, Igloo{NetworkMode: "none"}); no != nil {
		t.Errorf("a practice igloo cannot read the demo source: %+v", no)
	}
}
