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

// CA is the internal certificate authority.
type CA struct {
	cert *x509.Certificate
	pem  []byte
	key  *ecdsa.PrivateKey
	now  func() time.Time
}

// Load returns the CA, creating it on first use. Every Iglu instance gets
// the same one: the first to store it wins, and the others read it back.
func Load(ctx context.Context, pool *pgxpool.Pool, keys *keyring.Keyring) (*CA, error) {
	q := store.New(pool)
	row, err := q.InternalCA(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		certPEM, sealed, genErr := generate(keys, time.Now())
		if genErr != nil {
			return nil, genErr
		}
		if err := q.InsertInternalCA(ctx, store.InsertInternalCAParams{CertPem: string(certPEM), KeySealed: sealed}); err != nil {
			return nil, err
		}
		row, err = q.InternalCA(ctx)
	}
	if err != nil {
		return nil, err
	}
	der, err := keys.Open(row.KeySealed, sealContext)
	if err != nil {
		return nil, fmt.Errorf("the internal CA key cannot be opened with IGLU_ENC_KEYS: %w", err)
	}
	key, err := x509.ParseECPrivateKey(der)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode([]byte(row.CertPem))
	if block == nil {
		return nil, errors.New("the internal CA certificate is damaged")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	return &CA{cert: cert, pem: []byte(row.CertPem), key: key, now: time.Now}, nil
}

func serial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
}

func generate(keys *keyring.Keyring, now time.Time) (certPEM, sealed []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	sn, err := serial()
	if err != nil {
		return nil, nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber:          sn,
		Subject:               pkix.Name{CommonName: "Iglu internal CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(caLifetime),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	raw, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	if sealed, err = keys.Seal(raw, sealContext); err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), sealed, nil
}

// PEM is the CA certificate, for template trust stores.
func (ca *CA) PEM() []byte { return ca.pem }

// leaf issues a server certificate for the listener's address.
func (ca *CA) leaf(ip netip.Addr) (*tls.Certificate, error) {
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
		Subject:      pkix.Name{CommonName: "Iglu internal listener"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(leafLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{ip.AsSlice()},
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

// ServerTLS is the internal listener's TLS configuration: TLS 1.3, and a
// certificate for ip from this CA, replaced 30 days before it ends.
func (ca *CA) ServerTLS(ip netip.Addr) *tls.Config {
	var (
		mu  sync.Mutex
		cur *tls.Certificate
	)
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			mu.Lock()
			defer mu.Unlock()
			if cur == nil || ca.now().After(cur.Leaf.NotAfter.Add(-renewBefore)) {
				next, err := ca.leaf(ip)
				if err != nil {
					return nil, err
				}
				cur = next
			}
			return cur, nil
		},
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
