package codequality

import "testing"

func TestTheFirmsSecretRulesExtendGitleaksOwn(t *testing.T) {
	got := SecretRulesTOML([]SecretRule{{ID: "firm-token", Description: `Firm "API" token`, Regex: `FIRM-[A-Z0-9]{20}\b`, Keywords: []string{"FIRM-"}}})
	want := "# The firm's secret-scanning rules (Iglu, spec §12.12). Iglu writes this file.\n[extend]\nuseDefault = true\n" +
		"\n[[rules]]\nid = \"firm-token\"\ndescription = \"Firm \\\"API\\\" token\"\nregex = \"FIRM-[A-Z0-9]{20}\\\\b\"\nkeywords = [\"firm-\"]\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if SecretRulesTOML(nil) != "# The firm's secret-scanning rules (Iglu, spec §12.12). Iglu writes this file.\n[extend]\nuseDefault = true\n" {
		t.Error("no firm rules should leave gitleaks' own")
	}
}
