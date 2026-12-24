package release

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// A program that replaced itself says so and ends: its process must not be gone
// before the answer is out.
func TestServeEndsOnlyOnceTheAnswersUnderWayAreOut(t *testing.T) {
	like := httptest.NewTLSServer(nil) // for its certificate and a client that trusts it
	defer like.Close()
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	at := make(chan string, 1)
	var answered atomic.Bool
	hs := &http.Server{Addr: "127.0.0.1:0", TLSConfig: like.TLS, ReadHeaderTimeout: time.Second,
		BaseContext: func(l net.Listener) context.Context { at <- l.Addr().String(); return context.Background() },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			leave()
			time.Sleep(200 * time.Millisecond)
			w.WriteHeader(http.StatusNoContent)
			answered.Store(true)
		})}
	got := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+<-at, nil)
		if err == nil {
			var res *http.Response
			if res, err = like.Client().Do(req); err == nil {
				err = res.Body.Close()
			}
		}
		got <- err
	}()
	if err := Serve(ctx, hs, func(ctx context.Context) { _ = hs.Shutdown(ctx) }); err != nil {
		t.Fatal(err)
	}
	if !answered.Load() {
		t.Error("the program ends before it has answered")
	}
	if err := <-got; err != nil {
		t.Error(err)
	}
}

func TestServeSaysWhenItCannotListen(t *testing.T) {
	like := httptest.NewTLSServer(nil)
	defer like.Close()
	hs := &http.Server{Addr: like.Listener.Addr().String(), TLSConfig: like.TLS, ReadHeaderTimeout: time.Second}
	if err := Serve(t.Context(), hs, func(context.Context) {}); err == nil {
		t.Error("an address that is taken is no error")
	}
}
