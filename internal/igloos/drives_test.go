package igloos

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// driveRules grant the research share by the service account and one
// folder of the team share with the person's own sign-in.
type driveRules struct{}

func (driveRules) For(context.Context, string) (map[string]entitlements.Field, error) {
	return map[string]entitlements.Field{"data.data_access": {Steps: []entitlements.Step{{Layer: entitlements.LayerGrant, Policy: "Data",
		Value: json.RawMessage(`[{"source": "slug:research", "mode": "read", "auth_mode": "service"},
			{"source": "slug:team", "mode": "read_write", "auth_mode": "user_password", "subpaths": ["\\Q4 Close"]}]`)}}}}, nil
}

func TestDrivesAreMountedOnTheNodeBeforeAStartAndTheirOwnReleasedAfterAStop(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, _ := f.running(t, generous)
	igloo := id.String()
	ig, err := f.Get(ctx, igloo)
	if err != nil {
		t.Fatal(err)
	}
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	keys, _ := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	creds := datasources.NewCredentials(f.pool, keys)
	broker := &datasources.Broker{Credentials: creds, Vault: secrets.Fake{"research-svc": `{"username": "svc-research", "password": "s3cret"}`},
		Checker: &datasources.Checker{Catalog: catalog, Access: access, Fields: driveRules{}, Decode: func(string, any) error { return nil }}}
	node := hostapi.NewFake()
	f.Drives = &datasources.Drives{Hosts: node.Hosts(), Broker: broker}
	research, err := catalog.Create(ctx, "research", datasources.Draft{Name: "Research", Type: "smb", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{UNC: `\\files.firm.example\research`, Domain: "FIRM", Seal: true},
		AuthModes: []string{"service"}, Secrets: datasources.SecretRefs{Read: "research-svc"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	team, err := catalog.Create(ctx, "team", datasources.Draft{Name: "Team", Type: "smb", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{UNC: `\\files.firm.example\team`}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, igloo, research, datasources.Use{Mode: "read", AuthMode: "service"}); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, igloo, team, datasources.Use{Mode: "read_write", AuthMode: "user_password"}); err != nil {
		t.Fatal(err)
	}
	vmid := int(ig.Vmid.Int32)
	prepare := func() {
		t.Helper()
		if err := f.prepareDrives(ctx, ig.ID, ig.OwnerID, ig.TemplateID, ig.SettingsJson, ig.Node, vmid); err != nil {
			t.Fatal(err)
		}
	}

	prepare() // no personal sign-in for the team share yet
	if b := node.Bound(vmid); len(b) != 1 || b[0].Name != "research" || b[0].Mode != "ro" {
		t.Fatalf("bound %+v", b)
	}
	attached, _ := access.Attachments(ctx, igloo)
	for _, a := range attached {
		if a.Source == "team" && (a.Status != "error" || !strings.HasPrefix(a.StatusReason, datasources.DriveFailed) || !strings.Contains(a.StatusReason, "Data credentials")) {
			t.Errorf("team without a sign-in: %s %q", a.Status, a.StatusReason)
		}
	}

	if _, err := f.pool.Exec(ctx, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
		VALUES ('\x02', $1, 'github', '', now(), now(), now() + interval '1 hour')`, f.owner); err != nil {
		t.Fatal(err)
	}
	if _, err := creds.Put(ctx, f.owner, []byte{2}, team, "olga", "pw-2", true); err != nil {
		t.Fatal(err)
	}
	prepare()
	b := node.Bound(vmid)
	if len(b) != 2 || b[1].Name != "team/q4-close" || b[1].Igloo != igloo || b[1].Mode != "rw" {
		t.Fatalf("bound %+v", b)
	}
	mounts, _ := node.ListMounts(ctx)
	if len(mounts) != 2 || mounts[0].Source != "//files.firm.example/team/Q4 Close" || mounts[0].Path != hostapi.DrivesRoot+"/igloo-"+igloo+"/team+q4-close" ||
		mounts[1].Path != hostapi.DrivesRoot+"/shared/research/ro" {
		t.Errorf("mounts %+v", mounts)
	}
	if node.Credentials() != 0 {
		t.Error("a credentials file outlived its mount")
	}
	var issued int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM data_credential_issues WHERE purpose = 'mount'`).Scan(&issued); err != nil || issued != 3 {
		t.Errorf("mount issuances %d, %v", issued, err)
	}

	f.releaseDrives(ctx, ig)
	if mounts, _ := node.ListMounts(ctx); len(mounts) != 1 || mounts[0].Path != hostapi.DrivesRoot+"/shared/research/ro" {
		t.Errorf("after the stop %+v", mounts)
	}

	// A virtual machine mounts its drives itself: its node is not asked, at a
	// start or before a move, and need not have iglu-hostd.
	f.exec(t, "UPDATE templates SET kind = 'vm_linux'")
	f.exec(t, "UPDATE igloos SET workspace_kind = 'vm_linux'")
	prepare()
	if err := f.reachDrives(ctx, ig, "pve9"); err != nil {
		t.Errorf("a move asked for %v", err)
	}
	if n := len(node.Bound(vmid)); n != 2 {
		t.Errorf("%d drives after a virtual machine's start, want the 2 from before", n)
	}
	if has, err := store.New(f.pool).IglooHasDrives(ctx, ig.ID); err != nil || has {
		t.Errorf("placement looks for a node with iglu-hostd: %t, %v", has, err)
	}
}

func TestTheAgentOfAVirtualMachineSaysWhatIsWrongWithItsDrives(t *testing.T) {
	r := &Reconciler{}
	for kind, st := range map[string]agentapi.Status{
		KindLinuxVM:   {Drives: map[string]string{"research": "Permission denied"}},
		KindWindowsVM: {Desktop: &agentapi.DesktopState{Drives: map[string]string{"research": "Permission denied"}}},
	} {
		vm := store.ReconcileTargetsRow{WorkspaceKind: kind}
		if got := r.driveStates(vm, nil, driveProblems(st)); len(got) != 1 || got["research"].Problem != "Permission denied" || got["research"].Bound {
			t.Errorf("%s: %+v", kind, got)
		}
		if got := r.driveStates(vm, nil, driveProblems(agentapi.Status{})); got == nil || len(got) != 0 {
			t.Errorf("%s with nothing wrong: %+v", kind, got)
		}
		if got := r.driveStates(vm, nil, nil); got != nil {
			t.Errorf("%s without an answer: %+v", kind, got)
		}
	}
}

func TestTheContainerConfigurationSaysWhichDrivesAreBound(t *testing.T) {
	r := &Reconciler{drives: &nodeDrives{used: map[string]bool{}, mounts: map[string][]hostapi.Mount{
		"pve1": {{Path: "/srv/iglu/drives/igloo-x/team+q4", Stale: true}}}}}
	got := r.driveStates(store.ReconcileTargetsRow{Node: "pve1"}, map[string]string{
		"mp0":    "/srv/iglu/drives/shared/research/ro,mp=/mnt/drives/research,backup=0,replicate=0,ro=1",
		"mp1":    "/srv/iglu/drives/igloo-x/team+q4,mp=/mnt/drives/team/q4,ro=0",
		"mp2":    "/opt/tools,mp=/opt/tools",
		"rootfs": "local-lvm:vm-1-disk-0,mp=/mnt/drives/fake",
	}, nil)
	if len(got) != 2 || !got["research"].Bound || got["research"].Unavailable || !got["team"].Bound || !got["team"].Unavailable {
		t.Errorf("states = %+v", got)
	}
	if !r.drives.used["/srv/iglu/drives/shared/research/ro"] || len(r.drives.used) != 2 {
		t.Errorf("used = %v", r.drives.used)
	}
}

func TestUnusedDriveMountsGoAfterAGraceAndStaleOnesAreTimed(t *testing.T) {
	ctx := context.Background()
	node := hostapi.NewFake()
	for _, d := range []hostapi.Drive{{Source: "research", Mode: "ro"}, {Source: "scratch", Mode: "rw"}} {
		if _, err := node.Mount(ctx, hostapi.MountRequest{Drive: d, Type: "nfs", Remote: "nas:/" + d.Source}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	f := newFixture(t, 20300, 20399)
	r := &Reconciler{svc: f.Service, Hosts: node.Hosts()}
	pass := func(incomplete bool) {
		t.Helper()
		r.readMounts(ctx, []store.ReconcileTargetsRow{{Node: "pve1"}})
		r.drives.used[hostapi.DrivesRoot+"/shared/research/ro"] = true // a running igloo binds research
		r.services.incomplete = incomplete
		r.driveUpkeep(ctx, now)
	}
	pass(false)
	now = now.Add(DriveUnusedFor + time.Minute)
	pass(true) // an igloo failed this pass: nothing is unmounted
	if m, _ := node.ListMounts(ctx); len(m) != 2 {
		t.Fatalf("unmounted after an incomplete pass: %+v", m)
	}
	pass(false)
	if m, _ := node.ListMounts(ctx); len(m) != 2 {
		t.Fatalf("unmounted before its grace after the incomplete pass: %+v", m)
	}
	now = now.Add(DriveUnusedFor)
	pass(false)
	if m, _ := node.ListMounts(ctx); len(m) != 1 || m[0].Path != hostapi.DrivesRoot+"/shared/research/ro" {
		t.Errorf("after the grace: %+v", m)
	}
}

// hoursRules grant the research share on weekdays from 07:00 to 20:00.
type hoursRules struct{}

func (hoursRules) For(context.Context, string) (map[string]entitlements.Field, error) {
	return map[string]entitlements.Field{"data.data_access": {Steps: []entitlements.Step{{Layer: entitlements.LayerGrant, Policy: "Data",
		Value: json.RawMessage(`[{"source": "slug:research", "mode": "read", "auth_mode": "service", "conditions": {"hours": "Mon-Fri 07:00-20:00"}}]`)}}}}, nil
}

func TestADriveOutsideItsHoursIsBoundClosedAndOpensWithItsWindow(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	id, _, _ := f.running(t, generous)
	igloo := id.String()
	ig, err := f.Get(ctx, igloo)
	if err != nil {
		t.Fatal(err)
	}
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	keys, _ := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	at := time.Date(2026, 12, 21, 6, 30, 0, 0, time.UTC) // a Monday, before the window
	checker := &datasources.Checker{Catalog: catalog, Access: access, Fields: hoursRules{}, Decode: func(string, any) error { return nil },
		Now: func() time.Time { return at }}
	broker := &datasources.Broker{Credentials: datasources.NewCredentials(f.pool, keys), Checker: checker,
		Vault: secrets.Fake{"research-svc": `{"username": "svc-research", "password": "s3cret"}`}}
	node := hostapi.NewFake()
	f.Drives = &datasources.Drives{Hosts: node.Hosts(), Broker: broker}
	research, err := catalog.Create(ctx, "research", datasources.Draft{Name: "Research", Type: "smb", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{UNC: `\\10.20.1.5\research`},
		AuthModes: []string{"service"}, Secrets: datasources.SecretRefs{Read: "research-svc"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, igloo, research, datasources.Use{Mode: "read", AuthMode: "service"}); err != nil {
		t.Fatal(err)
	}
	vmid := int(ig.Vmid.Int32)
	if err := f.prepareDrives(ctx, ig.ID, ig.OwnerID, ig.TemplateID, ig.SettingsJson, ig.Node, vmid); err != nil {
		t.Fatal(err)
	}
	if b := node.Bound(vmid); len(b) != 1 || b[0].Name != "research" {
		t.Fatalf("a drive outside its hours was not bound for its window: %+v", b)
	}
	f.Drives.Started(ctx, ig.Node, vmid, igloo)
	if got := node.Suspended(vmid); len(got) != 1 || got[0] != "research" {
		t.Fatalf("closed after the start: %v", got)
	}

	delivery := &datasources.Delivery{Checker: checker, Allowed: allowed}
	r := &Reconciler{svc: f.Service}
	row := store.ReconcileTargetsRow{ID: ig.ID, Node: ig.Node, Vmid: ig.Vmid}
	pass := func() []datasources.Changed {
		t.Helper()
		states := map[string]datasources.DriveState{"research": {Bound: true, Names: []string{"research"}}}
		_, changed, err := delivery.Deliver(ctx, igloo, f.owner, ig.TemplateID, nil, states)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.holdDrives(ctx, row, states); err != nil {
			t.Fatal(err)
		}
		return changed
	}
	if changed := pass(); len(changed) != 1 || changed[0].To != "outside_hours" || len(node.Suspended(vmid)) != 1 {
		t.Errorf("before the window: %+v, closed %v", changed, node.Suspended(vmid))
	}
	at = time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC)
	if changed := pass(); len(changed) != 1 || changed[0].To != "attached" || len(node.Suspended(vmid)) != 0 {
		t.Errorf("at the window's start: %+v, closed %v", changed, node.Suspended(vmid))
	}
	at = time.Date(2026, 12, 21, 19, 50, 0, 0, time.UTC)
	if changed := pass(); len(changed) != 1 || changed[0].Closes != "2026-12-21" || changed[0].To != "attached" {
		t.Errorf("ten minutes before the end: %+v", changed)
	}
	at = time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	if changed := pass(); len(changed) != 1 || changed[0].To != "outside_hours" || len(node.Suspended(vmid)) != 1 {
		t.Errorf("at the window's end: %+v, closed %v", changed, node.Suspended(vmid))
	}
	// Disabling the source closes its bound drive at the next pass (§8.1).
	at = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	if pass(); len(node.Suspended(vmid)) != 0 {
		t.Fatalf("the next morning: closed %v", node.Suspended(vmid))
	}
	if _, err := f.pool.Exec(ctx, `UPDATE data_sources SET enabled = false WHERE slug = 'research'`); err != nil {
		t.Fatal(err)
	}
	if changed := pass(); len(changed) != 1 || changed[0].To != "expired" || len(node.Suspended(vmid)) != 1 {
		t.Errorf("disabled: %+v, closed %v", changed, node.Suspended(vmid))
	}
}

// Another Iglu instance's start is known only from the database.
func TestADriveAnIglooIsStartingWithStaysMounted(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20400, 20499)
	node := hostapi.NewFake()
	if _, err := node.Mount(ctx, hostapi.MountRequest{Drive: hostapi.Drive{Source: "research", Mode: "ro"}, Type: "nfs", Remote: "nas:/research"}); err != nil {
		t.Fatal(err)
	}
	id := f.igloo(t, "one", "starting", 0, 0)
	research, err := datasources.NewCatalog(f.pool, func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }).
		Create(ctx, "research", datasources.Draft{Name: "Research", Type: "smb", Environment: "uat", Classification: "internal",
			Owners: []string{f.owner}, Config: datasources.Config{UNC: `\\files.firm.example\research`}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := datasources.NewAccess(f.pool).Attach(ctx, id.String(), research, datasources.Use{Mode: "read", AuthMode: "user_password"}); err != nil {
		t.Fatal(err)
	}
	f.exec(t, "UPDATE igloos SET node = 'pve1' WHERE id = $1", id)

	// This instance last saw the drive in use long ago and prepared nothing.
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	r := &Reconciler{svc: f.Service, Hosts: node.Hosts()}
	pass := func() int {
		t.Helper()
		r.readMounts(ctx, []store.ReconcileTargetsRow{{Node: "pve1"}})
		r.driveUpkeep(ctx, now)
		now = now.Add(DriveUnusedFor + time.Minute)
		m, err := node.ListMounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(m)
	}
	f.exec(t, "UPDATE igloos SET status = 'stopped' WHERE id = $1", id)
	pass()
	f.exec(t, "UPDATE igloos SET status = 'starting' WHERE id = $1", id)
	if pass() != 1 {
		t.Fatal("unmounted while an igloo that attaches it is starting")
	}
	f.exec(t, "UPDATE igloos SET status = 'stopped' WHERE id = $1", id)
	pass() // the grace starts again
	if pass() != 0 {
		t.Error("still mounted long after the igloo stopped")
	}
}
