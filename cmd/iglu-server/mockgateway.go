package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"

	"github.com/mchrisgm/iglu-code/internal/datasources"
)

// mockGateway is the fake gateway connection tests go through in mock mode
// (spec §30): the seed sources' hosts answer like their kind of server, and
// no other name resolves. The prober's own checks run against it unchanged.
type mockGateway struct {
	hosts map[string]bool
	addr  string
	cert  tls.Certificate
	roots *x509.CertPool
}

// newMockGateway listens on a loopback port until ctx ends.
func newMockGateway(ctx context.Context) (*mockGateway, error) {
	g := &mockGateway{hosts: map[string]bool{}, roots: x509.NewCertPool()}
	var names []string
	for _, s := range mockSources {
		c := s.d.Config
		urls := append([]string{c.Endpoint}, c.BaseURLs...)
		found := []string{c.Host, c.Server}
		if rest, ok := strings.CutPrefix(c.UNC, `\\`); ok {
			host, _, _ := strings.Cut(rest, `\`)
			found = append(found, host)
		}
		for _, raw := range urls {
			if u, err := url.Parse(raw); err == nil {
				found = append(found, u.Hostname())
			}
		}
		for _, h := range found {
			if h != "" && !g.hosts[h] {
				g.hosts[h] = true
				names = append(names, h)
			}
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: names, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	g.roots.AddCert(leaf)
	g.cert = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	g.addr = ln.Addr().String()
	context.AfterFunc(ctx, func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go g.serve(conn)
		}
	}()
	return g, nil
}

// use points p at the gateway.
func (g *mockGateway) use(p *datasources.Prober) {
	p.Roots = g.roots
	p.Gateway = func(t datasources.Target) (netip.Addr, string, error) {
		host := strings.ToLower(t.Host)
		if !g.hosts[host] {
			return netip.Addr{}, "", &net.DNSError{Err: "no such host", Name: t.Host, IsNotFound: true}
		}
		if t.Proxied {
			return netip.MustParseAddr("93.184.216.34"), g.addr, nil // any public address: nothing dials it
		}
		return mockAddr(host), g.addr, nil
	}
}

// serve answers one connection by what its first byte says the client
// speaks. Connections the client only opens (NFS) just close.
func (g *mockGateway) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(conn)
	first, err := r.Peek(1)
	if err != nil {
		return
	}
	buf := make([]byte, 512)
	switch first[0] {
	case 0x00: // Postgres SSLRequest, or SMB over direct TCP: both start with a zero
		head, err := r.Peek(8)
		if err != nil {
			return
		}
		if string(head[4:8]) == "\xfeSMB" {
			_, _ = r.Read(buf)
			_, _ = conn.Write([]byte("\x00\x00\x00\x40\xfeSMB"))
			return
		}
		_, _ = r.Discard(8)
		if _, err := conn.Write([]byte("S")); err == nil {
			g.postgres(tls.Server(conn, g.tlsConfig()))
		}
	case 0x12: // TDS prelogin, answered by a tabular result
		_, _ = r.Read(buf)
		_, _ = conn.Write([]byte{0x04, 0x01, 0, 8, 0, 0, 1, 0})
	case 0x16: // TLS: an HTTPS API or object store
		tc := tls.Server(peeked{conn, r}, g.tlsConfig())
		req, err := http.ReadRequest(bufio.NewReader(tc))
		if err != nil {
			return
		}
		_ = req.Body.Close()
		_, _ = tc.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
		_ = tc.Close()
	}
}

func (g *mockGateway) tlsConfig() *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{g.cert}, MinVersion: tls.VersionTLS12}
}

// postgres takes any sign-in and answers every query, enough for the signed-in
// check's SELECT 1.
func (g *mockGateway) postgres(conn net.Conn) {
	b := pgproto3.NewBackend(conn, conn)
	if _, err := b.ReceiveStartupMessage(); err != nil {
		return
	}
	b.Send(&pgproto3.AuthenticationOk{})
	b.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	for b.Flush() == nil {
		msg, err := b.Receive()
		if err != nil {
			return
		}
		if _, ok := msg.(*pgproto3.Query); !ok {
			return
		}
		b.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")})
		b.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	}
}

// peeked is a connection whose first bytes are already buffered.
type peeked struct {
	net.Conn
	r *bufio.Reader
}

func (p peeked) Read(b []byte) (int, error) { return p.r.Read(b) }
