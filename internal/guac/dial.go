package guac

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// dialTimeout covers the handshake. guacd answers it before it connects to
// the desktop itself.
const dialTimeout = 15 * time.Second

// Desktop is the Windows desktop to open, and what it may do.
type Desktop struct {
	// Host and Port are where guacd finds it.
	Host string
	Port int
	User string
	// Password signs in. guacd gets it, and never the browser.
	Password string
	// CertSHA256 is the only certificate to accept, in hexadecimal.
	CertSHA256 string
	// Width, Height and DPI are the browser's window.
	Width, Height, DPI int
	// Timezone is the browser's, or empty.
	Timezone string
	// Copy lets text out through the clipboard, and Paste lets it in.
	Copy, Paste bool
	// Drive is a folder, as guacd sees it, that the desktop shows as a drive;
	// empty for none.
	Drive string
	// RecordDir and RecordName are the file the session is recorded to, as
	// guacd sees it; empty for none.
	RecordDir, RecordName string
	// plainTLS signs in on the desktop's own screen. It is for tests with a
	// server that has no network level authentication.
	plainTLS bool
}

// Conn is an open connection to guacd.
type Conn struct {
	// ID is guacd's name for the connection.
	ID  string
	net net.Conn
	r   *Reader
	mu  sync.Mutex // held while writing
}

// DriveName is what Windows calls the drive that takes files to and from the
// browser.
const DriveName = "Iglu"

// parameters are the connection parameters of d by guacd's names.
// Source: https://guacamole.apache.org/doc/1.6.0/gug/configuring-guacamole.html#rdp
func (d Desktop) parameters() (map[string]string, error) {
	digest := strings.ToLower(d.CertSHA256)
	if len(digest) != 64 || strings.Trim(digest, "0123456789abcdef") != "" {
		return nil, errors.New("guac: the desktop's certificate is not known")
	}
	// FreeRDP compares the text, so the digest needs its colons.
	pairs := make([]string, 0, 32)
	for i := 0; i < len(digest); i += 2 {
		pairs = append(pairs, digest[i:i+2])
	}
	off := func(allowed bool) string { return strconv.FormatBool(!allowed) }
	p := map[string]string{
		"hostname": d.Host, "port": strconv.Itoa(d.Port), "username": d.User, "password": d.Password,
		"security": "nla", "ignore-cert": "false", "cert-tofu": "false", "cert-fingerprints": "sha256:" + strings.Join(pairs, ":"),
		"disable-copy": off(d.Copy), "disable-paste": off(d.Paste),
		"enable-printing": "false", "enable-audio-input": "false", "enable-sftp": "false",
		"enable-drive": strconv.FormatBool(d.Drive != ""), "create-drive-path": "false",
		"resize-method": "display-update", "enable-font-smoothing": "true", "client-name": "Iglu",
	}
	if d.plainTLS {
		p["security"] = "tls"
	}
	if d.Drive != "" {
		p["drive-name"], p["drive-path"] = DriveName, d.Drive
	}
	if d.RecordName != "" {
		p["recording-path"], p["recording-name"] = d.RecordDir, d.RecordName
		// A name is used once: were it taken, guacd would record elsewhere, and
		// the session would end because its file never appeared.
		p["create-recording-path"], p["recording-write-existing"] = "false", "false"
		p["recording-include-keys"] = "false" // they would hold passwords
	}
	return p, nil
}

// Dial opens d through the guacd at address. It fails when guacd does not know
// a parameter that Iglu sets, because that may be a control.
func Dial(ctx context.Context, address string, d Desktop) (_ *Conn, err error) {
	want, err := d.parameters()
	if err != nil {
		return nil, err
	}
	hello := [][]string{{"size", strconv.Itoa(d.Width), strconv.Itoa(d.Height), strconv.Itoa(d.DPI)}}
	if d.Timezone != "" {
		hello = append(hello, []string{"timezone", d.Timezone})
	}
	return dial(ctx, address, "rdp", want, hello)
}

// Join opens one more view of the desktop that the connection with an id shows
// (spec §12.19). Nothing goes in through it with watch, and nothing but the
// keyboard and the mouse without. guacd keeps a desktop until its last view
// closes, so the caller ends this one when the first does.
// Source: https://guacamole.apache.org/doc/1.6.0/gug/guacamole-protocol.html#joining-an-existing-connection
func Join(ctx context.Context, address, id string, watch bool) (*Conn, error) {
	if !strings.HasPrefix(id, "$") { // guacd would take it for the name of a protocol
		return nil, errors.New("guac: this is no connection's id")
	}
	return dial(ctx, address, id, map[string]string{"read-only": strconv.FormatBool(watch), "disable-copy": "true", "disable-paste": "true",
		"enable-drive": "false", "enable-printing": "false", "enable-audio-input": "false", "enable-sftp": "false"}, [][]string{{"size", "1024", "768", "96"}})
}

func dial(ctx context.Context, address, what string, want map[string]string, hello [][]string) (_ *Conn, err error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	nc, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("guac: %w", err)
	}
	defer func() {
		if err != nil {
			_ = nc.Close()
		}
	}()
	stop := context.AfterFunc(ctx, func() { _ = nc.SetDeadline(time.Unix(1, 0)) })
	c := &Conn{net: nc, r: NewReader(nc)}
	if err := c.Send("select", what); err != nil {
		return nil, err
	}
	names, err := c.expect("args")
	if err != nil {
		return nil, err
	}
	if len(names) == 0 || !strings.HasPrefix(names[0], "VERSION_") {
		return nil, errors.New("guac: guacd is older than 1.1")
	}
	values := make([]string, len(names))
	values[0] = names[0] // Iglu needs nothing newer than what guacd offers
	for i, name := range names[1:] {
		values[i+1] = want[name]
		delete(want, name)
	}
	if len(want) > 0 {
		var missing []string
		for name := range want {
			missing = append(missing, name)
		}
		slices.Sort(missing)
		return nil, fmt.Errorf("guac: guacd does not know %s", strings.Join(missing, ", "))
	}
	hello = append(hello, []string{"audio", "audio/L16"}, []string{"video"}, []string{"image", "image/png", "image/jpeg"}, append([]string{"connect"}, values...))
	for _, i := range hello {
		if err := c.Send(i...); err != nil {
			return nil, err
		}
	}
	ready, err := c.expect("ready")
	if err != nil {
		return nil, err
	}
	if len(ready) > 0 {
		c.ID = ready[0]
	}
	if !stop() {
		return nil, fmt.Errorf("guac: %w", context.Cause(ctx))
	}
	return c, nc.SetDeadline(time.Time{})
}

// expect reads the one instruction of the handshake that comes next.
func (c *Conn) expect(opcode string) ([]string, error) {
	in, err := c.r.Next()
	if err != nil {
		return nil, fmt.Errorf("guac: guacd did not answer: %w", err)
	}
	switch {
	case in[0].Opcode == "error":
		return nil, ProblemOf(in[0].Raw)
	case in[0].Opcode != opcode:
		return nil, fmt.Errorf("guac: guacd answered %.20q for %s", in[0].Opcode, opcode)
	}
	c.r.start -= rest(in[1:]) // guacd may draw at once after ready
	return Args(in[0].Raw)
}

func rest(in []Instruction) (n int) {
	for _, i := range in {
		n += len(i.Raw)
	}
	return n
}

// Send writes one instruction to guacd.
func (c *Conn) Send(elements ...string) error { return c.write(Encode(elements...)) }

func (c *Conn) write(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.net.Write(b); err != nil {
		return fmt.Errorf("guac: %w", err)
	}
	return nil
}

// Close ends the connection, and with the last one to a desktop the desktop's.
// The programs in it keep running. guacd 1.6.0 takes 15 seconds to see that a
// connection is gone, and holds up the others for its answers, so it is told.
func (c *Conn) Close() error {
	_ = c.net.SetWriteDeadline(time.Now().Add(time.Second))
	_ = c.Send("disconnect") // it may be gone already
	return c.net.Close()
}
