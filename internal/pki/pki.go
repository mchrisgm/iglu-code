// Package pki is Iglu's internal certificate authority (spec §12.3). It signs
// the certificate of the internal listener that igloos call; templates ship
// the CA in their trust store, so enrolment and credentials never cross the
// igloo bridge in clear text.
package pki

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	caLifetime   = 10 * 365 * 24 * time.Hour
	leafLifetime = 365 * 24 * time.Hour
	// renewBefore is how long before its end a listener certificate is
	// replaced, so a server that runs for a year never serves an expired one.
	renewBefore = 30 * 24 * time.Hour
)

// sealContext binds the sealed CA key to its column.
var sealContext = []byte("internal_ca.key_sealed")

// CA is a certificate authority: the internal one, or that of a home (package
// home), which is limited to it.
type CA struct {
	cert *x509.Certificate
	pem  []byte
	key  *ecdsa.PrivateKey
	now  func() time.Time

	mu     sync.Mutex
	leaves map[string]*tls.Certificate // by host
}

// mostLeaves bounds the certificates that are kept. At home a client names the
// host that it wants one for.
const mostLeaves = 64

// New makes an authority called name. limit narrows what it can vouch for.
func New(name string, limit func(*x509.Certificate)) (*CA, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	sn, err := serial()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tpl := &x509.Certificate{
		SerialNumber:          sn,
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(caLifetime),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	if limit != nil {
		limit(tpl)
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	return Read(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), key)
}

// Read returns the authority with a certificate and its key.
func Read(certPEM []byte, key *ecdsa.PrivateKey) (*CA, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil, errors.New("the CA certificate is damaged")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	return &CA{cert: cert, pem: certPEM, key: key, now: time.Now, leaves: map[string]*tls.Certificate{}}, nil
}

// SealKey is the CA's key, sealed for a column.
func (ca *CA) SealKey(keys *keyring.Keyring, column []byte) ([]byte, error) {
	raw, err := x509.MarshalECPrivateKey(ca.key)
	if err != nil {
		return nil, err
	}
	return keys.Seal(raw, column)
}

// OpenKey opens what SealKey sealed.
func OpenKey(keys *keyring.Keyring, sealed, column []byte) (*ecdsa.PrivateKey, error) {
	der, err := keys.Open(sealed, column)
	if err != nil {
		return nil, err
	}
	return x509.ParseECPrivateKey(der)
}

// Load returns the CA, creating it on first use. Every Iglu instance gets
// the same one: the first to store it wins, and the others read it back.
func Load(ctx context.Context, pool *pgxpool.Pool, keys *keyring.Keyring) (*CA, error) {
	q := store.New(pool)
	row, err := q.InternalCA(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		ca, genErr := New("Iglu internal CA", nil)
		if genErr != nil {
			return nil, genErr
		}
		sealed, genErr := ca.SealKey(keys, sealContext)
		if genErr != nil {
			return nil, genErr
		}
		if err := q.InsertInternalCA(ctx, store.InsertInternalCAParams{CertPem: string(ca.pem), KeySealed: sealed}); err != nil {
			return nil, err
		}
		row, err = q.InternalCA(ctx)
	}
	if err != nil {
		return nil, err
	}
	key, err := OpenKey(keys, row.KeySealed, sealContext)
	if err != nil {
		return nil, fmt.Errorf("the internal CA key cannot be opened with IGLU_ENC_KEYS: %w", err)
	}
	return Read([]byte(row.CertPem), key)
}

func serial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
}

// PEM is the CA certificate, for the trust stores of templates or devices.
func (ca *CA) PEM() []byte { return ca.pem }

// Certificate is the CA's own.
func (ca *CA) Certificate() *x509.Certificate { return ca.cert }

// leaf issues a server certificate for hosts, which are names and addresses.
func (ca *CA) leaf(hosts []string) (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	sn, err := serial()
	if err != nil {
		return nil, err
	}
	now := ca.now()
	tpl := &x509.Certificate{
		SerialNumber: sn,
		Subject:      pkix.Name{CommonName: "Iglu"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(leafLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, host)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &tls.Certificate{Certificate: [][]byte{der, ca.cert.Raw}, PrivateKey: key, Leaf: leaf}, nil
}

// For is a server certificate for hosts from this CA, replaced 30 days before
// it ends.
func (ca *CA) For(hosts ...string) (*tls.Certificate, error) {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	at := strings.Join(hosts, " ")
	if cur := ca.leaves[at]; cur != nil && ca.now().Before(cur.Leaf.NotAfter.Add(-renewBefore)) {
		return cur, nil
	}
	next, err := ca.leaf(hosts)
	if err != nil {
		return nil, err
	}
	if len(ca.leaves) >= mostLeaves {
		clear(ca.leaves)
	}
	ca.leaves[at] = next
	return next, nil
}

// ServerTLS is the internal listener's TLS configuration: TLS 1.3, and a
// certificate for ip.
func (ca *CA) ServerTLS(ip netip.Addr) *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS13,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return ca.For(ip.String()) },
	}
}

// Reseal seals the CA key again with the newest encryption key, if an older
// one sealed it. It reports whether it changed anything.
func Reseal(ctx context.Context, pool *pgxpool.Pool, keys *keyring.Keyring) (bool, error) {
	q := store.New(pool)
	row, err := q.InternalCA(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || !keys.Stale(row.KeySealed) {
		return false, err
	}
	plain, err := keys.Open(row.KeySealed, sealContext)
	if err != nil {
		return false, fmt.Errorf("the internal CA key cannot be opened with IGLU_ENC_KEYS: %w", err)
	}
	sealed, err := keys.Seal(plain, sealContext)
	if err != nil {
		return false, err
	}
	n, err := q.ResealInternalCA(ctx, store.ResealInternalCAParams{KeySealed: sealed, Was: row.KeySealed})
	return n > 0, err
}
