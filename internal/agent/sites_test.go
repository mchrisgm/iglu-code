package agent

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

const (
	siteA = "0b6f8c1e-2d3a-4b5c-8d9e-0f1a2b3c4d5e"
	siteB = "1c7a9d2f-3e4b-4c6d-9e0f-1a2b3c4d5e6f"
)

func testSites(t *testing.T, from string) (*Sites, *systemd) {
	t.Helper()
	sd := &systemd{running: map[string]bool{}}
	st := &Sites{Root: t.TempDir(), Systemctl: sd.run, From: &Callers{Iglu: netip.MustParseAddr(from)},
		Listen: func(int) (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") },
		Dial: func(ctx context.Context, port int) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
		}}
	t.Cleanup(func() { _, _ = st.apply(context.Background(), agentapi.SitesRequest{}) })
	return st, sd
}

func (st *Sites) addr(id string) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.running[id].ln.Addr().String()
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	res, err := http.Get(url) //nolint:gosec,noctx // a test server
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestTheRelayReachesAnAppOnLocalhostForIgluOnly(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("streamlit")) }))
	defer app.Close()
	port := app.Listener.Addr().(*net.TCPAddr).Port
	st, _ := testSites(t, "127.0.0.1")
	got, err := st.apply(t.Context(), agentapi.SitesRequest{Sites: []agentapi.SiteSpec{
		{ID: siteA, Type: "live_port", Port: port, Relay: 40000},
		{ID: siteB, Type: "live_port", Port: 1, Relay: 40001},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Sites) != 2 || !got.Sites[0].Up || got.Sites[1].Up || got.Sites[1].Error == "" {
		t.Errorf("health = %+v", got.Sites)
	}
	if code, body := get(t, "http://"+st.addr(siteA)+"/"); code != 200 || body != "streamlit" {
		t.Errorf("through the relay: %d %s", code, body)
	}
	other, _ := testSites(t, "10.0.0.9")
	if _, err := other.apply(t.Context(), agentapi.SitesRequest{Sites: []agentapi.SiteSpec{{ID: siteA, Type: "live_port", Port: port, Relay: 40000}}}); err != nil {
		t.Fatal(err)
	}
	if code, _ := get(t, "http://"+other.addr(siteA)+"/"); code != 0 {
		t.Errorf("a caller that is not Iglu got %d", code)
	}
	// A site no longer asked for stops listening.
	addr := st.addr(siteA)
	if _, err := st.apply(t.Context(), agentapi.SitesRequest{}); err != nil {
		t.Fatal(err)
	}
	if code, _ := get(t, "http://"+addr+"/"); code != 0 {
		t.Errorf("an ended site still answers: %d", code)
	}
}

func TestAStaticFolderServesFilesNotSecrets(t *testing.T) {
	st, _ := testSites(t, "127.0.0.1")
	dir := filepath.Join(st.Root, devHome, "work", "site")
	for name, body := range map[string]string{"index.html": "<h1>home</h1>", "app.css": "body{}", ".env": "TOKEN=x", "docs/index.html": "docs", ".git/config": "x"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.apply(t.Context(), agentapi.SitesRequest{Sites: []agentapi.SiteSpec{{ID: siteA, Type: "static_live", Folder: workDir + "/site", Static: 41000}}}); err != nil {
		t.Fatal(err)
	}
	base := "http://" + st.addr(siteA)
	for path, want := range map[string]string{"/": "<h1>home</h1>", "/app.css": "body{}", "/docs/": "docs", "/reports/q3": "<h1>home</h1>"} {
		if code, body := get(t, base+path); code != 200 || body != want {
			t.Errorf("%s: %d %q", path, code, body)
		}
	}
	// Nobody writes to the pipe, which must not be waited for.
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.txt"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/.env", "/.git/config", "/leak.txt", "/missing.js", "/pipe.txt", "/../" + filepath.Base(outside)} {
		if code, body := get(t, base+path); code != 404 {
			t.Errorf("%s: %d %q, want 404", path, code, body)
		}
	}
	res, err := http.Get(base + "/app.css") //nolint:noctx // a test server
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Errorf("content type %q", ct)
	}
}

// dev owns ~/work: the site folder itself, or ~/work, can be a link (#331).
func TestAStaticFolderThatIsALinkOutOfTheHomeServesNothing(t *testing.T) {
	for _, linked := range []string{"work/site", "work"} {
		t.Run(linked, func(t *testing.T) {
			st, _ := testSites(t, "127.0.0.1")
			outside := t.TempDir()
			putFile(t, filepath.Join(outside, "token"), "root's", 0o600)
			putFile(t, filepath.Join(outside, "site", "token"), "root's", 0o600)
			plant(t, outside, filepath.Join(st.Root, devHome, linked))
			got, err := st.apply(t.Context(), agentapi.SitesRequest{Sites: []agentapi.SiteSpec{{ID: siteA, Type: "static_live", Folder: workDir + "/site", Static: 41000}}})
			if err != nil {
				t.Fatal(err)
			}
			if got.Sites[0].Up {
				t.Errorf("health = %+v", got.Sites[0])
			}
			if code, body := get(t, "http://"+st.addr(siteA)+"/token"); code != 404 {
				t.Errorf("/token: %d %q, want 404", code, body)
			}
		})
	}
}

func TestAManagedProcessIsAUnitAsDev(t *testing.T) {
	st, sd := testSites(t, "127.0.0.1")
	spec := agentapi.SiteSpec{ID: siteA, Type: "live_port", Port: 8501, Relay: 40000, Process: &agentapi.SiteProcess{
		Argv: []string{"streamlit", "run", "app.py", "--title", `50% "fx"`, "", "two\nlines"}, Workdir: `/home/dev/work/my "fx" 100% \`, Env: map[string]string{"MODE": "$prod\r\n"}}}
	if _, err := st.apply(t.Context(), agentapi.SitesRequest{Sites: []agentapi.SiteSpec{spec}}); err != nil {
		t.Fatal(err)
	}
	unit := "iglu-site-" + siteA + ".service"
	raw, err := os.ReadFile(filepath.Join(st.Root, unitDir, unit)) //nolint:gosec // the test's own temp folder
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"User=dev", `ExecStart=/usr/bin/env -C "/home/dev/work/my \"fx\" 100%% \\" -- "MODE=$$prod\r\n" ` +
		`"streamlit" "run" "app.py" "--title" "50%% \"fx\"" "" "two\nlines"` + "\n", "Restart=on-failure"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("unit lacks %s:\n%s", want, raw)
		}
	}
	if verify, err := exec.LookPath("systemd-analyze"); err == nil {
		said, err := exec.CommandContext(t.Context(), verify, "verify", filepath.Join(st.Root, unitDir, unit)).CombinedOutput() //nolint:gosec // the test's own unit
		if err != nil {
			t.Errorf("systemd would not start it: %v\n%s", err, said)
		}
	}
	if !sd.running[unit] {
		t.Errorf("not started: %v", sd.calls)
	}
	if _, err := st.apply(t.Context(), agentapi.SitesRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(st.Root, unitDir, unit)); !os.IsNotExist(err) || sd.running[unit] {
		t.Errorf("an ended site's unit is left: %v %v", err, sd.calls)
	}
}

// systemd reads a +, ! or - before a program as a wish to run it as root, with
// more rights, or whatever its answer; behind env they are part of its name.
func TestAStartCommandNeverRunsAsRoot(t *testing.T) {
	for _, first := range []string{"+/bin/sh", "!!/bin/sh", ":/bin/sh", "@/bin/sh"} {
		spec := agentapi.SiteSpec{ID: siteA, Type: "live_port", Port: 8501, Relay: 40000, Process: &agentapi.SiteProcess{Argv: []string{first, "-c", "id"}}}
		if err := checkSites(agentapi.SitesRequest{Sites: []agentapi.SiteSpec{spec}}); err != nil {
			continue // refused outright does as well
		}
		if want := `ExecStart=/usr/bin/env -C "/home/dev/work" -- "` + first + `" "-c" "id"` + "\n"; !strings.Contains(string(siteUnit(spec)), want) {
			t.Errorf("unit lacks %s:\n%s", want, siteUnit(spec))
		}
	}
}

func TestTheAgentRefusesSitesItWillNotServe(t *testing.T) {
	for name, s := range map[string]agentapi.SiteSpec{
		"not an id":          {ID: "../x", Type: "live_port", Port: 8501, Relay: 40000},
		"relay out of range": {ID: siteA, Type: "live_port", Port: 8501, Relay: 8080},
		"folder outside":     {ID: siteA, Type: "static_live", Folder: "/etc", Static: 41000},
		"folder escaping":    {ID: siteA, Type: "static_live", Folder: "/home/dev/work/../.ssh", Static: 41000},
		"snapshot":           {ID: siteA, Type: "static_snapshot"},
		"an option for env":  {ID: siteA, Type: "live_port", Port: 8501, Relay: 40000, Process: &agentapi.SiteProcess{Argv: []string{"-S", "sh"}}},
		"line in the folder": {ID: siteA, Type: "live_port", Port: 8501, Relay: 40000, Process: &agentapi.SiteProcess{Argv: []string{"a"}, Workdir: "/home/dev/work/x\nExecStartPre=+/bin/id"}},
		"bad env name":       {ID: siteA, Type: "live_port", Port: 8501, Relay: 40000, Process: &agentapi.SiteProcess{Argv: []string{"a"}, Env: map[string]string{"A=B": "c"}}},
	} {
		if err := checkSites(agentapi.SitesRequest{Sites: []agentapi.SiteSpec{s}}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	two := agentapi.SitesRequest{Sites: []agentapi.SiteSpec{{ID: siteA, Type: "live_port", Port: 1, Relay: 40000}, {ID: siteB, Type: "live_port", Port: 2, Relay: 40000}}}
	if err := checkSites(two); err == nil {
		t.Error("two sites on one relay port")
	}
}

func TestASnapshotCopiesFilesNotDotfilesOrLinks(t *testing.T) {
	work := t.TempDir()
	site := filepath.Join(work, "site")
	putFile(t, filepath.Join(site, "index.html"), "<h1>docs</h1>", 0o644)
	putFile(t, filepath.Join(site, "css", "a.css"), "body{}", 0o644)
	putFile(t, filepath.Join(site, ".env"), "TOKEN=x", 0o600)
	putFile(t, filepath.Join(site, ".git", "config"), "x", 0o644)
	putFile(t, filepath.Join(work, "secret.txt"), "secret", 0o600)
	if err := os.Symlink(filepath.Join(work, "secret.txt"), filepath.Join(site, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	c := serveWork(t, work)
	stream, err := c.SnapshotFolder(t.Context(), agentapi.SnapshotRequest{Folder: site, MaxBytes: 1 << 20, MaxFiles: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	got := map[string]string{}
	tr := tar.NewReader(stream)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		got[h.Name] = string(b)
	}
	if len(got) != 2 || got["index.html"] != "<h1>docs</h1>" || got["css/a.css"] != "body{}" {
		t.Errorf("snapshot = %v", got)
	}
	var refused *agentapi.Refused
	if _, err := c.SnapshotFolder(t.Context(), agentapi.SnapshotRequest{Folder: site, MaxBytes: 1 << 20, MaxFiles: 1}); !errors.As(err, &refused) || refused.Status != 413 {
		t.Errorf("over the file limit: %v", err)
	}
	if _, err := c.SnapshotFolder(t.Context(), agentapi.SnapshotRequest{Folder: "/etc", MaxBytes: 1, MaxFiles: 1}); !errors.As(err, &refused) || refused.Status != 400 {
		t.Errorf("outside the work folder: %v", err)
	}
}

func TestALinkedWorkFolderLeadsNowhereOutsideTheHome(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	putFile(t, filepath.Join(outside, "site", "token"), "root's", 0o600)
	work := filepath.Join(home, "work")
	plant(t, outside, work)
	c := serveWork(t, work)
	if got, err := c.WorkFiles(t.Context(), ""); err == nil {
		t.Errorf("listed %+v", got.Entries)
	}
	if stream, err := c.StageFiles(t.Context(), agentapi.StageRequest{Paths: []string{"site/token"}, MaxBytes: 1 << 20}); err == nil {
		_ = stream.Close()
		t.Error("an outside file was staged")
	}
	if stream, err := c.SnapshotFolder(t.Context(), agentapi.SnapshotRequest{Folder: filepath.Join(work, "site"), MaxBytes: 1 << 20, MaxFiles: 10}); err == nil {
		_ = stream.Close()
		t.Error("an outside folder was snapshotted")
	}
}

// Spec §24.2: the index file and the single-page-app fallback are the site's
// own options.
func TestAStaticFolderFollowsTheSitesIndexAndFallback(t *testing.T) {
	st, _ := testSites(t, "127.0.0.1")
	dir := filepath.Join(st.Root, devHome, "work", "site")
	putFile(t, filepath.Join(dir, "home.html"), "home", 0o600)
	putFile(t, filepath.Join(dir, "docs", "home.html"), "docs", 0o600)
	spec := agentapi.SiteSpec{ID: siteA, Type: "static_live", Folder: workDir + "/site", Static: 41000, Index: "home.html"}
	apply := func() string {
		t.Helper()
		if _, err := st.apply(t.Context(), agentapi.SitesRequest{Sites: []agentapi.SiteSpec{spec}}); err != nil {
			t.Fatal(err)
		}
		return "http://" + st.addr(siteA)
	}
	base := apply()
	for path, want := range map[string]string{"/": "home", "/docs/": "docs", "/reports/q3": "home"} {
		if code, body := get(t, base+path); code != 200 || body != want {
			t.Errorf("%s: %d %q", path, code, body)
		}
	}
	spec.NoFallback = true
	base = apply()
	if code, body := get(t, base+"/reports/q3"); code != 404 {
		t.Errorf("without the fallback: %d %q", code, body)
	}
	for _, bad := range []string{"../x", "a/b", ".env"} {
		spec.Index = bad
		if checkSites(agentapi.SitesRequest{Sites: []agentapi.SiteSpec{spec}}) == nil {
			t.Errorf("index %q accepted", bad)
		}
	}
}

// Spec §12.18, §24.2: a Windows igloo's sites have processes that the agent looks after.
func TestAManagedProcessInAWindowsIgloo(t *testing.T) {
	st, _ := testSites(t, "127.0.0.1")
	m := &fakeMachine{units: map[string]Unit{}}
	st.Machine, st.Systemctl = m, nil
	const id = "0b7d8f0a-3f0e-4c1b-9a55-6f1f2c3d4e5f"
	const unit = "iglu-site-" + id
	site := agentapi.SiteSpec{ID: id, Type: "live_port", Port: 3000, Relay: 40001, Process: &agentapi.SiteProcess{Argv: []string{"python", "app.py"}, Workdir: "/home/dev/work/app", Env: map[string]string{"A": "b"}}}
	apply := func(sites ...agentapi.SiteSpec) {
		t.Helper()
		if _, err := st.apply(t.Context(), agentapi.SitesRequest{Sites: sites}); err != nil {
			t.Fatal(err)
		}
	}
	// After a restart of the igloo it waits for the user's sign-in, and Iglu asks each pass.
	apply(site)
	m.sessions = []uint32{0}
	apply(site)
	apply(site)
	if u := m.units[unit]; m.starts != 1 || !u.Again || u.Dir != filepath.Join(st.Root, "home/dev/work/app") || u.Args[1] != "app.py" || u.Env["A"] != "b" {
		t.Errorf("started %d times: %+v", m.starts, u)
	}
	if err := os.WriteFile(st.siteLog(unit), []byte("listening\r\n10%\r20%\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Server{Sites: st, Windows: &Windows{State: st.Root}}
	rec := httptest.NewRecorder()
	s.logStream(rec, httptest.NewRequest("GET", "/logs/stream?unit="+unit, nil))
	if got := rec.Body.String(); !strings.Contains(got, `"msg":"listening"`) || !strings.Contains(got, `"msg":"20%"`) {
		t.Errorf("its log is %d %s", rec.Code, got)
	}
	if err := os.Truncate(st.siteLog(unit), maxSiteLog+1); err != nil {
		t.Fatal(err)
	}
	site.Process = &agentapi.SiteProcess{Argv: []string{"python", "new.py"}}
	apply(site)
	if u := m.units[unit]; m.starts != 2 || u.Args[1] != "new.py" || u.Dir != filepath.Join(st.Root, "home/dev/work") {
		t.Errorf("started %d times: %+v", m.starts, u)
	}
	if info, err := os.Stat(st.siteLog(unit)); err != nil || info.Size() != 0 {
		t.Errorf("a log of 10 MB goes on: %v, %v", info, err)
	}
	apply()
	if _, err := os.Stat(st.siteLog(unit)); len(m.units) > 0 || err == nil {
		t.Errorf("a site that ended leaves %v, and its log: %v", m.units, err)
	}
}
