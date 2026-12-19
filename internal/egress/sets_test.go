package egress

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func setsDB(t *testing.T) (*Sets, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return NewSets(pool), pool
}

func problem(t *testing.T, err error, code, field string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Code != code || p.Field != field {
		t.Errorf("got %v, want %s on %q", err, code, field)
	}
}

func TestEgressSetsAreKeptAndChecked(t *testing.T) {
	s, pool := setsDB(t)
	ctx := context.Background()
	var owner string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Olga') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	review := time.Date(2027, 6, 30, 0, 0, 0, 0, time.UTC)
	d := SetDraft{Name: " Python docs ", Description: "The Python manuals", Domains: []string{"Docs.Python.org", "*.readthedocs.io", "git.example.com:8443", "docs.python.org"},
		Owner: owner, ReviewDue: review}
	set, err := s.Create(ctx, "python-docs", d)
	if err != nil {
		t.Fatal(err)
	}
	if set.Name != "Python docs" || len(set.Domains) != 3 || set.Domains[0] != "docs.python.org" || set.Version != 1 || !set.ReviewDue.Equal(review) || set.Owner != owner || set.OwnerName != "Olga" {
		t.Errorf("created %+v", set)
	}
	_, err = s.Create(ctx, "python-docs", d)
	problem(t, err, "id_taken", "id")
	_, err = s.Create(ctx, "other", d)
	problem(t, err, "name_taken", "name")

	for _, c := range []struct {
		id    string
		draft SetDraft
		field string
	}{
		{"Bad_Id", d, "id"},
		{"xy", SetDraft{Domains: []string{"a.example"}, ReviewDue: review}, "name"},
		{"xy", SetDraft{Name: "X", Domains: []string{"10.0.0.1"}, ReviewDue: review}, "domains"},
		{"xy", SetDraft{Name: "X", Domains: []string{"example"}, ReviewDue: review}, "domains"},
		{"xy", SetDraft{Name: "X", Domains: []string{"a.example:0"}, ReviewDue: review}, "domains"},
		{"xy", SetDraft{Name: "X", Domains: []string{"a.example"}}, "review_due"},
		{"xy", SetDraft{Name: "X", Domains: []string{"a.example"}, ReviewDue: review, Owner: "not-a-uuid"}, "owner"},
		{"xy", SetDraft{Name: "X", Domains: []string{"a.example"}, ReviewDue: review, Owner: "00000000-0000-0000-0000-000000000001"}, "owner"},
	} {
		_, err := s.Create(ctx, c.id, c.draft)
		problem(t, err, "invalid", c.field)
	}

	d.Domains = []string{"docs.python.org", "pypi.org"}
	changed, err := s.Change(ctx, "python-docs", 1, d)
	if err != nil || changed.Version != 2 || len(changed.Domains) != 2 {
		t.Fatalf("changed %+v, %v", changed, err)
	}
	_, err = s.Change(ctx, "python-docs", 1, d)
	problem(t, err, "conflict", "")
	_, err = s.Change(ctx, "missing", 1, d)
	problem(t, err, "not_found", "")

	got, err := s.Domains(ctx, []string{"python-docs", "missing"})
	if err != nil || len(got) != 2 {
		t.Errorf("domains %v, %v", got, err)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO policies (name, kind, fields) VALUES ('Py', 'grant', '{"network.egress_sets": ["python-docs"]}')`); err != nil {
		t.Fatal(err)
	}
	problem(t, s.Delete(ctx, "python-docs"), "in_use", "")
	if _, err := pool.Exec(ctx, `DELETE FROM policies WHERE name = 'Py'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "python-docs"); err != nil {
		t.Fatal(err)
	}
	problem(t, s.Delete(ctx, "python-docs"), "not_found", "")
	if all, err := s.List(ctx); err != nil || len(all) != 0 {
		t.Errorf("list %v, %v", all, err)
	}
}
