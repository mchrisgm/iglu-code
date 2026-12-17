package identity

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func withGroups(p Profile, groups ...ExternalGroup) Profile {
	p.Groups = groups
	return p
}

// groupsOf reads an account's stored groups, by id.
func (f *fixture) groupsOf(t *testing.T, p Profile) []ExternalGroup {
	t.Helper()
	rows, err := f.pool.Query(context.Background(),
		"SELECT group_id, name FROM external_groups WHERE provider = $1 AND subject = $2 ORDER BY group_id", string(p.Provider), p.Subject)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	groups := []ExternalGroup{}
	for rows.Next() {
		var g ExternalGroup
		if err := rows.Scan(&g.ID, &g.Name); err != nil {
			t.Fatal(err)
		}
		groups = append(groups, g)
	}
	return groups
}

var (
	devs  = ExternalGroup{ID: "11", Name: "firm/devs"}
	quant = ExternalGroup{ID: "12", Name: "firm/quant"}
	staff = ExternalGroup{ID: "aaaaaaaa-0000-0000-0000-000000000001"}
)

func TestSignInReplacesTheAccountsGroups(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withGroups(octo, devs, quant))
	if got := f.groupsOf(t, octo); !reflect.DeepEqual(got, []ExternalGroup{devs, quant}) {
		t.Fatalf("groups = %+v, want devs and quant", got)
	}
	// Left one team, and the other was renamed.
	renamed := ExternalGroup{ID: "12", Name: "firm/quants"}
	f.signIn(t, withGroups(octo, renamed, renamed))
	if got := f.groupsOf(t, octo); !reflect.DeepEqual(got, []ExternalGroup{renamed}) {
		t.Fatalf("groups = %+v, want only the renamed team, once", got)
	}
	f.signIn(t, octo)
	if got := f.groupsOf(t, octo); len(got) != 0 {
		t.Fatalf("groups = %+v, want none after leaving every team", got)
	}
}

func TestEachAccountKeepsItsOwnGroups(t *testing.T) {
	f := newFixture(t)
	session, err := f.Session(context.Background(), f.signIn(t, withGroups(alice, staff)))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Link(context.Background(), session.UserID, withGroups(octo, devs)); err != nil {
		t.Fatal(err)
	}
	if ms, gh := f.groupsOf(t, alice), f.groupsOf(t, octo); !reflect.DeepEqual(ms, []ExternalGroup{staff}) || !reflect.DeepEqual(gh, []ExternalGroup{devs}) {
		t.Fatalf("Microsoft groups %+v, GitHub groups %+v", ms, gh)
	}
	if err := f.Unlink(context.Background(), session.UserID, GitHub); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, "external_groups"); n != 1 {
		t.Fatalf("%d group rows after unlinking GitHub, want the Microsoft one", n)
	}
}

func TestRefreshReplacesGroupsAndARefusalRemovesThem(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withGroups(withToken(octo, "ghr-1"), devs))
	github := &fakeProvider{next: "ghr-2", groups: []ExternalGroup{quant}}
	f.now = start.Add(interval)
	f.refresh(t, map[Provider]Refresher{GitHub: github})
	if got := f.groupsOf(t, octo); !reflect.DeepEqual(got, []ExternalGroup{quant}) {
		t.Fatalf("after a refresh: groups = %+v, want quant", got)
	}

	// An outage must not look like leaving every group.
	github.err, github.groups = errors.New("github: teams: status 502"), nil
	f.now = f.now.Add(interval)
	f.refresh(t, map[Provider]Refresher{GitHub: github})
	if got := f.groupsOf(t, octo); !reflect.DeepEqual(got, []ExternalGroup{quant}) {
		t.Fatalf("after an outage: groups = %+v, want quant kept", got)
	}

	github.err = ErrRevoked
	f.now = f.now.Add(interval)
	f.refresh(t, map[Provider]Refresher{GitHub: github})
	if got := f.groupsOf(t, octo); len(got) != 0 {
		t.Fatalf("after a refusal: groups = %+v, want none", got)
	}
}
