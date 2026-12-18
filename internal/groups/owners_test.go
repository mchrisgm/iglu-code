package groups

import (
	"context"
	"slices"
	"testing"
)

func TestAnOwnerSeesTheirGroupsAndEveryGroupBelow(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	olga, pete, ann := person(t, pool, "Olga Owner"), person(t, pool, "Pete Parent"), person(t, pool, "Ann")
	tech := must(t)(s.Create(ctx, Draft{Name: "Technology", Owners: []string{pete}}))
	quants := must(t)(s.Create(ctx, Draft{Name: "Quant Developers", Owners: []string{olga}, Parents: []string{tech.ID}}))
	must(t)(s.Create(ctx, Draft{Name: "Rates", Owners: []string{olga, pete}, Parents: []string{quants.ID}}))
	must(t)(s.Create(ctx, Draft{Name: "Risk", Owners: []string{ann}}))
	if err := s.AddMembers(ctx, tech.ID, olga, []string{ann}, nil); err != nil {
		t.Fatal(err)
	}
	all, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	named := func(set map[string]bool) []string {
		out := []string{}
		for _, g := range all {
			if set[g.ID] {
				out = append(out, g.Name)
			}
		}
		return out
	}
	for _, c := range []struct {
		who            string
		owned, visible []string
	}{
		{pete, []string{"Rates", "Technology"}, []string{"Quant Developers", "Rates", "Technology"}},
		{olga, []string{"Quant Developers", "Rates"}, []string{"Quant Developers", "Rates"}},
		{ann, []string{"Risk"}, []string{"Risk"}}, // a member of Technology, which gives her nothing here
		{"00000000-0000-4000-8000-000000000000", []string{}, []string{}},
		{"nobody", []string{}, []string{}},
	} {
		owned, visible, err := s.OwnedBy(ctx, c.who)
		if err != nil || !slices.Equal(named(owned), c.owned) || !slices.Equal(named(visible), c.visible) {
			t.Errorf("OwnedBy(%s) = %v, %v (%v), want %v, %v", c.who, named(owned), named(visible), err, c.owned, c.visible)
		}
	}
}
