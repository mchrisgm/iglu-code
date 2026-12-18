package pki

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

func testKeys(t *testing.T, spec ...string) *keyring.Keyring {
	t.Helper()
	if len(spec) == 0 {
		spec = []string{"k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))}
	}
	keys, err := keyring.Parse(spec[0])
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func TestEveryInstanceSharesOneCA(t *testing.T) {
	ctx := context.Background()
	pool, keys := testPool(t), testKeys(t)
	cas := make([]*CA, 5)
	var wg sync.WaitGroup
	for i := range cas {
		wg.Go(func() {
			ca, err := Load(ctx, pool, keys)
			if err != nil {
				t.Error(err)
			}
			cas[i] = ca
		})
	}
	wg.Wait()
	for _, ca := range cas[1:] {
		if ca == nil || !bytes.Equal(ca.PEM(), cas[0].PEM()) {
			t.Fatal("two instances made different CAs")
		}
	}
	cert := cas[0].cert
	if !cert.IsCA || cert.MaxPathLen != 0 || !cert.MaxPathLenZero || cert.KeyUsage&x509.KeyUsageCertSign == 0 {
		t.Errorf("not a CA that only signs leaves: %+v", cert)
	}
	if cert.NotAfter.Before(time.Now().AddDate(9, 0, 0)) {
		t.Errorf("CA ends %s", cert.NotAfter)
	}
}

func TestTheListenerCertificateIsTrustedThroughTheCA(t *testing.T) {
	ctx := context.Background()
	ca, err := Load(ctx, testPool(t), testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	ip := netip.MustParseAddr("127.0.0.1")
	ln, err := tls.Listen("tcp", "127.0.0.1:0", ca.ServerTLS(ip))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.(*tls.Conn).Handshake()
			_ = c.Close()
		}
	}()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca.PEM()) {
		t.Fatal("the CA PEM does not parse")
	}
	conn, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatalf("an igloo trusting the CA cannot connect: %v", err)
	}
	leaf := conn.ConnectionState().PeerCertificates[0]
	_ = conn.Close()
	if len(leaf.IPAddresses) != 1 || !leaf.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")) || leaf.IsCA {
		t.Errorf("leaf %v, CA %v", leaf.IPAddresses, leaf.IsCA)
	}
	if _, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{MinVersion: tls.VersionTLS13}); err == nil {
		t.Error("a client that does not trust the CA connected")
	}
}

func TestALeafCloseToItsEndIsRenewed(t *testing.T) {
	ca, err := Load(context.Background(), testPool(t), testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca.now = func() time.Time { return now }
	cfg := ca.ServerTLS(netip.MustParseAddr("10.77.0.2"))
	first, err := cfg.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := cfg.GetCertificate(nil); again != first {
		t.Error("a fresh leaf was issued again")
	}
	now = first.Leaf.NotAfter.Add(-renewBefore + time.Hour)
	if later, _ := cfg.GetCertificate(nil); later == first || !later.Leaf.NotAfter.After(first.Leaf.NotAfter) {
		t.Error("a leaf near its end was not renewed")
	}
}

func TestTheCAKeyNeedsTheEncryptionKeys(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	if _, err := Load(ctx, pool, testKeys(t)); err != nil {
		t.Fatal(err)
	}
	other := testKeys(t, "k9:"+base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)))
	if _, err := Load(ctx, pool, other); err == nil {
		t.Error("the CA key opened without its encryption key")
	}
	var sealed []byte
	if err := pool.QueryRow(ctx, "SELECT key_sealed FROM internal_ca").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("PRIVATE KEY")) {
		t.Error("the CA key is stored in the clear")
	}
}

func TestResealMovesTheCAKeyToTheNewestKey(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	old := "k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	first, err := Load(ctx, pool, testKeys(t, old))
	if err != nil {
		t.Fatal(err)
	}
	both := testKeys(t, "k2:"+base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32))+","+old)
	if done, err := Reseal(ctx, pool, both); err != nil || !done {
		t.Fatalf("Reseal = %v, %v", done, err)
	}
	if done, err := Reseal(ctx, pool, both); err != nil || done {
		t.Errorf("a second Reseal = %v, %v", done, err)
	}
	newest := testKeys(t, "k2:"+base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32)))
	again, err := Load(ctx, pool, newest)
	if err != nil || !bytes.Equal(again.PEM(), first.PEM()) {
		t.Fatalf("after rotation the CA is %v", err)
	}
}
