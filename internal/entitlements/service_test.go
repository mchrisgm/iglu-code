package entitlements

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/settings"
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
	if err := groups.Sync(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := policies.Sync(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return NewService(pool, settings.New(pool)), pool
}

// sql runs statements and returns the first column of the last one's row.
func sql(t *testing.T, pool *pgxpool.Pool, query string, args ...any) string {
	t.Helper()
	var out string
	if err := pool.QueryRow(context.Background(), query+" RETURNING id::text", args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return out
}

func exec(t *testing.T, pool *pgxpool.Pool, query string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func policy(t *testing.T, pool *pgxpool.Pool, name, kind, fields string, onGroups ...string) {
	t.Helper()
	id := sql(t, pool, `INSERT INTO policies (name, kind, fields) VALUES ($1, $2, $3)`, name, kind, fields)
	for _, g := range onGroups {
		exec(t, pool, `INSERT INTO group_policies (group_id, policy_id) VALUES ($1, $2)`, g, id)
	}
}

func value(t *testing.T, f Field) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(f.Value, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestForMergesThePoliciesOnAPersonsGroups(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	anna := sql(t, pool, `INSERT INTO users (display_name) VALUES ('Anna')`)
	ben := sql(t, pool, `INSERT INTO users (display_name) VALUES ('Ben')`)
	parent := sql(t, pool, `INSERT INTO groups (name) VALUES ('Parent')`)
	child := sql(t, pool, `INSERT INTO groups (name) VALUES ('Child')`)
	everyone := sql(t, pool, `UPDATE groups SET name = name WHERE name = 'Everyone'`)
	exec(t, pool, `INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)`, child, parent)
	exec(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, child, anna)
	exec(t, pool, `INSERT INTO group_members (group_id, user_id, expires_at) VALUES ($1, $2, now() - interval '1 day')`, child, ben)
	exec(t, pool, `INSERT INTO settings (key, value_json) VALUES ('igloos.max_igloos', '1')`)
	exec(t, pool, `INSERT INTO setting_ceilings (key, value_json) VALUES ('igloos.memory_mb', '8192')`)
	policy(t, pool, "Parent grant", "grant", `{"igloos.max_igloos": 2, "igloos.memory_mb": 16384}`, parent)
	policy(t, pool, "Child grant", "grant", `{"igloos.max_igloos": 3, "igloos.cores": 4}`, child)
	// On two of Anna's groups: it counts once, from the nearer.
	policy(t, pool, "Shared", "grant", `{"igloos.disk_gb": 50}`, child, parent)
	// A suggestion: the nearest group's wins, and Everyone is the farthest.
	policy(t, pool, "Everyone app", "grant", `{"workspace.default_app": "terminal"}`, everyone)
	policy(t, pool, "Parent app", "grant", `{"workspace.default_app": "rstudio"}`, parent)
	policy(t, pool, "Everyone cap", "restrict", `{"igloos.cores": 2, "igloos.gone_field": 1}`, everyone)
	policy(t, pool, "Out of date", "grant", `{"igloos.max_running_igloos": -5}`, everyone)

	got, err := s.For(ctx, anna)
	if err != nil {
		t.Fatal(err)
	}
	if v, from := value(t, got["igloos.max_igloos"]), got["igloos.max_igloos"].From(); v != 3.0 || from.Policy != "Child grant" || from.Group != "Child" || from.Version != 1 {
		t.Errorf("max_igloos = %v from %+v, want 3 from Child grant on Child", v, from)
	}
	if v, from := value(t, got["igloos.cores"]), got["igloos.cores"].From(); v != 2.0 || from.Layer != LayerRestrict || from.Group != "Everyone" {
		t.Errorf("cores = %v from %+v, want 2 from the restriction on Everyone", v, from)
	}
	if v, from := value(t, got["igloos.memory_mb"]), got["igloos.memory_mb"].From(); v != 8192.0 || from.Layer != LayerCeiling {
		t.Errorf("memory_mb = %v from %+v, want the ceiling 8192", v, from)
	}
	if v := value(t, got["workspace.default_app"]); v != "rstudio" {
		t.Errorf("default_app = %v, want rstudio from Parent, nearer than Everyone", v)
	}
	var shared []Step
	for _, st := range got["igloos.disk_gb"].Steps {
		if st.Policy == "Shared" {
			shared = append(shared, st)
		}
	}
	if len(shared) != 1 || shared[0].Group != "Child" {
		t.Errorf("Shared steps = %+v, want one, through Child", shared)
	}
	if _, ok := got["igloos.gone_field"]; ok {
		t.Error("a field that left the registry is in the result")
	}
	if v := value(t, got["igloos.max_running_igloos"]); v != 0.0 {
		t.Errorf("max_running_igloos = %v, want the default 0: a stored value that no longer passes is left out", v)
	}

	// Ben's membership has ended: only Everyone reaches him, and the global value is his.
	got, err = s.For(ctx, ben)
	if err != nil {
		t.Fatal(err)
	}
	if v, from := value(t, got["igloos.max_igloos"]), got["igloos.max_igloos"].From(); v != 1.0 || from.Layer != LayerGlobal {
		t.Errorf("Ben's max_igloos = %v from %+v, want the global 1", v, from)
	}
}

// eventually waits up to two seconds for check to hold.
func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if check() {
			return
		}
	}
	t.Fatalf("%s: not within two seconds", what)
}

func coresOf(t *testing.T, s *Service, person string) any {
	t.Helper()
	got, err := s.For(context.Background(), person)
	if err != nil {
		t.Fatal(err)
	}
	return value(t, got["igloos.cores"])
}

func TestForIsCachedUntilARelatedChange(t *testing.T) {
	s, pool := newService(t)
	listening, stop := context.WithCancel(context.Background())
	defer stop()
	ctx := context.Background()
	anna := sql(t, pool, `INSERT INTO users (display_name) VALUES ('Anna')`)
	devs := sql(t, pool, `INSERT INTO groups (name) VALUES ('Developers')`)
	everyone := sql(t, pool, `UPDATE groups SET name = name WHERE name = 'Everyone'`)
	policy(t, pool, "Big", "grant", `{"igloos.cores": 8}`, devs)

	// Before the listener is up nothing is cached, so nothing can go stale.
	if got := coresOf(t, s, anna); got != 0.0 {
		t.Fatalf("cores = %v, want 0 before Anna joins", got)
	}
	exec(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, devs, anna)
	if got := coresOf(t, s, anna); got != 8.0 {
		t.Fatalf("cores = %v without a listener, want 8 at once", got)
	}

	go s.Run(listening)
	eventually(t, "listening", s.cache.listening)
	coresOf(t, s, anna)
	// A change made with triggers off sends no notice: the cached value stays.
	quiet := func(query string, args ...any) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	quiet(`DELETE FROM group_members WHERE user_id = $1`, anna)
	if got := coresOf(t, s, anna); got != 8.0 {
		t.Fatalf("cores = %v, want the cached 8", got)
	}
	// Any change to a table entitlements read drops the cache everywhere.
	policy(t, pool, "Unrelated", "grant", `{}`, everyone)
	eventually(t, "a policy change reaching the cache", func() bool { return coresOf(t, s, anna) == 0.0 })

	// A membership that ends fires no trigger; the cache does not outlive it.
	exec(t, pool, `INSERT INTO group_members (group_id, user_id, expires_at) VALUES ($1, $2, now() + interval '500 milliseconds')`, devs, anna)
	eventually(t, "the new membership", func() bool { return coresOf(t, s, anna) == 8.0 })
	eventually(t, "the membership ending", func() bool { return coresOf(t, s, anna) == 0.0 })

	// Once the listener stops, nothing is cached again.
	stop()
	eventually(t, "not listening", func() bool { return !s.cache.listening() })
	quiet(`UPDATE group_members SET expires_at = NULL WHERE group_id = $1 AND user_id = $2`, devs, anna)
	if got := coresOf(t, s, anna); got != 8.0 {
		t.Errorf("cores = %v after the listener stopped, want 8 read fresh", got)
	}
}

// The reconcile loop is woken by the same notice (spec §12.5).
func TestCatalogueAndGrantChangesAreAnnounced(t *testing.T) {
	s, pool := newService(t)
	changed := make(chan struct{}, 100)
	s.Changed = func(what string) {
		if what != "" { // it says so once it listens
			changed <- struct{}{}
		}
	}
	go s.Run(t.Context())
	eventually(t, "listening", s.cache.listening)
	exec(t, pool, `INSERT INTO egress_sets (id, name, domains, review_due_at) VALUES ('news', 'News', '{example.com}', now())`)
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("a new egress set was not announced")
	}
	exec(t, pool, `UPDATE egress_sets SET name = 'None' WHERE id = 'no-such-set'`)
	select {
	case <-changed:
		t.Fatal("a statement that changed nothing was announced")
	case <-time.After(200 * time.Millisecond):
	}
	for _, table := range []string{"templates", "runtimes", "data_sources", "data_access_grants", "egress_sets", "ca_bundles",
		"package_registries", "package_profiles", "ai_providers", "code_quality_profiles", "secrets_catalog", "personal_secrets", "data_attachments"} {
		var ok bool
		if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM pg_trigger WHERE tgrelid = $1::regclass AND tgname = 'entitlements_' || $1)`, table).Scan(&ok); err != nil || !ok {
			t.Errorf("changes to %s are not announced: %v", table, err)
		}
	}
}

func TestForGroupIsWhatAMemberGetsThroughIt(t *testing.T) {
	s, pool := newService(t)
	parent := sql(t, pool, `INSERT INTO groups (name) VALUES ('Parent')`)
	child := sql(t, pool, `INSERT INTO groups (name) VALUES ('Child')`)
	other := sql(t, pool, `INSERT INTO groups (name) VALUES ('Other')`)
	everyone := sql(t, pool, `UPDATE groups SET name = name WHERE name = 'Everyone'`)
	exec(t, pool, `INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)`, child, parent)
	policy(t, pool, "Parent grant", "grant", `{"igloos.cores": 4, "igloos.disk_gb": 50}`, parent)
	policy(t, pool, "Child grant", "grant", `{"igloos.cores": 8}`, child)
	policy(t, pool, "Other grant", "grant", `{"igloos.cores": 32}`, other)
	policy(t, pool, "Everyone cap", "restrict", `{"igloos.disk_gb": 20}`, everyone)
	got, err := s.ForGroup(context.Background(), child)
	if err != nil {
		t.Fatal(err)
	}
	if v, from := value(t, got["igloos.cores"]), got["igloos.cores"].From(); v != 8.0 || from.Group != "Child" {
		t.Errorf("cores = %v from %+v, want 8 from Child, not Other's 32", v, from)
	}
	if v, from := value(t, got["igloos.disk_gb"]), got["igloos.disk_gb"].From(); v != 20.0 || from.Group != "Everyone" {
		t.Errorf("disk = %v from %+v, want Everyone's cap 20", v, from)
	}
	// The parent alone does not get the child's policies.
	if got, err = s.ForGroup(context.Background(), parent); err != nil || value(t, got["igloos.cores"]) != 4.0 {
		t.Errorf("Parent cores = %v (%v), want 4", value(t, got["igloos.cores"]), err)
	}
}

func TestAPersonsOverrideCountsUntilItEnds(t *testing.T) {
	s, pool := newService(t)
	listening, stop := context.WithCancel(context.Background())
	defer stop()
	anna := sql(t, pool, `INSERT INTO users (display_name) VALUES ('Anna')`)
	devs := sql(t, pool, `INSERT INTO groups (name) VALUES ('Developers')`)
	exec(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, devs, anna)
	policy(t, pool, "Big", "grant", `{"igloos.cores": 8}`, devs)
	policy(t, pool, "Cap", "restrict", `{"igloos.cores": 4}`, devs)
	if got := coresOf(t, s, anna); got != 4.0 {
		t.Fatalf("cores = %v, want 4 under the cap", got)
	}
	go s.Run(listening)
	eventually(t, "listening", s.cache.listening)
	exec(t, pool, `INSERT INTO user_overrides (user_id, fields, reason, expires_at) VALUES ($1, '{"igloos.cores": 16, "igloos.nope": 1}', 'Training', now() + interval '700 milliseconds')`, anna)
	eventually(t, "the override reaching the cache", func() bool { return coresOf(t, s, anna) == 16.0 })
	got, err := s.For(context.Background(), anna)
	if err != nil {
		t.Fatal(err)
	}
	if from := got["igloos.cores"].From(); from.Layer != LayerOverride || from.Reason != "Training" {
		t.Errorf("cores from %+v, want the override", from)
	}
	// An ending fires no trigger; the cache does not outlive it.
	eventually(t, "the override ending", func() bool { return coresOf(t, s, anna) == 4.0 })
}

func TestATemporaryGrantCountsUntilItEnds(t *testing.T) {
	s, pool := newService(t)
	listening, stop := context.WithCancel(context.Background())
	defer stop()
	anna := sql(t, pool, `INSERT INTO users (display_name) VALUES ('Anna')`)
	devs := sql(t, pool, `INSERT INTO groups (name) VALUES ('Developers')`)
	exec(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, devs, anna)
	policy(t, pool, "Big", "grant", `{"igloos.cores": 8}`, devs)
	policy(t, pool, "Cap", "restrict", `{"igloos.cores": 4}`, devs)
	go s.Run(listening)
	eventually(t, "listening", s.cache.listening)
	if got := coresOf(t, s, anna); got != 4.0 {
		t.Fatalf("cores = %v, want 4 under the cap", got)
	}
	ask := func(cores int, justification string) string {
		return sql(t, pool, `INSERT INTO access_requests (user_id, field, value, justification, days, status, decided_at)
			VALUES ($1, 'igloos.cores', to_jsonb($2::int), $3, 1, 'approved', now())`, anna, cores, justification)
	}
	exec(t, pool, `INSERT INTO grants (user_id, request_id, field, value, expires_at)
		SELECT user_id, id, field, value, now() + interval '700 milliseconds' FROM access_requests WHERE id = $1`, ask(16, "Model training"))
	exec(t, pool, `INSERT INTO grants (user_id, request_id, field, value, created_at, expires_at)
		SELECT user_id, id, field, value, now() - interval '2 days', now() - interval '1 day' FROM access_requests WHERE id = $1`, ask(32, "Ended"))
	eventually(t, "the grant reaching the cache", func() bool { return coresOf(t, s, anna) == 16.0 })
	got, err := s.For(context.Background(), anna)
	if err != nil {
		t.Fatal(err)
	}
	if from := got["igloos.cores"].From(); from.Layer != LayerTemporary || from.Reason != "Model training" {
		t.Errorf("cores from %+v, want the temporary grant", from)
	}
	// An ending fires no trigger; the cache does not outlive it.
	eventually(t, "the grant ending", func() bool { return coresOf(t, s, anna) == 4.0 })
}

// A stored restriction that no longer passes its field's check stops
// applying, so the log says which policy and field.
func TestADroppedPolicyFieldIsLogged(t *testing.T) {
	s, pool := newService(t)
	var logged bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	everyone := sql(t, pool, `UPDATE groups SET name = name WHERE name = 'Everyone'`)
	policy(t, pool, "Tight", "restrict", `{"hosting.max_exposure": "nonsense"}`, everyone)
	anna := sql(t, pool, `INSERT INTO users (display_name) VALUES ('Anna')`)
	if _, err := s.For(t.Context(), anna); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"level=WARN", "kind=restrict", "key=hosting.max_exposure", "policy_id="} {
		if !strings.Contains(logged.String(), want) {
			t.Fatalf("log = %q; want %s", logged.String(), want)
		}
	}
}
