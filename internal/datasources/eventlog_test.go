package datasources

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// Spec §19.5: the Data source shows what the broker answered and connections,
// never a credential, at most so many lines a second.
func TestTheDataLogNeverHoldsACredential(t *testing.T) {
	var out bytes.Buffer
	e := NewEventLog(slog.New(slog.NewJSONHandler(&out, nil)), 5)
	r := Requester{IglooID: "igloo-1", Owner: "alice"}
	secret := Issue{Source: "trades", Type: "postgres", Mode: "read", AuthMode: "service", Username: "svc-user", Password: "pass-w0rd", Token: "tok-en", AccessKeyID: "AKIA1", SecretKey: "sec-ret", SessionToken: "sess-ion"}
	e.answered(r, "trades", "connect", secret, nil)
	e.answered(r, strings.Repeat("x", 5000), "connect", Issue{}, errNotAttached)
	e.answered(r, "trades", "connect", secret, errors.New("vault said pass-w0rd"))
	e.Direct([]Traffic{{Igloo: "igloo-1", Source: "trades", Connections: 3}, {Igloo: "igloo-1", Source: "idle", BytesUp: 9}})
	e.Proxied("igloo-1", "alice", "prices", "prices.firm.example", 443, "")
	e.Proxied("igloo-1", "alice", "prices", "prices.firm.example", 443, "internal_address")

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("%d lines, want the first 5 this second:\n%s", len(lines), out.String())
	}
	for i, want := range []string{"credential issued for trades (service, read)", "data.credential_refused", `"code":"error"`, "3 new connection(s) to trades", "connect to prices at prices.firm.example:443"} {
		if !strings.Contains(lines[i], want) {
			t.Errorf("line %d = %s, want %q", i, lines[i], want)
		}
		if len(lines[i]) > 1000 {
			t.Errorf("line %d is %d bytes", i, len(lines[i]))
		}
	}
	for _, v := range []string{"svc-user", "pass-w0rd", "tok-en", "AKIA1", "sec-ret", "sess-ion"} {
		if strings.Contains(out.String(), v) {
			t.Errorf("the log holds %q", v)
		}
	}
	var none *EventLog
	none.Direct([]Traffic{{Connections: 1}}) // does not panic
}
