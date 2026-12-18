package roles

import (
	"context"
	"testing"
)

func TestTooFewAdminsCountsActiveAdminsAgainstAtLeastTwo(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	check := func(wantHave, wantNeed int) {
		t.Helper()
		have, need, err := f.AdminCount(ctx)
		if err != nil || have != wantHave || need != wantNeed {
			t.Errorf("AdminCount = %d of %d (%v), want %d of %d", have, need, err, wantHave, wantNeed)
		}
	}
	check(0, 2)
	ada, _ := f.admin(t, "ada")
	f.admin(t, "ben")
	check(2, 2)
	exec(t, f.pool, "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1", ada)
	check(1, 2)
	// A lower MIN_ADMINS does not lower the warning below two (spec §4.1)...
	f.MinAdmins = func() int { return 1 }
	check(1, 2)
	// ...and a higher one raises it.
	f.MinAdmins = func() int { return 3 }
	check(1, 3)
}
