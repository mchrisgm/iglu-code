package proxmox

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Found is what a first look at a Proxmox server found (home spec §45.3).
type Found struct {
	Version string
	Nodes   []string
	// Storages are the ones that the token may use, those that fit first.
	Storages []Storage
	// CA is what to trust from now on, in PEM; empty when this machine trusts
	// the server's certificate anyway.
	CA string
}

// Storage is a place for igloos' disks. In a cluster with a storage of the same
// name on each node, Free and Size are those of the one with the least room.
type Storage struct {
	Name, Kind string
	// Fits says that it can hold save points.
	Fits       bool
	Free, Size int64
}

// UntrustedError means that nothing vouches for the server's certificate. A
// person can: by comparing the fingerprint with the one that Proxmox shows
// under Node → System → Certificates.
type UntrustedError struct {
	Fingerprint string // SHA-256, as Proxmox writes it
	Names       []string
	Issuer      string
	Expires     time.Time
}

func (e *UntrustedError) Error() string {
	return "proxmox: nothing vouches for the certificate " + e.Fingerprint
}

// OtherNameError means that the certificate is for other addresses.
type OtherNameError struct{ Names []string }

func (e *OtherNameError) Error() string {
	return "proxmox: the server's certificate is for " + strings.Join(e.Names, ", ")
}

// Look connects to a Proxmox server for the first time and says what is there.
// The certificate with the fingerprint trusted is accepted, and the token is
// sent to no server that is not trusted.
func Look(ctx context.Context, cfg Config, trusted string) (Found, error) {
	client, err := New(cfg)
	if err != nil {
		return Found{}, err
	}
	u, _ := url.Parse(cfg.URL) // New has checked it
	leaf, err := client.greet(ctx, u)
	if err != nil {
		return Found{}, err
	}
	var found Found
	if leaf != nil {
		names := namesOf(leaf)
		if err := leaf.VerifyHostname(u.Hostname()); err != nil {
			return Found{}, &OtherNameError{Names: names}
		}
		sum := sha256.Sum256(leaf.Raw)
		fingerprint := strings.ReplaceAll(fmt.Sprintf("% X", sum), " ", ":")
		if trusted != fingerprint {
			return Found{}, &UntrustedError{Fingerprint: fingerprint, Names: names, Issuer: leaf.Issuer.CommonName, Expires: leaf.NotAfter}
		}
		cfg.CAFile, cfg.CA = "", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw}))
		if client, err = New(cfg); err != nil {
			return Found{}, err
		}
	}
	client.backoff = 100 * time.Millisecond // somebody waits for the answer
	var version struct{ Version string }
	if err := client.call(ctx, http.MethodGet, "/version", nil, &version); err != nil {
		return Found{}, err
	}
	found.Version, found.CA = version.Version, cfg.CA
	nodes, err := client.Resources(ctx, "node")
	if err != nil {
		return Found{}, err
	}
	for _, n := range nodes {
		found.Nodes = append(found.Nodes, n.Node)
	}
	if leaf != nil {
		if ca := client.authorityOf(ctx, leaf, nodes); ca != "" {
			found.CA = ca
		}
	}
	all, err := client.Resources(ctx, "storage")
	if err != nil {
		return Found{}, err
	}
	for _, r := range all {
		s := Storage{Name: r.Storage, Kind: r.PluginType, Fits: snapshotKinds[r.PluginType], Free: max(r.MaxDisk-r.Disk, 0), Size: r.MaxDisk}
		if i := slices.IndexFunc(found.Storages, func(o Storage) bool { return o.Name == s.Name }); i < 0 {
			found.Storages = append(found.Storages, s)
		} else if s.Free < found.Storages[i].Free {
			found.Storages[i] = s
		}
	}
	slices.SortStableFunc(found.Storages, func(a, b Storage) int {
		if a.Fits != b.Fits {
			if a.Fits {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return found, nil
}

// greet makes a TLS connection and sends nothing. It returns the certificate if
// nothing vouches for it, and nil if it is fine.
func (c *Client) greet(ctx context.Context, u *url.URL) (*x509.Certificate, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "443")
	}
	d := tls.Dialer{Config: c.tls}
	conn, err := d.DialContext(ctx, "tcp", host)
	if err == nil {
		return nil, conn.Close()
	}
	var refused *tls.CertificateVerificationError
	if errors.As(err, &refused) && len(refused.UnverifiedCertificates) > 0 {
		return refused.UnverifiedCertificates[0], nil
	}
	return nil, &Error{Kind: Unavailable, Op: "connect", Err: err}
}

// authorityOf returns the certificate that signed the server's own, if the
// server has it. Proxmox renews its own certificate by itself and keeps the one
// that signs it for ten years. It gives its certificates to every token
// (PVE::API2::Certificates, info).
func (c *Client) authorityOf(ctx context.Context, leaf *x509.Certificate, nodes []Resource) string {
	for _, n := range nodes {
		if n.Status != "online" {
			continue
		}
		var certs []struct {
			PEM string `json:"pem"`
		}
		if err := c.call(ctx, http.MethodGet, "/nodes/"+url.PathEscape(n.Node)+"/certificates/info", nil, &certs); err != nil {
			continue
		}
		for _, one := range certs {
			roots := x509.NewCertPool()
			block, _ := pem.Decode([]byte(one.PEM))
			if block == nil {
				continue
			}
			ca, err := x509.ParseCertificate(block.Bytes)
			if err != nil || !ca.IsCA {
				continue
			}
			roots.AddCert(ca)
			if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots}); err == nil {
				return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw}))
			}
		}
	}
	return ""
}

func namesOf(c *x509.Certificate) []string {
	names := slices.Clone(c.DNSNames)
	for _, ip := range c.IPAddresses {
		names = append(names, ip.String())
	}
	return names
}
