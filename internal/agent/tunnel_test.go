package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// listen takes a free port that a site may use: the system also hands out
// ports from the range that Iglu keeps for itself, which the agent refuses.
func listen(t *testing.T) (ln net.Listener, port int) {
	t.Helper()
	for {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		if port := ln.Addr().(*net.TCPAddr).Port; agentapi.Hostable(port) {
			return ln, port
		}
	}
}

// echo is an app on the igloo's loopback that sends back what it gets, says
// goodbye when its client has finished, and closes.
func echo(t *testing.T) (port int) {
	t.Helper()
	ln, port := listen(t)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(c, c)
				_, _ = c.Write([]byte("bye"))
				_ = c.Close()
			}()
		}
	}()
	return port
}

func tunnelClient(t *testing.T, http2 bool) *agentapi.Client {
	t.Helper()
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sites, _ := testSites(t, "127.0.0.1")
	s := &Server{ControlHash: agentapi.Hash(control), Started: time.Now(), Root: t.TempDir(), Now: time.Now, Iglu: netip.MustParseAddr("127.0.0.1"), Sites: sites}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.EnableHTTP2 = http2
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)
}

func TestATunnelCarriesAConnectionBothWays(t *testing.T) {
	for name, http2 := range map[string]bool{"HTTP/2, as in an igloo": true, "HTTP/1.1": false} {
		t.Run(name, func(t *testing.T) {
			c := tunnelClient(t, http2)
			st, err := c.Tunnel(context.Background(), echo(t))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			// Back and forth while both halves are open: nothing waits for the end.
			for _, word := range []string{"one", "two"} {
				if _, err := st.Write([]byte(word)); err != nil {
					t.Fatal(err)
				}
				got := make([]byte, 3)
				if _, err := io.ReadFull(st, got); err != nil || string(got) != word {
					t.Fatalf("read %q, %v", got, err)
				}
			}
			big := bytes.Repeat([]byte("0123456789abcdef"), 1<<16) // 1 MiB
			go func() {
				_, _ = st.Write(big)
				_ = st.CloseWrite()
			}()
			got, err := io.ReadAll(st)
			if err != nil || !bytes.Equal(got, append(big, "bye"...)) {
				t.Errorf("read %d bytes, %v; want the %d sent and a goodbye after the half close", len(got), err, len(big))
			}
		})
	}
}

func TestATunnelIsRefusedWithAReason(t *testing.T) {
	c := tunnelClient(t, true)
	ln, free := listen(t)
	_ = ln.Close()
	for port, want := range map[int]int{free: 404, 22: 400, agentapi.Port: 400, 0: 400, 40001: 400} {
		_, err := c.Tunnel(context.Background(), port)
		if refused, ok := errors.AsType[*agentapi.Refused](err); !ok || refused.Status != want {
			t.Errorf("port %d: %v, want a %d", port, err, want)
		}
	}
}

func TestATunnelEndsWhenIgluLetsGo(t *testing.T) {
	c := tunnelClient(t, true)
	closed := make(chan struct{})
	ln, port := listen(t)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, conn)
		close(closed)
	}()
	st, err := c.Tunnel(context.Background(), port)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Error("the app's connection is still open")
	}
}
