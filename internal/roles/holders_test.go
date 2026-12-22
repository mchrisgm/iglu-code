package roles

import (
	"context"
	"slices"
	"testing"
)

func TestHoldersOnListsWhoMayDoSomethingToOneGroup(t *testing.T) {
	f := newAuthFixture(t)
	fay := f.user(t, "fay")
	f.assign(t, "finance", "user", fay, everywhere)
	gil := f.user(t, "gil")
	f.assign(t, "finance", "user", gil, `{"type":"cost_centres","values":["CC1"]}`)
	hal := f.user(t, "hal")
	f.assign(t, "finance", "user", hal, `{"type":"cost_centres","values":["CC2"]}`)

	got, err := f.HoldersOn(context.Background(), "budgets.manage", Resource{CostCentre: "CC1"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	want := []string{fay, gil}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("HoldersOn(budgets.manage, CC1) = %v, want fay and gil %v", got, want)
	}
}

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
