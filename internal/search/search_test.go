package search

import "testing"

func TestQueryKeepsOnlyWordsAsPrefixes(t *testing.T) {
	for typed, want := range map[string]string{
		"Risk model":           "risk:* & model:*",
		"  ":                   "",
		"a&b|!c:*('d')":        "a:* & b:* & c:* & d:*",
		"1 2 3 4 5 6 7 8 9 10": "1:* & 2:* & 3:* & 4:* & 5:* & 6:* & 7:* & 8:*",
		"Zoë-Ångström":         "zoë:* & ångström:*",
	} {
		if got, _ := Query(typed); got != want {
			t.Errorf("Query(%q) = %q, want %q", typed, got, want)
		}
	}
}
