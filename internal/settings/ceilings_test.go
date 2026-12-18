package settings

import (
	"context"
	"encoding/json"
	"testing"
)

func TestCeilingsAreStoredBesideTheGlobalValue(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	var carol string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Carol Clark') RETURNING id::text`).Scan(&carol); err != nil {
		t.Fatal(err)
	}
	s := loaded(t, pool)
	err := s.Apply(ctx, carol, []Change{
		{Key: "igloos.cores", Value: json.RawMessage(`2`)},
		{Key: "igloos.cores", Value: json.RawMessage(`16`), Ceiling: true},
		{Key: "network.network_mode", Value: json.RawMessage(`"allowlist"`), Ceiling: true},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	var cores int
	if err := s.Decode("igloos.cores", &cores); err != nil || cores != 2 {
		t.Errorf("the global value = %d (%v), want 2", cores, err)
	}
	ceilings, err := s.Ceilings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ceilings) != 2 || string(ceilings["igloos.cores"]) != "16" || string(ceilings["network.network_mode"]) != `"allowlist"` {
		t.Errorf("ceilings = %s", ceilings)
	}
	all, err := s.Values(ctx, "igloos_resources")
	if err != nil {
		t.Fatal(err)
	}
	if v := valueOf(t, all, "igloos.cores"); string(v.Ceiling) != "16" || string(v.Value) != "2" {
		t.Errorf("cores = %+v", v)
	}
	if v := valueOf(t, all, "igloos.memory_mb"); v.Ceiling != nil {
		t.Errorf("memory has a ceiling nobody set: %s", v.Ceiling)
	}

	// Taking a ceiling away leaves the global value.
	if err := s.Apply(ctx, carol, []Change{{Key: "igloos.cores", Reset: true, Ceiling: true}}); err != nil {
		t.Fatal(err)
	}
	if ceilings, _ := s.Ceilings(ctx); len(ceilings) != 1 {
		t.Errorf("after the reset, ceilings = %s", ceilings)
	}
	if err := s.Decode("igloos.cores", &cores); err != nil || cores != 2 {
		t.Errorf("the global value after the reset = %d", cores)
	}

	// Only numbers, enums and objects of them that policies set have ceilings.
	problems := problemsOf(t, s.Apply(ctx, carol, []Change{
		{Key: "features.docker", Value: json.RawMessage(`true`), Ceiling: true},
		{Key: "admins.min_admins", Value: json.RawMessage(`3`), Ceiling: true},
		{Key: "igloos.disk_gb", Value: json.RawMessage(`-1`), Ceiling: true},
		{Key: "network.network_mode", Value: json.RawMessage(`"open"`), Ceiling: true},
		{Key: "network.network_mode", Value: json.RawMessage(`"none"`), Ceiling: true},
	}))
	if len(problems) != 4 || problems["features.docker"] == "" || problems["admins.min_admins"] == "" || problems["igloos.disk_gb"] == "" ||
		problems["network.network_mode"] == "" {
		t.Errorf("problems = %v", problems)
	}
}

func TestAStoredCeilingThatIsNoLongerValidIsLeftOut(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO setting_ceilings (key, value_json) VALUES
		('igloos.cores', '"many"'), ('features.docker', 'true'), ('gone.key', '1'), ('igloos.disk_gb', '100')`); err != nil {
		t.Fatal(err)
	}
	ceilings, err := loaded(t, pool).Ceilings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ceilings) != 1 || string(ceilings["igloos.disk_gb"]) != "100" {
		t.Errorf("ceilings = %s", ceilings)
	}
}
