package home

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/pki"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// A home's certificate authority may vouch for the names that only a home
// network gives out, for private addresses, and for the hosts it was made for
// (§48). Whoever steals its key can pretend to be the router, but no bank.
var (
	localZones = []string{"local", "lan", "home", "internal", "home.arpa", "localhost"}
	localNets  = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16", "127.0.0.0/8", "fc00::/7", "fe80::/10", "::1/128"}
)

// httpsKeyContext binds the sealed key of the authority to its column.
var httpsKeyContext = []byte("installation.https_key_enc")

// HTTPS is Iglu's own HTTPS at home.
type HTTPS struct {
	ca    *pki.CA // nil until the owner asks for it
	hosts []string
	only  bool
}

// HTTPS returns what LoadHTTPS read last.
func (s *Service) HTTPS() *HTTPS {
	if now := s.https.Load(); now != nil {
		return now
	}
	return &HTTPS{}
}

// Certificate is what a device has to trust, in PEM, or nil.
func (h *HTTPS) Certificate() []byte {
	if h.ca == nil {
		return nil
	}
	return h.ca.PEM()
}

// Name is what a device lists the certificate as.
func (h *HTTPS) Name() string { return h.ca.Certificate().Subject.CommonName }

// Only says that Iglu refuses plain HTTP.
func (h *HTTPS) Only() bool { return h.only }

// Covers says whether a device that trusts the certificate can open Iglu at
// host. Iglu cannot tell every address of its own: it may be behind Docker.
func (h *HTTPS) Covers(host string) bool {
	return h.ca != nil && permits(h.ca.Certificate(), host) && (net.ParseIP(host) == nil || slices.Contains(h.hosts, host))
}

func permits(ca *x509.Certificate, host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return slices.ContainsFunc(ca.PermittedIPRanges, func(n *net.IPNet) bool { return n.Contains(ip) })
	}
	return slices.ContainsFunc(ca.PermittedDNSDomains, func(zone string) bool { return host == zone || strings.HasSuffix(host, "."+zone) })
}

// leaf is the certificate for the name that a browser asked for. It asks for
// none when it has an address: that is then the local one or a known one.
func (h *HTTPS) leaf(name string, local net.Addr) (*tls.Certificate, error) {
	if h.ca == nil {
		return nil, errors.New("home: HTTPS is not set up")
	}
	if name != "" {
		return h.ca.For(name)
	}
	hosts := slices.Clone(h.hosts)
	if at, ok := local.(*net.TCPAddr); ok {
		hosts = append(hosts, at.IP.String())
	}
	// One that the authority may not vouch for would spoil the others.
	return h.ca.For(slices.DeleteFunc(hosts, func(host string) bool {
		return net.ParseIP(host) == nil || !permits(h.ca.Certificate(), host)
	})...)
}

// TLS is how Iglu answers HTTPS at home, as LoadHTTPS read it last.
func (s *Service) TLS() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			return s.HTTPS().leaf(hello.ServerName, hello.Conn.LocalAddr())
		},
	}
}

// LoadHTTPS reads what Cover and OnlyHTTPS saved. Iglu uses it from then on.
func (s *Service) LoadHTTPS(ctx context.Context) error {
	now, err := s.readHTTPS(ctx)
	if err != nil {
		return err
	}
	s.https.Store(now)
	return nil
}

func (s *Service) readHTTPS(ctx context.Context) (*HTTPS, error) {
	row, err := store.New(s.db).HomeHTTPS(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotHome
	}
	if err != nil {
		return nil, fmt.Errorf("home: %w", err)
	}
	now := &HTTPS{hosts: row.HttpsHosts, only: row.HttpsOnly}
	if row.HttpsCaPem == "" {
		return now, nil
	}
	key, err := pki.OpenKey(s.keys, row.HttpsKeyEnc, httpsKeyContext)
	if err != nil {
		return nil, fmt.Errorf("home: the key of the certificate for HTTPS: %w", err)
	}
	if now.ca, err = pki.Read([]byte(row.HttpsCaPem), key); err != nil {
		return nil, fmt.Errorf("home: %w", err)
	}
	return now, nil
}

// Cover saves a certificate authority with which a device can open Iglu at
// host. It is the one there was, unless that may not vouch for host.
func (s *Service) Cover(ctx context.Context, host string) error {
	if host == "" {
		return errors.New("home: no host to cover") // as a limit, an empty name means every name
	}
	if err := store.New(s.db).LockInstallation(ctx); err != nil {
		return fmt.Errorf("home: %w", err)
	}
	now, err := s.readHTTPS(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(now.hosts, host) {
		now.hosts = append(now.hosts, host)
	}
	if now.ca == nil || !permits(now.ca.Certificate(), host) {
		if now.ca, err = newAuthority(now.hosts); err != nil {
			return fmt.Errorf("home: %w", err)
		}
	}
	sealed, err := now.ca.SealKey(s.keys, httpsKeyContext)
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}
	if err := store.New(s.db).SetHomeCertificate(ctx, store.SetHomeCertificateParams{CaPem: string(now.ca.PEM()), KeyEnc: sealed, Hosts: now.hosts}); err != nil {
		return fmt.Errorf("home: %w", err)
	}
	return nil
}

// OnlyHTTPS says whether Iglu refuses plain HTTP.
func (s *Service) OnlyHTTPS(ctx context.Context, only bool) error {
	if err := store.New(s.db).SetHTTPSOnly(ctx, only); err != nil {
		return fmt.Errorf("home: %w", err)
	}
	return nil
}

func newAuthority(hosts []string) (*pki.CA, error) {
	// Every device lists it by its name, and a home can have had several.
	return pki.New("Iglu at home "+rand.Text()[:6], func(ca *x509.Certificate) {
		ca.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		ca.PermittedDNSDomainsCritical = true
		ca.PermittedDNSDomains = slices.Clone(localZones)
		for _, n := range localNets {
			_, network, _ := net.ParseCIDR(n) // a constant
			ca.PermittedIPRanges = append(ca.PermittedIPRanges, network)
		}
		for _, host := range hosts {
			if permits(ca, host) {
				continue
			}
			if ip := net.ParseIP(host); ip != nil {
				if v4 := ip.To4(); v4 != nil {
					ip = v4
				}
				ca.PermittedIPRanges = append(ca.PermittedIPRanges, &net.IPNet{IP: ip, Mask: net.CIDRMask(8*len(ip), 8*len(ip))})
			} else {
				ca.PermittedDNSDomains = append(ca.PermittedDNSDomains, host)
			}
		}
	})
}

// helloTimeout is how long a new connection may stay silent. Browsers open some
// ahead of need.
const helloTimeout = 30 * time.Second

// Listener serves HTTPS and plain HTTP on the port of ln (§48).
func (s *Service) Listener(ln net.Listener) net.Listener {
	b := &both{Listener: ln, config: s.TLS(), accepted: make(chan accepted), closed: make(chan struct{})}
	go b.run()
	return b
}

type both struct {
	net.Listener
	config   *tls.Config
	accepted chan accepted
	closed   chan struct{}
}

type accepted struct {
	conn net.Conn
	err  error
}

func (b *both) run() {
	defer close(b.closed)
	for {
		conn, err := b.Listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			b.accepted <- accepted{err: err} // the server waits a little and asks again
			continue
		}
		go b.look(conn)
	}
}

// look reads the first byte of a connection on its own, so that a silent one
// holds nobody up. A TLS connection begins with a handshake record, which is no
// letter of an HTTP method.
func (b *both) look(conn net.Conn) {
	c := &peeked{Conn: conn, first: make([]byte, 1)}
	err := conn.SetReadDeadline(time.Now().Add(helloTimeout))
	if err == nil {
		_, err = io.ReadFull(conn, c.first)
	}
	if err == nil {
		err = conn.SetReadDeadline(time.Time{})
	}
	if err != nil {
		_ = conn.Close()
		return
	}
	next := accepted{conn: c}
	if c.first[0] == 0x16 { // RFC 8446 §5.1
		next.conn = tls.Server(c, b.config)
	}
	select {
	case b.accepted <- next:
	case <-b.closed:
		_ = conn.Close()
	}
}

func (b *both) Accept() (net.Conn, error) {
	select {
	case a := <-b.accepted:
		return a.conn, a.err
	case <-b.closed:
		return nil, net.ErrClosed
	}
}

// peeked is a connection whose first byte was read already.
type peeked struct {
	net.Conn
	first []byte
}

func (p *peeked) Read(b []byte) (int, error) {
	if len(p.first) > 0 && len(b) > 0 {
		n := copy(b, p.first)
		p.first = p.first[n:]
		return n, nil
	}
	return p.Conn.Read(b)
}

// CloseWrite keeps half-closing, which net/http does at the end, working
// through the wrapper.
func (p *peeked) CloseWrite() error {
	if c, ok := p.Conn.(interface{ CloseWrite() error }); ok {
		return c.CloseWrite()
	}
	return nil
}
