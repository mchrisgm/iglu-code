package egress

import (
	"context"
	"net"
	"sync"

	"golang.org/x/time/rate"
)

// DenyTooManyConnections is the refusal when an igloo already has its
// limit of open connections (§7.5).
const DenyTooManyConnections = "too_many_connections"

// minBurst lets one buffer of a copy through at once, whatever the rate.
const minBurst = 64 << 10

// limits holds each igloo's open connections and the bandwidth they share.
type limits struct {
	mu     sync.Mutex
	igloos map[string]*iglooLimit
}

type iglooLimit struct {
	open int
	rate *rate.Limiter
}

// take counts a connection for an igloo, or refuses past most (0: no limit).
// The release function gives the place back.
func (l *limits) take(igloo string, most int, bytesPerSecond float64) (*rate.Limiter, func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.igloos == nil {
		l.igloos = map[string]*iglooLimit{}
	}
	il := l.igloos[igloo]
	if il == nil {
		il = &iglooLimit{}
		if bytesPerSecond > 0 {
			il.rate = rate.NewLimiter(rate.Limit(bytesPerSecond), max(int(bytesPerSecond), minBurst))
		}
		l.igloos[igloo] = il
	} else if il.rate != nil && bytesPerSecond > 0 && il.rate.Limit() != rate.Limit(bytesPerSecond) {
		// A changed cap applies to the connections already open too.
		il.rate.SetLimit(rate.Limit(bytesPerSecond))
		il.rate.SetBurst(max(int(bytesPerSecond), minBurst))
	}
	if most > 0 && il.open >= most {
		return nil, nil, false
	}
	il.open++
	var once sync.Once
	return il.rate, func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if il.open--; il.open == 0 {
				delete(l.igloos, igloo)
			}
		})
	}, true
}

// throttled is an upstream connection whose bytes, both ways, wait for the
// igloo's shared bandwidth.
type throttled struct {
	net.Conn
	limit *rate.Limiter
}

func (c *throttled) wait(n int) {
	for n > 0 {
		step := min(n, c.limit.Burst())
		_ = c.limit.WaitN(context.Background(), step) // never fails: step is within the burst and nothing cancels
		n -= step
	}
}

func (c *throttled) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.wait(n)
	return n, err
}

func (c *throttled) Write(b []byte) (int, error) {
	written := 0
	for len(b) > 0 {
		step := min(len(b), c.limit.Burst())
		c.wait(step)
		n, err := c.Conn.Write(b[:step])
		written += n
		if err != nil {
			return written, err
		}
		b = b[step:]
	}
	return written, nil
}

// CloseWrite keeps half-closing working through the wrapper.
func (c *throttled) CloseWrite() error {
	if tc, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return tc.CloseWrite()
	}
	return nil
}
