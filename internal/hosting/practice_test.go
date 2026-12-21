package hosting

import "testing"

func TestPracticePrefixComesFromTheSignInName(t *testing.T) {
	for upn, want := range map[string]string{
		"alice@firm.example":          "practice-alice-",
		"Mary.O'Neil@firm.example":    "practice-mary-o-neil-",
		"averyveryverylongname@x":     "practice-averyveryver-",
		"@firm.example":               "practice-user-",
		"0b6f0c7e-0000-0000-0000-000": "practice-0b6f0c7e-000-",
	} {
		if got := PracticePrefix(upn); got != want {
			t.Errorf("PracticePrefix(%q) = %q, want %q", upn, got, want)
		}
	}
}
