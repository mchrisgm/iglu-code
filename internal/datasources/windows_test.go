package datasources

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/secrets"
)

// A Windows igloo connects its network drives itself, so Iglu gives its agent
// the sign-in, and opens the way to the file server (spec §12.18).
func TestAVirtualMachineConnectsItsOwnDrives(t *testing.T) {
	ctx := context.Background()
	pool, person := accessDB(t)
	olga := person("olga", "")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO templates (id, version, name, flavour, status, vmid, kind, apps) VALUES
		('windows-11', '1', 'Windows 11', 'windows', 'current', 9100, 'vm_windows', '{desktop}'), ('base', '1', 'Base', 'base', 'current', 9101, 'lxc', '{vscode}'),
		('linux-vm', '1', 'Linux virtual machine', 'base', 'current', 9102, 'vm_linux', '{vscode}')`)
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog := NewCatalog(pool, allowed)
	add := func(slug string, d Draft) Source {
		t.Helper()
		d.Name, d.Environment, d.Classification, d.Owners, d.Enabled = slug, "uat", "internal", []string{olga}, true
		src, err := catalog.Create(ctx, slug, d)
		if err != nil {
			t.Fatal(err)
		}
		return src
	}
	research := add("research", Draft{Type: "smb", AuthModes: []string{"service"}, Secrets: SecretRefs{Read: "research-svc"},
		Config: Config{UNC: `\\10.20.1.5\research`, Domain: "FIRM"}})
	folders := Config{UNC: `\\10.20.1.5\desks`, Domain: "FIRM", SubpathsAllowed: []string{`\Quant`, `\Rates\Daily`}}
	add("desks", Draft{Type: "smb", AuthModes: []string{"service", "user_password"}, Secrets: SecretRefs{Read: "research-svc"}, Config: folders})
	add("rates", Draft{Type: "smb", AuthModes: []string{"service"}, Secrets: SecretRefs{Read: "research-svc"}, Config: Config{UNC: `\\10.20.1.5\rates`, SubpathsAllowed: []string{`\Daily`}}})
	add("archive", Draft{Type: "nfs", AuthModes: []string{"anonymous"}, Config: Config{Server: "10.20.1.6", Export: "/archive"}})
	add("prices", Draft{Type: "postgres", AuthModes: []string{"service"}, Secrets: SecretRefs{Read: "research-svc"}, Config: Config{Host: "10.20.1.7", Database: "p"}})
	c := &Checker{Catalog: catalog, Access: NewAccess(pool), Decode: func(string, any) error { return errors.New("unset") },
		Fields: held(`[{"source":"slug:research","mode":"read","auth_mode":"service","conditions":{"require_command_audit":true}},
			{"source":"slug:archive","mode":"read","auth_mode":"anonymous"}, {"source":"slug:prices","mode":"read","auth_mode":"service"},
			{"source":"slug:desks","mode":"read","auth_mode":"service"}, {"source":"slug:desks","mode":"read","auth_mode":"user_password"}, {"source":"slug:rates","mode":"read","auth_mode":"service"}]`)}

	recorded := map[string]json.RawMessage{"audit.session_recording": []byte(`"on"`)}
	admin := map[string]json.RawMessage{"audit.session_recording": []byte(`"on"`), "features.sudo": []byte("true")}
	for _, x := range []struct {
		slug, template string
		settings       map[string]json.RawMessage
		want           string
	}{
		{"research", "windows-11", recorded, ""},
		{"research", "windows-11", nil, "Only with command audit on"},
		{"research", "base", recorded, "Only with command audit on"}, // which records no desktop
		{"research", "windows-11", admin, NoWindowsAdmin},
		{"prices", "windows-11", admin, NoWindowsAdmin}, // as every other shared account
		{"prices", "windows-11", nil, ""},
		{"prices", "base", admin, ""},
		// Windows would open the whole share, and more, to a shared account.
		{"rates", "windows-11", nil, NoWindowsFolder},
		{"rates", "base", nil, ""},
		{"desks", "windows-11", admin, ""}, // the person's own rule for it
		{"archive", "windows-11", nil, NoMachineNFS},
		{"archive", "linux-vm", nil, NoMachineNFS},
		{"archive", "base", nil, ""},
		// Root in a virtual machine can read what its agent signs in with. Only
		// the allowed folders are mounted, as in a container.
		{"rates", "linux-vm", nil, ""},
		{"rates", "linux-vm", admin, NoMachineAdmin},
		{"desks", "linux-vm", admin, ""},
		{"prices", "linux-vm", admin, ""},
	} {
		ch, err := c.For(ctx, olga, "", x.template, x.settings)
		if err != nil {
			t.Fatal(err)
		}
		_, _, no, err := c.Choose(ctx, ch, x.slug, "read")
		if err != nil {
			t.Fatal(err)
		}
		if got := no; (got == nil) != (x.want == "") || got != nil && !slices.Equal(got.Unmet, []string{x.want}) {
			t.Errorf("%s in %s with %v: %+v, want %q", x.slug, x.template, x.settings, got, x.want)
		}
	}

	var igloo string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, template_id, template_version, status) VALUES ($1, 'desk', 'windows-11', '1', 'running') RETURNING id::text`, olga).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Access.Attach(ctx, igloo, research, Use{Mode: "read", AuthMode: "service"}); err != nil {
		t.Fatal(err)
	}
	d := &Delivery{Checker: c, Allowed: allowed}
	deliver := func(drives map[string]DriveState) (Reach, Attachment) {
		t.Helper()
		reach, _, err := d.Deliver(ctx, igloo, olga, "windows-11", recorded, drives)
		if err != nil || len(reach) != 1 {
			t.Fatalf("reach %+v, %v", reach, err)
		}
		at, err := c.Access.Attachments(ctx, igloo)
		if err != nil || len(at) != 1 {
			t.Fatal(at, err)
		}
		return reach[0], at[0]
	}
	reach, at := deliver(map[string]DriveState{})
	if !slices.Equal(reach.To, []netip.AddrPort{netip.MustParseAddrPort("10.20.1.5:445")}) || at.Status != "attached" || at.StatusReason != "" {
		t.Errorf("opens %v; %s %q", reach.To, at.Status, at.StatusReason)
	}
	set := reach.File.Settings
	if set["unc"] != "//10.20.1.5/research" || set["paths"] != "" || set["domain"] != "FIRM" {
		t.Errorf("settings %v", set)
	}
	if f := fileOf(Source{Type: "smb", Config: folders}, Use{}, "vm_windows"); f.Settings["paths"] != "/Quant|/Rates/Daily" {
		t.Errorf("folders %v", f.Settings)
	}
	// What its agent says went wrong is shown, and stays while it is silent.
	const problem = "R: The network path was not found."
	if _, at = deliver(map[string]DriveState{"research": {Problem: problem}}); at.Status != "attached" || at.StatusReason != problem {
		t.Errorf("%s %q", at.Status, at.StatusReason)
	}
	if _, at = deliver(nil); at.StatusReason != problem {
		t.Errorf("without an answer: %q", at.StatusReason)
	}
	if _, at = deliver(map[string]DriveState{}); at.StatusReason != "" {
		t.Errorf("once it is connected: %q", at.StatusReason)
	}

	b := &Broker{Checker: c, Vault: secrets.Fake{"research-svc": `{"username": "svc-research", "password": "s3cret"}`}}
	who := Requester{IglooID: igloo, Owner: olga, Template: "windows-11", Status: "running", OwnerActive: true, Settings: recorded}
	if got, err := b.Issue(ctx, who, "research", agentapi.DriveMountPurpose); err != nil || got.Username != "svc-research" || got.Password != "s3cret" {
		t.Errorf("the agent of a Windows igloo got %+v, %v", got, err)
	}
	if _, err := b.Issue(ctx, who, "research", "connect"); !errors.Is(err, errDrive) {
		t.Errorf("a program in the igloo got %v", err)
	}
	// Whoever was its administrator may have left something behind that reads passwords.
	exec("UPDATE igloos SET had_admin = true WHERE id = $1", igloo)
	if _, err := b.Issue(ctx, who, "research", agentapi.DriveMountPurpose); err == nil {
		t.Error("a former administrator's igloo got a shared account")
	}
	if reach, _, err := d.Deliver(ctx, igloo, olga, "windows-11", recorded, map[string]DriveState{}); err != nil || len(reach) != 0 {
		t.Errorf("opens %+v, %v", reach, err)
	}
	if at, err := c.Access.Attachments(ctx, igloo); err != nil || at[0].Status != "blocked" || at[0].StatusReason != NoWindowsAfter+"." {
		t.Errorf("%+v, %v", at, err)
	}

	// The agent of a Linux virtual machine mounts the folders itself.
	exec("UPDATE templates SET kind = 'vm_linux' WHERE id = 'windows-11'")
	exec("UPDATE igloos SET workspace_kind = 'vm_linux', had_admin = false WHERE id = $1", igloo)
	who.Settings = map[string]json.RawMessage{"audit.command_audit": []byte(`"commands"`)}
	reach2, _, err := d.Deliver(ctx, igloo, olga, "windows-11", who.Settings, map[string]DriveState{"research": {Problem: "Permission denied"}})
	if err != nil || len(reach2) != 1 || !slices.Equal(reach2[0].To, reach.To) || reach2[0].File.Settings["domain"] != "FIRM" ||
		!slices.Equal(reach2[0].File.Shares, []agentapi.DriveShare{{Remote: "//10.20.1.5/research", Version: "3.1.1", NoDFS: true}}) {
		t.Errorf("a Linux virtual machine: %+v, %v", reach2, err)
	}
	if at, err := c.Access.Attachments(ctx, igloo); err != nil || at[0].Status != "attached" || at[0].StatusReason != "Permission denied" {
		t.Errorf("%+v, %v", at, err)
	}
	if f := fileOf(Source{Type: "smb", Config: folders}, Use{Mode: "read"}, "vm_linux"); len(f.Shares) != 2 || f.Shares[1].Sub != "rates-daily" || f.Shares[1].Remote != "//10.20.1.5/desks/Rates/Daily" {
		t.Errorf("folders %+v", f.Shares)
	}
	if got, err := b.Issue(ctx, who, "research", agentapi.DriveMountPurpose); err != nil || got.Password != "s3cret" {
		t.Errorf("its agent got %+v, %v", got, err)
	}
	if _, err := b.Issue(ctx, who, "research", "connect"); !errors.Is(err, errDrive) {
		t.Errorf("a program in it got %v", err)
	}
	// Once its owner has been root, their programs may read what is kept there.
	exec(`UPDATE igloos SET settings_json = '{"features.sudo": true}' WHERE id = $1`, igloo)
	exec(`UPDATE igloos SET settings_json = '{"features.sudo": false}' WHERE id = $1`, igloo)
	if _, _, err := d.Deliver(ctx, igloo, olga, "windows-11", who.Settings, map[string]DriveState{}); err != nil {
		t.Fatal(err)
	}
	if at, err := c.Access.Attachments(ctx, igloo); err != nil || at[0].Status != "blocked" || at[0].StatusReason != NoMachineAfter+"." {
		t.Errorf("%+v, %v", at, err)
	}
	// In a container the node signs in, so an igloo has no use for the password.
	exec("UPDATE templates SET kind = 'lxc'")
	who.Settings = map[string]json.RawMessage{"audit.command_audit": []byte(`"commands"`)}
	if _, err := b.Issue(ctx, who, "research", agentapi.DriveMountPurpose); !errors.Is(err, errDrive) {
		t.Errorf("a container got %v", err)
	}
}
