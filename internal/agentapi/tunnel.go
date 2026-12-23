package agentapi

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"
)

// Stream is one TCP connection carried inside a request: what is written goes
// in the body while the answer is read (spec §24.7).
type Stream interface {
	io.ReadWriteCloser
	// CloseWrite says that nothing more will be written.
	CloseWrite() error
}

// Tunnel implements POST /tunnel?port=: a connection to a port on the
// igloo's own loopback, for as long as ctx lasts. A *Refused with status 404
// means that nothing listens there.
//
// shortcut: each connection makes its own TLS connection to the agent; keep a
// client per igloo if pages of many small files get slow.
func (c *Client) Tunnel(ctx context.Context, port int) (Stream, error) {
	return c.stream(ctx, "/tunnel?port="+strconv.Itoa(port))
}

func (c *Client) stream(ctx context.Context, path string) (Stream, error) {
	long := *c.hc
	long.Timeout = 0
	ctx, cancel := context.WithCancel(ctx)
	answer := time.AfterFunc(tunnelWait, cancel)
	pr, pw := io.Pipe()
	resp, err := c.send(ctx, &long, http.MethodPost, path, "application/octet-stream", pr)
	if !answer.Stop() && err == nil {
		_ = resp.Body.Close()
		err = context.DeadlineExceeded
	}
	if err != nil {
		cancel()
		_ = pw.Close()
		return nil, err
	}
	return &requestStream{ReadCloser: resp.Body, w: pw, done: cancel}, nil
}

// tunnelWait is how long the agent may take to connect.
const tunnelWait = 15 * time.Second

// NewStream makes a Stream of a request's body writer and its answer.
func NewStream(answer io.ReadCloser, body *io.PipeWriter) Stream {
	return &requestStream{ReadCloser: answer, w: body, done: func() {}}
}

type requestStream struct {
	io.ReadCloser
	w    *io.PipeWriter
	done func()
}

func (s *requestStream) Write(p []byte) (int, error) { return s.w.Write(p) }
func (s *requestStream) CloseWrite() error           { return s.w.Close() }
func (s *requestStream) Close() error {
	_ = s.w.CloseWithError(io.ErrClosedPipe)
	defer s.done()
	return s.ReadCloser.Close()
}

// ServeStream answers r with a connection: up gets the body, and what up
// sends is the answer, until either side ends. It closes up.
//
// shortcut: the end of up's sending ends the connection, so an app that
// closes its own half first and still wants to read gets no more; servers
// that people open in a browser do not do that.
func ServeStream(w http.ResponseWriter, r *http.Request, up io.ReadWriteCloser) {
	defer func() { _ = up.Close() }()
	rc := http.NewResponseController(w)
	_ = rc.EnableFullDuplex() // HTTP/2 always is, and says it cannot be asked
	w.WriteHeader(http.StatusOK)
	if rc.Flush() != nil {
		return
	}
	go func() {
		_, err := io.Copy(up, r.Body)
		half, ok := up.(interface{ CloseWrite() error })
		if err != nil || !ok {
			_ = up.Close()
			return
		}
		_ = half.CloseWrite()
	}()
	if _, err := io.Copy(flushing{w, rc}, up); err != nil {
		panic(http.ErrAbortHandler) // tells the other end that it broke, not that it finished
	}
}

// flushing sends every write at once: the other end is waiting for it.
type flushing struct {
	w  io.Writer
	rc *http.ResponseController
}

func (f flushing) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if err == nil {
		err = f.rc.Flush()
	}
	return n, err
}

// Pipe is a connection to h, for what Iglu answers itself: a published
// snapshot, a site through the hosting proxy, or the mock's app.
func Pipe(h http.Handler) Stream {
	near, far := net.Pipe()
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	_ = srv.Serve(One(far)) // ends at once; the connection goes on
	return pipe{near}
}

type pipe struct{ net.Conn }

// CloseWrite closes the whole pipe: it has no halves.
func (p pipe) CloseWrite() error { return p.Close() }

// One is a listener with a single connection.
func One(conn net.Conn) net.Listener { return &one{conn: conn} }

type one struct {
	conn net.Conn
	used atomic.Bool
}

func (l *one) Accept() (net.Conn, error) {
	if l.used.Swap(true) {
		return nil, errors.New("agentapi: the only connection is taken")
	}
	return l.conn, nil
}
func (l *one) Close() error   { return nil }
func (l *one) Addr() net.Addr { return l.conn.LocalAddr() }
