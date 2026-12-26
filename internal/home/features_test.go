package home

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ready is atHome with the groups and policies a started server has.
func (f *fixture) ready(t *testing.T) string {
	t.Helper()
	owner := f.atHome(t, nil)
	f.prepare(t)
	return owner
}

// prepare makes the roles, groups and policies that come with Iglu.
func (f *fixture) prepare(t *testing.T) {
	t.Helper()
	for _, sync := range []error{roles.Sync(t.Context(), f.pool), groups.Sync(t.Context(), f.pool), policies.Sync(t.Context(), f.pool)} {
		if sync != nil {
			t.Fatal(sync)
		}
	}
}

func (f *fixture) exec(t *testing.T, sql string) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

// policy returns the "Home" policy's fields and version, after checking that
// Everyone has it.
func (f *fixture) policy(t *testing.T) (map[string]any, int) {
	t.Helper()
	svc := policies.New(f.pool)
	all, err := svc.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(p policies.Policy) bool { return p.Name == PolicyName })
	if i < 0 {
		t.Fatal("there is no Home policy")
	}
	if all[i].Attached != 1 {
		t.Fatalf("the Home policy is on %d groups, want 1", all[i].Attached)
	}
	fields := map[string]any{}
	for key, raw := range all[i].Fields {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		fields[key] = v
	}
	return fields, all[i].Version
}

func (f *fixture) sync(t *testing.T, changes bool) {
	t.Helper()
	changed, err := f.SyncPolicy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if changed != changes {
		t.Fatalf("SyncPolicy changed the policy: %v, want %v", changed, changes)
	}
}

func TestTheHomePolicyFollowsTheCatalogues(t *testing.T) {
	f := newFixture(t)
	f.ready(t)
	f.sync(t, true)
	fields, version := f.policy(t)
	if got := fields["igloos.allowed_templates"]; len(got.([]any)) != 0 {
		t.Fatalf("templates before there are any: %v", got)
	}
	f.sync(t, false) // nothing is different

	f.exec(t, `INSERT INTO templates (id, version, name, flavour, vmid, kind) VALUES
		('base', '1', 'Base', 'base', 9000, 'lxc'), ('base', '2', 'Base', 'base', 9001, 'lxc'),
		('linux-vm', '1', 'Linux', 'vm', 9002, 'vm_linux'), ('windows-11', '1', 'Windows', 'vm', 9003, 'vm_windows')`)
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at) VALUES
		('small', true, 4, 16384, 200, 0, now()), ('large', true, 16, 65536, 900, 0, now())`)
	f.exec(t, `INSERT INTO data_sources (slug, name, type, environment, classification, auth_modes_allowed, discoverable)
		VALUES ('nas', 'NAS', 'smb', 'prod', 'internal', '{service,user_password}', false)`)
	f.sync(t, true)
	fields, now := f.policy(t)
	if now != version+1 {
		t.Errorf("the policy went from version %d to %d", version, now)
	}
	for key, want := range map[string]string{
		"igloos.allowed_templates":    `["base","linux-vm"]`,
		"workspace.windows_templates": `["windows-11"]`,
		"workspace.kinds":             `["lxc","vm_linux","vm_windows"]`,
		"igloos.cores":                `16`,
		"igloos.memory_mb":            `65536`,
		"igloos.disk_gb":              `900`,
		"network.network_mode":        `"open"`,
	} {
		if got, _ := json.Marshal(fields[key]); string(got) != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	if rules := fields["data.data_access"].([]any); len(rules) != 4 { // read and read_write, for each way to sign in
		t.Errorf("rules for one source with two ways to sign in: %v", rules)
	}
	f.sync(t, false)
}

func TestASwitchedOffFeatureLeavesThePolicy(t *testing.T) {
	f := newFixture(t)
	f.ready(t)
	f.exec(t, `INSERT INTO templates (id, version, name, flavour, vmid, kind) VALUES
		('base', '1', 'Base', 'base', 9000, 'lxc'), ('linux-vm', '1', 'Linux', 'vm', 9002, 'vm_linux')`)
	f.sync(t, true)
	on, _ := f.policy(t)
	for _, feature := range Features {
		if err := f.SetFeatures(t.Context(), []string{feature.ID}); err != nil {
			t.Fatal(err)
		}
		off, _ := f.policy(t)
		if len(diff(on, off)) == 0 {
			t.Errorf("switching %s off changes nothing", feature.ID)
		}
	}
	if err := f.SetFeatures(t.Context(), []string{"docker", "vms", "internet"}); err != nil {
		t.Fatal(err)
	}
	fields, _ := f.policy(t)
	for key, want := range map[string]string{
		"features.docker": `false`, "features.sudo": `true`, "workspace.kinds": `["lxc"]`,
		"igloos.allowed_templates": `["base"]`, "network.network_mode": `"allowlist"`,
	} {
		if got, _ := json.Marshal(fields[key]); string(got) != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	if now, err := f.Installation(t.Context()); err != nil || !slices.Equal(now.FeaturesOff, []string{"docker", "vms", "internet"}) {
		t.Errorf("features off = %v, %v", now, err)
	}
	if err := f.SetFeatures(t.Context(), []string{"dokcer"}); !errors.Is(err, ErrNoFeature) {
		t.Errorf("an unknown feature: %v, want ErrNoFeature", err)
	}
}

func TestASwitchSaysWhatItWaitsFor(t *testing.T) {
	f := newFixture(t)
	f.ready(t)
	needs := func() map[string]string {
		t.Helper()
		switches, err := f.Switches(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, s := range switches {
			if s.Needs != "" {
				out[s.ID] = s.Needs
			}
		}
		return out
	}
	if got, want := needs(), map[string]string{"rstudio": "a version of R", "vms": "a template for a virtual machine", "gpus": "a graphics card in your server", "backups": "a backup storage"}; !maps.Equal(got, want) {
		t.Errorf("on a new server they wait for %v, want %v", got, want)
	}
	f.exec(t, `INSERT INTO runtimes (lang, version) VALUES ('r', '4.5.1')`)
	if got := needs()["rstudio"]; got != "" {
		t.Errorf("with R, RStudio waits for %s", got)
	}
}

// The background pass waits for a change that is being saved. Otherwise it would
// write the policy from the features as they were, and switch one on again.
func TestThePolicyWaitsForAChangeOfFeatures(t *testing.T) {
	f := newFixture(t)
	f.ready(t)
	f.sync(t, true)
	log := audit.New(f.pool, f.keys)
	if err := log.InTx(t.Context(), func(ctx context.Context) error {
		if err := f.SetFeatures(ctx, []string{"sudo"}); err != nil {
			return err
		}
		other, stop := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer stop()
		if err := log.InTx(other, func(ctx context.Context) error { _, err := f.SyncPolicy(ctx); return err }); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the background pass went on: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.sync(t, false)
}

func diff(a, b map[string]any) (keys []string) {
	for key := range a {
		x, _ := json.Marshal(a[key])
		if y, _ := json.Marshal(b[key]); string(x) != string(y) {
			keys = append(keys, key)
		}
	}
	return keys
}

// Every policy field is either in the Home policy or left at its default on
// purpose. A new field makes this fail, so that somebody decides.
func TestNoPolicyFieldIsForgotten(t *testing.T) {
	fields := homeFields(catalogues{}, nil)
	for _, def := range registry.All() {
		if !slices.Contains(def.Scopes, registry.ScopePolicy) {
			continue
		}
		_, set := fields[def.Key]
		if reason, left := leftAtDefault[def.Key]; set == left {
			t.Errorf("%s: set by the Home policy is %v, left at its default is %v (%s)", def.Key, set, left, reason)
		}
	}
}

func TestACompanyHasNoHomePolicy(t *testing.T) {
	f := newFixture(t)
	if err := f.Save(t.Context(), Setup{Values: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SyncPolicy(t.Context()); !errors.Is(err, ErrNotHome) {
		t.Errorf("SyncPolicy for a company: %v, want ErrNotHome", err)
	}
	if err := f.SetFeatures(t.Context(), nil); !errors.Is(err, ErrNotHome) {
		t.Errorf("SetFeatures for a company: %v, want ErrNotHome", err)
	}
}
