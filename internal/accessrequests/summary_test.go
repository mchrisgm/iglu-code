package accessrequests

import "testing"

func TestSummarySaysTheValueInWords(t *testing.T) {
	for value, want := range map[string]string{
		`true`:  "Docker: On",
		`false`: "Docker: Off",
		`8`:     "Docker: 8",
		`"x"`:   "Docker: x",
	} {
		if got := Summary("features.docker", []byte(value)); got != want {
			t.Errorf("Summary(%s) = %q, want %q", value, got, want)
		}
	}
	if got := Summary("no.such", []byte(`1`)); got != "no.such: 1" {
		t.Errorf("an unknown field = %q", got)
	}
}
