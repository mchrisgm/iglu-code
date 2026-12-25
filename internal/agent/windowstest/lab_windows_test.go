package windowstest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func mini(t *testing.T, i *iglu, program string) {
	raw, err := os.ReadFile(program)
	must(t, err)
	must(t, os.MkdirAll(programs, 0o755))
	must(t, os.MkdirAll(agentapi.WindowsState, 0o755))
	must(t, os.WriteFile(programs+`\iglu-agent.exe`, raw, 0o755))
	must(t, os.WriteFile(`C:\ca.pem`, []byte(i.ca), 0o600))
	powershell(t, `$ProgressPreference='SilentlyContinue'; Import-Certificate -FilePath C:\ca.pem -CertStoreLocation Cert:\LocalMachine\Root | Out-Null
Invoke-WebRequest https://github.com/tsl0922/ttyd/releases/download/1.7.7/ttyd.win32.exe -OutFile 'C:\Program Files\Iglu\ttyd.exe'
$service = '"C:\Program Files\Iglu\iglu-agent.exe" -iglu `+i.url+` -build-id windows-1'
New-Service -Name iglu-agent -BinaryPathName $service -StartupType Manual | Out-Null
sc.exe failure iglu-agent reset= 0 actions= restart/5000 | Out-Null`)
}

func TestLab(t *testing.T) {
	if who := run(t, "whoami"); !strings.Contains(strings.ToLower(who), "system") {
		t.Fatalf("this runs as LocalSystem, not as %s", who)
	}
	i := startIglu(t)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	pubKey := base64.StdEncoding.EncodeToString(pub)

	mini(t, i, build(t, "v1.0.0", pubKey, "../../../cmd/iglu-agent"))
	must(t, os.WriteFile(filepath.Join(agentapi.WindowsState, "enrol.key"), []byte("build-key\n"), 0o600)) // seal.ps1 does this
	run(t, "git", "config", "--system", "credential."+i.url+".helper", `!"C:/Program Files/Iglu/iglu-agent.exe" git-credential`)
	run(t, "git", "config", "--system", "credential."+i.url+".useHttpPath", "true")
	run(t, "sc.exe", "start", "iglu-agent")
	t.Cleanup(func() {
		log, _ := os.ReadFile(filepath.Join(agentapi.WindowsState, "agent.log"))
		t.Logf("the agent's log:\n%s", log)
	})

	until(t, time.Minute, "the agent does not enrol", func() error {
		i.mu.Lock()
		defer i.mu.Unlock()
		if i.enrolled == 0 {
			return errors.New("no enrolment")
		}
		return nil
	})
	c, ctx := i.client(), t.Context()
	until(t, time.Minute, "the agent does not answer", func() error { return c.Heartbeat(ctx) })
	st, err := c.Status(ctx)
	must(t, err)
	if st.Version != "v1.0.0" || st.Desktop == nil || len(st.Desktop.Missing) != 4 || st.DiskTotal == 0 || st.DiskUsed == 0 {
		t.Errorf("status %+v", st)
	}

	if !t.Run("the user gets a password and a folder", func(t *testing.T) {
		ready, err := c.SetDesktop(ctx, agentapi.Desktop{Password: userPassword, Sudo: true})
		must(t, err)
		if len(ready.CertSHA256) != 64 {
			t.Errorf("the certificate is %q", ready.CertSHA256)
		}
		if got := powershell(t, "(Get-LocalGroupMember -SID S-1-5-32-544).Name -join ' '"); !strings.Contains(got, `\iglu`) {
			t.Errorf("the administrators are %s", got)
		}
		if _, err := c.SetDesktop(ctx, agentapi.Desktop{Password: userPassword}); err != nil {
			t.Fatal(err)
		}
		for sid, want := range map[string]bool{"S-1-5-32-544": false, "S-1-5-32-545": true, "S-1-5-32-555": true} {
			if got := powershell(t, "(Get-LocalGroupMember -SID "+sid+").Name -join ' '"); strings.Contains(got, `\iglu`) != want {
				t.Errorf("the members of %s are %s", sid, got)
			}
		}
		if info, err := os.Stat(filepath.Join(agentapi.WindowsHome, "work")); err != nil || !info.IsDir() {
			t.Errorf("the work folder: %v", err)
		}
	}) {
		t.FailNow() // nothing below works without
	}

	secrets := agentapi.Secrets{
		Secrets: []agentapi.Secret{{Name: "API_KEY", Value: "s3cret & \"quoted\" %PATH%"}, {Name: "KEY_FILE", Value: "s3cret in a file", File: true}},
		Creds:   []agentapi.Cred{{Name: "nuget", Content: `<configuration><packageSources><clear/><add key="firm" value="https://nuget.firm.example/v3/index.json"/></packageSources></configuration>`}},
	}
	keyFile := filepath.Join(agentapi.WindowsRun, "personal", "KEY_FILE")

	t.Run("the settings", func(t *testing.T) {
		_, err := c.ApplyConfig(ctx, agentapi.Config{Proxy: "http://" + i.ip.String() + ":3128", NoProxy: "localhost,127.0.0.1," + i.ip.String() + ",.firm.example",
			Env: map[string]string{"STAGE": "dev"},
			Packages: []agentapi.PackageFile{{Path: "/usr/local/share/ca-certificates/iglu/firm-1.crt", Content: firmCA(t)}, {Path: "/etc/pip.conf", Content: "[global]\nindex-url = https://pypi.firm.example/simple\n"},
				{Path: "/etc/opt/NuGet/Config/NuGet.Config", Link: agentapi.CredsDir + "/nuget"}},
			PackagesLocked:    true,
			ExtensionsAllowed: map[string]bool{"redhat.vscode-yaml": true}})
		must(t, err)
		if got := run(t, "netsh", "winhttp", "show", "proxy"); !strings.Contains(got, i.ip.String()+":3128") || !strings.Contains(got, "*.firm.example") {
			t.Errorf("WinHTTP: %s", got)
		}
		if got := powershell(t, `(Get-ChildItem Cert:\LocalMachine\Root | Where-Object Subject -eq 'CN=Firm CA (test)').Count`); got != "1" {
			t.Errorf("the firm's certificate is there %q times", got)
		}
		roots, err := os.ReadFile(filepath.Join(agentapi.WindowsPublic, "ca.pem"))
		if err != nil || strings.Count(string(roots), "BEGIN CERTIFICATE") < 5 {
			t.Errorf("ca.pem: %v, %d bytes", err, len(roots))
		}
		must(t, c.ApplySecrets(ctx, secrets))
	})

	_ = secrets
	terminal(t, i, c)
	jobs(t, c, i)
	notebook(t, c, i)
	t.Run("an update", func(t *testing.T) {
		ttyd := listener(t)
		long := counting('5', "long.txt")
		must(t, c.StartJob(ctx, long))
		next := build(t, "v1.1.0", pubKey, "../../../cmd/iglu-agent")
		f := signed(t, key, "v1.1.0", next)
		i.mu.Lock()
		i.releases[f.SHA256] = next
		i.mu.Unlock()
		must(t, c.Update(ctx, agentapi.Update{File: f}))
		until(t, time.Minute, "the new agent does not answer", func() error { return is(ctx, c, "v1.1.0") })
		st, err := c.Status(ctx)
		must(t, err)
		_ = st
		until(t, 3*time.Minute, "the check after the update does not end", func() error {
			if out, err := exec.CommandContext(ctx, "schtasks", "/Query", "/TN", "iglu-agent-check").CombinedOutput(); err == nil {
				return errors.New(string(out))
			}
			return nil
		})
		must(t, is(ctx, c, "v1.1.0"))
		// Iglu gives a new agent a new password, and what is open goes on.
		_, err = c.SetDesktop(ctx, agentapi.Desktop{Password: userPassword + "2"})
		must(t, err)
		_, err = c.ApplyConfig(ctx, agentapi.Config{Env: map[string]string{"STAGE": "dev"}})
		must(t, errors.Join(err, c.ApplySecrets(ctx, secrets)))
		if got := typed(t, "work>", "'stage='+$env:STAGE; 'file='+(Get-Content "+keyFile+"); 'end='+(1+1)\r", "end=2"); listener(t) != ttyd || !strings.Contains(got, "stage=dev") || !strings.Contains(got, "file=s3cret in a file") {
			t.Errorf("another terminal, or it lacks something: %q", got)
		}
		if !counts(t, "long.txt") {
			t.Error("a job ended with the agent before it")
		}
		must(t, c.FreezeJobs(ctx))
		if counts(t, "long.txt") {
			t.Error("a frozen job goes on")
		}
		must(t, c.CancelJob(ctx, long.ID))
		if e := i.jobEnd(t, long.ID); e.Result != "cancelled" {
			t.Errorf("a job from before the update ended as %+v", e)
		}
	})

	t.Run("a bad update is taken back", func(t *testing.T) {
		next := build(t, "v1.2.0", pubKey, "./broken")
		f := signed(t, key, "v1.2.0", next)
		i.mu.Lock()
		i.releases[f.SHA256] = next
		i.mu.Unlock()
		must(t, c.Update(ctx, agentapi.Update{File: f}))
		time.Sleep(10 * time.Second)
		if err := c.Heartbeat(ctx); err == nil {
			t.Error("the broken agent answers")
		}
		until(t, 4*time.Minute, "the agent from before does not come back", func() error { return is(ctx, c, "v1.1.0") })
	})

	t.Run("the service stops and starts", func(t *testing.T) {
		must(t, c.Sync(ctx))
		run(t, "sc.exe", "stop", "iglu-agent")
		until(t, 30*time.Second, "it does not stop", func() error {
			if got := run(t, "sc.exe", "query", "iglu-agent"); !strings.Contains(got, "STOPPED") {
				return errors.New(got)
			}
			return nil
		})
		run(t, "sc.exe", "start", "iglu-agent")
		until(t, time.Minute, "it does not start", func() error { return is(ctx, c, "v1.1.0") })
		if i.enrolled != 1 {
			t.Errorf("it enrolled %d times", i.enrolled)
		}
		if got, err := c.ApplyApps(ctx, agentapi.AppsRequest{Apps: []string{"desktop"}}); err != nil || len(got.Apps) != 1 {
			t.Errorf("the apps are %+v, %v", got, err)
		}
		if got := listener(t); got != "" {
			t.Errorf("the terminal still runs: %s", got)
		}
	})
}

