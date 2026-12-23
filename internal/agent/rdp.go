package agent

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// DesktopCertificate is the SHA-256 of the certificate that the remote desktop
// service at addr shows. Windows makes that certificate itself, so nobody can
// vouch for it but this machine: Iglu asks the agent, over a connection it
// trusts, and has guacd accept that one alone.
//
// Remote desktop talks of security first and starts TLS on the same connection.
// Source: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr (2.2.1.1 and 2.2.1.2)
func DesktopCertificate(ctx context.Context, addr string) (string, error) {
	c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close() }()
	if err := c.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return "", err
	}
	// A TPKT header, an X.224 connection request, and the request for TLS (1)
	// with network level authentication (2).
	if _, err := c.Write([]byte{3, 0, 0, 19, 14, 0xe0, 0, 0, 0, 0, 0, 1, 0, 8, 0, 3, 0, 0, 0}); err != nil {
		return "", err
	}
	head := make([]byte, 4)
	if _, err := io.ReadFull(c, head); err != nil {
		return "", err
	}
	n := int(binary.BigEndian.Uint16(head[2:]))
	if head[0] != 3 || n < 19 || n > 512 {
		return "", errors.New("the answer is not remote desktop's")
	}
	rest := make([]byte, n-len(head))
	if _, err := io.ReadFull(c, rest); err != nil {
		return "", err
	}
	if rest[7] != 2 || binary.LittleEndian.Uint32(rest[11:])&3 == 0 {
		return "", errors.New("the remote desktop service offers no TLS")
	}
	t := tls.Client(c, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}) //nolint:gosec // G402: only reads which certificate this machine's own service shows
	if err := t.HandshakeContext(ctx); err != nil {
		return "", err
	}
	return agentapi.Fingerprint(t.ConnectionState().PeerCertificates[0].Raw), nil
}
