package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// released publishes a team template of the igloo, shared with groups.
func (x *publishing) released(t *testing.T, name string, groups ...string) TeamTemplate {
	t.Helper()
	x.mode = "auto"
	id := x.ask(t, x.draft(name, groups...)).ID
	x.work(t)
	p := x.reload(t, id)
	for _, v := range x.versions(t) {
		if v.ID == p.TemplateID && v.Version == p.Version {
			return v
		}
	}
	t.Fatalf("%s is %s (%s)", name, p.Status, p.Detail)
	return TeamTemplate{}
}

func (x *publishing) mayUse(t *testing.T, person, template string, allowed ...string) bool {
	t.Helper()
	ok, err := x.MayUseTemplate(context.Background(), person, TemplateRights{Allowed: allowed}, template)
	if err != nil {
		t.Fatal(err)
	}
	list, err := x.TemplatesFor(context.Background(), person, TemplateRights{Allowed: allowed})
	if err != nil {
		t.Fatal(err)
	}
	if listed := slices.ContainsFunc(list, func(l LatestTemplate) bool { return l.ID == template }); listed != ok {
		t.Errorf("%s may use %s: %v, but it is listed: %v", person, template, ok, listed)
	}
	return ok
}

func TestATeamTemplateIsForMembersOfItsGroupsWhoMayUseItsBase(t *testing.T) {
	x := publishingFrom(t)
	x.agents(t, testKey)
	base := x.igloo.TemplateID
	made := x.released(t, "quant-base", x.quants)
	mia, nora, sam := x.person(t, "Mia Member"), x.person(t, "Nora Nested"), x.person(t, "Sam Stranger")
	x.exec(t, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", x.quants, mia)
	below := x.group(t, "Interns", x.gil, nora)
	x.exec(t, "INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)", below, x.quants)

	for _, c := range []struct {
		who     string
		allowed []string
		want    bool
	}{
		{mia, []string{base}, true},
		{nora, []string{base}, true},
		{mia, []string{"python-data"}, false},
		{mia, nil, false},
		{sam, []string{base}, false},
		{sam, []string{base, made.ID}, false}, // naming it in a policy opens nothing
		{mia, []string{made.ID}, false},
	} {
		if got := x.mayUse(t, c.who, made.ID, c.allowed...); got != c.want {
			t.Errorf("with %v: %v, want %v", c.allowed, got, c.want)
		}
	}
	if !x.mayUse(t, sam, base, base) || x.mayUse(t, sam, base) {
		t.Error("an official template is for whoever has it in their policy")
	}

	// The author was in a group that a barrier now keeps from Quants.
	other := x.group(t, "Banking", x.gil, x.owner)
	x.released(t, "from-both", x.quants)
	x.exec(t, "INSERT INTO barriers (id, name, mode, enabled) VALUES ('11111111-1111-1111-1111-111111111111', 'Wall', 'crossing_required', true)")
	x.exec(t, "INSERT INTO barrier_sides (barrier_id, side, group_id) VALUES ('11111111-1111-1111-1111-111111111111', 'a', $1), ('11111111-1111-1111-1111-111111111111', 'b', $2)", x.quants, other)
	if !x.mayUse(t, mia, made.ID, base) {
		t.Error("the barrier hides what was made on her own side")
	}
	for _, v := range x.versions(t) {
		if v.Name != "from-both" {
			continue
		}
		if x.mayUse(t, mia, v.ID, base) {
			t.Error("a team template reaches someone across a barrier")
		}
		theirs := x.igloo
		theirs.OwnerID = toUUID(mia)
		d := x.draft("", x.quants)
		d.Template = v.ID
		if _, err := x.SaveAsTemplate(context.Background(), theirs, d, by(mia)); !refused(err, "not_found") {
			t.Errorf("a next version across a barrier = %v", err)
		}
	}
}

func TestAnIglooFromATeamTemplateIsAtLeastAsBigAndIsRecorded(t *testing.T) {
	ctx := context.Background()
	x := publishingFrom(t)
	x.agents(t, testKey)
	made := x.released(t, "quant-base", x.quants)
	n := NewIgloo{Owner: x.gil, Name: "from-team", Template: made.ID, MaxIgloos: 5, MaxRunning: 5,
		Settings: map[string]json.RawMessage{"igloos.disk_gb": json.RawMessage("1"), "igloos.cores": json.RawMessage("1"), "igloos.memory_mb": json.RawMessage("1024")}}
	x.exec(t, "UPDATE templates SET disk_gb = 12 WHERE scope = 'team'")
	if _, err := x.Create(ctx, by(x.gil), n); !refused(err, "disk_too_small") {
		t.Fatalf("on a smaller disk = %v", err)
	}
	n.Settings["igloos.disk_gb"] = json.RawMessage("12")
	ig, err := x.Create(ctx, by(x.gil), n)
	if err != nil || ig.TemplateID != made.ID || ig.TemplateVersion != "1" {
		t.Fatalf("created %+v, %v", ig, err)
	}
	var based string
	if err := x.pool.QueryRow(ctx, "SELECT details_json->>'based_on' FROM audit_events WHERE action = 'igloo.create' AND target_id = $1", ig.ID.String()).Scan(&based); err != nil || based != made.BasedOnTemplateID {
		t.Errorf("recorded as based on %q, %v", based, err)
	}
}

func TestAnOfficialTemplateHasNoTeamTemplatesID(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	err := RegisterTemplate(context.Background(), f.pool, Template{ID: "team-quant-base-0001", Version: "1", Name: "x", Flavour: "base", VMID: 9100}, strings.Repeat("k", 40))
	if err == nil || !strings.Contains(err.Error(), "team-") {
		t.Errorf("registered with %v", err)
	}
}

func TestABlockedBaseDeprecatesTheTeamTemplatesMadeOfIt(t *testing.T) {
	ctx := context.Background()
	x := publishingFrom(t)
	x.agents(t, testKey)
	made := x.released(t, "quant-base", x.quants)
	if was, err := x.SetTemplateStatus(ctx, made.BasedOnTemplateID, made.BasedOnVersion, "blocked"); err != nil || was != "current" {
		t.Fatalf("blocked: was %s, %v", was, err)
	}
	got := x.versions(t)[0]
	if got.Status != "deprecated" || !strings.Contains(got.StatusNote, "blocked") {
		t.Errorf("it is %s: %s", got.Status, got.StatusNote)
	}
	for _, who := range []string{x.gil, x.owner} { // who owns its group, and its author
		if n := x.told(t, who); len(n) == 0 || !strings.Contains(n[len(n)-1], "quant-base") {
			t.Errorf("told %+v", n)
		}
	}

	owner := TemplateManager{Person: x.gil}
	if _, err := x.ChangeTeamTemplate(ctx, made.ID, "1", "current", owner, by(x.gil)); !refused(err, "template_blocked") {
		t.Errorf("current again on a blocked base = %v", err)
	}
	if _, err := x.SetTemplateStatus(ctx, made.BasedOnTemplateID, made.BasedOnVersion, "current"); err != nil {
		t.Fatal(err)
	}
	if got, err := x.ChangeTeamTemplate(ctx, made.ID, "1", "current", owner, by(x.gil)); err != nil || got.Status != "current" || got.StatusNote != "" {
		t.Errorf("current again: %+v, %v", got, err)
	}
}

func TestOwnersOfItsGroupLookAfterATeamTemplate(t *testing.T) {
	ctx := context.Background()
	x := publishingFrom(t)
	x.agents(t, testKey)
	rita := x.person(t, "Rita Riskowner")
	risk := x.group(t, "Risk", rita, x.owner)
	made := x.released(t, "quant-base", x.quants, risk)
	gil, admin := TemplateManager{Person: x.gil}, TemplateManager{Person: x.person(t, "Ada Admin"), All: true}

	for _, who := range []string{x.owner, rita} { // neither its author nor who owns another group it is shared with
		if _, err := x.ChangeTeamTemplate(ctx, made.ID, "1", "deprecated", TemplateManager{Person: who}, by(who)); !refused(err, "not_yours") {
			t.Errorf("deprecated by someone else = %v", err)
		}
	}
	if got, err := x.ChangeTeamTemplate(ctx, made.ID, "1", "blocked", gil, by(x.gil)); err != nil || got.Status != "blocked" {
		t.Fatalf("blocked: %+v, %v", got, err)
	}
	if _, err := x.ChangeTeamTemplate(ctx, made.ID, "1", "current", gil, by(x.gil)); !refused(err, "blocked") {
		t.Errorf("an owner lifts a block = %v", err)
	}
	if _, err := x.ChangeTeamTemplate(ctx, made.ID, "1", "current", admin, by(admin.Person)); !refused(err, "blocked") {
		t.Errorf("a block is lifted without approval = %v", err)
	}
	if _, err := x.SetTemplateStatus(ctx, made.ID, "1", "current"); err != nil { // Admin, Templates
		t.Errorf("an admin lifts a block = %v", err)
	}
	if _, err := x.ChangeTeamTemplate(ctx, made.ID, "7", "current", gil, by(x.gil)); !refused(err, "not_found") {
		t.Errorf("a version there is not = %v", err)
	}

	d := TemplateDetails{Name: "quant-tools", Description: "For pricing", Groups: []string{x.quants}}
	got, err := x.EditTeamTemplate(ctx, made.ID, d, gil, by(x.gil))
	if err != nil || got.Name != "quant-tools" || got.Description != "For pricing" || len(got.Groups) != 1 {
		t.Fatalf("edited: %+v, %v", got, err)
	}
	d.Groups = []string{x.quants, risk}
	if _, err := x.EditTeamTemplate(ctx, made.ID, d, gil, by(x.gil)); !refused(err, "group") {
		t.Errorf("shared with more groups = %v", err)
	}
	d.Groups = []string{}
	if _, err := x.EditTeamTemplate(ctx, made.ID, d, gil, by(x.gil)); !refused(err, "group") {
		t.Errorf("kept from its own group = %v", err)
	}
	d.Groups, d.Name = nil, "No Good"
	if _, err := x.EditTeamTemplate(ctx, made.ID, d, gil, by(x.gil)); !refused(err, "name") {
		t.Errorf("a bad name = %v", err)
	}
	if n := x.audits(t, "team_template.status", "success"); n != 1 {
		t.Errorf("%d status changes are recorded", n)
	}
	if n := x.audits(t, "team_template.edit", "success"); n != 1 {
		t.Errorf("%d edits are recorded", n)
	}
}

func TestADeletedVersionLeavesTheClusterOnceNoIglooIsBuiltFromIt(t *testing.T) {
	ctx := context.Background()
	x := publishingFrom(t)
	x.agents(t, testKey)
	made := x.released(t, "quant-base", x.quants)
	gil := TemplateManager{Person: x.gil}
	n := NewIgloo{Owner: x.gil, Name: "from-team", Template: made.ID, MaxIgloos: 5, MaxRunning: 5,
		Settings: map[string]json.RawMessage{"igloos.disk_gb": json.RawMessage("50"), "igloos.cores": json.RawMessage("1"), "igloos.memory_mb": json.RawMessage("1024")}}
	ig, err := x.Create(ctx, by(x.gil), n)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.DeleteTeamTemplate(ctx, made.ID, "1", TemplateManager{Person: x.owner}, by(x.owner)); !refused(err, "not_yours") {
		t.Errorf("deleted by someone else = %v", err)
	}
	if err := x.DeleteTeamTemplate(ctx, made.ID, "1", gil, by(x.gil)); err != nil {
		t.Fatal(err)
	}
	if len(x.versions(t)) != 0 || x.mayUse(t, x.gil, made.ID, made.BasedOnTemplateID) {
		t.Error("a deleted version can still be used")
	}
	// It keeps its container while the igloo is made, and while it waits for room.
	x.work(t)
	if len(x.containers(t)) != 1 {
		t.Fatal("its container went while an igloo is being made from it")
	}
	x.exec(t, "UPDATE igloos SET status = 'waiting', wait_action = 'create', wait_reason = 'cluster', wait_since = now(), wait_until = now() + interval '1 day' WHERE id = $1", ig.ID)
	x.work(t)
	if len(x.containers(t)) != 1 {
		t.Fatal("its container went while an igloo to be made from it waits for room")
	}
	x.exec(t, "UPDATE igloos SET status = 'stopped', wait_action = NULL, wait_since = NULL, wait_until = NULL WHERE id = $1", ig.ID)
	x.work(t)
	if left := x.containers(t); len(left) != 0 {
		t.Fatalf("still on the cluster: %+v", left)
	}
	var kept bool
	if err := x.pool.QueryRow(ctx, "SELECT container_gone_at IS NOT NULL AND enrol_key_hash IS NOT NULL FROM templates WHERE id = $1", made.ID).Scan(&kept); err != nil || !kept {
		t.Errorf("what its igloos enrol with is kept: %v, %v", kept, err)
	}
	if x.audits(t, "team_template.delete", "success") != 1 {
		t.Error("the deletion is not in the audit log")
	}
	if again := x.released(t, "quant-base", x.quants); again.ID == made.ID {
		t.Error("a new template took the deleted one's id")
	}
}

// An access review deletes a team template with all of its versions.
func TestEveryVersionIsDeletedAtOnce(t *testing.T) {
	x := publishingFrom(t)
	x.agents(t, testKey)
	made := x.released(t, "quant-base", x.quants)
	x.exec(t, `INSERT INTO templates (id, version, name, flavour, vmid, build_id, scope, owner_group_id, based_on_template_id, based_on_version, deleted_at)
		SELECT id, v, name, flavour, vmid + v::int, gen_random_uuid()::text, scope, owner_group_id, based_on_template_id, based_on_version, CASE v WHEN '2' THEN now() END
		FROM templates, unnest('{2,3}'::text[]) v WHERE id = $1`, made.ID)
	if err := x.DeleteTeamTemplate(context.Background(), made.ID, "", TemplateManager{Person: x.gil}, by(x.gil)); err != nil {
		t.Fatal(err)
	}
	var how string
	if err := x.pool.QueryRow(context.Background(), "SELECT details_json->>'versions' FROM audit_events WHERE action = 'team_template.delete'").Scan(&how); err != nil || how != "2" || len(x.versions(t)) != 0 {
		t.Errorf("%s deleted, %d left, %v", how, len(x.versions(t)), err)
	}
}

func TestTeamTemplatesAreScannedEveryNight(t *testing.T) {
	x := publishingFrom(t)
	x.agents(t, testKey)
	made := x.released(t, "quant-base", x.quants)
	scans := 0
	x.host.Scan = func(vmid int) (hostapi.TemplateScan, error) {
		if scans++; vmid != int(made.Vmid) {
			t.Errorf("scanned container %d", vmid)
		}
		return hostapi.TemplateScan{Scanner: "trivy",
			Report: json.RawMessage(`{"SchemaVersion":2,"Results":[{"Vulnerabilities":[{"VulnerabilityID":"CVE-9","PkgName":"openssl","InstalledVersion":"3","FixedVersion":"4","Severity":"CRITICAL"}]}]}`)}, nil
	}
	rescan := func(after time.Duration) {
		t.Helper()
		x.p.svc.Now = func() time.Time { return time.Now().Add(after) }
		if err := x.p.rescanTemplates(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	rescan(time.Hour)
	if scans != 0 {
		t.Fatal("scanned again within the day")
	}
	rescan(25 * time.Hour)
	if got := x.versions(t)[0]; scans != 1 || got.Status != "deprecated" || !strings.Contains(got.StatusNote, "vulnerabilit") {
		t.Fatalf("after %d scans it is %s: %s", scans, got.Status, got.StatusNote)
	}
	if n := x.told(t, x.gil); len(n) == 0 || !strings.Contains(n[len(n)-1], "quant-base") {
		t.Errorf("the owner of its group was told %+v", n)
	}
	x.exec(t, "UPDATE templates SET rescanned_at = now() - interval '2 days' WHERE scope = 'team'")
	x.host.Scan = func(int) (hostapi.TemplateScan, error) { return hostapi.TemplateScan{}, errors.New("off") }
	if err := x.p.rescanTemplates(context.Background()); err != nil {
		t.Errorf("a scan that fails stops the others: %v", err)
	}
}
