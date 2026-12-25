package windowstest

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

var work = filepath.Join(agentapi.WindowsHome, "work")

// powershellJob is a job that runs a script.
func powershellJob(id byte, script string) agentapi.JobStart {
	return agentapi.JobStart{ID: string(id) + "b7d8f0a-3f0e-4c1b-9a55-6f1f2c3d4e5f", Argv: []string{"powershell", "-NoProfile", "-NonInteractive", "-Command", script},
		Workdir: agentapi.JobWork, Env: map[string]string{}, Outputs: []string{}, TimeoutSeconds: 120, MemoryBytes: 1 << 30, KeepLogDays: 30}
}

// jobEnd waits for the agent to say how a job ended.
func (i *iglu) jobEnd(t *testing.T, id string) agentapi.JobEvent {
	t.Helper()
	var e agentapi.JobEvent
	until(t, 5*time.Minute, "job "+id+" does not end", func() error {
		i.mu.Lock()
		defer i.mu.Unlock()
		n := slices.IndexFunc(i.jobs, func(e agentapi.JobEvent) bool { return e.Run == id && e.Event == agentapi.JobEnded })
		if n < 0 {
			return errors.New("no end")
		}
		e = i.jobs[n]
		return nil
	})
	return e
}

// counting is a job that writes a number to a file, over and over, from a program
// that it starts.
func counting(id byte, name string) agentapi.JobStart {
	return powershellJob(id, `powershell -NoProfile -Command 'for ($n = 0; ; $n++) { [IO.File]::WriteAllText(''`+name+`'', $n); Start-Sleep -Milliseconds 100 }'`)
}

// counts says whether such a job goes on.
func counts(t *testing.T, name string) bool {
	t.Helper()
	read := func() string {
		raw, _ := os.ReadFile(filepath.Join(work, name))
		return string(raw)
	}
	first := read()
	for range 30 {
		time.Sleep(100 * time.Millisecond)
		if now := read(); now != "" && now != first {
			return true
		}
	}
	return false
}

// jobs tries jobs (spec §23.3), sites (§24) and tunnels (§24.7).
func jobs(t *testing.T, c *agentapi.Client, i *iglu) {
	t.Helper()
	ctx := t.Context()
	t.Run("jobs", func(t *testing.T) {
		must(t, os.MkdirAll(filepath.Join(work, "reports"), 0o755))
		first := powershellJob('0', `'who='+[Environment]::UserName; 'stage='+$env:STAGE; 'desk='+$env:DESK; 'key='+$env:API_KEY; 'in='+(Get-Location).Path; [Console]::Error.WriteLine('trouble'); Set-Content out.csv 1; exit 3`)
		first.Workdir, first.Env, first.Outputs = agentapi.JobWork+"/reports", map[string]string{"DESK": `fx "a" %PATH%`}, []string{"*.csv"}
		must(t, c.StartJob(ctx, first))
		if e := i.jobEnd(t, first.ID); e.Result != "failed" || e.ExitCode == nil || *e.ExitCode != 3 || len(e.Outputs) != 1 || e.Outputs[0].Path != "reports/out.csv" {
			t.Errorf("it ended as %+v", e)
		}
		log, err := c.JobLog(ctx, first.ID)
		must(t, err)
		for _, want := range []string{"who=iglu", "stage=dev", `desk=fx "a" %PATH%`, "key=" + agentapi.Masked, `in=C:\Users\iglu\work\reports`, "trouble"} {
			if !strings.Contains(string(log), want) {
				t.Errorf("the log lacks %s:\n%s", want, log)
			}
		}
		if got := powershell(t, `(Get-Acl 'C:\Users\iglu\`+filepath.FromSlash(strings.TrimPrefix(agentapi.JobLogDir, "/home/dev/"))+`\`+first.ID+`.log').Access.IdentityReference.Value -join ' '`); !strings.Contains(got, `\iglu`) {
			t.Errorf("the log is for %s", got)
		}

		late := powershellJob('1', "Start-Sleep 60")
		late.TimeoutSeconds = 3
		big := powershellJob('2', "try { $a = [byte[]]::new(900MB); 'it fits' } catch { exit 9 }")
		big.MemoryBytes = 400 << 20
		none := powershellJob('3', "")
		none.Argv = []string{"no-such-program"}
		for _, j := range []agentapi.JobStart{late, big, none} {
			must(t, c.StartJob(ctx, j))
		}
		if e := i.jobEnd(t, late.ID); e.Result != "timed_out" {
			t.Errorf("a long one ended as %+v", e)
		}
		if e := i.jobEnd(t, big.ID); e.ExitCode == nil || *e.ExitCode != 9 {
			t.Errorf("a big one ended as %+v", e)
		}
		if e := i.jobEnd(t, none.ID); e.Result != "failed" || e.Reason != "It could not be started. Its log says why." {
			t.Errorf("one without a program ended as %+v", e)
		}
		if log, err := c.JobLog(ctx, none.ID); err != nil || !strings.Contains(string(log), "no-such-program") {
			t.Errorf("its log is %q, %v", log, err)
		}

		cancelled := counting('4', "cancelled.txt")
		must(t, c.StartJob(ctx, cancelled))
		until(t, 30*time.Second, "it does not count", func() error {
			if !counts(t, "cancelled.txt") {
				return errors.New("the number stays")
			}
			return nil
		})
		must(t, c.CancelJob(ctx, cancelled.ID))
		if e := i.jobEnd(t, cancelled.ID); e.Result != "cancelled" {
			t.Errorf("it ended as %+v", e)
		}
		if counts(t, "cancelled.txt") {
			t.Error("what a cancelled job started goes on")
		}
	})

	t.Run("sites and tunnels", func(t *testing.T) {
		const live, folder = "5b6f8c1e-2d3a-4b5c-8d9e-0f1a2b3c4d5e", "6c7a9d2f-3e4b-4c6d-9e0f-1a2b3c4d5e6f"
		must(t, os.MkdirAll(filepath.Join(work, "page", ".git"), 0o755))
		must(t, errors.Join(os.WriteFile(filepath.Join(work, "page", "index.html"), []byte("a page"), 0o644), os.WriteFile(filepath.Join(work, "page", ".git", "config"), []byte("x"), 0o644)))
		server := func(says string) *agentapi.SiteProcess {
			return &agentapi.SiteProcess{Argv: []string{"powershell", "-NoProfile", "-Command", `$l = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 3000); $l.Start(); 'listening'
while ($true) { $c = $l.AcceptTcpClient(); $s = $c.GetStream(); $null = $s.Read([byte[]]::new(4096), 0, 4096); $b = [Text.Encoding]::ASCII.GetBytes("HTTP/1.1 200 OK` + "`r`nContent-Length: $($env:SAYS.Length)`r`nConnection: close`r`n`r`n" + `$env:SAYS"); $s.Write($b, 0, $b.Length); $c.Close() }`}, Env: map[string]string{"SAYS": says}}
		}
		sites := func(says string) agentapi.SitesRequest {
			return agentapi.SitesRequest{Sites: []agentapi.SiteSpec{{ID: live, Type: "live_port", Port: 3000, Relay: agentapi.RelayFirst, Process: server(says)},
				{ID: folder, Type: "static_live", Folder: agentapi.JobWork + "/page", Static: agentapi.StaticFirst}}}
		}
		apply := func(says string) {
			t.Helper()
			until(t, 30*time.Second, "a site is not up", func() error {
				got, err := c.ApplySites(ctx, sites(says))
				if err == nil && slices.ContainsFunc(got.Sites, func(s agentapi.SiteState) bool { return !s.Up }) {
					err = fmt.Errorf("%+v", got.Sites)
				}
				return err
			})
		}
		get := func(port int, path string) (int, string) {
			t.Helper()
			res, err := http.Get(fmt.Sprintf("http://%s:%d%s", i.ip, port, path)) //nolint:noctx // this machine's own
			must(t, err)
			defer func() { _ = res.Body.Close() }()
			body, _ := io.ReadAll(res.Body)
			return res.StatusCode, string(body)
		}
		apply("hello")
		if code, body := get(agentapi.RelayFirst, "/"); code != 200 || body != "hello" {
			t.Errorf("the program answers %d %q", code, body)
		}
		if code, body := get(agentapi.StaticFirst, "/"); code != 200 || body != "a page" {
			t.Errorf("the folder answers %d %q", code, body)
		}
		for _, hidden := range []string{"/.git/config", "/GIT~1/config", "/x%5C..%5C.git/config", "/index.html::$DATA"} {
			if code, body := get(agentapi.StaticFirst, hidden); code != 404 {
				t.Errorf("%s answers %d %q", hidden, code, body)
			}
		}
		apply("hello again")
		until(t, 30*time.Second, "the changed program does not answer", func() error {
			if _, body := get(agentapi.RelayFirst, "/"); body != "hello again" {
				return errors.New(body)
			}
			return nil
		})
		lines := []string{}
		must(t, c.LogStream(ctx, "iglu-site-"+live, time.Time{}, false, func(l agentapi.LogLine) error { lines = append(lines, l.Msg); return nil }))
		if !slices.Contains(lines, "listening") {
			t.Errorf("the program's log is %q", lines)
		}

		s, err := c.Tunnel(ctx, 3000)
		must(t, err)
		_, err = io.WriteString(s, "GET / HTTP/1.0\r\n\r\n")
		must(t, err)
		if body, _ := io.ReadAll(s); !strings.HasSuffix(string(body), "\r\n\r\nhello again") {
			t.Errorf("through a tunnel: %q", body)
		}
		_ = s.Close()

		snap, err := c.SnapshotFolder(ctx, agentapi.SnapshotRequest{Folder: agentapi.JobWork + "/page", MaxBytes: 1 << 20, MaxFiles: 10})
		must(t, err)
		h, err := tar.NewReader(snap).Next()
		must(t, errors.Join(err, snap.Close()))
		if h.Name != "index.html" {
			t.Errorf("a snapshot starts with %s", h.Name)
		}

		_, err = c.ApplySites(ctx, agentapi.SitesRequest{Sites: []agentapi.SiteSpec{}})
		must(t, err)
		ports, err := c.ListeningPorts(ctx)
		must(t, err)
		if slices.ContainsFunc(ports.Ports, func(l agentapi.Listener) bool { return l.Port == 3000 || l.Port == agentapi.RelayFirst }) {
			t.Errorf("sites that ended still listen: %+v", ports)
		}
	})
}
