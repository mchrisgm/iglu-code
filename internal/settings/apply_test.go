package settings

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mchrisgm/iglu-code/internal/store"
	"testing"
)

func problemsOf(t *testing.T, err error) map[string]string {
	t.Helper()
	invalid, ok := errors.AsType[*Invalid](err)
	if !ok {
		t.Fatalf("err = %v, want *Invalid", err)
	}
	return invalid.Problems
}

func TestApplyStoresSeveralChangesAsTheirAuthor(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	var carol string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Carol Clark') RETURNING id::text`).Scan(&carol); err != nil {
		t.Fatal(err)
	}
	s := loaded(t, pool)
	if err := s.Set(ctx, "admins.activation_max_hours", json.RawMessage(`6`)); err != nil {
		t.Fatal(err)
	}
	err := s.Apply(ctx, carol, []Change{
		{Key: "admins.min_admins", Value: json.RawMessage(`3`)},
		{Key: "system.auto_migrate", Value: json.RawMessage(`false`)},
		{Key: "admins.activation_max_hours", Reset: true},
		{Key: "admins.admin_session_hours", Reset: true}, // nothing stored: still fine
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	// In force at once here, and after a restart.
	for _, service := range []*Service{s, loaded(t, pool)} {
		var admins, hours int
		if err := service.Decode("admins.min_admins", &admins); err != nil || admins != 3 {
			t.Errorf("admins.min_admins = %d (%v), want 3", admins, err)
		}
		if err := service.Decode("admins.activation_max_hours", &hours); err != nil || hours != 4 {
			t.Errorf("a reset setting = %d (%v), want the default 4", hours, err)
		}
		if decodeBool(t, service, "system.auto_migrate") {
			t.Error("system.auto_migrate is still true")
		}
	}
	all, err := s.Values(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if v := valueOf(t, all, "admins.min_admins"); v.UpdatedBy != "Carol Clark" || !v.Changed {
		t.Errorf("the changed value = %+v, want Carol's", v)
	}
	if v := valueOf(t, all, "admins.activation_max_hours"); v.UpdatedAt != nil || v.Changed {
		t.Errorf("the reset value = %+v, want nothing stored", v)
	}
	// A later change by someone else replaces the author.
	if err := s.Set(ctx, "admins.min_admins", json.RawMessage(`2`)); err != nil {
		t.Fatal(err)
	}
	all, _ = s.Values(ctx, "")
	if v := valueOf(t, all, "admins.min_admins"); v.UpdatedBy != "" {
		t.Errorf("after a change with no author, updated by %q", v.UpdatedBy)
	}
}

func TestApplyChangesNothingWhenAnyChangeIsWrong(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	s := loaded(t, pool)
	err := s.Apply(ctx, "", []Change{
		{Key: "system.auto_migrate", Value: json.RawMessage(`false`)}, // fine on its own
		{Key: "admins.min_admins", Value: json.RawMessage(`0`)},
		{Key: "no.such.key", Value: json.RawMessage(`1`)},
		{Key: "admins.admin_session_hours", Value: json.RawMessage(`2`), Reset: true},
		{Key: "admins.activation_max_hours"},
		{Key: "data.data_access_restrict", Value: json.RawMessage(`[]`)}, // policies only
	})
	problems := problemsOf(t, err)
	if len(problems) != 5 || problems["system.auto_migrate"] != "" {
		t.Errorf("problems = %v, want one for each of the five wrong changes", problems)
	}
	if problems["data.data_access_restrict"] != "This is set only in policies." {
		t.Errorf("a setting with no value for everyone: %q", problems["data.data_access_restrict"])
	}
	if problems["admins.activation_max_hours"] != "A value is needed." {
		t.Errorf("neither a value nor a reset: %q", problems["admins.activation_max_hours"])
	}
	if problems["no.such.key"] != "There is no such setting." {
		t.Errorf("an unknown key: %q", problems["no.such.key"])
	}
	if !decodeBool(t, s, "system.auto_migrate") || !decodeBool(t, loaded(t, pool), "system.auto_migrate") {
		t.Error("the valid change was applied although another was refused")
	}

	twice := []Change{{Key: "admins.min_admins", Value: json.RawMessage(`3`)}, {Key: "admins.min_admins", Value: json.RawMessage(`4`)}}
	if problems := problemsOf(t, s.Apply(ctx, "", twice)); problems["admins.min_admins"] == "" {
		t.Errorf("the same setting twice: %v", problems)
	}
	if problems := problemsOf(t, s.Apply(ctx, "", nil)); len(problems) != 1 {
		t.Errorf("no changes at all: %v", problems)
	}
	var rows int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM settings").Scan(&rows); err != nil || rows != 0 {
		t.Errorf("%d rows stored by refused changes (%v)", rows, err)
	}
}

func TestApplyStoresNothingWhenTheDatabaseRefusesOneChange(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	s := loaded(t, pool)
	// Stands in for any failure part-way through the write.
	if _, err := pool.Exec(ctx, `ALTER TABLE settings ADD CONSTRAINT refuse_one CHECK (key <> 'system.auto_migrate')`); err != nil {
		t.Fatal(err)
	}
	err := s.Apply(ctx, "", []Change{
		{Key: "admins.min_admins", Value: json.RawMessage(`3`)},
		{Key: "system.auto_migrate", Value: json.RawMessage(`false`)},
	})
	if err == nil {
		t.Fatal("Apply succeeded although the database refused a change")
	}
	if _, ok := errors.AsType[*Invalid](err); ok {
		t.Errorf("a database failure was reported as the person's mistake: %v", err)
	}
	var rows, admins int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM settings").Scan(&rows); err != nil || rows != 0 {
		t.Errorf("%d rows stored (%v), want the first change rolled back", rows, err)
	}
	if err := s.Decode("admins.min_admins", &admins); err != nil || admins != 2 {
		t.Errorf("admins.min_admins in force = %d (%v), want the default 2", admins, err)
	}
}

// Under a caller's transaction (store.WithTx) Apply writes to it and leaves
// the values in memory alone: the caller may still roll back (spec §13.1).
func TestApplyInACallersTransactionWaitsForItsCommit(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	s := loaded(t, pool)
	change := []Change{{Key: "admins.min_admins", Value: json.RawMessage(`3`)}}
	minAdmins := func(service *Service) (n int) {
		t.Helper()
		if err := service.Decode("admins.min_admins", &n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(store.WithTx(ctx, tx), "", change); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := minAdmins(s); got != 2 {
		t.Errorf("in force before the commit: %d", got)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if got := minAdmins(loaded(t, pool)); got != 2 {
		t.Errorf("stored although rolled back: %d", got)
	}

	if tx, err = pool.Begin(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(store.WithTx(ctx, tx), "", change); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if got := minAdmins(s); got != 3 {
		t.Errorf("after commit and Load: %d, want 3", got)
	}
}
