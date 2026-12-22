package cliapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// dial opens a tunnel to h over a real WebSocket.
func dial(t *testing.T, h http.Handler) (client *http.Client, socket *websocket.Conn) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		ServeTunnel(r.Context(), websocket.NetConn(r.Context(), c, websocket.MessageBinary), h)
	}))
	t.Cleanup(ts.Close)
	c, _, err := websocket.Dial(context.Background(), ts.URL, nil) //nolint:bodyclose // the library's answer has no body to close
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	cc, err := OpenTunnel(context.Background(), websocket.NetConn(context.Background(), c, websocket.MessageBinary))
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: cc}, c
}

// Many connections share the one WebSocket, each flowing both ways at once.
func TestStreamsShareOneWebSocket(t *testing.T) {
	client, _ := dial(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		_ = rc.Flush()
		buf := make([]byte, 1024)
		for {
			n, err := r.Body.Read(buf)
			_, _ = w.Write([]byte(strings.ToUpper(string(buf[:n]))))
			_ = rc.Flush()
			if err != nil {
				return
			}
		}
	}))
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			pr, pw := io.Pipe()
			resp, err := client.Post("http://tunnel/x", "application/octet-stream", pr)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = resp.Body.Close() }()
			for _, word := range []string{"hello", "again"} {
				_, _ = pw.Write([]byte(word))
				got := make([]byte, 5)
				if _, err := io.ReadFull(resp.Body, got); err != nil || string(got) != strings.ToUpper(word) {
					t.Errorf("got %q, %v", got, err)
				}
			}
			_ = pw.Close()
			if rest, err := io.ReadAll(resp.Body); err != nil || len(rest) != 0 {
				t.Errorf("after the end: %q, %v", rest, err)
			}
		})
	}
	wg.Wait()
}

func TestABrokenTunnelFailsRatherThanHangs(t *testing.T) {
	client, socket := dial(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	resp, err := client.Get("http://tunnel/x")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	_ = socket.CloseNow()
	ended := make(chan error, 1)
	go func() { _, err := io.ReadAll(resp.Body); ended <- err }()
	select {
	case err := <-ended:
		if err == nil {
			t.Error("a broken stream reads as a finished one")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream hangs")
	}
	if resp, err := client.Get("http://tunnel/x"); err == nil {
		_ = resp.Body.Close()
		t.Error("a request went through a broken tunnel")
	}
}
