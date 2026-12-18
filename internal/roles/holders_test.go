package roles

import (
	"context"
	"slices"
	"testing"
)

func TestHoldersListsWhoMayDoSomethingEverywhere(t *testing.T) {
	f := newAuthFixture(t)
	sam := f.user(t, "sam")
	f.assign(t, "security", "user", sam, everywhere)
	carol := f.user(t, "carol")
	f.assign(t, "admin", "user", carol, everywhere)
	jane := f.user(t, "jane")
	f.assign(t, "helpdesk", "user", jane, everywhere)
	scoped := f.user(t, "scoped")
	f.assign(t, "security", "user", scoped, `{"type":"cost_centres","values":["CC1"]}`)
	waiting := f.user(t, "waiting")
	exec(t, f.pool, "UPDATE role_assignments SET eligible = true WHERE id = $1", f.assign(t, "security", "user", waiting, everywhere))

	got, err := f.Holders(context.Background(), "alerts.read")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	want := []string{sam, carol}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("Holders(alerts.read) = %v, want sam and carol %v", got, want)
	}
}
