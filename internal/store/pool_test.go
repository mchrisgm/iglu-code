package store

import (
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// Each background pass holds a connection for its lock and works through
// others, so a pool as small as the machine's cores leaves the server waiting
// on itself.
func TestThePoolHasRoomForEveryPass(t *testing.T) {
	t.Parallel()
	pool, err := Open(t.Context(), storetest.NewEmptyDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if n := pool.Config().MaxConns; n < 20 {
		t.Errorf("the pool has %d connections, want 20 or more", n)
	}
}
