package igloos

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// dialled records how Iglu reached the agent.
type dialled struct {
	assistedAgent
	addr          netip.AddrPort
	pin, control  string
	down          bool
	statusAnswers int
	onStatus      func() // runs while the agent says how it is
	froze         int
	freezeErr     error
	editor        []agentapi.EditorInfo
	editorHash    string
	editorErr     error
	inside        []agentapi.Collab // what SetCollab was told
	insideHash    string
	old           bool // from before protocols were numbered
	hooks         []agentapi.HooksRequest
	hooksErr      error
	hooksHash     string
	hookBlocks    map[string]int
	secretEvents  []agentapi.SecretEvent
	keptWorking   *time.Time
	applied       []agentapi.Config
	synced        int
	cloned        []agentapi.CloneRequest
	percent       int
	cloneErr      error
	inits         []agentapi.InitRepoRequest
	initErr       error
	repos         []agentapi.RepoStatus
	unread        int
	prUpdates     []agentapi.PRUpdate
	prErr         error
	drift         []string
	secrets       []agentapi.Secrets
	data          []agentapi.Data
	patched       int
	patch         agentapi.Patched
	patchErr      error
	runtimesErr   error
	onRuntimes    func() // runs while the agent installs languages
	onClone       func() // runs while the agent clones
	// aroundRestore runs before and after the agent reads a work folder.
	aroundRestore func(after bool)
	repoPins      agentapi.Pins
	workSize      int64
	workErr       error
	workStream    io.Reader
	restored      []agentapi.Restored
	runtimes      []agentapi.RuntimesRequest
	pins          map[string]string
	rotations     []agentapi.Credentials
	// accepts, if set, is the only control token the agent answers;
	// rotateLost makes the answer to /rotate go missing, after the agent
	// took the new tokens ("after") or before it did ("before").
	accepts, rotateLost string
	// unknown runs when the agent refuses another control token.
	unknown  func()
	apps     []agentapi.AppsRequest
	appsDown string // an app that will not start
	sites    []agentapi.SitesRequest
	sitesErr error
	own      own
	setups   []agentapi.SetupStep
	setupErr error
	jobLog   []byte
	// desktops are the passwords given to a Windows igloo, and desktop what
	// its agent says of itself.
	desktops   []agentapi.Desktop
	desktop    *agentapi.DesktopState
	desktopErr error
}

func (d *dialled) SetDesktop(_ context.Context, x agentapi.Desktop) (agentapi.DesktopReady, error) {
	d.desktops = append(d.desktops, x)
	return agentapi.DesktopReady{CertSHA256: strings.Repeat("ab", 32)}, d.desktopErr
}

func (d *dialled) Tunnel(context.Context, int) (agentapi.Stream, error) {
	return nil, errors.New("no tunnels in this test")
}

func (d *dialled) PersonConn(ctx context.Context, person, app string) (agentapi.Stream, error) {
	return agentapi.Fake{}.PersonConn(ctx, person, app)
}

func (d *dialled) SSHSession(ctx context.Context, req agentapi.SSHSession) (agentapi.SSHReady, error) {
	return agentapi.Fake{}.SSHSession(ctx, req)
}

func (d *dialled) ApplySites(ctx context.Context, req agentapi.SitesRequest) (agentapi.SitesApplied, error) {
	d.sites = append(d.sites, req)
	if d.sitesErr != nil {
		return agentapi.SitesApplied{}, d.sitesErr
	}
	return agentapi.Fake{}.ApplySites(ctx, req)
}

func (d *dialled) SnapshotFolder(ctx context.Context, req agentapi.SnapshotRequest) (io.ReadCloser, error) {
	return agentapi.Fake{}.SnapshotFolder(ctx, req)
}

func (d *dialled) ListeningPorts(ctx context.Context) (agentapi.Ports, error) {
	return agentapi.Fake{}.ListeningPorts(ctx)
}

// assistedAgent has what assistants ask of an agent, which no test here does.
type assistedAgent interface {
	StartCommand(ctx context.Context, j agentapi.JobStart) error
	CommandState(ctx context.Context, id string, from int64) (agentapi.CommandState, error)
	StopCommand(ctx context.Context, id string) error
	ChangeFile(ctx context.Context, c agentapi.FileChange) (agentapi.FileChanged, error)
}

func (d *dialled) StartJob(ctx context.Context, j agentapi.JobStart) error {
	return agentapi.Fake{}.StartJob(ctx, j)
}

func (d *dialled) RunSetup(_ context.Context, s agentapi.SetupStep) error {
	d.setups = append(d.setups, s)
	return d.setupErr
}

func (d *dialled) CancelJob(context.Context, string) error { return nil }

func (d *dialled) FreezeJobs(context.Context) error {
	d.froze++
	return d.freezeErr
}

func (d *dialled) JobLog(context.Context, string) ([]byte, error) { return d.jobLog, nil }

func (d *dialled) Files(context.Context, string) (agentapi.Listing, error) {
	return agentapi.Listing{}, nil
}

func (d *dialled) WorkFiles(ctx context.Context, path string) (agentapi.Listing, error) {
	return agentapi.Fake{}.WorkFiles(ctx, path)
}

func (d *dialled) SharedFiles(ctx context.Context, path string) (agentapi.Listing, error) {
	return agentapi.Fake{}.SharedFiles(ctx, path)
}

func (d *dialled) SharedFile(ctx context.Context, path string) (agentapi.FileContent, error) {
	return agentapi.Fake{}.SharedFile(ctx, path)
}

func (d *dialled) SharedLog(ctx context.Context, dir string) (agentapi.Log, error) {
	return agentapi.Fake{}.SharedLog(ctx, dir)
}

func (d *dialled) StageFiles(ctx context.Context, req agentapi.StageRequest) (io.ReadCloser, error) {
	return agentapi.Fake{}.StageFiles(ctx, req)
}

func (d *dialled) File(context.Context, string) (agentapi.FileContent, error) {
	return agentapi.FileContent{}, nil
}

func (d *dialled) Update(context.Context, agentapi.Update) error { return nil }

func (d *dialled) Rotate(_ context.Context, creds agentapi.Credentials) error {
	if d.down {
		return errors.New("connection refused")
	}
	d.rotations = append(d.rotations, creds)
	if d.rotateLost != "before" && d.accepts != "" {
		d.accepts = creds.Control
	}
	if d.rotateLost != "" {
		return errors.New("the agent cannot be reached: i/o timeout")
	}
	return nil
}

func (d *dialled) ApplyApps(ctx context.Context, req agentapi.AppsRequest) (agentapi.AppsApplied, error) {
	d.apps = append(d.apps, req)
	out, err := agentapi.Fake{}.ApplyApps(ctx, req)
	for i := range out.Apps {
		if out.Apps[i].App == d.appsDown {
			out.Apps[i] = agentapi.AppState{App: d.appsDown, Error: "exited with status 1"}
		}
	}
	return out, err
}

func (d *dialled) ApplyRuntimes(ctx context.Context, req agentapi.RuntimesRequest) (agentapi.RuntimesApplied, error) {
	d.runtimes = append(d.runtimes, req)
	if d.onRuntimes != nil {
		d.onRuntimes()
	}
	if d.runtimesErr != nil {
		return agentapi.RuntimesApplied{}, d.runtimesErr
	}
	return agentapi.Fake{}.ApplyRuntimes(ctx, req)
}

func (d *dialled) Pins(context.Context) (agentapi.Pins, error) { return d.repoPins, nil }

func (d *dialled) Sync(context.Context) error {
	if d.down {
		return errors.New("connection refused")
	}
	d.synced++
	return nil
}

func (d *dialled) ApplyConfig(_ context.Context, cfg agentapi.Config) (agentapi.Applied, error) {
	d.applied = append(d.applied, cfg)
	return agentapi.Applied{}, nil
}

func (d *dialled) ApplySecrets(_ context.Context, s agentapi.Secrets) error {
	d.secrets = append(d.secrets, s)
	return nil
}

func (d *dialled) ApplyData(_ context.Context, x agentapi.Data) error {
	d.data = append(d.data, x)
	return nil
}

func (d *dialled) Sanitise(ctx context.Context, req agentapi.SanitiseRequest) (agentapi.SanitiseReport, error) {
	return agentapi.Fake{}.Sanitise(ctx, req)
}

func (d *dialled) dial(addr netip.AddrPort, pin, control string) Agent {
	d.addr, d.pin, d.control = addr, pin, control
	return d
}

func (d *dialled) Status(context.Context) (agentapi.Status, error) {
	if d.down {
		return agentapi.Status{}, errors.New("connection refused")
	}
	if d.accepts != "" && d.control != d.accepts {
		if d.unknown != nil {
			d.unknown()
		}
		return agentapi.Status{}, errors.New("the agent answered 401 Unauthorized to GET /status")
	}
	d.statusAnswers++
	if d.onStatus != nil {
		d.onStatus()
	}
	drift := d.drift
	d.drift = nil
	protocol := agentapi.Protocol
	if d.old {
		protocol = 0
	}
	return agentapi.Status{Version: "2026.12.1", Protocol: protocol, Repos: d.repos, ReposUnread: d.unread, PackageDrift: drift, EditorHash: d.editorHash, CollabHash: d.insideHash, KeptWorkingAt: d.keptWorking, HooksHash: d.hooksHash, HookBlocks: d.hookBlocks, SecretEvents: d.secretEvents, Desktop: d.desktop}, nil
}

func (d *dialled) SetEditor(_ context.Context, info agentapi.EditorInfo) error {
	if d.editorErr != nil {
		return d.editorErr
	}
	d.editor = append(d.editor, info)
	d.editorHash = agentapi.EditorHash(info)
	return nil
}

func (d *dialled) SetCollab(_ context.Context, req agentapi.Collab) error {
	d.inside = append(d.inside, req)
	d.insideHash = agentapi.CollabHash(req)
	return nil
}

func (d *dialled) ApplyHooks(_ context.Context, req agentapi.HooksRequest) error {
	if d.hooksErr != nil {
		return d.hooksErr
	}
	d.hooks = append(d.hooks, req)
	d.hooksHash = agentapi.HooksHash(req)
	return nil
}

// enrolled builds an igloo, enrols it and returns its credentials and a
// provisioner whose agent calls d answers.
func (f *fixture) enrolled(t *testing.T, d *dialled) (pgtype.UUID, agentapi.Credentials, *Provisioner) {
	t.Helper()
	id, req := f.starting(t)
	creds, err := f.Enrol(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	f.Dial, f.agentWait, f.retry = d.dial, 50*time.Millisecond, 10*time.Millisecond
	return id, creds, p
}

func TestAnEnrolledIglooIsConfiguredSnapshottedAndRunning(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id, creds, p := f.enrolled(t, d)

	if took, err := p.Next(ctx); err != nil || !took {
		t.Fatalf("Next = %v, %v", took, err)
	}
	if status, reason := f.statusOf(t, id); status != "running" || reason != "" {
		t.Fatalf("status %s (%s)", status, reason)
	}
	if d.addr != netip.MustParseAddrPort("10.77.0.3:8081") || d.pin != testCertPin || d.control != creds.Control {
		t.Errorf("Iglu dialled %v with pin %q and the issued control token: %v", d.addr, d.pin, d.control == creds.Control)
	}
	var version, detail, hash string
	if err := f.pool.QueryRow(ctx, "SELECT agent_version, status_detail, settings_hash FROM igloos WHERE id = $1", id).Scan(&version, &detail, &hash); err != nil {
		t.Fatal(err)
	}
	if version != "2026.12.1" || detail != "" {
		t.Errorf("agent version %q, detail %q", version, detail)
	}
	if len(d.applied) != 1 || hash != ConfigHash(d.applied[0]) {
		t.Errorf("applied %v, recorded hash %q", d.applied, hash)
	}
	c, ok := f.fake.Container(f.vmidOf(t, id))
	if !ok || !slices.Equal(c.Snapshots, []string{"base"}) {
		t.Errorf("snapshots %v", c.Snapshots)
	}
	var steps []any
	for _, e := range f.events(t, id, "provision.step") {
		steps = append(steps, e["step"])
	}
	if !slices.Equal(steps[len(steps)-5:], []any{"agent", "settings", "apps", "secrets", "snapshot"}) {
		t.Errorf("steps %v", steps)
	}
	if took, err := p.Next(ctx); err != nil || took {
		t.Errorf("a running igloo was taken again: %v %v", took, err)
	}
}

func TestTheChosenLanguagesAreInstalledBeforeTheBaseSnapshot(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id, _, p := f.enrolled(t, d)
	sum := strings.Repeat("a", 64)
	for _, r := range [][2]string{{"python", "3.12.8"}, {"node", "22.12.0"}} {
		if err := store.New(f.pool).UpsertRuntime(ctx, store.UpsertRuntimeParams{Lang: r[0], Version: r[1], ArtifactRef: sum, Sha256: sum}); err != nil {
			t.Fatal(err)
		}
	}
	// Python is published; Node was blocked after it was chosen.
	if _, err := f.pool.Exec(ctx, `UPDATE runtimes SET published_at = now(), status = CASE lang WHEN 'node' THEN 'blocked' ELSE 'current' END`); err != nil {
		t.Fatal(err)
	}
	chosen := `{"python":{"version":"3.12.8","source":"policy"},"node":{"version":"22.12.0","source":"user"}}`
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET runtimes_json = $2 WHERE id = $1", id, chosen); err != nil {
		t.Fatal(err)
	}

	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("status %s (%s)", status, reason)
	}
	want := agentapi.RuntimesRequest{Runtimes: []agentapi.Runtime{{Lang: "python", Version: "3.12.8", SHA256: sum}}, Defaults: map[string]string{"python": "3.12.8"}}
	if len(d.runtimes) != 1 || !reflect.DeepEqual(d.runtimes[0], want) {
		t.Errorf("the agent was asked for %+v", d.runtimes)
	}
	var recorded []string
	rows, err := f.pool.Query(ctx, "SELECT lang || '@' || version || ' ' || source FROM igloo_runtimes WHERE igloo_id = $1", id)
	if err != nil {
		t.Fatal(err)
	}
	if recorded, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || !slices.Equal(recorded, []string{"python@3.12.8 policy"}) {
		t.Errorf("recorded %v, %v", recorded, err)
	}
	var steps []any
	for _, e := range f.events(t, id, "provision.step") {
		steps = append(steps, e["step"])
	}
	if !slices.Equal(steps[len(steps)-3:], []any{"secrets", "runtimes", "snapshot"}) {
		t.Errorf("steps %v", steps)
	}
}

func TestAnAgentThatNeverAnswersPutsTheIglooInError(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, p := f.enrolled(t, &dialled{down: true})
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if status, reason := f.statusOf(t, id); status != "error" || reason != "the agent did not answer after the start: connection refused" {
		t.Errorf("status %s (%s)", status, reason)
	}
	c, _ := f.fake.Container(f.vmidOf(t, id))
	if len(c.Snapshots) != 0 {
		t.Errorf("a base snapshot was taken of an igloo whose agent never answered: %v", c.Snapshots)
	}
	if ev := f.events(t, id, "provision.failed"); len(ev) != 1 || ev[0]["step"] != "agent" {
		t.Errorf("failure events %v", ev)
	}
}

// Proxmox's firewall is off until somebody turns it on for the whole cluster.
func TestAnIglooWhoseFirewallHasNoEffectIsStopped(t *testing.T) {
	ctx := context.Background()
	for name, start := range map[string]func(f *fixture) pgtype.UUID{
		"a new igloo": func(f *fixture) pgtype.UUID {
			id, _, p := f.enrolled(t, &dialled{})
			f.Exposed = func(_ context.Context, igloo netip.Addr) bool { return igloo == netip.MustParseAddr("10.77.0.3") }
			if _, err := p.Next(ctx); err != nil {
				t.Fatal(err)
			}
			return id
		},
		"one that starts again": func(f *fixture) pgtype.UUID {
			id := f.built(t, &dialled{})
			if _, err := f.Stop(ctx, id.String(), audit.Event{}); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
			f.Exposed = func(context.Context, netip.Addr) bool { return true }
			if _, err := f.Start(ctx, id.String(), audit.Event{}); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
			return id
		},
	} {
		f := newFixture(t, 20000, 20099)
		id := start(f)
		if status, reason := f.statusOf(t, id); status != "error" || !strings.HasPrefix(reason, "the firewall of this igloo has no effect") {
			t.Errorf("%s: status %s (%s)", name, status, reason)
		}
		if c, _ := f.fake.Container(f.vmidOf(t, id)); c.Status == "running" {
			t.Errorf("%s still runs", name)
		}
	}
}

// Proxmox applies a new igloo's rules up to ten seconds after its start.
func TestIgluWaitsForTheFirewall(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id, _, p := f.enrolled(t, &dialled{})
	f.firewallWait = time.Minute
	tries := 0
	f.Exposed = func(context.Context, netip.Addr) bool { tries++; return tries < 3 }
	if _, err := p.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	if status, reason := f.statusOf(t, id); status != "running" || tries < 3 {
		t.Errorf("after %d tries: status %s (%s)", tries, status, reason)
	}
}

func TestExposedTellsARefusalFromSilence(t *testing.T) {
	// Nothing listens on port 9 here, and this machine says so.
	if !Exposed(context.Background(), netip.MustParseAddr("127.0.0.1")) {
		t.Error("a refusal was taken for a firewall")
	}
	silent, stop := context.WithTimeout(context.Background(), time.Nanosecond)
	defer stop()
	if Exposed(silent, netip.MustParseAddr("127.0.0.1")) {
		t.Error("no answer was taken for an open port")
	}
}

func TestEnrolmentWakesTheProvisioner(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	_, req := f.starting(t)
	woken := 0
	f.Enrolled = func() { woken++ }
	if _, err := f.Enrol(context.Background(), req); err != nil || woken != 1 {
		t.Errorf("Enrol: %v, woke %d times", err, woken)
	}
}

func TestRotateKeysSealsControlTokensAgain(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	_, creds, _ := f.enrolled(t, &dialled{})
	key := func(id string, b byte) string {
		return id + ":" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
	}
	rotated, err := keyring.Parse(key("k2", 9) + "," + key("k1", 7))
	if err != nil {
		t.Fatal(err)
	}
	if done, failed, err := ResealAgentControls(ctx, f.pool, rotated); done != 1 || failed != 0 || err != nil {
		t.Fatalf("reseal: %d done, %d failed, %v", done, failed, err)
	}
	if done, _, _ := ResealAgentControls(ctx, f.pool, rotated); done != 0 {
		t.Error("a second run sealed again")
	}
	newest, _ := keyring.Parse(key("k2", 9))
	var sealed []byte
	var id pgtype.UUID
	if err := f.pool.QueryRow(ctx, "SELECT id, agent_control_sealed FROM igloos WHERE agent_control_sealed IS NOT NULL").Scan(&id, &sealed); err != nil {
		t.Fatal(err)
	}
	if plain, err := newest.Open(sealed, controlContext(id)); err != nil || string(plain) != creds.Control {
		t.Errorf("the newest key alone does not open the token: %v", err)
	}
	lost, _ := keyring.Parse(key("k3", 1))
	if _, failed, _ := ResealAgentControls(ctx, f.pool, lost); failed != 1 {
		t.Errorf("a token no key opens counted %d failures", failed)
	}
}

func TestAgentConfigFollowsTheIgloosSettings(t *testing.T) {
	ctx := context.Background()
	pool := newFixture(t, 20000, 20099).pool
	none, own := []agentapi.PackageFile{}, map[string]bool{} // no extension setting is "none": the template's own only
	for _, tc := range []struct {
		settings string
		want     agentapi.Config
	}{
		{`{}`, agentapi.Config{Packages: none, ExtensionsAllowed: own}},
		{`{"features.file_download":"approval","features.file_upload":"off","features.sudo":false}`, agentapi.Config{Packages: none, ExtensionsAllowed: own}},
		{`{"features.file_download":"on","features.file_upload":"on","features.sudo":true}`, agentapi.Config{FileUploads: true, Sudo: true, Packages: none, ExtensionsAllowed: own}},
		{`{"sync.local_ide":"ssh_gateway"}`, agentapi.Config{Packages: none, ExtensionsAllowed: own, SSH: true}},
		{`{"sync.local_ide":"off"}`, agentapi.Config{Packages: none, ExtensionsAllowed: own}},
	} {
		got, err := (&Service{pool: pool}).agentConfig(ctx, pgtype.UUID{}, pgtype.UUID{}, "", []byte(tc.settings))
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v, %v", tc.settings, got, err)
		}
	}
	if _, err := (&Service{pool: pool}).agentConfig(ctx, pgtype.UUID{}, pgtype.UUID{}, "", []byte(`{"features.sudo":"yes"}`)); err == nil {
		t.Error("a malformed setting was accepted")
	}
	// With Iglu's igloo-facing address known, the igloo is pointed at its egress proxy.
	got, err := (&Service{pool: pool, Internal: netip.MustParseAddr("10.77.0.2")}).agentConfig(ctx, pgtype.UUID{}, pgtype.UUID{}, "", []byte(`{}`))
	if err != nil || got.Proxy != "http://10.77.0.2:3128" || got.NoProxy != "localhost,127.0.0.1,::1,10.77.0.2" {
		t.Errorf("proxy config = %+v, %v", got, err)
	}
	if ConfigHash(agentapi.Config{}) == ConfigHash(agentapi.Config{Sudo: true}) {
		t.Error("different configurations share a hash")
	}
}

func TestCommandAuditFollowsTheIglooAndItsOwnersPolicies(t *testing.T) {
	ctx, f := t.Context(), newFixture(t, 20000, 20099)
	for _, tc := range []struct {
		settings string
		policy   ents
		want     bool
	}{
		{`{}`, nil, false},
		{`{"audit.command_audit":"off"}`, ents{"audit.command_audit": `"off"`}, false},
		{`{"audit.command_audit":"commands"}`, ents{"audit.command_audit": `"off"`}, true}, // the owner asked for it
		{`{"audit.command_audit":"off"}`, ents{"audit.command_audit": `"commands"`}, true}, // required since the igloo was made
	} {
		s := &Service{Entitlements: tc.policy, pool: f.pool}
		cfg, err := s.agentConfig(ctx, pgtype.UUID{}, pgtype.UUID{}, "", []byte(tc.settings))
		on, err2 := s.CommandAudit(ctx, store.Igloo{SettingsJson: []byte(tc.settings)})
		if err != nil || err2 != nil || cfg.CommandAudit != tc.want || on != tc.want {
			t.Errorf("%s with %v: config %v, reports taken %v (%v, %v), want %v", tc.settings, tc.policy, cfg.CommandAudit, on, err, err2, tc.want)
		}
	}
}

func TestAgentConfigCarriesTheProfilesFiles(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	ctx := context.Background()
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO package_registries (id, name, ecosystem, url) VALUES
			('nexus-pypi', 'Nexus PyPI', 'pip', 'https://nexus.firm.example/simple/'), ('deb', 'Debian', 'apt', 'https://apt.firm.example/debian');
		INSERT INTO package_profiles (id, name, entries_json) VALUES ('ds', 'Data science', '{"pip": ["nexus-pypi"], "apt": ["deb"]}')`); err != nil {
		t.Fatal(err)
	}
	// Public registries and the lock are the owner's entitlements.
	f.Entitlements = ents{"packages.allow_public_registries": "false", "packages.package_config_locked": "true"}
	cfg, err := f.agentConfig(ctx, pgtype.UUID{}, pgtype.UUID{}, "", []byte(`{"packages.package_profiles": ["ds", "gone"]}`))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, p := range cfg.Packages {
		paths = append(paths, p.Path)
	}
	if !slices.Equal(paths, []string{"/etc/pip.conf", "/etc/uv/uv.toml", "/etc/apt/sources.list.d/iglu.sources"}) || !cfg.AptDefaultsOff || !cfg.PackagesLocked {
		t.Errorf("packages = %v, apt defaults off %v", paths, cfg.AptDefaultsOff)
	}
	// Public registries allowed: Debian's own sources stay on.
	f.Entitlements = ents{"packages.allow_public_registries": "true"}
	cfg, err = f.agentConfig(ctx, pgtype.UUID{}, pgtype.UUID{}, "", []byte(`{"packages.package_profiles": ["ds"]}`))
	if err != nil || cfg.AptDefaultsOff || cfg.PackagesLocked || len(cfg.Packages) != 3 {
		t.Errorf("with public registries: %+v, %v", cfg, err)
	}
	// A profile change is a new hash, so the reconcile loop pushes it.
	before := ConfigHash(cfg)
	if _, err := f.pool.Exec(ctx, `UPDATE package_profiles SET entries_json = '{"pip": ["nexus-pypi"]}', version = version + 1`); err != nil {
		t.Fatal(err)
	}
	if cfg, err = f.agentConfig(ctx, pgtype.UUID{}, pgtype.UUID{}, "", []byte(`{"packages.package_profiles": ["ds"]}`)); err != nil || ConfigHash(cfg) == before {
		t.Errorf("a changed profile kept the hash: %v", err)
	}
}

func TestRegistryCredentialsGoOnlyWhenTheOwnerIsEntitledToTheirSecret(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO package_registries (id, name, ecosystem, url, auth_type, auth_secret_name) VALUES
			('nexus-pypi', 'Nexus PyPI', 'pip', 'https://nexus.firm.example/simple/', 'basic', 'nexus-pypi-cred'),
			('trades-npm', 'Trades npm', 'npm', 'https://npm.trades.example/', 'bearer', 'trades-npm-token');
		INSERT INTO package_profiles (id, name, entries_json) VALUES ('ds', 'Data science', '{"pip": ["nexus-pypi"], "npm": ["trades-npm"]}')`); err != nil {
		t.Fatal(err)
	}
	catalog := secrets.NewCatalog(f.pool)
	for _, e := range []struct{ id, vault, env string }{{"nexus-pypi", "nexus-pypi-cred", "NEXUS_PYPI"}, {"trades-npm", "trades-npm-token", "TRADES_NPM"}} {
		if _, err := catalog.Create(ctx, e.id, secrets.Draft{Name: e.id, VaultName: e.vault, EnvVar: e.env}); err != nil {
			t.Fatal(err)
		}
	}
	f.Secrets = &secrets.Delivery{Catalog: catalog, Vault: secrets.Fake{"nexus-pypi-cred": "svc:pw", "trades-npm-token": "tok"}}
	f.Entitlements = ents{"secrets.secret_names": `["nexus-*"]`, "packages.package_profiles": `["ds"]`} //nolint:gosec // G101: secret names, no values
	d := &dialled{}
	id, _, p := f.enrolled(t, d)
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"packages.package_profiles": ["ds"]}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if took, err := p.Next(ctx); err != nil || !took {
		t.Fatalf("Next = %v, %v", took, err)
	}
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("status %s (%s)", status, reason)
	}
	if len(d.secrets) != 1 {
		t.Fatalf("delivered %d times", len(d.secrets))
	}
	creds := map[string]string{}
	for _, c := range d.secrets[0].Creds {
		creds[c.Name] = c.Content
	}
	// Entitled to nexus-*, not to trades-npm: its token stays in the vault, its npmrc empty.
	if !strings.Contains(creds["netrc"], "machine nexus.firm.example login svc password pw") || strings.Contains(creds["npmrc"], "tok") || !strings.HasPrefix(creds["npmrc"], "# Managed by Iglu") {
		t.Errorf("creds %q", creds)
	}
	var outcomes, details string
	if err := f.pool.QueryRow(ctx, `SELECT string_agg(outcome, ',' ORDER BY id), string_agg(details_json::text, ' ') FROM audit_events WHERE action = 'secret.fetch'`).Scan(&outcomes, &details); err != nil {
		t.Fatal(err)
	}
	if outcomes != "success,failure" || strings.Contains(details, "svc:pw") || !strings.Contains(details, "trades-npm-token") {
		t.Errorf("audited %s: %s", outcomes, details)
	}
}

func TestAProfileIsLockedWhileItNeedsARegistrySecretTheOwnerMayNotUse(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO package_registries (id, name, ecosystem, url, auth_type, auth_secret_name) VALUES
			('nexus-pypi', 'Nexus PyPI', 'pip', 'https://nexus.firm.example/simple/', 'basic', 'nexus-pypi-cred'),
			('trades-npm', 'Trades npm', 'npm', 'https://npm.trades.example/', 'bearer', 'trades-npm-token'),
			('public-pypi', 'PyPI', 'pip', 'https://pypi.org/simple/', 'none', '');
		INSERT INTO package_profiles (id, name, entries_json) VALUES
			('ds', 'Data science', '{"pip": ["nexus-pypi"], "npm": ["trades-npm"]}'),
			('open', 'Open', '{"pip": ["public-pypi"]}')`); err != nil {
		t.Fatal(err)
	}
	catalog := secrets.NewCatalog(f.pool)
	for _, e := range []struct{ id, vault, env string }{{"nexus-pypi", "nexus-pypi-cred", "NEXUS_PYPI"}, {"trades-npm", "trades-npm-token", "TRADES_NPM"}} {
		if _, err := catalog.Create(ctx, e.id, secrets.Draft{Name: e.id, VaultName: e.vault, EnvVar: e.env}); err != nil {
			t.Fatal(err)
		}
	}
	f.Secrets = &secrets.Delivery{Catalog: catalog, Vault: secrets.Fake{}}
	locked, err := f.LockedProfiles(ctx, []string{"ds", "open", "gone"}, []string{"nexus-*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(locked) != 1 || !slices.Equal(locked["ds"], []string{"Trades npm"}) {
		t.Errorf("locked %v", locked)
	}
	if locked, err = f.LockedProfiles(ctx, []string{"ds"}, []string{"nexus-*", "trades-*"}); err != nil || len(locked) != 0 {
		t.Errorf("fully entitled: %v, %v", locked, err)
	}
}

func TestSecretsAreFetchedAuditedByNameAndDelivered(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	catalog := secrets.NewCatalog(f.pool)
	for _, e := range []struct{ id, vault, env string }{{"market-data", "market-data-api-key", "MARKET_DATA_KEY"}, {"trades-prod", "trades-prod-password", "TRADES_PASSWORD"}, {"rotated-out", "rotated-out", "ROTATED_OUT"}} {
		if _, err := catalog.Create(ctx, e.id, secrets.Draft{Name: e.id, VaultName: e.vault, EnvVar: e.env}); err != nil {
			t.Fatal(err)
		}
	}
	f.Secrets = &secrets.Delivery{Catalog: catalog, Vault: secrets.Fake{"market-data-api-key": "md-value", "trades-prod-password": "tp-value"}}
	f.Entitlements = ents{"secrets.secret_names": `["market-*", "rotated-out"]`} //nolint:gosec // G101: secret names, no values
	d := &dialled{}
	id, _, p := f.enrolled(t, d)
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"secrets.secret_names": ["market-data", "trades-prod", "rotated-out"]}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if took, err := p.Next(ctx); err != nil || !took {
		t.Fatalf("Next = %v, %v", took, err)
	}
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("status %s (%s)", status, reason)
	}
	// trades-prod is chosen but not entitled; rotated-out is gone from the vault.
	if len(d.secrets) != 1 || !slices.Equal(d.secrets[0].Secrets, []agentapi.Secret{{Name: "MARKET_DATA_KEY", Value: "md-value"}}) {
		t.Fatalf("delivered %+v", d.secrets)
	}
	var fetches, details string
	if err := f.pool.QueryRow(ctx, `SELECT string_agg(outcome, ',' ORDER BY id), string_agg(details_json::text, ' ') FROM audit_events WHERE action = 'secret.fetch'`).Scan(&fetches, &details); err != nil {
		t.Fatal(err)
	}
	if fetches != "success,failure" || strings.Contains(details, "md-value") || !strings.Contains(details, "market-data-api-key") {
		t.Errorf("audited %s: %s", fetches, details)
	}

	// Rotated in the vault, the new value goes at the next start.
	f.Secrets.Vault = secrets.Fake{"market-data-api-key": "md-rotated"}
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	if _, err := f.Stop(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if _, err := f.Start(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if len(d.secrets) != 2 || !slices.Equal(d.secrets[1].Secrets, []agentapi.Secret{{Name: "MARKET_DATA_KEY", Value: "md-rotated"}}) {
		t.Errorf("after the start %+v", d.secrets)
	}
}

func (d *dialled) LogStream(_ context.Context, unit string, _ time.Time, _ bool, fn func(agentapi.LogLine) error) error {
	if d.down {
		return errors.New("the agent does not answer")
	}
	return fn(agentapi.LogLine{Level: "INFO", Unit: unit, Msg: "started"})
}

func (d *dialled) StatsStream(_ context.Context, fn func(agentapi.StatsSample) error) error {
	return fn(agentapi.StatsSample{CPU: 0.5})
}

func (d *dialled) Processes(context.Context) (agentapi.Processes, error) {
	return agentapi.Processes{}, nil
}

func (d *dialled) GPU(context.Context) (agentapi.GPU, error) {
	busy := 0.5
	return agentapi.GPU{Cards: 1, Use: &busy, Memory: 1 << 30, MemoryMax: 4 << 30}, nil
}

func (d *dialled) TestData(context.Context, string) (agentapi.DataTest, error) {
	return agentapi.DataTest{}, nil
}

func (d *dialled) DiskUsage(context.Context) (agentapi.DiskUsage, error) {
	if d.down {
		return agentapi.DiskUsage{}, errors.New("the agent does not answer")
	}
	return agentapi.DiskUsage{Path: "/home/dev/work", Complete: true, Folders: []agentapi.FolderUsage{{Name: "notes", Bytes: 5 << 20}}}, nil
}
