package egress

import (
	"net"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func TestAThrottledConnectionKeepsToItsRate(t *testing.T) {
	a, b := net.Pipe()
	defer func() { _ = b.Close() }()
	go func() {
		buf := make([]byte, 64<<10)
		for {
			if _, err := b.Read(buf); err != nil {
				return
			}
		}
	}()
	// 1 MB/s with a 64 KiB burst: 320 KiB beyond the burst takes about 0.25 s.
	c := &throttled{Conn: a, limit: rate.NewLimiter(1<<20, 64<<10)}
	start := time.Now()
	if _, err := c.Write(make([]byte, 320<<10)); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 200*time.Millisecond {
		t.Errorf("320 KiB took %v, want at least 0.2 s at 1 MB/s", took)
	}
}

// §7.5: a changed cap reaches an igloo that is connected now.
func TestAChangedCapAppliesToOpenConnections(t *testing.T) {
	var l limits
	before, release, _ := l.take("a", 2, 1000)
	defer release()
	after, done, ok := l.take("a", 2, 5000)
	if !ok || after != before || after.Limit() != 5000 {
		t.Fatalf("limit %v", after.Limit())
	}
	done()
	if _, _, ok := l.take("a", 1, 5000); ok {
		t.Error("a lowered connection cap was not applied")
	}
}
