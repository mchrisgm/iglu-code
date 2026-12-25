package igloos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// cleaned is the agent in the copy of an igloo: it keeps what it was asked to
// clean, and runs look while it does.
type cleaned struct {
	*dialled
	asked []agentapi.SanitiseRequest
	look  func()
	err   error
	in    *agentapi.Contents // what it says of a Windows igloo, if not what Fake does
}

func (c *cleaned) Sanitise(ctx context.Context, req agentapi.SanitiseRequest) (agentapi.SanitiseReport, error) {
	c.asked = append(c.asked, req)
	if c.look != nil {
		c.look()
	}
	if c.err != nil {
		return agentapi.SanitiseReport{}, c.err
	}
	report, err := agentapi.Fake{}.Sanitise(ctx, req)
	if c.in != nil {
		report.Contents = c.in
	}
	return report, err
}

// publishing is a cluster with one saved igloo of Olga, who is in the group
// Quants, which Gil owns.
type publishing struct {
	*fixture
	p      *Provisioner
	agent  *cleaned
	host   *hostapi.Fake
	id     pgtype.UUID
	quants string
	gil    string
	igloo  Igloo
	mode   string
}

func publishingFrom(t *testing.T) *publishing { return publishingOf(t, false) }

func publishingOf(t *testing.T, windows bool) *publishing {
	t.Helper()
	f := newFixture(t, 20000, 20099)
	f.vm, f.windows = windows, windows
	x := &publishing{fixture: f, mode: "owner_approval", agent: &cleaned{dialled: &dialled{}}, host: hostapi.NewFake()}
	x.id = f.built(t, &dialled{})
	f.exec(t, "UPDATE templates SET status = 'current', name = 'Base', package_manifest_json = '{\"code-server\":\"4.99\",\"dpkg\":[{\"name\":\"git\",\"version\":\"1:2.47\"}]}'")
	f.exec(t, "INSERT INTO internal_ca (cert_pem, key_sealed) VALUES ('-----BEGIN CERTIFICATE-----', 'x') ON CONFLICT DO NOTHING")
	if _, err := f.Stop(context.Background(), x.id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	x.igloo = f.get(t, x.id)
	g := groups.New(f.pool)
	f.Groups, f.Barriers, f.Notices = g, barriers.New(f.pool, g), notify.New(f.pool)
	f.Drives = &datasources.Drives{Hosts: x.host.Hosts()}
	x.gil = x.person(t, "Gil Groupowner")
	x.quants = x.group(t, "Quants", x.gil, f.owner, x.gil)
	f.Dial = func(addr netip.AddrPort, pin, control string) Agent {
		x.agent.dial(addr, pin, control)
		return x.agent
	}
	x.p = NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	x.p.drillWait = 2 * time.Second
	return x
}

func (x *publishing) person(t *testing.T, name string) string {
	t.Helper()
	var id string
	if err := x.pool.QueryRow(context.Background(), "INSERT INTO users (display_name) VALUES ($1) RETURNING id::text", name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (x *publishing) group(t *testing.T, name, owner string, members ...string) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := x.pool.QueryRow(ctx, "INSERT INTO groups (name) VALUES ($1) RETURNING id::text", name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	x.exec(t, "INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)", id, owner)
	for _, m := range members {
		x.exec(t, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", id, m)
	}
	return id
}

func (x *publishing) draft(name string, in ...string) TemplateDraft {
	return TemplateDraft{Name: name, Description: "What the quants use", Note: "First one", OwnerGroup: in[0], Groups: in, Mode: x.mode, Most: 5}
}

// told are the titles of what someone was told about team templates.
func (x *publishing) told(t *testing.T, user string) []string {
	t.Helper()
	rows, err := x.pool.Query(context.Background(), "SELECT title FROM notifications WHERE user_id = $1 AND kind LIKE 'team_template.%' ORDER BY id", user)
	if err != nil {
		t.Fatal(err)
	}
	titles, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return titles
}

func by(user string) audit.Event { return audit.Event{Actor: audit.Actor{UserID: user}} }

// ask saves the igloo as a team template, or fails the test.
func (x *publishing) ask(t *testing.T, d TemplateDraft) Publishing {
	t.Helper()
	got, err := x.SaveAsTemplate(context.Background(), x.igloo, d, by(x.owner))
	if err != nil {
		t.Fatalf("SaveAsTemplate = %v", err)
	}
	return got
}

func (x *publishing) reload(t *testing.T, id pgtype.UUID) Publishing {
	t.Helper()
	got, err := x.Publishing(context.Background(), id.String())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// work runs one pass of the worker.
func (x *publishing) work(t *testing.T) {
	t.Helper()
	if err := x.p.publish(context.Background()); err != nil {
		t.Fatalf("publish = %v", err)
	}
}

// containers are the cluster's containers but for the official template and
// the igloo.
func (x *publishing) containers(t *testing.T) []proxmox.Resource {
	t.Helper()
	guests, err := x.fake.Resources(context.Background(), "vm")
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(guests, func(g proxmox.Resource) bool { return g.VMID == 9000 || g.VMID == int(x.igloo.Vmid.Int32) })
}

func (x *publishing) versions(t *testing.T) []TeamTemplate {
	t.Helper()
	all, err := x.TeamTemplates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestAnIglooBecomesATeamTemplateOnceItsGroupsOwnerApproves(t *testing.T) {
	ctx := context.Background()
	x := publishingFrom(t)
	x.agents(t, testKey)
	x.agent.look = func() { // the copy is shut in while it is cleaned
		in := x.containers(t)
		if len(in) != 1 {
			t.Errorf("%d containers while cleaning", len(in))
			return
		}
		c, _ := x.fake.Container(in[0].VMID)
		if c.Status != "running" || c.Config.Get("onboot") != "0" || !strings.Contains(c.Config.Get("tags"), "iglu-template") {
			t.Errorf("the copy is %s with %v", c.Status, c.Config)
		}
		for _, r := range c.Rules {
			if (r.Type == "out" && (r.Dport != "8788" || r.Dest != testNetwork.Internal.String())) || (r.Type == "in" && r.Dport != strconv.Itoa(agentapi.Port)) {
				t.Errorf("its firewall lets through %+v", r)
			}
		}
	}
	x.host.Scan = func(int) (hostapi.TemplateScan, error) {
		return hostapi.TemplateScan{Scanner: "trivy",
			Report: json.RawMessage(`{"SchemaVersion":2,"Results":[{"Vulnerabilities":[{"VulnerabilityID":"CVE-1","PkgName":"git","InstalledVersion":"1:2.47","FixedVersion":"1:2.48","Severity":"HIGH"}]}]}`),
			Dpkg:   []hostapi.TemplatePackage{{Name: "git", Version: "1:2.47"}, {Name: "jq", Version: "1.7"}}, Pip: []hostapi.TemplatePackage{{Name: "polars", Version: "1.17"}}}, nil
	}
	x.exec(t, "UPDATE templates SET gpu_driver = '535'")
	asked := x.ask(t, x.draft("quant-base", x.quants))
	if asked.Status != "queued" || !strings.HasPrefix(asked.TemplateID, "team-quant-base-") || asked.BasedOnTemplateID != x.igloo.TemplateID || asked.BasedOnVersion != x.igloo.TemplateVersion {
		t.Fatalf("asked = %+v", asked.TemplatePublish)
	}
	x.work(t)

	got := x.reload(t, asked.ID)
	if got.Status != "waiting" || got.Detail != "" || got.ScanProblem != "" {
		t.Fatalf("after the work it is %s (%s, %s)", got.Status, got.Detail, got.ScanProblem)
	}
	if len(x.agent.asked) != 1 || x.agent.asked[0].KeepWork || x.agent.asked[0].BuildID != asked.ID.String() || x.agent.asked[0].CA != "-----BEGIN CERTIFICATE-----" {
		t.Errorf("the agent was asked %+v", x.agent.asked)
	}
	if status, _ := x.statusOf(t, x.id); status != "stopped" {
		t.Errorf("the igloo itself is %s", status)
	}
	var sum ScanSummary
	var m Manifest
	if json.Unmarshal(got.VulnSummaryJson, &sum) != nil || sum.Fixable["high"] != 1 || json.Unmarshal(got.ManifestJson, &m) != nil || len(m.Dpkg) != 2 || len(m.Pip) != 1 || m.CodeServer != "4.99" {
		t.Errorf("the scan was kept as %s and %s", got.VulnSummaryJson, got.ManifestJson)
	}
	left := x.containers(t)
	if len(left) != 1 || !bool(left[0].Template) || left[0].Pool != "iglu" || int32(left[0].VMID) != got.TemplateVmid.Int32 || got.CopyVmid.Valid { //nolint:gosec // a test's id
		t.Fatalf("on the cluster: %+v, held %v and %v", left, got.CopyVmid, got.TemplateVmid)
	}
	if n := x.told(t, x.gil); len(n) != 1 || !strings.Contains(n[0], "quant-base") {
		t.Errorf("the owner of the group was told %+v", n)
	}
	if len(x.versions(t)) != 0 {
		t.Error("it can be used before anyone approved it")
	}

	// Neither who asked nor a member who owns nothing answers.
	member := x.person(t, "Mia Member")
	for _, who := range []string{x.owner, member} {
		if _, err := x.DecidePublishing(ctx, asked.ID.String(), true, "", false, by(who)); !refused(err, "not_yours") {
			t.Errorf("%s decided: %v", who, err)
		}
	}
	done, err := x.DecidePublishing(ctx, asked.ID.String(), true, "Fine", false, by(x.gil))
	if err != nil || done.Status != "published" || done.Version != "1" {
		t.Fatalf("approved = %+v, %v", done.TemplatePublish, err)
	}
	all := x.versions(t)
	if len(all) != 1 || all[0].ID != asked.TemplateID || all[0].Version != "1" || all[0].Status != "current" || all[0].OwnerGroupName != "Quants" ||
		all[0].AuthorName != "Olga Owner" || len(all[0].Groups) != 1 || all[0].Groups[0].Name != "Quants" || all[0].DiskGb == 0 {
		t.Fatalf("team templates = %+v", all)
	}
	latest, err := x.Templates(ctx)
	if err != nil || len(latest) != 2 || slices.ContainsFunc(latest, func(l LatestTemplate) bool { return l.GpuDriver != "535" }) {
		t.Errorf("its igloos cannot use the GPUs of the template it came from: %+v, %v", latest, err)
	}
	if x.host.SBOMs != nil {
		t.Error("the node took the word of a container's agent for what is in it")
	}
	for _, action := range []string{"team_template.request", "team_template.clean", "team_template.scan", "team_template.approve", "team_template.publish"} {
		if x.audits(t, action, "success") != 1 {
			t.Errorf("%s is in the audit log %d times", action, x.audits(t, action, "success"))
		}
	}
	if n := x.told(t, x.owner); len(n) != 1 || !strings.Contains(n[0], "quant-base") {
		t.Errorf("who asked was told %+v", n)
	}

	// An igloo made from it enrols with the key its agent was given.
	key := x.agent.asked[0].EnrolKey
	var ok bool
	if err := x.pool.QueryRow(ctx, "SELECT enrol_key_hash = $1 AND build_id = $2 FROM templates WHERE id = $3", keyHash(key), asked.ID.String(), asked.TemplateID).Scan(&ok); err != nil || !ok {
		t.Errorf("the template's key is not the one its agent has: %v, %v", ok, err)
	}
	x.work(t) // and nothing more happens
	if len(x.containers(t)) != 1 {
		t.Error("a later pass took the template away")
	}
}

func refused(err error, code string) bool {
	r, ok := errors.AsType[*Refusal](err)
	return ok && r.Code == code
}

func TestAutoPublishesUnlessACriticalFixIsMissingOrTheScanFailed(t *testing.T) {
	const critical = `{"SchemaVersion":2,"Results":[{"Vulnerabilities":[{"VulnerabilityID":"CVE-9","PkgName":"openssl","InstalledVersion":"3","FixedVersion":%q,"Severity":"CRITICAL"}]}]}`
	x := publishingFrom(t)
	x.agents(t, testKey)
	x.mode = "auto"
	for _, c := range []struct {
		name string
		scan func(int) (hostapi.TemplateScan, error)
		want string
	}{
		{"clean", nil, "published"},
		{"no-fix", scanned(strings.ReplaceAll(critical, "%q", `""`)), "published"},
		{"fix", scanned(strings.ReplaceAll(critical, "%q", `"4"`)), "waiting"},
		{"no-scanner", func(int) (hostapi.TemplateScan, error) {
			return hostapi.TemplateScan{Problem: "neither trivy nor grype is installed"}, nil
		}, "waiting"},
		{"no-host", func(int) (hostapi.TemplateScan, error) { return hostapi.TemplateScan{}, errors.New("refused") }, "waiting"},
	} {
		x.host.Scan = c.scan
		id := x.ask(t, x.draft("t-"+c.name, x.quants)).ID
		x.work(t)
		got := x.reload(t, id)
		if got.Status != c.want || (c.want == "waiting") != (got.Detail != "") {
			t.Errorf("%s: %s (%s)", c.name, got.Status, got.Detail)
		}
		if got.Status == "waiting" {
			if _, err := x.WithdrawPublishing(context.Background(), id.String(), by(x.owner)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func scanned(report string) func(int) (hostapi.TemplateScan, error) {
	return func(int) (hostapi.TemplateScan, error) {
		return hostapi.TemplateScan{Scanner: "trivy", Report: json.RawMessage(report)}, nil
	}
}

func TestADenialAWithdrawalAndAFailureLeaveNothingOnTheCluster(t *testing.T) {
	ctx := context.Background()
	x := publishingFrom(t)
	x.agents(t, testKey)

	id := x.ask(t, x.draft("one", x.quants)).ID
	if _, err := x.SaveAsTemplate(ctx, x.igloo, x.draft("two", x.quants), by(x.owner)); !refused(err, "publishing") {
		t.Errorf("a second publishing of the igloo = %v", err)
	}
	x.work(t)
	if _, err := x.DecidePublishing(ctx, id.String(), false, "", false, by(x.gil)); !refused(err, "reason_needed") {
		t.Errorf("a denial without a reason = %v", err)
	}
	got, err := x.DecidePublishing(ctx, id.String(), false, "Not like this", false, by(x.gil))
	if err != nil || got.Status != "denied" || got.Groups[0].Reason != "Not like this" {
		t.Fatalf("denied = %+v, %v", got, err)
	}
	x.work(t)
	if left := x.containers(t); len(left) != 0 {
		t.Errorf("after the denial: %+v", left)
	}

	// Withdrawn while it is cleaned.
	id = x.ask(t, x.draft("two", x.quants)).ID
	x.agent.look = func() {
		if _, err := x.WithdrawPublishing(ctx, id.String(), by(x.owner)); err != nil {
			t.Error(err)
		}
	}
	x.work(t)
	if got := x.reload(t, id); got.Status != "withdrawn" {
		t.Errorf("it is %s (%s)", got.Status, got.Detail)
	}
	if left := x.containers(t); len(left) != 0 {
		t.Errorf("after the withdrawal: %+v", left)
	}

	x.agent.look, x.agent.err = nil, errors.New("the copy keeps a file of root's")
	id = x.ask(t, x.draft("three", x.quants)).ID
	x.work(t)
	if got := x.reload(t, id); got.Status != "failed" || !strings.Contains(got.Detail, "a file of root's") {
		t.Errorf("it is %s (%s)", got.Status, got.Detail)
	}
	if left := x.containers(t); len(left) != 0 {
		t.Errorf("after the failure: %+v", left)
	}
	var held int
	if err := x.pool.QueryRow(ctx, "SELECT count(*) FROM ip_allocations WHERE igloo_id IS NULL AND released_at IS NULL").Scan(&held); err != nil || held != 0 {
		t.Errorf("%d addresses are still held, %v", held, err)
	}
	if n := x.told(t, x.owner); len(n) != 2 { // the denial and the failure; the withdrawal was theirs
		t.Errorf("who asked was told %+v", n)
	}
}

func TestPublishingGoesOnAfterItsServerStoppedAndGivesUpAfterThreeTries(t *testing.T) {
	x := publishingFrom(t)
	x.agents(t, testKey)
	id := x.ask(t, x.draft("quant-base", x.quants)).ID
	for range publishTries {
		ctx, stop := context.WithCancel(context.Background())
		x.agent.look = stop
		x.agent.err = context.Canceled
		if err := x.p.publish(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("cut short = %v", err)
		}
		if got := x.reload(t, id); got.Status != "cleaning" || !got.CopyVmid.Valid {
			t.Fatalf("cut short, it is %s with %v", got.Status, got.CopyVmid)
		}
	}
	x.agent.look, x.agent.err = nil, nil
	x.exec(t, "UPDATE template_publishes SET tries = 1")
	x.work(t)
	if got := x.reload(t, id); got.Status != "waiting" || len(x.containers(t)) != 1 {
		t.Fatalf("taken over, it is %s (%s) with %d containers", got.Status, got.Detail, len(x.containers(t)))
	}

	x.exec(t, "UPDATE template_publishes SET tries = 3, status = 'cleaning'")
	x.work(t)
	if got := x.reload(t, id); got.Status != "failed" || !strings.Contains(got.Detail, "stopped during it") || len(x.containers(t)) != 0 {
		t.Fatalf("after three tries it is %s (%s) with %d containers", got.Status, got.Detail, len(x.containers(t)))
	}
}

func TestTheNextVersionIsApprovedByEveryGroupThatHasTheTemplate(t *testing.T) {
	ctx := context.Background()
	x := publishingFrom(t)
	x.agents(t, testKey)
	rita := x.person(t, "Rita Riskowner")
	risk := x.group(t, "Risk", rita, x.owner)
	first := x.ask(t, x.draft("quant-base", x.quants, risk))
	x.work(t)
	if got, err := x.DecidePublishing(ctx, first.ID.String(), true, "", false, by(x.gil)); err != nil || got.Status != "waiting" {
		t.Fatalf("one of two owners: %s, %v", got.Status, err)
	}
	if got, err := x.DecidePublishing(ctx, first.ID.String(), true, "", false, by(rita)); err != nil || got.Status != "published" {
		t.Fatalf("both owners: %s, %v", got.Status, err)
	}

	// The publisher has left Risk since: it keeps the template all the same.
	x.exec(t, "DELETE FROM group_members WHERE group_id = $1 AND user_id = $2", risk, x.owner)
	d := x.draft("ignored", x.quants)
	d.Template, d.Note = first.TemplateID, "Newer polars"
	second := x.ask(t, d)
	if second.TemplateID != first.TemplateID || second.Name != "quant-base" || len(second.Groups) != 2 {
		t.Fatalf("the next version = %+v for %+v", second.TemplatePublish, second.Groups)
	}
	x.work(t)
	for _, who := range []string{x.gil, rita} {
		if _, err := x.DecidePublishing(ctx, second.ID.String(), true, "", false, by(who)); err != nil {
			t.Fatal(err)
		}
	}
	all := x.versions(t)
	if len(all) != 2 || all[0].Version != "2" || all[1].Version != "1" || all[0].VersionNote != "Newer polars" {
		t.Fatalf("versions = %+v", all)
	}
	latest, err := x.Templates(ctx)
	if err != nil || !slices.ContainsFunc(latest, func(l LatestTemplate) bool { return l.ID == first.TemplateID && l.Version == "2" }) {
		t.Errorf("new igloos get %+v, %v", latest, err)
	}
}

func TestWhatCannotBecomeATeamTemplate(t *testing.T) {
	ctx := context.Background()
	x := publishingFrom(t)
	other := x.group(t, "Strangers", x.gil)
	try := func(want string, change func(*TemplateDraft, *Igloo)) {
		t.Helper()
		d, ig := x.draft("quant-base", x.quants), x.igloo
		change(&d, &ig)
		if _, err := x.SaveAsTemplate(ctx, ig, d, by(x.owner)); !refused(err, want) {
			t.Errorf("wanted %s, got %v", want, err)
		}
	}
	try("off", func(d *TemplateDraft, _ *Igloo) { d.Mode = "off" })
	try("name", func(d *TemplateDraft, _ *Igloo) { d.Name = "Quant Base!" })
	try("group", func(d *TemplateDraft, _ *Igloo) { d.Groups = nil })
	try("group", func(d *TemplateDraft, _ *Igloo) { d.Groups = []string{other}; d.OwnerGroup = other })
	try("group", func(d *TemplateDraft, _ *Igloo) { d.OwnerGroup = other })
	try("not_saved", func(_ *TemplateDraft, ig *Igloo) { ig.Status = "running" })
	try("practice", func(_ *TemplateDraft, ig *Igloo) { ig.Practice = true })
	try("vm", func(_ *TemplateDraft, ig *Igloo) { ig.WorkspaceKind = "vm_linux" })
	try("template_limit", func(d *TemplateDraft, _ *Igloo) { d.Most = 0 })
	try("not_found", func(d *TemplateDraft, _ *Igloo) { d.Template = "team-gone-0000" })

	x.exec(t, "INSERT INTO group_quotas (group_id, team_templates) VALUES ($1, 0)", x.quants)
	try("team_full", func(*TemplateDraft, *Igloo) {})
	x.exec(t, "UPDATE group_quotas SET team_templates = 1")
	x.ask(t, x.draft("quant-base", x.quants))
	x.exec(t, "UPDATE template_publishes SET igloo_id = NULL")
	x.exec(t, "UPDATE group_quotas SET team_templates = 9")
	try("name_taken", func(*TemplateDraft, *Igloo) {})
	try("template_limit", func(d *TemplateDraft, _ *Igloo) { d.Name, d.Most = "another", 1 })

	x.exec(t, "UPDATE templates SET status = 'blocked'")
	try("template_blocked", func(d *TemplateDraft, _ *Igloo) { d.Name = "another" })
}

// What was right when it was asked for is looked at again before the disk is
// copied: the owner may have started the igloo or attached data to it since.
func TestTheIglooIsCheckedAgainBeforeItIsCopied(t *testing.T) {
	x := publishingFrom(t)
	x.agents(t, testKey)
	id := x.ask(t, x.draft("started", x.quants)).ID
	x.exec(t, "UPDATE igloos SET status = 'running' WHERE id = $1", x.id)
	x.work(t)
	if got := x.reload(t, id); got.Status != "failed" || !strings.Contains(got.Detail, "Save this igloo first") {
		t.Errorf("a running igloo: %s (%s)", got.Status, got.Detail)
	}
	x.exec(t, "UPDATE igloos SET status = 'saved' WHERE id = $1", x.id)

	d := x.draft("with-data", x.quants)
	d.KeepWork = true
	id = x.ask(t, d).ID
	x.exec(t, `WITH d AS (INSERT INTO data_sources (slug, name, type, environment, classification, auth_modes_allowed, discoverable)
			VALUES ('prices', 'Prices', 'postgres', 'prod', 'restricted', '{service}', true) RETURNING id)
			INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) SELECT $1, d.id, 'read', 'service' FROM d`, x.id)
	x.work(t)
	if got := x.reload(t, id); got.Status != "failed" || !strings.Contains(got.Detail, "Firm data is attached") {
		t.Errorf("with data and its work folder: %s (%s)", got.Status, got.Detail)
	}
	if _, err := x.SaveAsTemplate(context.Background(), x.igloo, d, by(x.owner)); !refused(err, "data_attached") {
		t.Errorf("asked with data and its work folder = %v", err)
	}
	if len(x.agent.asked) != 0 || len(x.containers(t)) != 0 {
		t.Error("a copy was made")
	}
	id = x.ask(t, x.draft("without-work", x.quants)).ID
	x.work(t)
	if got := x.reload(t, id); got.Status != "waiting" {
		t.Errorf("without the work folder: %s (%s)", got.Status, got.Detail)
	}
}

// What cannot be removed from the cluster yet holds up nothing but itself.
func TestALeftoverHoldsUpItsOwnPublishingOnly(t *testing.T) {
	x := publishingFrom(t)
	x.agents(t, testKey)
	made := x.released(t, "old", x.quants)
	x.mode = "owner_approval"
	id := x.ask(t, x.draft("new", x.quants)).ID
	// 9000 is the official template, which is not in Iglu's pool.
	x.exec(t, "UPDATE template_publishes SET status = 'packing', template_vmid = 9000, status_at = now() WHERE id = $1", id)
	if err := x.DeleteTeamTemplate(context.Background(), made.ID, "1", TemplateManager{Person: x.gil}, by(x.gil)); err != nil {
		t.Fatal(err)
	}
	if err := x.p.publish(context.Background()); err == nil || !strings.Contains(err.Error(), "9000") {
		t.Errorf("publish = %v", err)
	}
	if got := x.reload(t, id); got.Status != "packing" || got.Tries != 0 {
		t.Errorf("it is %s after %d tries", got.Status, got.Tries)
	}
	if left := x.containers(t); len(left) != 0 {
		t.Errorf("the deleted template is still there: %+v", left)
	}
}

// Whoever has a template's id in an igloo or a rule means that template, so
// the id is never given to another.
func TestATeamTemplateNeverGetsAnIDThatWasUsed(t *testing.T) {
	x := publishingFrom(t)
	x.exec(t, `INSERT INTO template_publishes (requested_by, igloo_name, template_id, next_version, name, keep_work, based_on_template_id, based_on_version, mode, status, ended_at)
		SELECT $1, 'x', 'team-quant-base-' || lpad(to_hex(n), 4, '0'), false, 'x', false, 'b', '1', 'auto', 'withdrawn', now() FROM generate_series(0, 64879) n`, x.owner)
	if got := x.ask(t, x.draft("quant-base", x.quants)); got.TemplateID < "team-quant-base-fd70" {
		t.Errorf("it got %s, which is taken", got.TemplateID)
	}
}

func TestABarrierKeepsATeamTemplateOnItsSide(t *testing.T) {
	ctx := context.Background()
	x := publishingFrom(t)
	x.agents(t, testKey)
	banking := x.group(t, "Banking", x.gil)
	x.exec(t, "INSERT INTO barriers (id, name, mode, enabled) VALUES ('11111111-1111-1111-1111-111111111111', 'Wall', 'block', true)")
	x.exec(t, "INSERT INTO barrier_sides (barrier_id, side, group_id) VALUES ('11111111-1111-1111-1111-111111111111', 'a', $1), ('11111111-1111-1111-1111-111111111111', 'b', $2)", x.quants, banking)
	id := x.ask(t, x.draft("quant-base", x.quants)).ID
	x.work(t)

	// Someone on the other side by then may not answer, and the publisher who is
	// put on both sides shares with neither.
	x.exec(t, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", banking, x.gil)
	x.exec(t, "DELETE FROM group_members WHERE group_id = $1 AND user_id = $2", x.quants, x.gil)
	if _, err := x.DecidePublishing(ctx, id.String(), true, "", false, by(x.gil)); !refused(err, "not_yours") {
		t.Errorf("an owner across the barrier = %v", err)
	}
	if seen, err := x.Publishes(ctx, x.gil, false); err != nil || len(seen) != 0 {
		t.Errorf("an owner across the barrier sees %+v, %v", seen, err)
	}
	across := x.person(t, "Mark Manager")
	x.exec(t, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", banking, across)
	if _, err := x.DecidePublishing(ctx, id.String(), true, "", true, by(across)); !refused(err, "barrier") {
		t.Errorf("a manager across the barrier = %v", err)
	}
	x.exec(t, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", banking, x.owner)
	manager := x.person(t, "Mona Manager")
	x.exec(t, "DELETE FROM group_owners WHERE group_id = $1", x.quants)
	got, err := x.DecidePublishing(ctx, id.String(), true, "", true, by(manager))
	if err != nil || got.Status != "failed" || !strings.Contains(got.Detail, "barrier") {
		t.Fatalf("published across a barrier: %s (%s), %v", got.Status, got.Detail, err)
	}
	if _, err := x.SaveAsTemplate(ctx, x.igloo, x.draft("second", x.quants), by(x.owner)); !refused(err, "barrier") {
		t.Errorf("asked across a barrier = %v", err)
	}
}

func TestAnUnansweredPublishingEndsAfterThirtyDays(t *testing.T) {
	x := publishingFrom(t)
	x.agents(t, testKey)
	id := x.ask(t, x.draft("quant-base", x.quants)).ID
	x.work(t)
	x.exec(t, "UPDATE template_publishes SET status_at = now() - interval '29 days'")
	x.work(t)
	if got := x.reload(t, id); got.Status != "waiting" {
		t.Fatalf("after 29 days it is %s", got.Status)
	}
	x.exec(t, "UPDATE template_publishes SET status_at = now() - interval '31 days'")
	x.work(t)
	if got := x.reload(t, id); got.Status != "withdrawn" || len(x.containers(t)) != 0 {
		t.Fatalf("after 31 days it is %s with %d containers", got.Status, len(x.containers(t)))
	}
	x.exec(t, "UPDATE template_publishes SET ended_at = now() - interval '91 days'")
	x.work(t)
	var n int
	if err := x.pool.QueryRow(context.Background(), "SELECT count(*) FROM template_publishes").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d publishes are kept, %v", n, err)
	}
}

func TestAnIglooUnderReviewBecomesNoTeamTemplate(t *testing.T) {
	x := publishingFrom(t)
	x.agents(t, testKey)
	id := x.ask(t, x.draft("quant-base", x.quants)).ID
	x.work(t)
	if _, err := x.Quarantine(t.Context(), x.igloo.ID.String(), "mining", false, by(x.gil)); err != nil {
		t.Fatal(err)
	}
	if _, err := x.DecidePublishing(t.Context(), id.String(), true, "", false, by(x.gil)); refusedAs(err) != "decided" {
		t.Errorf("approved afterwards: %v", err)
	}
	x.work(t)
	if got := x.reload(t, id); got.Status != "failed" || !strings.Contains(got.Detail, "under review") || len(x.containers(t)) != 0 || len(x.versions(t)) != 0 {
		t.Errorf("it is %s (%s), with %d containers and %d versions", got.Status, got.Detail, len(x.containers(t)), len(x.versions(t)))
	}
	if n := x.audits(t, "team_template.fail", audit.Failure); n != 1 {
		t.Errorf("%d team_template.fail records", n)
	}
	if told := x.told(t, x.owner); len(told) != 1 || told[0] != "quant-base could not be published" {
		t.Errorf("the author was told %q", told)
	}
}

func TestAFreezeHoldsPublishingUp(t *testing.T) {
	x := publishingFrom(t)
	x.agents(t, testKey)
	id := x.ask(t, x.draft("quant-base", x.quants)).ID
	x.Frozen = func(context.Context, pgtype.UUID, string) (string, error) { return "incident", nil }
	x.work(t)
	if got := x.reload(t, id); got.Status != "queued" || !strings.Contains(got.Detail, "incident") || got.Tries != 0 || len(x.containers(t)) != 0 {
		t.Fatalf("frozen, it is %s (%s) after %d tries", got.Status, got.Detail, got.Tries)
	}
	x.Frozen = nil
	x.work(t)
	if got := x.reload(t, id); got.Status != "waiting" || got.Detail != "" {
		t.Fatalf("after the freeze it is %s (%s)", got.Status, got.Detail)
	}
}

func TestAnSBOMIsKeptOrMadeFromThePackages(t *testing.T) {
	x := publishingFrom(t)
	x.agents(t, testKey)
	x.mode = "auto"
	x.host.Scan = func(int) (hostapi.TemplateScan, error) {
		return hostapi.TemplateScan{Scanner: "trivy", Report: json.RawMessage(`{"SchemaVersion":2}`), Dpkg: []hostapi.TemplatePackage{{Name: "jq", Version: "1.7"}}}, nil
	}
	x.ask(t, x.draft("quant-base", x.quants))
	x.work(t)
	var sbom []byte
	var ref string
	if err := x.pool.QueryRow(context.Background(), "SELECT sbom_json, sbom_ref FROM templates WHERE scope = 'team'").Scan(&sbom, &ref); err != nil {
		t.Fatal(err)
	}
	if CheckSBOM(sbom) != nil || !bytes.Contains(sbom, []byte(`"jq"`)) || !strings.HasPrefix(ref, "sha256:") {
		t.Errorf("the SBOM is %.200s (%s)", sbom, ref)
	}
}
