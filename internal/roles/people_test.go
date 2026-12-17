package roles

import (
	"context"
	"fmt"
	"testing"
)

func TestPeopleFindsWhoCanBeGivenARole(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	jane := f.user(t, "Jane Jones")
	f.user(t, "John Major")
	gone := f.user(t, "Joan Gone")
	exec(t, f.pool, "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1", gone)
	exec(t, f.pool, "UPDATE identities SET status = 'disabled' WHERE user_id = $1", f.user(t, "Joe Disabled"))
	var hugo string
	if err := f.pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ('Jo Hub') RETURNING id::text").Scan(&hugo); err != nil {
		t.Fatal(err)
	}
	f.account(t, hugo, "github", "jo-hub") // roles count only with a Microsoft account
	for i := range 25 {
		f.user(t, fmt.Sprintf("Bulk %02d", i))
	}

	names := func(query string) (out []string) {
		t.Helper()
		people, err := f.People(ctx, query)
		if err != nil {
			t.Fatalf("People(%q): %v", query, err)
		}
		for _, p := range people {
			out = append(out, p.Name)
		}
		return out
	}
	for query, want := range map[string]string{
		"jo":             "[Jane Jones John Major]", // by name, any case, in name order; not the suspended or the GitHub-only
		"JONES":          "[Jane Jones]",
		"oid-john":       "[John Major]", // by sign-in name
		"  jane jones  ": "[Jane Jones]",
		"j":              "[]", // too short to search
		"%%":             "[]", // not a wildcard
		"j_ne":           "[]",
		"nobody":         "[]",
	} {
		if got := fmt.Sprint(names(query)); got != want {
			t.Errorf("People(%q) = %s, want %s", query, got, want)
		}
	}
	if got := names("bulk"); len(got) != 20 || got[0] != "Bulk 00" || got[19] != "Bulk 19" {
		t.Errorf("People(bulk) = %d people %v, want the first 20 by name", len(got), got)
	}
	people, err := f.People(ctx, "jane")
	if err != nil || len(people) != 1 || people[0].ID != jane || people[0].Login != "oid-Jane Jones" {
		t.Errorf("People(jane) = %+v, %v", people, err)
	}
}
