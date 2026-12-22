package sshgate

import (
	"strings"
	"testing"
)

func TestTheSnippetsForAPersonsComputer(t *testing.T) {
	host, line := newKey(t)
	a := Address{Host: "iglu.firm.example", Port: 2222, Key: host.PublicKey()}
	if got, want := a.KnownHost(), "[iglu.firm.example]:2222 "+line; got != want {
		t.Errorf("known_hosts line %q, want %q", got, want)
	}
	want := `Host iglu-risk
  HostName iglu.firm.example
  Port 2222
  User risk
  IdentityFile ~/.ssh/id_ed25519
  IdentitiesOnly yes
  ServerAliveInterval 60
`
	if got := a.Config([]string{"risk", "fx"}); got != want+"\n"+strings.ReplaceAll(want, "risk", "fx") {
		t.Errorf("config:\n%s", got)
	}
}
