package cliapi

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// The tunnel (spec §24.7) is one WebSocket at TunnelPath that carries HTTP/2
// without TLS of its own: the standard library then gives many streams, flow
// control and pings over the one connection. A stream is a request whose body
// and answer flow at the same time, one for each TCP connection.
//
//	PUT  /igloos/{igloo}/ports/{port}   may this tunnel be opened?
//	POST /igloos/{igloo}/ports/{port}   one TCP connection to it
//	PUT  /sites/{site}, POST /sites/{site}   the same for a hosted site
//
// A refusal is a 4xx or 5xx with a Refusal.
const (
	TunnelPath = "/api/tunnel"
	// MaxStreams is how many TCP connections one tunnel carries at a time.
	MaxStreams = 250
	// SignInEnded is the WebSocket close code that says to sign in again;
	// after any other the command connects again.
	SignInEnded = 4401
	// pingEvery finds a connection whose other end went away, and keeps
	// proxies from taking a quiet one for unused.
	pingEvery = 25 * time.Second
)

// Refusal is why a tunnel was not opened, in the shape of the API's errors.
type Refusal struct {
	Code    string `json:"error"`
	Message string `json:"message"`
}

func (r *Refusal) Error() string { return r.Message }

func overWebSocket() (*http.Protocols, *http.HTTP2Config) {
	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	return p, &http.HTTP2Config{MaxConcurrentStreams: MaxStreams, SendPingTimeout: pingEvery, PingTimeout: 15 * time.Second}
}

// ServeTunnel answers the requests on conn with h until conn or ctx ends.
func ServeTunnel(ctx context.Context, conn net.Conn, h http.Handler) {
	done := make(chan struct{})
	protocols, h2 := overWebSocket()
	srv := &http.Server{Handler: h, Protocols: protocols, HTTP2: h2, ReadHeaderTimeout: 0, //nolint:gosec // G112: the connection is one signed-in command's, and a deadline on it would close it
		BaseContext: func(net.Listener) context.Context { return ctx },
		ConnState: func(_ net.Conn, s http.ConnState) {
			if s == http.StateClosed {
				close(done)
			}
		}}
	_ = srv.Serve(agentapi.One(conn)) // ends at once: it has no second connection
	select {
	case <-done:
	case <-ctx.Done():
	}
	_ = conn.Close()
}

// OpenTunnel starts HTTP/2 on conn, which must be a tunnel, as its client.
// Once the connection breaks every request on it fails.
func OpenTunnel(ctx context.Context, conn net.Conn) (*http.ClientConn, error) {
	protocols, h2 := overWebSocket()
	t := &http.Transport{Protocols: protocols, HTTP2: h2, DialContext: func(context.Context, string, string) (net.Conn, error) { return conn, nil }}
	return t.NewClientConn(ctx, "http", "tunnel:80")
}
