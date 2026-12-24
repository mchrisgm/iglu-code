package groups

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAListOrACSVFileIsPreviewedThenAdded(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	olga := person(t, pool, "Olga Owner")
	ann, ben, cat, dan := person(t, pool, "Ann"), person(t, pool, "Ben"), person(t, pool, "Cat"), person(t, pool, "Dan")
	for _, q := range []struct{ sql, user, value string }{
		{`UPDATE users SET email = $2 WHERE id = $1`, ann, "Ann.Archer@firm.example"},
		{`INSERT INTO identities (provider, subject, user_id, login) VALUES ('microsoft', 'oid-ben', $1, $2)`, ben, "ben@firm.example"},
		{`INSERT INTO identities (provider, subject, user_id, login) VALUES ('github', '77', $1, $2)`, ben, "Ben-Hub"},
		{`INSERT INTO identities (provider, subject, user_id, login, status) VALUES ('github', '78', $1, $2, 'disabled')`, cat, "cat-hub"},
		// Two people who share a name at two providers.
		{`INSERT INTO identities (provider, subject, user_id, login) VALUES ('github', '79', $1, $2)`, dan, "twin"},
		{`UPDATE users SET email = $2 WHERE id = $1`, cat, "twin"},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.user, q.value); err != nil {
			t.Fatal(err)
		}
	}
	g := must(t)(s.Create(ctx, Draft{Name: "Quant Developers", Owners: []string{olga}}))
	if err := s.AddMembers(ctx, g.ID, olga, []string{cat}, nil); err != nil {
		t.Fatal(err)
	}
	// Ann belongs through a group below, which is not the same as being added by hand.
	below := must(t)(s.Create(ctx, Draft{Name: "Rates", Owners: []string{olga}, Parents: []string{g.ID}}))
	if err := s.AddMembers(ctx, below.ID, olga, []string{ann}, nil); err != nil {
		t.Fatal(err)
	}
	show := func(rows []ImportRow) []string {
		out := []string{}
		for _, r := range rows {
			out = append(out, strings.TrimSpace(r.Input+" "+r.Status+" "+r.User.Name))
		}
		return out
	}

	// A pasted list: any mix of line ends, commas, semicolons and spaces.
	const list = " ann.archer@FIRM.example, ben-hub;BEN@firm.example\n\ncat-hub\tnobody@firm.example twin\r\n"
	rows, added, err := s.Import(ctx, g.ID, olga, "list", list, nil, false)
	want := []string{
		"ann.archer@FIRM.example ok Ann",
		"ben-hub ok Ben",
		"BEN@firm.example duplicate Ben",
		"cat-hub already_member Cat",
		"nobody@firm.example not_found",
		"twin ambiguous",
	}
	if err != nil || added != 0 || !slices.Equal(show(rows), want) {
		t.Fatalf("preview = %q, %d (%v)\nwant %q", show(rows), added, err, want)
	}
	if rows[0].User.ID != ann || rows[4].User != (Ref{}) || rows[5].User != (Ref{}) {
		t.Errorf("matched people = %+v", rows)
	}
	if got := labels(t, s, g.ID); !slices.Equal(got, []string{"Ann: from Rates", "Cat: direct"}) {
		t.Errorf("after a preview, members = %q", got)
	}

	// Applying adds the people that matched, with the end given, and skips the rest.
	end := time.Now().Add(48 * time.Hour)
	rows, added, err = s.Import(ctx, g.ID, olga, "list", list, &end, true)
	if err != nil || added != 3 || !slices.Equal(show(rows), want) {
		t.Fatalf("apply = %q, %d (%v)", show(rows), added, err)
	}
	members, err := s.Members(ctx, g.ID)
	if err != nil || len(members) != 3 {
		t.Fatalf("members = %+v (%v)", members, err)
	}
	for _, m := range members {
		if !m.Direct || m.ExpiresAt == nil || m.AddedBy != "Olga Owner" {
			t.Errorf("member = %+v", m)
		}
	}

	// A CSV file: the first column, a header row skipped, quotes understood.
	csv := "UPN,Name,Team\r\n\"ann.archer@firm.example\",\"Archer, Ann\",Quants\nben-hub\n\n dan@nowhere.example ,Dan\n,Nameless\nmember\n"
	rows, _, err = s.Import(ctx, g.ID, olga, "csv", csv, nil, false)
	if want := []string{"ann.archer@firm.example already_member Ann", "ben-hub already_member Ben", "dan@nowhere.example not_found", "member not_found"}; err != nil || !slices.Equal(show(rows), want) {
		t.Errorf("csv = %q (%v), want %q", show(rows), err, want)
	}
	// Without a header row the first row counts.
	rows, _, err = s.Import(ctx, g.ID, olga, "csv", "ben-hub,Ben\nBEN-HUB\n", nil, false)
	if err != nil || !slices.Equal(show(rows), []string{"ben-hub already_member Ben", "BEN-HUB duplicate Ben"}) {
		t.Errorf("csv without a header = %q (%v)", show(rows), err)
	}

	// An account that was merged into someone's is them, by its own address or by theirs.
	if _, err := pool.Exec(ctx, `INSERT INTO users (display_name, email, status, suspended_reason, suspended_at, merged_into) VALUES
		('Dan before', 'dan@old.example', 'suspended', 'merged', now(), $1), ('Ann before', 'ann.archer@firm.example', 'suspended', 'merged', now(), $2)`, dan, ann); err != nil {
		t.Fatal(err)
	}
	rows, _, err = s.Import(ctx, g.ID, olga, "list", "dan@old.example ann.archer@firm.example", nil, false)
	if err != nil || !slices.Equal(show(rows), []string{"dan@old.example ok Dan", "ann.archer@firm.example already_member Ann"}) {
		t.Errorf("merged accounts = %q (%v)", show(rows), err)
	}

	// What is refused.
	all, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	everyone := all[0]
	for what, try := range map[string]func() error{
		"invalid: nothing":      func() error { _, _, err := s.Import(ctx, g.ID, olga, "list", " \n", nil, true); return err },
		"invalid: a format":     func() error { _, _, err := s.Import(ctx, g.ID, olga, "xml", "ann", nil, false); return err },
		"invalid: a broken csv": func() error { _, _, err := s.Import(ctx, g.ID, olga, "csv", "\"ann\nben", nil, false); return err },
		"invalid: too many": func() error {
			_, _, err := s.Import(ctx, g.ID, olga, "list", strings.Repeat("x ", maxAtOnce+1), nil, false)
			return err
		},
		"invalid: an end in the past": func() error {
			past := time.Now().Add(-time.Minute)
			_, _, err := s.Import(ctx, g.ID, olga, "list", "ben-hub", &past, false)
			return err
		},
		"not_found: no group": func() error {
			_, _, err := s.Import(ctx, "00000000-0000-4000-8000-000000000000", olga, "list", "ann", nil, false)
			return err
		},
		"builtin: Everyone": func() error { _, _, err := s.Import(ctx, everyone.ID, olga, "list", "ann", nil, false); return err },
	} {
		if got := code(try()); got != strings.SplitN(what, ":", 2)[0] {
			t.Errorf("%s: code = %q", what, got)
		}
	}
	// Exactly the most allowed is fine, and nobody matching adds nobody.
	if rows, added, err := s.Import(ctx, g.ID, olga, "list", strings.Repeat("x ", maxAtOnce), nil, true); err != nil || added != 0 || len(rows) != maxAtOnce || rows[1].Status != "not_found" {
		t.Errorf("the most allowed = %d rows, %d added (%v)", len(rows), added, err)
	}
}
