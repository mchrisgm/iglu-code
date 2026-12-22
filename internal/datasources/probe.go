package datasources

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mchrisgm/iglu-code/internal/egress"
)

// Probe is the outcome of testing one target of a source (spec §8.1, Test
// connection): whether it is reachable, and whether it answers like the
// kind of server the source says it is.
type Probe struct {
	Target string `json:"target"`
	OK     bool   `json:"ok"`
	Check  string `json:"check"` // what was tried, such as "Postgres SSLRequest"
	Detail string `json:"detail"`
	// Skipped is a check Iglu does not run for this type.
	Skipped bool          `json:"skipped,omitempty"`
	Latency time.Duration `json:"-"`
}

// Prober tests sources from the server, the path igloo traffic takes
// through the gateway.
type Prober struct {
	// Allowed reports whether the address a connection reached may be
	// tested: inside the data networks for a direct target, a public address
	// for one through the egress proxy. It is checked on the address dialled,
	// after name resolution, so a name cannot point the test somewhere else.
	Allowed func(a netip.Addr, proxied bool) bool
	Timeout time.Duration // per target; 5 s when zero
	// Roots are the CAs the TLS checks trust; the system's when nil.
	Roots *x509.CertPool
	// Gateway, set in mock mode only (spec §30), stands in for the network:
	// it gives the address a host would resolve to, which Allowed still
	// judges, and the local address that answers for it.
	Gateway func(t Target) (pretend netip.Addr, answer string, err error)
}

// Prober returns a Prober for c's sources: a direct target must be inside
// DATA_ALLOWED_CIDRS, and one through the egress proxy a public address, as
// the proxy itself would allow (spec §7.5, §8.1).
func (c *Catalog) Prober(roots *x509.CertPool) Prober {
	p := Prober{Roots: roots, Allowed: func(a netip.Addr, proxied bool) bool {
		if proxied {
			return egress.Public(a)
		}
		return slices.ContainsFunc(c.Allowed(), func(p netip.Prefix) bool { return p.Contains(a) })
	}}
	if c.Gateway != nil {
		c.Gateway(&p)
	}
	return p
}

// checks name the handshake each type answers to; types not here are
// tested for TCP reachability only.
var checks = map[string]string{
	"postgres": "Postgres SSLRequest", "mysql": "MySQL greeting", "mssql": "TDS prelogin", "smb": "SMB2 negotiate",
	"snowflake": "TLS handshake", "databricks": "TLS handshake", "azure_blob": "TLS handshake", "adls": "TLS handshake",
	"http_api": "TLS handshake", "s3": "S3 HEAD bucket",
}

// Test tries every target of src in turn.
func (p Prober) Test(ctx context.Context, src Source) []Probe {
	out := make([]Probe, 0, len(src.Targets))
	for _, t := range src.Targets {
		out = append(out, p.one(ctx, src, t))
	}
	return out
}

func (p Prober) one(ctx context.Context, src Source, t Target) Probe {
	addr := net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
	res := Probe{Target: addr, Check: "TCP connect"}
	if c, ok := checks[src.Type]; ok {
		res.Check = c
	}
	ctx, cancel := context.WithTimeout(ctx, cmpDuration(p.Timeout, 5*time.Second))
	defer cancel()
	start := time.Now()
	conn, err := p.dial(t)(ctx, "tcp", addr)
	if err != nil {
		res.Detail = dialWords(err)
		return res
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	err = p.handshake(src, t, conn)
	res.Latency = time.Since(start)
	if err != nil {
		res.Detail = "Reachable, but " + err.Error() + "."
		return res
	}
	res.OK, res.Detail = true, fmt.Sprintf("Answered in %d ms.", res.Latency.Milliseconds())
	return res
}

var errNotAllowed = errors.New("address not allowed")

// dialer connects only to addresses Allowed accepts for t, checked on the
// address dialled.
func (p Prober) dialer(t Target) *net.Dialer {
	return &net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || p.Allowed == nil || !p.Allowed(ap.Addr().Unmap(), t.Proxied) {
			return errNotAllowed
		}
		return nil
	}}
}

// dial is how t is connected to: dialer, or through mock mode's Gateway.
func (p Prober) dial(t Target) func(ctx context.Context, network, address string) (net.Conn, error) {
	if p.Gateway == nil {
		return p.dialer(t).DialContext
	}
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		pretend, answer, err := p.Gateway(t)
		if err != nil {
			return nil, err
		}
		if p.Allowed == nil || !p.Allowed(pretend, t.Proxied) {
			return nil, errNotAllowed
		}
		var d net.Dialer
		return d.DialContext(ctx, network, answer)
	}
}

// HTTPClient calls a source over HTTP: it dials only what Allowed accepts
// for t and follows no redirect.
func (p Prober) HTTPClient(t Target) *http.Client {
	return &http.Client{Timeout: cmpDuration(p.Timeout, 5*time.Second), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: p.dial(t), TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: p.Roots}}}
}

// SignIn is Test connection's optional signed-in check (spec §8.1): it signs
// in at src's first target with the service credential c. Iglu signs in to
// Postgres, S3 and HTTP APIs from the server; other types need their
// drivers, so the check is skipped there and done from an igloo with
// iglu-data.
func (p Prober) SignIn(ctx context.Context, src Source, c Issue) Probe {
	res := Probe{Check: "Sign in with the service account"}
	if len(src.Targets) == 0 {
		res.Detail = "The source has no address to sign in at."
		return res
	}
	t := src.Targets[0]
	res.Target = net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
	ctx, cancel := context.WithTimeout(ctx, cmpDuration(p.Timeout, 5*time.Second))
	defer cancel()
	start := time.Now()
	var err error
	switch src.Type {
	case "postgres":
		err = p.postgresSignIn(ctx, src, t, c)
	case "s3":
		err = p.httpSignIn(ctx, t, http.MethodHead, strings.TrimSuffix(src.Config.Endpoint, "/")+"/"+url.PathEscape(src.Config.Bucket), func(r *http.Request) {
			if c.SessionToken != "" {
				r.Header.Set("X-Amz-Security-Token", c.SessionToken)
			}
			signV4(r, nil, AWSKeys{AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretKey}, signingRegion(src.Config.Region), "s3", time.Now())
		})
	case "http_api":
		if len(src.Config.BaseURLs) == 0 {
			err = errors.New("it has no base address")
			break
		}
		err = p.httpSignIn(ctx, t, http.MethodGet, src.Config.BaseURLs[0], func(r *http.Request) {
			switch src.Config.AuthStyle {
			case "header":
				r.Header.Set(src.Config.Header, c.Token)
			case "bearer":
				r.Header.Set("Authorization", "Bearer "+c.Token)
			}
		})
	default:
		res.Skipped, res.Detail = true, "Iglu signs in to Postgres, S3 and HTTP APIs itself. Test this source from an igloo with iglu-data."
		return res
	}
	res.Latency = time.Since(start)
	var whole sentence
	switch {
	case errors.As(err, &whole):
		res.Detail = string(whole)
		return res
	case err != nil:
		res.Detail = "Could not sign in: " + err.Error() + "."
		return res
	}
	res.OK, res.Detail = true, fmt.Sprintf("Signed in, in %d ms.", res.Latency.Milliseconds())
	return res
}

// signingRegion is the region requests are signed for: us-east-1 when the
// source names none, as AWS and MinIO expect.
func signingRegion(r string) string {
	if r == "" {
		return "us-east-1"
	}
	return r
}

// sentence is an error already worded as a whole sentence for the admin.
type sentence string

func (s sentence) Error() string { return string(s) }

var errRefusedCredential = errors.New("the server refused the credential")

func (p Prober) postgresSignIn(ctx context.Context, src Source, t Target, c Issue) error {
	q := func(v string) string { return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'" }
	cfg, err := pgconn.ParseConfig(strings.Join([]string{"host=" + q(t.Host), "port=" + strconv.Itoa(t.Port), "dbname=" + q(src.Config.Database),
		"user=" + q(c.Username), "password=" + q(c.Password), "sslmode=" + q(src.Config.SSLMode), "connect_timeout=5"}, " "))
	if err != nil {
		return errors.New("its settings are not ones Postgres takes")
	}
	cfg.DialFunc = p.dial(t)
	if p.Gateway != nil {
		// Mock names resolve nowhere: the gateway does that part.
		cfg.LookupFunc = func(_ context.Context, host string) ([]string, error) { return []string{host}, nil }
	}
	for _, tc := range append([]*tls.Config{cfg.TLSConfig}, fallbackTLS(cfg)...) {
		if tc != nil && p.Roots != nil {
			tc.RootCAs = p.Roots
		}
	}
	conn, err := pgconn.ConnectConfig(ctx, cfg)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && (pgErr.Code == "28P01" || pgErr.Code == "28000") {
			return errRefusedCredential
		}
		return sentence(dialWords(err))
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	_, err = conn.Exec(ctx, "SELECT 1").ReadAll()
	if err != nil {
		return errors.New("it signed in but could not run SELECT 1")
	}
	return nil
}

func fallbackTLS(cfg *pgconn.Config) []*tls.Config {
	var out []*tls.Config
	for _, f := range cfg.Fallbacks {
		out = append(out, f.TLSConfig)
	}
	return out
}

func (p Prober) httpSignIn(ctx context.Context, t Target, method, address string, sign func(*http.Request)) error {
	hc := p.HTTPClient(t)
	req, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return errors.New("its address is not one Iglu can call")
	}
	sign(req)
	resp, err := hc.Do(req)
	if err != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			return errors.New("the TLS certificate is not trusted")
		}
		return sentence(dialWords(err))
	}
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return errRefusedCredential
	case resp.StatusCode == http.StatusNotFound && method == http.MethodHead:
		return errors.New("the bucket does not exist there")
	case resp.StatusCode >= 500:
		return fmt.Errorf("the server answered %d", resp.StatusCode)
	}
	return nil
}

func dialWords(err error) string {
	var dns *net.DNSError
	switch {
	case errors.Is(err, errNotAllowed):
		return "Not tested: the address is outside the data networks (or, through the proxy, not a public address)."
	case errors.As(err, &dns):
		return "The name does not resolve."
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, syscall.ETIMEDOUT):
		return "No answer: a firewall may be dropping the connection."
	case errors.Is(err, syscall.ECONNREFUSED):
		return "Refused: nothing is listening on that port."
	}
	return "Could not connect."
}

func cmpDuration(a, b time.Duration) time.Duration {
	if a > 0 {
		return a
	}
	return b
}

func (p Prober) handshake(src Source, t Target, conn net.Conn) error {
	switch src.Type {
	case "postgres":
		return postgresSSL(conn)
	case "mysql":
		return mysqlGreeting(conn)
	case "mssql":
		return tdsPrelogin(conn)
	case "smb":
		return smbNegotiate(conn)
	case "snowflake", "databricks", "azure_blob", "adls", "http_api":
		return p.tlsHandshake(conn, t.Host)
	case "s3":
		return p.headBucket(conn, t, src.Config.Bucket)
	}
	return nil
}

// postgresSSL sends SSLRequest and expects S or N (PostgreSQL protocol,
// "SSL Session Encryption").
func postgresSSL(conn net.Conn) error {
	if _, err := conn.Write([]byte{0, 0, 0, 8, 0x04, 0xd2, 0x16, 0x2f}); err != nil {
		return errors.New("the connection closed")
	}
	b := make([]byte, 1)
	if _, err := io.ReadFull(conn, b); err != nil || (b[0] != 'S' && b[0] != 'N') {
		return errors.New("it did not answer like Postgres")
	}
	if b[0] == 'N' {
		return errors.New("it does not offer TLS, which the source requires")
	}
	return nil
}

// mysqlGreeting reads the server's initial handshake packet: a 4-byte
// header, then protocol version 10 (or an error packet, 0xff).
func mysqlGreeting(conn net.Conn) error {
	h := make([]byte, 5)
	if _, err := io.ReadFull(conn, h); err != nil {
		return errors.New("it did not greet like MySQL")
	}
	switch h[4] {
	case 10:
		return nil
	case 0xff:
		return errors.New("MySQL refused the connection (it may block this host)")
	}
	return errors.New("it did not greet like MySQL")
}

// tdsPrelogin sends a PRELOGIN (packet type 0x12) with VERSION and
// ENCRYPTION and expects a tabular result (0x04) (MS-TDS 2.2.6.5).
func tdsPrelogin(conn net.Conn) error {
	payload := []byte{
		0x00, 0x00, 0x0b, 0x00, 0x06, // VERSION at 11, 6 bytes
		0x01, 0x00, 0x11, 0x00, 0x01, // ENCRYPTION at 17, 1 byte
		0xff,
		0, 0, 0, 0, 0, 0, // version: unknown client
		0x01, // ENCRYPT_ON
	}
	packet := append([]byte{0x12, 0x01, 0, 8 + 18, 0, 0, 1, 0}, payload...) // length: header and payload
	if _, err := conn.Write(packet); err != nil {
		return errors.New("the connection closed")
	}
	h := make([]byte, 8)
	if _, err := io.ReadFull(conn, h); err != nil || h[0] != 0x04 {
		return errors.New("it did not answer like SQL Server")
	}
	return nil
}

// smbNegotiate sends an SMB2 NEGOTIATE offering 3.0 and 3.0.2, over direct
// TCP with its 4-byte length prefix, and expects an SMB2 answer (MS-SMB2
// 2.2.1.2, 2.2.3). Older dialects are not offered: the source needs 3.0+.
func smbNegotiate(conn net.Conn) error {
	var msg bytes.Buffer
	header := make([]byte, 64)
	copy(header, "\xfeSMB")
	binary.LittleEndian.PutUint16(header[4:], 64) // StructureSize
	binary.LittleEndian.PutUint16(header[14:], 1) // CreditRequest
	msg.Write(header)
	body := make([]byte, 36)
	binary.LittleEndian.PutUint16(body[0:], 36) // StructureSize
	binary.LittleEndian.PutUint16(body[2:], 2)  // DialectCount
	binary.LittleEndian.PutUint16(body[4:], 1)  // SIGNING_ENABLED
	msg.Write(body)
	_ = binary.Write(&msg, binary.LittleEndian, []uint16{0x0300, 0x0302})
	frame := append([]byte{0, 0, 0, 64 + 36 + 4}, msg.Bytes()...) // direct TCP: zero, then the 3-byte length
	if _, err := conn.Write(frame); err != nil {
		return errors.New("the connection closed")
	}
	h := make([]byte, 8)
	if _, err := io.ReadFull(conn, h); err != nil || h[0] != 0 || string(h[4:8]) != "\xfeSMB" {
		return errors.New("it did not answer like an SMB 3 server")
	}
	return nil
}

func (p Prober) tlsHandshake(conn net.Conn, host string) error {
	cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	cfg.RootCAs = p.Roots
	if err := tls.Client(conn, cfg).Handshake(); err != nil {
		return fmt.Errorf("the TLS handshake failed: %w", err)
	}
	return nil
}

// headBucket asks for the bucket without credentials, as S3's HEAD bucket:
// any answer but 404 shows the endpoint is an S3 server that has it.
func (p Prober) headBucket(conn net.Conn, t Target, bucket string) error {
	tc := tls.Client(conn, &tls.Config{ServerName: t.Host, MinVersion: tls.VersionTLS12, RootCAs: p.Roots})
	if err := tc.Handshake(); err != nil {
		return fmt.Errorf("the TLS handshake failed: %w", err)
	}
	req, err := http.NewRequest(http.MethodHead, "https://"+net.JoinHostPort(t.Host, strconv.Itoa(t.Port))+"/"+url.PathEscape(bucket), nil)
	if err != nil {
		return err
	}
	if err := req.Write(tc); err != nil {
		return errors.New("the connection closed")
	}
	resp, err := http.ReadResponse(bufio.NewReader(tc), req)
	if err != nil {
		return errors.New("it did not answer like an S3 server")
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errors.New("the bucket does not exist there")
	}
	return nil
}
