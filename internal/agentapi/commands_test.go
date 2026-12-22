package agentapi

import "testing"

func TestRedactingCommands(t *testing.T) {
	r, err := NewRedactor(DefaultRedaction)
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{ //nolint:gosec // G101: made-up secrets the test masks
		"psql --password hunter2 -h db":            "psql --password [masked] -h db",
		"curl --token=abc https://x":               "curl --token=[masked] https://x",
		"export API_KEY=abc TOKEN=def":             "export API_KEY=[masked] TOKEN=[masked]",
		`mysql password="two words" x`:             "mysql password=[masked] x",
		"export PASSWORD='two words'; ls":          "export PASSWORD=[masked]; ls",
		"PGPASSWORD=abc psql -h db":                "PGPASSWORD=[masked] psql -h db",
		"git clone https://me:abc@git.firm/x.git":  "git clone https://me:[masked]@git.firm/x.git",
		`curl -H "Authorization: Bearer abc" x`:    `curl -H "Authorization: Bearer [masked]" x`,
		"ssh me@host:22 && curl http://host:80/@a": "ssh me@host:22 && curl http://host:80/@a",
		"make test": "make test",
		"git commit -m 'explain the token bucket'": "git commit -m 'explain the token bucket'",
	} {
		if got := r.Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
	// A rule of the firm's own masks its group named value, or all it matches.
	r, err = NewRedactor([]string{`acct-(?P<value>\d+)-(\w+)`, `CUST\d+`, `x*`})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := r.Redact("pay acct-1234-gbp acct-5-usd for CUST99"), "pay acct-[masked]-gbp acct-[masked]-usd for [masked]"; got != want {
		t.Errorf("own rules: %q, want %q", got, want)
	}
	if _, err := NewRedactor([]string{"ok", "("}); err == nil {
		t.Error("a broken rule was taken")
	}
}
