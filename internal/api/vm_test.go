package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// A virtual machine needs a policy that names its kind, and is held to the
// size limits for virtual machines, not to the containers' (spec §12.18).
func TestAVirtualMachineIsMadeWithinItsOwnLimits(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid, kind) VALUES
			('base', '1', 'Base', 'base', 'current', 9000, 'lxc'), ('machine', '1', 'Machine', 'linux-vm', 'current', 9001, 'vm_linux');
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant',
			'{"igloos.max_igloos": 9, "igloos.max_running_igloos": 9, "igloos.cores": 2, "igloos.memory_mb": 4096, "igloos.disk_gb": 20, "igloos.allowed_templates": ["base", "machine"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	create := func(name, template, settings string) (int, string) {
		rec := sendJSONKeyed(s, "/api/igloos", "", `{"name":"`+name+`","template_id":"`+template+`","settings":`+settings+`}`, dave)
		return rec.Code, rec.Body.String()
	}
	allowed := func() bool {
		for _, c := range decode[IglooChoices](t, send(s, http.MethodGet, "/api/igloos/choices", "", dave)).Templates {
			if c.Id == "machine" {
				if c.Kind != "vm_linux" {
					t.Errorf("the template's kind is %q", c.Kind)
				}
				return c.Allowed
			}
		}
		t.Fatal("the template is not listed")
		return false
	}
	if code, body := create("early", "machine", `{"igloos.cores":1}`); code != http.StatusUnprocessableEntity || !strings.Contains(body, "You may not have Linux virtual machines, which this template makes.") || allowed() {
		t.Fatalf("before a policy lets them = %d %s", code, body)
	}

	if _, err := pool.Exec(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Machines', 'grant',
			'{"workspace.kinds": ["lxc", "vm_linux"], "workspace.vm_sizes": {"cores": 8, "memory_mb": 32768}}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	if !allowed() {
		t.Fatal("the template is still locked")
	}
	for _, c := range []struct{ name, template, settings, refused string }{
		{"vm-big", "machine", `{"igloos.cores":8,"igloos.memory_mb":32768,"igloos.disk_gb":20}`, ""},
		{"ct-big", "base", `{"igloos.cores":8}`, "igloos.cores"},
		{"vm-more", "machine", `{"igloos.cores":9}`, "igloos.cores"},
		{"vm-disk", "machine", `{"igloos.disk_gb":21}`, "igloos.disk_gb"}, // no limit of its own
	} {
		code, body := create(c.name, c.template, c.settings)
		if c.refused == "" && code != http.StatusAccepted || c.refused != "" && (code != http.StatusUnprocessableEntity || !strings.Contains(body, `"field":"`+c.refused+`"`)) {
			t.Errorf("%s = %d %s", c.name, code, body)
		}
		// The dialog asks the same question before it lets the person go on.
		check := send(s, http.MethodPost, "/api/igloos/validate-settings", `{"template_id":"`+c.template+`","settings":`+c.settings+`}`, dave)
		if got := strings.Contains(check.Body.String(), c.refused) && c.refused != ""; check.Code != http.StatusOK || got != (c.refused != "") {
			t.Errorf("checking %s = %d %s", c.name, check.Code, check.Body)
		}
	}

	var id, kind string
	if err := pool.QueryRow(t.Context(), "UPDATE igloos SET status = 'running' WHERE name = 'vm-big' RETURNING id::text, workspace_kind").Scan(&id, &kind); err != nil || kind != "vm_linux" {
		t.Fatalf("the igloo is a %s, %v", kind, err)
	}
	if rec := send(s, http.MethodPatch, "/api/igloos/"+id, `{"settings":{"igloos.cores":6}}`, dave); rec.Code != http.StatusOK {
		t.Errorf("an edit within its limits = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, "/api/igloos/"+id, `{"settings":{"igloos.cores":12}}`, dave); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("an edit beyond its limits = %d %s", rec.Code, rec.Body)
	}
}

// An igloo that is copied or given away keeps the size limits of its kind, and
// goes only to someone who may have that kind.
func TestAVirtualMachineIsCopiedAndGivenWithinItsOwnLimits(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "dave")
	id := giveIgloo(t, s, pool, "approval")
	if _, err := pool.Exec(t.Context(), `
		UPDATE templates SET kind = 'vm_linux';
		UPDATE policies SET fields = fields || '{"features.duplicate": "approval", "igloos.cores": 2, "workspace.vm_sizes": {"cores": 8}}';
		UPDATE igloos SET workspace_kind = 'vm_linux', settings_json = settings_json || '{"igloos.cores": 8}'`); err != nil {
		t.Fatal(err)
	}
	check := func() TransferCheck {
		t.Helper()
		c := decode[TransferChoices](t, call(s, http.MethodGet, "/api/igloos/"+id+"/transfer?to="+userID(t, pool, "Dave Diaz"), alice)).Check
		if c == nil {
			t.Fatal("nothing was checked")
		}
		return *c
	}
	if c := check(); c.Ok || c.Code == nil || *c.Code != "template_not_allowed" {
		t.Errorf("to someone who may have containers only: %+v", c)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE policies SET fields = fields || '{"workspace.kinds": ["lxc", "vm_linux"]}'`); err != nil {
		t.Fatal(err)
	}
	if c := check(); !c.Ok || len(c.Settings) != 0 {
		t.Errorf("to someone who may have virtual machines: %+v", c)
	}
}
