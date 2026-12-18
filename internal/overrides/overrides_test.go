package overrides

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func newService(t *testing.T) (*Service, *pgxpool.Pool) {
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
	return New(pool), pool
}

func person(t *testing.T, pool *pgxpool.Pool, name string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func code(t *testing.T, err error) string {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) {
		t.Fatalf("err = %v, want a Problem", err)
	}
	return p.Code
}

func fields(s string) map[string]json.RawMessage {
	var out map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		panic(err)
	}
	return out
}

func TestAnOverrideIsSetChangedAndRemoved(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	anna, carol := person(t, pool, "Anna"), person(t, pool, "Carol")
	end := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)

	made, err := s.Put(ctx, anna, 0, Draft{Fields: fields(`{"igloos.cores":16}`), Reason: "  Model training  ", ExpiresAt: &end}, carol)
	if err != nil {
		t.Fatal(err)
	}
	if made.User != "Anna" || made.Reason != "Model training" || made.Version != 1 || made.UpdatedBy != "Carol" ||
		string(made.Fields["igloos.cores"]) != "16" || made.ExpiresAt == nil || !made.ExpiresAt.Equal(end) {
		t.Errorf("made = %+v", made)
	}
	if _, err := s.Put(ctx, anna, 0, Draft{Fields: fields(`{"igloos.cores":8}`), Reason: "again"}, carol); code(t, err) != "conflict" {
		t.Errorf("a second override for the same person: %v", err)
	}
	changed, err := s.Put(ctx, anna, 1, Draft{Fields: fields(`{"igloos.cores":8,"features.docker":true}`), Reason: "Smaller"}, carol)
	if err != nil {
		t.Fatal(err)
	}
	if changed.Version != 2 || changed.ExpiresAt != nil || len(changed.Fields) != 2 {
		t.Errorf("changed = %+v", changed)
	}
	if _, err := s.Put(ctx, anna, 1, Draft{Fields: fields(`{"igloos.cores":4}`), Reason: "stale"}, carol); code(t, err) != "conflict" {
		t.Errorf("a stale version: %v", err)
	}
	all, err := s.List(ctx)
	if err != nil || len(all) != 1 || all[0].UserID != anna {
		t.Fatalf("List = %+v, %v", all, err)
	}
	if got, err := s.Get(ctx, anna); err != nil || got.Version != 2 {
		t.Errorf("Get = %+v, %v", got, err)
	}
	if err := s.Delete(ctx, anna); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, anna); code(t, err) != "not_found" {
		t.Errorf("after delete: %v", err)
	}
	if err := s.Delete(ctx, anna); code(t, err) != "not_found" {
		t.Errorf("deleting again: %v", err)
	}
}

func TestAnOverrideIsCheckedAgainstTheRegistry(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	anna := person(t, pool, "Anna")
	past := time.Now().Add(-time.Hour)
	for _, c := range []struct {
		name  string
		user  string
		d     Draft
		want  string
		field string
	}{
		{"no fields", anna, Draft{Fields: fields(`{}`), Reason: "r"}, "invalid", "fields"},
		{"no reason", anna, Draft{Fields: fields(`{"igloos.cores":2}`), Reason: " "}, "invalid", "reason"},
		{"a long reason", anna, Draft{Fields: fields(`{"igloos.cores":2}`), Reason: strings.Repeat("x", 501)}, "invalid", "reason"},
		{"an end in the past", anna, Draft{Fields: fields(`{"igloos.cores":2}`), Reason: "r", ExpiresAt: &past}, "invalid", "expires_at"},
		{"an unknown field", anna, Draft{Fields: fields(`{"igloos.nope":2}`), Reason: "r"}, "invalid_field", "igloos.nope"},
		{"a global-only setting", anna, Draft{Fields: fields(`{"identity.step_up_window":"5m"}`), Reason: "r"}, "invalid_field", "identity.step_up_window"},
		{"a restrict-only field", anna, Draft{Fields: fields(`{"data.data_access_restrict":[]}`), Reason: "r"}, "invalid_field", "data.data_access_restrict"},
		{"a bad value", anna, Draft{Fields: fields(`{"igloos.cores":-1}`), Reason: "r"}, "invalid_field", "igloos.cores"},
		{"nobody", "00000000-0000-4000-8000-000000000000", Draft{Fields: fields(`{"igloos.cores":2}`), Reason: "r"}, "user_not_found", ""},
		{"a bad id", "x", Draft{Fields: fields(`{"igloos.cores":2}`), Reason: "r"}, "user_not_found", ""},
	} {
		_, err := s.Put(ctx, c.user, 0, c.d, "")
		var p *Problem
		if !errors.As(err, &p) || p.Code != c.want || p.Field != c.field {
			t.Errorf("%s: err = %v, want %s on %q", c.name, err, c.want, c.field)
		}
	}
	if all, _ := s.List(ctx); len(all) != 0 {
		t.Errorf("refusals stored %+v", all)
	}
}
