package sshgate

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Address is where people's own SSH programs find the gateway.
type Address struct {
	Host string
	Port int
	Key  ssh.PublicKey
}

// KnownHost is the gateway's line for ~/.ssh/known_hosts, so that the first
// connection asks nobody to trust an unknown key.
func (a Address) KnownHost() string {
	return knownhosts.Line([]string{net.JoinHostPort(a.Host, strconv.Itoa(a.Port))}, a.Key)
}

// Config is an entry for ~/.ssh/config for each of the named igloos (spec
// §26.3). Editors such as VS Code list these entries as hosts. The keepalive
// stops firewalls and proxies on the way from closing a quiet connection.
func (a Address) Config(igloos []string) string {
	var b strings.Builder
	for i, name := range igloos {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "Host iglu-%s\n  HostName %s\n  Port %d\n  User %s\n  IdentityFile ~/.ssh/id_ed25519\n  IdentitiesOnly yes\n  ServerAliveInterval 60\n", name, a.Host, a.Port, name)
	}
	return b.String()
}
