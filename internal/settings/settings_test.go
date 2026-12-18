package settings

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

const boolKey = "system.auto_migrate" // a registered bool whose default is true

func newPool(t *testing.T) *pgxpool.Pool {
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
	return pool
}

func loaded(t *testing.T, pool *pgxpool.Pool) *Service {
	t.Helper()
	s := New(pool)
	if err := s.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	return s
}

func decodeBool(t *testing.T, s *Service, key string) bool {
	t.Helper()
	var v bool
	if err := s.Decode(key, &v); err != nil {
		t.Fatalf("Decode(%s): %v", key, err)
	}
	return v
}

func TestDecodeReturnsTheDefaultWhenNothingIsStored(t *testing.T) {
	s := loaded(t, newPool(t))
	if !decodeBool(t, s, boolKey) {
		t.Error("got false, want the registry default true")
	}
}

func TestDecodeRejectsAKeyThatIsNotInTheRegistry(t *testing.T) {
	s := loaded(t, newPool(t))
	var v bool
	if err := s.Decode("no.such.key", &v); err == nil {
		t.Error("Decode accepted an unregistered key")
	}
}

func TestSetStoresAValueThatSurvivesARestart(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	s := loaded(t, pool)

	if err := s.Set(ctx, boolKey, json.RawMessage(`false`)); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if decodeBool(t, s, boolKey) {
		t.Error("the service that wrote the value still returns the default")
	}
	if decodeBool(t, loaded(t, pool), boolKey) {
		t.Error("a fresh service did not load the stored value")
	}
}

func TestSetRejectsInvalidValuesAndUnknownKeys(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	s := loaded(t, pool)

	if err := s.Set(ctx, boolKey, json.RawMessage(`"yes"`)); err == nil {
		t.Error("Set accepted a value of the wrong type")
	}
	if err := s.Set(ctx, "no.such.key", json.RawMessage(`true`)); err == nil {
		t.Error("Set accepted an unregistered key")
	}
	if err := s.Set(ctx, "data.data_access_restrict", json.RawMessage(`[]`)); err == nil {
		t.Error("Set accepted a value for everyone of a policy-only field")
	}
	var rows int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM settings").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Errorf("%d rows were written by rejected Sets", rows)
	}
}

func TestLoadFallsBackToTheDefaultForAStoredValueThatIsNoLongerValid(t *testing.T) {
	// For example after an upgrade that tightened a rule. The built-in default
	// is the safe value; a broken row must not stop the server.
	pool := newPool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ($1, '"broken"'), ('retired.setting', '1')`, boolKey); err != nil {
		t.Fatal(err)
	}
	s := loaded(t, pool) // must not fail on the bad or the unknown row
	if !decodeBool(t, s, boolKey) {
		t.Error("an invalid stored value was used instead of the default")
	}
}

func TestRunPicksUpChangesMadeByAnotherInstance(t *testing.T) {
	pool := newPool(t)
	ctx, cancel := context.WithCancel(context.Background())
	reader, writer := loaded(t, pool), loaded(t, pool)

	done := make(chan struct{})
	go func() {
		reader.Run(ctx, 20*time.Millisecond)
		close(done)
	}()

	if err := writer.Set(ctx, boolKey, json.RawMessage(`false`)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for decodeBool(t, reader, boolKey) {
		if time.Now().After(deadline) {
			t.Fatal("the reader never saw the other instance's change")
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop when its context was cancelled")
	}
}

const providersKey = "identity.login_providers" // seeded by LOGIN_PROVIDERS

func providers(t *testing.T, s *Service) []string {
	t.Helper()
	var got []string
	if err := s.Decode(providersKey, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func env(values map[string]string) func(string) string {
	return func(k string) string { return values[k] }
}

func TestSeedStoresAnEnvironmentValueOnFirstStartOnly(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()

	s := New(pool)
	if problems := s.Seed(ctx, env(map[string]string{"LOGIN_PROVIDERS": "github"})); len(problems) != 0 {
		t.Fatalf("Seed: %q", problems)
	}
	if got := providers(t, loaded(t, pool)); len(got) != 1 || got[0] != "github" {
		t.Fatalf("after the first start: %q, want [github]", got)
	}

	// Later starts: the database wins, whatever the environment says now.
	if err := s.Set(ctx, providersKey, json.RawMessage(`["microsoft"]`)); err != nil {
		t.Fatal(err)
	}
	if problems := New(pool).Seed(ctx, env(map[string]string{"LOGIN_PROVIDERS": "github"})); len(problems) != 0 {
		t.Fatalf("second Seed: %q", problems)
	}
	if got := providers(t, loaded(t, pool)); len(got) != 1 || got[0] != "microsoft" {
		t.Errorf("after a later start: %q, want the stored [microsoft]", got)
	}
}

func TestSeedLeavesTheDefaultWhenTheVariableIsUnset(t *testing.T) {
	pool := newPool(t)
	if problems := New(pool).Seed(context.Background(), env(nil)); len(problems) != 0 {
		t.Fatalf("Seed: %q", problems)
	}
	if got := providers(t, loaded(t, pool)); len(got) != 2 {
		t.Errorf("providers = %q, want the default of both", got)
	}
}

func TestSeedReportsAnInvalidValueAndStoresNothing(t *testing.T) {
	pool := newPool(t)
	problems := New(pool).Seed(context.Background(), env(map[string]string{"LOGIN_PROVIDERS": "microsoft,okta"}))
	if len(problems) != 1 || !strings.Contains(problems[0], "LOGIN_PROVIDERS") {
		t.Fatalf("problems = %q, want one naming LOGIN_PROVIDERS", problems)
	}
	if got := providers(t, loaded(t, pool)); len(got) != 2 {
		t.Errorf("providers = %q, want the default: nothing should be stored", got)
	}
}
