package windowstest

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/mchrisgm/iglu-code/internal/agent"
	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/release"
)

const (
	programs = agentapi.WindowsPrograms
	// handover is where the workflow finds the user's password, to sign in.
	handover     = `C:\iglu-test`
	userPassword = "Not-A-Real-Pass-1!"
	filePassword = "Files-Pass-2!word"
)

// iglu plays Iglu's internal listener.
type iglu struct {
	url  string
	ip   netip.Addr
	ca   string // PEM
	pin  string
	repo string // a folder that git clones from

	mu       sync.Mutex
	key      string // that igloos enrol with
	mac      string
	control  string
	token    string
	enrolled int
	releases map[string]string // by SHA-256
	sums     map[string]string // of the language versions
	asked    []agentapi.DataCredentialRequest
	commands []agentapi.CommandEvent
	jobs     []agentapi.JobEvent
}

func (i *iglu) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	i.mu.Lock()
	defer i.mu.Unlock()
	answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	mine := r.Header.Get("Authorization") == "Bearer "+i.token
	switch path := r.URL.Path; {
	case path == "/internal/enrol":
		var ask agentapi.EnrolRequest
		if err := json.NewDecoder(r.Body).Decode(&ask); err != nil || ask.EnrolKey != i.key || ask.Again {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		i.enrolled++
		i.mac = ask.MAC
		i.token, i.control, i.pin = "agent-token", "control-token-of-this-igloo", ask.CertSHA256
		answer(agentapi.Credentials{Token: i.token, Control: i.control})
	case path == "/internal/servers":
		answer(map[string]any{"addresses": []netip.Addr{i.ip}})
	case path == "/internal/data-credential" && mine:
		var ask agentapi.DataCredentialRequest
		_ = json.NewDecoder(r.Body).Decode(&ask)
		i.asked = append(i.asked, ask)
		if ask.Purpose == agentapi.DriveMountPurpose {
			answer(map[string]any{"type": "smb", "username": `.\iglufiles`, "password": filePassword, "expires_at": time.Now().Add(time.Hour)})
			return
		}
		answer(map[string]any{"type": "postgres", "username": "reader", "password": "db-pass", "expires_at": time.Now().Add(time.Hour)})
	case path == "/internal/command-events" && mine:
		var b agentapi.CommandEvents
		_ = json.NewDecoder(r.Body).Decode(&b)
		i.commands = append(i.commands, b.Events...)
		w.WriteHeader(http.StatusNoContent)
	case path == "/internal/job-events" && mine:
		var e agentapi.JobEvent
		_ = json.NewDecoder(r.Body).Decode(&e)
		i.jobs = append(i.jobs, e)
		w.WriteHeader(http.StatusNoContent)
	case path == "/internal/git-credential" && mine:
		answer(map[string]any{"username": "x-access-token", "password": "git-pass", "expires_at": time.Now().Add(time.Hour)})
	case (strings.HasPrefix(path, "/internal/releases/") || strings.HasPrefix(path, "/internal/runtimes/")) && mine:
		http.ServeFile(w, r, i.releases[filepath.Base(path)])
	case strings.HasPrefix(path, "/firm/"):
		if user, pass, _ := r.BasicAuth(); user != "x-access-token" || pass != "git-pass" {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.StripPrefix("/firm/", http.FileServer(http.Dir(i.repo))).ServeHTTP(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// startIglu listens on this machine's own address, as Iglu does on the igloos'
// network.
func startIglu(t *testing.T) *iglu {
	t.Helper()
	c, err := net.Dial("udp", "10.0.0.1:9") // nothing is sent; it names the network card
	must(t, err)
	ip := c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
	must(t, c.Close())

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Iglu internal CA (test)"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	must(t, err)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "iglu"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{ip.AsSlice()}, DNSNames: []string{"git.iglu.test"}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, key)
	must(t, err)

	i := &iglu{url: "https://" + ip.String() + ":8788", ip: ip, releases: map[string]string{}, sums: map[string]string{}, repo: t.TempDir(), key: "build-key",
		ca: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))}
	l, err := tls.Listen("tcp", ip.String()+":8788", &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: key}}})
	must(t, err)
	hs := &http.Server{Handler: i, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = hs.Serve(l) }()
	t.Cleanup(func() { _ = hs.Close() })
	return i
}

func (i *iglu) client() *agentapi.Client {
	i.mu.Lock()
	defer i.mu.Unlock()
	return agentapi.NewClient(netip.AddrPortFrom(i.ip, agentapi.Port), i.pin, i.control)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out)
}

func powershell(t *testing.T, script string) string {
	t.Helper()
	return strings.TrimSpace(run(t, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; "+script))
}

// until tries for a while.
func until(t *testing.T, limit time.Duration, what string, ok func() error) {
	t.Helper()
	var err error
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(time.Second) {
		if err = ok(); err == nil {
			return
		}
	}
	t.Fatalf("%s: %v", what, err)
}

// build makes an agent of a version that takes updates signed with key.
func build(t *testing.T, version, key, pkg string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "iglu-agent.exe")
	const release = "github.com/mchrisgm/iglu-code/internal/release"
	run(t, "go", "build", "-buildvcs=false", "-ldflags", "-X "+release+".version="+version+" -X "+release+".Key="+key, "-o", out, pkg)
	return out
}

// signed describes a program as scripts/sign-release.sh does.
func signed(t *testing.T, key ed25519.PrivateKey, version, path string) release.File {
	t.Helper()
	raw, err := os.ReadFile(path)
	must(t, err)
	sum := sha256.Sum256(raw)
	f := release.File{Program: release.Agent, Version: version, Platform: "windows/amd64", SHA256: hex.EncodeToString(sum[:])}
	f.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte("iglu release\n"+f.Program+"\n"+version+"\n"+f.Platform+"\n"+f.SHA256+"\n")))
	return f
}

// inSession runs a command line in the user's session as they would, and gives
// what it prints.
func inSession(t *testing.T, session uint32, command string) string {
	t.Helper()
	var token windows.Token
	must(t, windows.WTSQueryUserToken(session, &token))
	defer func() { _ = token.Close() }()
	out := filepath.Join(agentapi.WindowsHome, "iglu-test-out.txt")
	_ = os.Remove(out)
	cmd := exec.CommandContext(t.Context(), `C:\Windows\System32\cmd.exe`)
	env, err := token.Environ(false)
	must(t, err)
	cmd.Env, cmd.Dir = env, agentapi.WindowsHome
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(token), CmdLine: `cmd.exe /d /s /c "(` + command + `) > "` + out + `" 2>&1"`, CreationFlags: windows.CREATE_NO_WINDOW}
	runErr := cmd.Run()
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("%s: %v, %v", command, runErr, err)
	}
	return string(raw)
}

// template turns this machine into what a build makes of a new Windows, with the
// build's own scripts and everything they download.
func template(t *testing.T, i *iglu, program string) {
	t.Helper()
	const scripts = "../../../deploy/packer/windows/"
	cd := t.TempDir()
	run(t, "go", "build", "-buildvcs=false", "-o", filepath.Join(cd, "iglu-data.exe"), "../../../cmd/iglu-data")
	for name, from := range map[string]string{"iglu-agent.exe": program, "iglu_data.py": "../../../clients/iglu_data/iglu_data.py", "setup.ps1": scripts + "setup.ps1", "scan.ps1": scripts + "scan.ps1", "pins.ps1": scripts + "pins.ps1", "inventory.ps1": scripts + "inventory.ps1", "sysprep.ps1": scripts + "sysprep.ps1", "start-here.html": scripts + "start-here.html", "iglu.vsix": "../../../clients/vscode-iglu/iglu.vsix", "pre-commit": "../../../deploy/template/iglu-hooks/pre-commit"} {
		raw, err := os.ReadFile(from)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(cd, name), raw, 0o600))
	}
	must(t, os.WriteFile(filepath.Join(cd, "iglu-internal-ca.pem"), []byte(i.ca), 0o600))
	answers, err := os.ReadFile(scripts + "unattend.xml")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(cd, "unattend.xml"), bytes.ReplaceAll(answers, []byte("${language}"), []byte("en-US")), 0o600)) // as Packer does
	// The firm's own program stands for Office.
	must(t, os.Mkdir(filepath.Join(cd, "firm"), 0o700))
	must(t, os.WriteFile(filepath.Join(cd, "firm", "install.ps1"), []byte(`Set-Content C:\iglu-build\firm.txt "from $PSScriptRoot"`), 0o600))
	i.bake(t, filepath.Join(cd, "languages"))
	raw, err := json.Marshal(map[string]any{"iglu_url": i.url, "build_id": "windows-1", "languages": []string{"python", "r", "oracle", "nvidia"}, "programs": "firm"})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(cd, "build.json"), raw, 0o600))
	run(t, "attrib.exe", "+R", filepath.Join(cd, "*"), "/S") // as Windows shows the files of a CD
	script := func(name string, args ...string) {
		t.Helper()
		began := time.Now()
		out := run(t, "powershell.exe", append([]string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(cd, name)}, args...)...)
		t.Logf("%s took %s:\n%s", name, time.Since(began).Round(time.Second), out)
	}
	script("setup.ps1")
	script("scan.ps1", "-Folder", `C:\Program Files\Microsoft VS Code`)

	var manifest struct {
		Apps      []string
		Agent     string
		GPUDriver string `json:"gpu-driver"`
		Dpkg, Pip []struct{ Name, Version string }
	}
	raw, err = os.ReadFile(`C:\iglu-build\manifest.json`)
	must(t, err)
	must(t, json.Unmarshal(raw, &manifest))
	installed := map[string]bool{}
	for _, p := range manifest.Dpkg {
		installed[p.Name] = p.Version != ""
	}
	if !slices.Equal(manifest.Apps, []string{"desktop", "terminal"}) || manifest.Agent != "v1.0.0" || manifest.GPUDriver != "582.99" || !installed["Git"] || !strings.HasPrefix(manifest.Dpkg[0].Version, "10.0.") || len(manifest.Pip) == 0 {
		t.Errorf("the manifest is %s", raw)
	}
	for _, name := range []string{"scan.json", "sbom.cdx.json"} {
		raw, err := os.ReadFile(`C:\iglu-build\` + name)
		must(t, err)
		if !json.Valid(raw) || len(raw) < 100 {
			t.Errorf("%s is %.200s", name, raw)
		}
	}
	for _, driver := range []string{"ODBC Driver 18 for SQL Server", "PostgreSQL Unicode(x64)", "MariaDB ODBC 3.2 Driver", "Oracle in instantclient_23_26", "SQLite3 ODBC Driver"} { // the names that DSNs use
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\ODBC\ODBCINST.INI\`+driver, registry.QUERY_VALUE)
		must(t, err)
		dll, _, err := k.GetStringValue("Driver")
		_ = k.Close()
		if _, there := os.Stat(dll); err != nil || there != nil {
			t.Errorf("the ODBC driver %s: %v, %v", driver, err, there)
		}
	}
	// The driver of a graphics card waits for one, and a remote desktop will use it.
	if got := run(t, "pnputil.exe", "/enum-drivers"); !strings.Contains(got, "nv_dispswi.inf") {
		t.Errorf("NVIDIA's driver is not in the store:\n%s", got)
	}
	if got := powershell(t, `(Select-String -SimpleMatch bEnumerateHWBeforeSW C:\Windows\PolicyDefinitions\TerminalServer.admx).Line.Trim()`); !strings.Contains(got, "bEnumerateHWBeforeSW") {
		t.Errorf("Windows has no such policy: %s", got)
	}
	if got := powershell(t, `(Get-CimInstance Win32_Service -Filter "Name='cloudbase-init'").StartName`); got != "LocalSystem" {
		t.Errorf("cloudbase-init runs as %s", got)
	}
	if got := powershell(t, `$url = [uri]((Get-Content 'C:\Users\Public\Desktop\Start here.url')[1] -replace '^URL='); (Get-Item $url.LocalPath).Length -gt 1000`); got != "True" {
		t.Errorf("the Start here shortcut leads nowhere: %s", got)
	}
	if got, err := os.ReadFile(`C:\iglu-build\firm.txt`); err != nil || !strings.Contains(string(got), "firm") {
		t.Errorf("the firm's programs: %s, %v", got, err)
	}
}

func TestTheAgentOnARealWindowsMachine(t *testing.T) {
	if who := run(t, "whoami"); !strings.Contains(strings.ToLower(who), "system") {
		t.Fatalf("this runs as LocalSystem, not as %s", who)
	}
	i := startIglu(t)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	pubKey := base64.StdEncoding.EncodeToString(pub)

	i.store(t)
	template(t, i, build(t, "v1.0.0", pubKey, "../../../cmd/iglu-agent"))
	seal, err := os.ReadFile("../../../deploy/packer/windows/seal.ps1")
	must(t, err)
	first, _, found := strings.Cut(string(seal), "\n# Packer is still connected") // the rest needs a restart
	if !found {
		t.Fatal("seal.ps1 has other steps")
	}
	must(t, os.WriteFile(`C:\iglu-build\enrol.key`, []byte("build-key\n"), 0o600))
	powershell(t, first)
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

	if g, err := c.GPU(ctx); err != nil || g.Cards != 0 {
		t.Errorf("a machine without a graphics card says %+v, %v", g, err)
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
		Secrets: []agentapi.Secret{{Name: "API_KEY", Value: "s3cret & \"quoted\" %PATH%"}, {Name: "KEY_FILE", Value: "s3cret in a file", File: true, Personal: true}},
		Creds:   []agentapi.Cred{{Name: "nuget", Content: `<configuration><packageSources><clear/><add key="firm" value="https://nuget.firm.example/v3/index.json"/></packageSources></configuration>`}},
	}
	keyFile := filepath.Join(agentapi.WindowsRun, "personal", "KEY_FILE")

	settings := agentapi.Config{Proxy: "http://" + i.ip.String() + ":3128", NoProxy: "localhost,127.0.0.1," + i.ip.String() + ",.firm.example",
		Env: map[string]string{"STAGE": "dev"},
		Packages: []agentapi.PackageFile{{Path: "/usr/local/share/ca-certificates/iglu/firm-1.crt", Content: firmCA(t)}, {Path: "/etc/pip.conf", Content: "[global]\nindex-url = https://pypi.firm.example/simple\n"},
			{Path: "/etc/opt/NuGet/Config/NuGet.Config", Link: agentapi.CredsDir + "/nuget"}},
		PackagesLocked:    true,
		ExtensionsAllowed: map[string]bool{"redhat.vscode-yaml": true}}
	t.Run("the settings", func(t *testing.T) {
		_, err := c.ApplyConfig(ctx, settings)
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

	t.Run("a clone as the user, with Iglu's credential", func(t *testing.T) {
		src := t.TempDir()
		for _, args := range [][]string{{"init", "-q", "-b", "main", src}, {"-C", src, "-c", "user.name=t", "-c", "user.email=t@iglu.test", "commit", "-q", "--allow-empty", "-m", "first"},
			{"clone", "-q", "--bare", src, filepath.Join(i.repo, "app.git")}, {"-C", filepath.Join(i.repo, "app.git"), "update-server-info"}} {
			run(t, "git", args...)
		}
		// Every git writes here what it starts and how that ends.
		trace := filepath.Join(handover, "git")
		must(t, os.MkdirAll(trace, 0o755))
		run(t, "icacls", trace, "/grant", "*S-1-1-0:(OI)(CI)F")
		run(t, "git", "config", "--system", "trace2.normalTarget", filepath.ToSlash(trace))
		if _, err := c.Clone(ctx, agentapi.CloneRequest{URL: i.url + "/firm/app.git", Dir: "app"}); err != nil {
			t.Log(run(t, "git", "config", "--system", "--list", "--show-origin"))
			files, _ := filepath.Glob(filepath.Join(trace, "*"))
			for _, f := range files {
				raw, _ := os.ReadFile(f)
				t.Logf("%s:\n%s", f, raw)
			}
			t.Fatal(err)
		}
		dir := filepath.Join(agentapi.WindowsHome, "work", "app")
		if owner := powershell(t, `(Get-Acl '`+dir+`').Owner`); !strings.HasSuffix(owner, `\iglu`) {
			t.Errorf("the clone belongs to %s", owner)
		}
		st, err := c.Status(ctx)
		must(t, err)
		if len(st.Repos) != 1 || st.Repos[0].Dir != "app" {
			t.Errorf("repositories %+v", st.Repos)
		}
	})

	t.Run("the work folder travels", func(t *testing.T) {
		body, _, err := c.WorkArchive(ctx)
		must(t, err)
		raw, err := io.ReadAll(body)
		must(t, errors.Join(err, body.Close()))
		var names []string
		for tr := tar.NewReader(bytes.NewReader(raw)); ; {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			must(t, err)
			names = append(names, h.Name)
		}
		if !slices.Contains(names, "app/.git/HEAD") {
			t.Errorf("the archive has %v", names)
		}
		var in bytes.Buffer
		tw := tar.NewWriter(&in)
		must(t, tw.WriteHeader(&tar.Header{Name: "brought/", Typeflag: tar.TypeDir, Mode: 0o755}))
		must(t, tw.WriteHeader(&tar.Header{Name: "brought/a.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 5}))
		_, _ = tw.Write([]byte("hello"))
		must(t, tw.Close())
		if got, err := c.RestoreWork(ctx, &in); err != nil || got.Files != 1 {
			t.Errorf("%+v, %v", got, err)
		}
		if use, err := c.DiskUsage(ctx); err != nil || len(use.Folders) == 0 {
			t.Errorf("disk usage %+v, %v", use, err)
		}
	})

	t.Run("the console", func(t *testing.T) {
		n, stop := 0, errors.New("enough")
		var last agentapi.StatsSample
		if err := c.StatsStream(ctx, func(s agentapi.StatsSample) error {
			if last, n = s, n+1; n == 3 {
				return stop
			}
			return nil
		}); !errors.Is(err, stop) {
			t.Fatal(err)
		}
		if last.Cores < 1 || last.CPU <= 0 || last.CPU > 1 || last.Memory == 0 || last.MemoryMax < last.Memory {
			t.Errorf("the numbers are %+v", last)
		}
		t.Logf("a sample: %+v", last)
		ps, err := c.Processes(ctx)
		must(t, err)
		if len(ps.Processes) != agentapi.TopProcesses || ps.Processes[0].Command == "" {
			t.Errorf("processes %+v", ps.Processes)
		}
		if !slices.ContainsFunc(ps.Ports, func(l agentapi.Listener) bool { return l.Port == agentapi.Port && l.Process == "iglu-agent.exe" }) ||
			!slices.ContainsFunc(ps.Ports, func(l agentapi.Listener) bool { return l.Port == agentapi.DesktopPort }) {
			t.Errorf("ports %+v", ps.Ports)
		}
		t.Logf("the first processes: %+v", ps.Processes[:3])
	})

	terminal(t, i, c, settings)
	assistant(t, c, i)
	jobs(t, c, i)
	languages(t, i, c, settings)
	checks(t, i, c)
	personal(t, i, c, settings)

	share(t)
	sources := []agentapi.DataSource{
		{Slug: "risk", Name: "Risk", Type: "postgres", Environment: "uat", Classification: "internal", Mode: "read", AuthMode: "service", Host: "pg.firm.example", Port: 5432, Database: "risk"},
		{Slug: "research", Name: "Research", Type: "smb", Environment: "prod", Classification: "internal", Mode: "read", AuthMode: "service",
			Settings: map[string]string{"unc": "//" + i.ip.String() + "/iglutest", "paths": "q3", "seal": "true"}},
		{Slug: "ledger", Name: "Ledger", Type: "oracle", Environment: "prod", Classification: "internal", Mode: "read", AuthMode: "user_password", Host: i.ip.String(), Port: 1521, Database: "LEDGER"},
	}
	must(t, c.ApplyData(ctx, agentapi.Data{Sources: sources}))

	// Somebody's own settings, although the policy locks them.
	npmrc := filepath.Join(agentapi.WindowsHome, ".npmrc")
	must(t, errors.Join(os.Chmod(npmrc, 0o600), os.WriteFile(npmrc, []byte("registry=https://registry.npmjs.org/\n"), 0o600)))

	// The workflow signs in with a real remote desktop client.
	must(t, os.MkdirAll(handover, 0o755))
	must(t, os.WriteFile(filepath.Join(handover, "password"), []byte(userPassword), 0o644))
	var session uint32
	until(t, 4*time.Minute, "nobody signed in to the desktop", func() error {
		ids, err := new(agent.System).Sessions(agentapi.DesktopUser)
		ids = slices.DeleteFunc(ids, func(id uint32) bool { return id == 0 }) // the terminal's
		if err == nil && len(ids) == 0 {
			err = errors.New("no session")
		}
		if err == nil {
			session = ids[0]
		}
		return err
	})
	t.Logf("the desktop is session %d", session)

	t.Run("the desktop session has what Iglu gave", func(t *testing.T) {
		until(t, time.Minute, "the drive is not connected", func() error {
			if got := inSession(t, session, "net use"); !strings.Contains(got, "Z:") {
				return errors.New(got)
			}
			return nil
		})
		if got := inSession(t, session, `type Z:\hello.txt`); !strings.Contains(got, "from the file server") {
			t.Errorf("the drive has %q", got)
		}
		vars := inSession(t, session, "set")
		for _, want := range []string{"HTTPS_PROXY=http://" + i.ip.String() + ":3128", "STAGE=dev", "IGLU_DATA_RISK_HOST=pg.firm.example", `API_KEY=s3cret & "quoted" %PATH%`} {
			if !strings.Contains(vars, want) {
				t.Errorf("the session lacks %s:\n%s", want, vars)
			}
		}
		if got := inSession(t, session, `"C:\Program Files\Iglu\iglu-data.exe" get risk`); !strings.Contains(got, `"IGLU_DATA_RISK_PASSWORD":"db-pass"`) {
			t.Errorf("iglu-data says %s", got)
		}
		if got := inSession(t, session, `"C:\Program Files\Iglu\iglu-data.exe" env risk -- cmd /c echo %OS% ^%PGUSER^%`); !strings.Contains(got, "reader") {
			t.Errorf("iglu-data env says %s", got)
		}
		for _, path := range []string{agentapi.WindowsState, filepath.Join(agentapi.WindowsState, "token"), filepath.Join(agentapi.WindowsState, "enrol.key")} {
			if got := inSession(t, session, `type "`+path+`"`); strings.Contains(got, "agent-token") || strings.Contains(got, "build-key") {
				t.Errorf("the user reads %s: %s", path, got)
			}
		}
		if got := inSession(t, session, `echo x> "`+agentapi.WindowsPublic+`\x.txt" & echo x> "`+agentapi.WindowsRun+`\x.txt" & dir "`+agentapi.WindowsPublic+`" "`+agentapi.WindowsRun+`"`); strings.Contains(got, "x.txt\r\n") && strings.Count(strings.ToLower(got), "denied") < 2 {
			t.Errorf("the user writes to the agent's folders: %s", got)
		}
		if got := inSession(t, session, `reg query "HKLM\SOFTWARE\ODBC\ODBC.INI\IGLU_RISK"`); !strings.Contains(got, "pg.firm.example") {
			t.Errorf("the data source: %s", got)
		}
	})

	// script runs a file in the session, which spares its quotes a trip through cmd.exe.
	script := func(t *testing.T, name, content, command string) string {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(handover, name), []byte(content), 0o644))
		return inSession(t, session, command+" "+filepath.Join(handover, name))
	}

	t.Run("the ODBC drivers", func(t *testing.T) {
		got := script(t, "odbc.ps1", `foreach ($to in 'DSN=IGLU_LEDGER;Uid=a;Pwd=b', "Driver={SQLite3 ODBC Driver};Database=$env:TEMP\x.db") {
  $c = New-Object System.Data.Odbc.OdbcConnection $to
  try { $c.Open(); $q = $c.CreateCommand(); $q.CommandText = "select 'opened ' || sqlite_version()"; $q.ExecuteScalar() } catch { "$_" }
}`, "powershell.exe -NoProfile -ExecutionPolicy Bypass -File")
		// ORA-12541 is that nothing listens there, so the name was found.
		if !strings.Contains(got, "ORA-12541") || !strings.Contains(got, "opened 3.") {
			t.Errorf("they say %s", got)
		}
	})

	t.Run("VS Code has the template's extensions", func(t *testing.T) {
		must(t, c.SetEditor(ctx, agentapi.EditorInfo{Name: "calc-1", Status: "running"}))
		const code = `C:\Program Files\Microsoft VS Code`
		inSession(t, session, `powershell.exe -NoProfile -Command "Start-Process '`+code+`\Code.exe' --disable-gpu"`)
		var iglu string
		until(t, 3*time.Minute, "VS Code does not install them", func() error {
			got := inSession(t, session, `"`+code+`\bin\code.cmd" --list-extensions --show-versions`)
			for _, id := range []string{"charliermarsh.ruff", "esbenp.prettier-vscode", "ms-python.python", "ms-python.debugpy", "ms-toolsai.jupyter", "iglu.iglu"} {
				if !strings.Contains(got, id+"@") {
					return fmt.Errorf("no %s in %s", id, got)
				}
			}
			_, iglu, _ = strings.Cut(got, "iglu.iglu@")
			return nil
		})
		// Iglu's asks the agent with this code of its own; VS Code's program is a Node.js too.
		got := script(t, "igloo.js", `const at = require('path').join(process.env.USERPROFILE, '.vscode', 'extensions', 'iglu.iglu-`+strings.Fields(iglu)[0]+`', 'out', 'src')
require(at + '/socket.js').readIgloo(require(at + '/info.js').socketPath).then((i) => console.log('this is ' + i.name), (e) => console.log(String(e)))
`, `set ELECTRON_RUN_AS_NODE=1& "`+code+`\Code.exe"`)
		if !strings.Contains(got, "this is calc-1") {
			t.Errorf("Iglu's extension gets %s", got)
		}
		// The formatters use the firm's rules (spec §12.21).
		raw, err := os.ReadFile(filepath.Join(agentapi.WindowsHome, `.vscode\extensions\iglu.iglu-`+strings.Fields(iglu)[0], "package.json"))
		if err != nil || !strings.Contains(string(raw), `"ruff.configuration": "C:/ProgramData/Iglu/public/code-quality/ruff.toml"`) || strings.Contains(string(raw), "/etc/iglu") {
			t.Errorf("Iglu's extension has %s, %v", raw, err)
		}
	})

	t.Run("secrets as files", func(t *testing.T) {
		if got := inSession(t, session, "type "+keyFile); got != "s3cret in a file" {
			t.Errorf("the user reads %q", got)
		}
	})

	t.Run("locked package settings", func(t *testing.T) {
		until(t, 30*time.Second, "the change is not put back", func() error { // when somebody signs in
			if raw, err := os.ReadFile(npmrc); err != nil || strings.Contains(string(raw), "npmjs") {
				return fmt.Errorf("%s, %v", raw, err)
			}
			return nil
		})
		st, err := c.Status(ctx)
		must(t, err)
		if !slices.Equal(st.PackageDrift, []string{"~/.npmrc"}) {
			t.Errorf("the agent reports %v", st.PackageDrift)
		}
		if got := inSession(t, session, `echo x>> "%APPDATA%\pip\pip.ini"`); !strings.Contains(got, "denied") {
			t.Errorf("the user writes to a locked file: %s", got)
		}
		// What the tools themselves say they read.
		if got := inSession(t, session, "python -m pip config debug"); !strings.Contains(got, `iglu\AppData\Roaming\pip\pip.ini, exists: True`) || !strings.Contains(got, `iglu\pip\pip.ini, exists: True`) || !strings.Contains(got, `global.index-url: https://pypi.firm.example/simple`) {
			t.Errorf("pip reads %s", got)
		}
		if got := inSession(t, session, "dotnet nuget list source"); !strings.Contains(got, "nuget.firm.example") || strings.Contains(got, "api.nuget.org") {
			t.Errorf("NuGet uses %s", got)
		}
	})

	t.Run("the agent's log", func(t *testing.T) {
		var lines []agentapi.LogLine
		must(t, c.LogStream(ctx, "iglu-agent", time.Time{}, false, func(l agentapi.LogLine) error { lines = append(lines, l); return nil }))
		if !slices.ContainsFunc(lines, func(l agentapi.LogLine) bool {
			return strings.Contains(l.Msg, "the agent is serving") && l.Level == "INFO" && time.Since(l.TS) < time.Hour
		}) {
			t.Errorf("the log has %+v", lines)
		}
	})

	t.Run("nothing secret is on the disk", func(t *testing.T) {
		k, err := registry.OpenKey(registry.USERS, userSID(t)+`\Volatile Environment`, registry.QUERY_VALUE)
		must(t, err)
		if v, _, err := k.GetStringValue("API_KEY"); err != nil || !strings.HasPrefix(v, "s3cret") {
			t.Errorf("API_KEY is %q, %v", v, err)
		}
		_ = k.Close()
		// What the user's part of the registry looks like on the disk.
		hive := filepath.Join(t.TempDir(), "user.hiv")
		run(t, "reg", "save", `HKU\`+userSID(t), hive, "/y")
		raw, err := os.ReadFile(hive)
		must(t, err)
		if bytes.Contains(raw, utf16le("s3cret")) || bytes.Contains(raw, utf16le("db-pass")) || bytes.Contains(raw, utf16le(filePassword)) {
			t.Error("a secret is in the user's registry file")
		}
		if raw, err := os.ReadFile(keyFile); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("another account reads a secret's file: %q, %v", raw, err)
		}
		if raw := onDisk(t, places(t, keyFile)); len(bytes.Trim(raw, "\x00")) == 0 || bytes.Contains(raw, []byte("s3cret")) {
			t.Errorf("the disk has %q", raw)
		}
	})

	t.Run("a detached drive goes", func(t *testing.T) {
		must(t, c.ApplyData(ctx, agentapi.Data{Sources: sources[:1]}))
		until(t, 30*time.Second, "the drive is still there", func() error {
			if got := inSession(t, session, "net use"); strings.Contains(got, "Z:") {
				return errors.New(got)
			}
			return nil
		})
		st, err := c.Status(ctx)
		must(t, err)
		if len(st.Desktop.Missing) > 0 {
			t.Errorf("the agent says that it lacks something: %+v", st.Desktop)
		}
		res, err := c.TestData(ctx, "risk")
		must(t, err)
		t.Logf("a source without a server: %+v", res) // the runner may have no database driver
		if res.OK || res.Detail == "" {
			t.Errorf("the test says %+v", res)
		}
	})

	t.Run("an update", func(t *testing.T) {
		ttyd, over := listener(t), overSSH(t, i, c)
		long := counting('5', "long.txt")
		long.TimeoutSeconds = 900 // the check after an update takes two minutes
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
		if len(st.Desktop.Missing) != 4 {
			t.Error("a new agent says that it has what only the old one was given")
		}
		until(t, 3*time.Minute, "the check after the update does not end", func() error {
			if out, err := exec.CommandContext(ctx, "schtasks", "/Query", "/TN", "iglu-agent-check").CombinedOutput(); err == nil {
				return errors.New(string(out))
			}
			return nil
		})
		must(t, is(ctx, c, "v1.1.0"))
		if got := inSession(t, session, `"C:\Program Files\Iglu\iglu-agent.exe" -version`); !strings.Contains(got, "v1.1.0") {
			t.Errorf("the user's git cannot run the new agent: %s", got)
		}
		// Iglu gives a new agent a new password, and what is open goes on.
		_, err = c.SetDesktop(ctx, agentapi.Desktop{Password: userPassword + "2"})
		must(t, err)
		_, err = c.ApplyConfig(ctx, agentapi.Config{Env: map[string]string{"STAGE": "dev"}, SSH: true})
		must(t, errors.Join(err, c.ApplySecrets(ctx, secrets)))
		if got := inSession(t, session, "type "+keyFile); got != "s3cret in a file" {
			t.Errorf("after a new password, the user reads %q", got)
		}
		if got := typed(t, "work>", "'stage='+$env:STAGE; 'file='+(Get-Content "+keyFile+"); 'end='+(1+1)\r", "end=2"); listener(t) != ttyd || !strings.Contains(got, "stage=dev") || !strings.Contains(got, "file=s3cret in a file") {
			t.Errorf("another terminal, or it lacks something: %q", got)
		}
		if got, _ := commanded(t, over, "type "+keyFile, ""); got != "s3cret in a file" {
			t.Errorf("a connection from before the update gives %q", got)
		}
		closed(ctx, t, c, agentapi.Config{Env: map[string]string{"STAGE": "dev"}})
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

	teamTemplate(t, i, c, session)
}

func is(ctx context.Context, c *agentapi.Client, version string) error {
	st, err := c.Status(ctx)
	if err == nil && st.Version != version {
		err = fmt.Errorf("version %s answers", st.Version)
	}
	return err
}

// place is where on the disk a part of a file is.
type place struct{ at, size int64 }

// places are where a file's parts are, in its order.
func places(t *testing.T, path string) (out []place) {
	t.Helper()
	const cluster = 4096
	for _, m := range regexp.MustCompile(`Clusters: 0x([0-9a-f]+) +LCN: 0x([0-9a-f]+)`).FindAllStringSubmatch(run(t, "fsutil", "file", "queryextents", path), -1) {
		n, err := strconv.ParseInt(m[1], 16, 64)
		must(t, err)
		at, err := strconv.ParseInt(m[2], 16, 64)
		must(t, err)
		out = append(out, place{at * cluster, n * cluster})
	}
	if out == nil {
		t.Fatalf("%s has no place on the disk", path)
	}
	return out
}

// onDisk is what the disk has there.
func onDisk(t *testing.T, there []place) []byte {
	t.Helper()
	disk, err := os.Open(`\\.\C:`)
	must(t, err)
	defer func() { _ = disk.Close() }()
	var out bytes.Buffer
	for _, p := range there {
		_, err := io.Copy(&out, io.NewSectionReader(disk, p.at, p.size))
		must(t, err)
	}
	return out.Bytes()
}

func firmCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "Firm CA (test)"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	must(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// share makes a file share that only another user may read.
func share(t *testing.T) {
	t.Helper()
	dir := `C:\iglu-share`
	must(t, os.MkdirAll(filepath.Join(dir, "q3"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "q3", "hello.txt"), []byte("from the file server\r\n"), 0o644))
	powershell(t, `New-LocalUser -Name iglufiles -Password (ConvertTo-SecureString '`+filePassword+`' -AsPlainText -Force) | Out-Null; `+
		`icacls '`+dir+`' /inheritance:r /grant '*S-1-5-18:(OI)(CI)F' 'iglufiles:(OI)(CI)RX' | Out-Null; `+
		`New-SmbShare -Name iglutest -Path '`+dir+`' -ReadAccess iglufiles | Out-Null`)
}

func userSID(t *testing.T) string {
	t.Helper()
	sid, _, _, err := windows.LookupSID("", agentapi.DesktopUser)
	must(t, err)
	return sid.String()
}

func utf16le(s string) []byte {
	var b []byte
	for _, r := range s {
		b = append(b, byte(r), byte(r>>8))
	}
	return b
}
