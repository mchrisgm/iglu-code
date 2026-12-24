package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func testFiles(t *testing.T) (Files, *[]string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, devHome), 0o750); err != nil { // every igloo has dev's home
		t.Fatal(err)
	}
	var restarted []string
	return Files{
		CodeServerConfig: filepath.Join(dir, "etc/iglu/code-server.yaml"), CodeServerUnit: "code-server.service",
		Sudoers:  filepath.Join(dir, "sudoers.d/iglu-dev"),
		ProxyEnv: filepath.Join(dir, "etc/iglu/proxy.env"), AptProxy: filepath.Join(dir, "apt.conf.d/80iglu-proxy"),
		Root:      dir,
		Restart:   func(unit string) error { restarted = append(restarted, unit); return nil },
		UpdateCAs: func() error { restarted = append(restarted, "update-ca-certificates"); return nil },
	}, &restarted
}

func TestApplyConfigWritesCodeServerFlagsAndRestartsOnlyOnChange(t *testing.T) {
	f, restarted := testFiles(t)
	if err := os.MkdirAll(filepath.Dir(f.Sudoers), 0o750); err != nil {
		t.Fatal(err)
	}

	got, err := f.apply(agentapi.Config{})
	if err != nil || !slices.Equal(got.Restarted, []string{"code-server.service"}) {
		t.Fatalf("first apply: %+v, %v", got, err)
	}
	raw, _ := os.ReadFile(f.CodeServerConfig)
	for _, want := range []string{"auth: none\n", "disable-telemetry: true\n", "disable-file-downloads: true\n", "disable-file-uploads: true\n"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("code-server config lacks %q:\n%s", want, raw)
		}
	}
	if _, err := os.Stat(f.Sudoers); !os.IsNotExist(err) {
		t.Errorf("sudo is off but the sudoers file is there: %v", err)
	}

	if got, _ := f.apply(agentapi.Config{}); len(got.Restarted) != 0 || len(*restarted) != 1 {
		t.Errorf("an unchanged configuration restarted %v", got.Restarted)
	}

	if _, err := f.apply(agentapi.Config{FileDownloads: true, FileUploads: true, Sudo: true}); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(f.CodeServerConfig)
	if strings.Contains(string(raw), "disable-file") || len(*restarted) != 2 {
		t.Errorf("downloads and uploads on, but:\n%s (restarts %d)", raw, len(*restarted))
	}
	info, err := os.Stat(f.Sudoers)
	if err != nil || info.Mode().Perm() != 0o440 {
		t.Fatalf("sudoers: %v", err)
	}

	if _, err := f.apply(agentapi.Config{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.Sudoers); !os.IsNotExist(err) {
		t.Error("turning sudo off left the sudoers entry")
	}
}

func TestNothingDevDoesToGradleKeepsASettingFromTakingEffect(t *testing.T) {
	open := agentapi.Config{FileDownloads: true, Sudo: true, Packages: []agentapi.PackageFile{{Path: agentapi.GradleInit, Content: "// iglu\n"}}}
	for name, plant := range map[string]func(t *testing.T, gradle string){
		"a plain file": func(t *testing.T, gradle string) { write(t, filepath.Dir(gradle), map[string]string{".gradle": ""}) },
		"an absolute link": func(t *testing.T, gradle string) {
			cache := filepath.Join(filepath.Dir(gradle), "work", "gradle-cache")
			if err := errors.Join(os.MkdirAll(cache, 0o750), os.Symlink(cache, gradle)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		f, restarted := testFiles(t)
		if err := os.MkdirAll(filepath.Dir(f.Sudoers), 0o750); err != nil {
			t.Fatal(err)
		}
		if _, err := f.apply(open); err != nil {
			t.Fatal(err)
		}
		gradle := filepath.Join(f.Root, devHome, ".gradle")
		if err := os.RemoveAll(gradle); err != nil {
			t.Fatal(err)
		}
		plant(t, gradle)
		before := len(*restarted)
		// With the init script sent, and with none.
		for _, cfg := range []agentapi.Config{{Packages: open.Packages}, {}} {
			if _, err := f.apply(cfg); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		raw, _ := os.ReadFile(f.CodeServerConfig)
		if _, err := os.Stat(f.Sudoers); !os.IsNotExist(err) || !strings.Contains(string(raw), "disable-file-downloads: true\n") || len(*restarted) != before+1 {
			t.Errorf("%s: sudo %v, restarts %d, code-server:\n%s", name, err, len(*restarted)-before, raw)
		}
	}
}

func TestAStepThatFailsDoesNotLoseTheRestart(t *testing.T) {
	f, restarted := testFiles(t)
	update := f.UpdateCAs
	f.UpdateCAs = func() error { return errors.New("no space left") }
	cfg := agentapi.Config{Proxy: "http://10.77.0.2:3128", NoProxy: "localhost", Packages: []agentapi.PackageFile{{Path: agentapi.CADir + "firm-1.crt", Content: certPEM(t)}}}
	if _, err := f.apply(cfg); err == nil {
		t.Fatal("the failure was swallowed")
	}
	if !slices.Contains(*restarted, "code-server.service") {
		t.Error("code-server still runs with the old proxy")
	}
	*restarted = nil
	f.UpdateCAs = update
	if _, err := f.apply(cfg); err != nil {
		t.Fatal(err)
	}
	if want := []string{"update-ca-certificates", "code-server.service"}; !slices.Equal(*restarted, want) {
		t.Errorf("the next pass ran %v, want %v", *restarted, want)
	}
}

func TestApplyConfigOverTheWire(t *testing.T) {
	addr, pin, _ := serve(t, mustLoopback())
	c := agentapi.NewClient(addr, pin, control)
	got, err := c.ApplyConfig(context.Background(), agentapi.Config{Sudo: true})
	if err != nil || len(got.Restarted) != 1 {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestApplyConfigPointsTheIglooAtTheEgressProxy(t *testing.T) {
	f, restarted := testFiles(t)
	cfg := agentapi.Config{Proxy: "http://10.77.0.2:3128", NoProxy: "localhost,127.0.0.1,::1,10.77.0.2"}
	if _, err := f.apply(cfg); err != nil {
		t.Fatal(err)
	}
	env, _ := os.ReadFile(f.ProxyEnv)
	for _, want := range []string{"http_proxy=http://10.77.0.2:3128\n", "HTTPS_PROXY=http://10.77.0.2:3128\n", "no_proxy=localhost,127.0.0.1,::1,10.77.0.2\n", "NO_PROXY=localhost,127.0.0.1,::1,10.77.0.2\n"} {
		if !strings.Contains(string(env), want) {
			t.Errorf("proxy.env lacks %q:\n%s", want, env)
		}
	}
	apt, _ := os.ReadFile(f.AptProxy)
	if !strings.Contains(string(apt), `Acquire::https::Proxy "http://10.77.0.2:3128";`) {
		t.Errorf("apt proxy:\n%s", apt)
	}
	// code-server reads the variables at start, so a new proxy restarts it.
	before := len(*restarted)
	cfg.Proxy = "http://10.77.0.3:3128"
	if got, _ := f.apply(cfg); !slices.Equal(got.Restarted, []string{"code-server.service"}) || len(*restarted) != before+1 {
		t.Errorf("a changed proxy restarted %v", got.Restarted)
	}
}

func TestApplyConfigRefusesAProxyThatWouldBreakTheFiles(t *testing.T) {
	f, _ := testFiles(t)
	for _, bad := range []agentapi.Config{{Proxy: "http://x\nLD_PRELOAD=/tmp/x"}, {Proxy: `http://x";`}, {Proxy: "http://x", NoProxy: "a b"}} {
		if _, err := f.apply(bad); err == nil {
			t.Errorf("%+v was written", bad)
		}
	}
}

func TestApplyConfigWritesThePackageFilesItMayAndRemovesTheRest(t *testing.T) {
	f, restarted := testFiles(t)
	at := func(p string) string { return filepath.Join(f.Root, p) }
	// Debian's own apt sources, there before Iglu.
	for _, p := range []string{"/etc/apt/sources.list", "/etc/apt/sources.list.d/debian.sources"} {
		if err := os.MkdirAll(filepath.Dir(at(p)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at(p), []byte("deb http://deb.debian.org/debian bookworm main\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := agentapi.Config{AptDefaultsOff: true, Packages: []agentapi.PackageFile{
		{Path: "/etc/pip.conf", Content: "[global]\n"},
		{Path: "/etc/apt/sources.list.d/iglu.sources", Content: "Types: deb\n"},
		{Path: "/etc/iglu/packages.env", Content: "GOPROXY='https://goproxy.firm.example/'\n"},
	}}
	if _, err := f.apply(cfg); err != nil {
		t.Fatal(err)
	}
	for _, p := range cfg.Packages {
		raw, err := os.ReadFile(at(p.Path))
		info, _ := os.Stat(at(p.Path))
		if err != nil || string(raw) != p.Content || info.Mode().Perm() != 0o644 {
			t.Errorf("%s = %q, %v", p.Path, raw, err)
		}
	}
	for _, p := range []string{"/etc/apt/sources.list", "/etc/apt/sources.list.d/debian.sources"} {
		if _, err := os.Stat(at(p)); !os.IsNotExist(err) {
			t.Errorf("%s is still on: %v", p, err)
		}
	}
	// The variables changed, so code-server restarts with them.
	if n := len(*restarted); n != 1 {
		t.Errorf("%d restarts", n)
	}

	// A path outside the list is refused, and nothing is written.
	if _, err := f.apply(agentapi.Config{Packages: []agentapi.PackageFile{{Path: "/etc/sudoers.d/x", Content: "dev ALL=(ALL) ALL\n"}}}); err == nil {
		t.Error("a file outside the package paths was accepted")
	}
	if _, err := os.Stat(at("/etc/sudoers.d/x")); !os.IsNotExist(err) {
		t.Error("the refused file was written")
	}

	// Profiles gone: their files go, and Debian's sources come back.
	if _, err := f.apply(agentapi.Config{}); err != nil {
		t.Fatal(err)
	}
	for _, p := range cfg.Packages {
		if _, err := os.Stat(at(p.Path)); !os.IsNotExist(err) {
			t.Errorf("%s was left: %v", p.Path, err)
		}
	}
	for _, p := range []string{"/etc/apt/sources.list", "/etc/apt/sources.list.d/debian.sources"} {
		if raw, err := os.ReadFile(at(p)); err != nil || !strings.Contains(string(raw), "deb.debian.org") {
			t.Errorf("%s was not restored: %v", p, err)
		}
	}
	if n := len(*restarted); n != 2 {
		t.Errorf("%d restarts after the variables went", n)
	}
}

func certPEM(t *testing.T) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Firm Root CA"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestApplyConfigInstallsCACertificatesAndRemovesTheRest(t *testing.T) {
	f, ran := testFiles(t)
	at := func(p string) string { return filepath.Join(f.Root, p) }
	cert := agentapi.PackageFile{Path: agentapi.CADir + "firm-root-1.crt", Content: certPEM(t)}
	cfg := agentapi.Config{Packages: []agentapi.PackageFile{cert}}
	if _, err := f.apply(cfg); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(at(cert.Path)); err != nil || string(raw) != cert.Content {
		t.Errorf("the certificate = %q, %v", raw, err)
	}
	// The trust store is rebuilt, and code-server restarts to read it.
	if !slices.Equal(*ran, []string{"update-ca-certificates", "code-server.service"}) {
		t.Errorf("ran %v", *ran)
	}
	if _, err := f.apply(cfg); err != nil || len(*ran) != 2 {
		t.Errorf("an unchanged certificate ran %v, %v", *ran, err)
	}

	// Only certificates, only at a certificate's path.
	for what, p := range map[string]agentapi.PackageFile{
		"a key":          {Path: agentapi.CADir + "firm-root-1.crt", Content: "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"},
		"no certificate": {Path: agentapi.CADir + "firm-root-1.crt", Content: "hello"},
		"a path outside": {Path: agentapi.CADir + "../evil.crt", Content: cert.Content},
		"another dir":    {Path: "/usr/local/share/ca-certificates/evil-1.crt", Content: cert.Content},
	} {
		if _, err := f.apply(agentapi.Config{Packages: []agentapi.PackageFile{p}}); err == nil {
			t.Errorf("%s was accepted", what)
		}
	}
	if raw, _ := os.ReadFile(at(cert.Path)); string(raw) != cert.Content {
		t.Error("a refused configuration changed the certificate")
	}

	// The bundle is gone: its certificate goes, with anything else left there.
	if err := os.WriteFile(at(agentapi.CADir+"stray.crt"), []byte(cert.Content), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.apply(agentapi.Config{}); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(at(agentapi.CADir + "*")); len(left) != 0 {
		t.Errorf("left %v", left)
	}
	if !slices.Equal((*ran)[2:], []string{"update-ca-certificates", "code-server.service"}) {
		t.Errorf("after removal ran %v", *ran)
	}
}

func TestARemovedCACertificateIsTriedAgainUntilNothingTrustsIt(t *testing.T) {
	f, ran := testFiles(t)
	cfg := agentapi.Config{Packages: []agentapi.PackageFile{{Path: agentapi.CADir + "firm-root-1.crt", Content: certPEM(t)}}}
	if _, err := f.apply(cfg); err != nil {
		t.Fatal(err)
	}
	rebuild := f.UpdateCAs
	f.UpdateCAs = func() error { return errors.New("the disk is full") }
	if _, err := f.apply(agentapi.Config{}); err == nil {
		t.Fatal("a failed rebuild was not reported")
	}
	f.UpdateCAs, *ran = rebuild, nil
	for range 2 {
		if _, err := f.apply(agentapi.Config{}); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(*ran, []string{"update-ca-certificates", "code-server.service"}) {
		t.Errorf("ran %v, want one more rebuild", *ran)
	}
}

func TestApplyConfigWritesAptKeysAndLeavesOtherKeys(t *testing.T) {
	f, ran := testFiles(t)
	at := func(p string) string { return filepath.Join(f.Root, p) }
	key := agentapi.PackageFile{Path: agentapi.AptKeyDir + "iglu-firm.asc", Content: testAptKey}
	if _, err := f.apply(agentapi.Config{}); err != nil { // code-server's first configuration
		t.Fatal(err)
	}
	*ran = (*ran)[:0]
	if err := os.MkdirAll(at(agentapi.AptKeyDir), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"docker.asc", "iglu-old.asc"} {
		if err := os.WriteFile(at(agentapi.AptKeyDir+name), []byte(testAptKey), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.apply(agentapi.Config{Packages: []agentapi.PackageFile{key}}); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(at(key.Path)); err != nil || string(raw) != key.Content {
		t.Errorf("the key = %q, %v", raw, err)
	}
	if _, err := os.Stat(at(agentapi.AptKeyDir + "iglu-old.asc")); !os.IsNotExist(err) {
		t.Errorf("a key no profile sends is still there: %v", err)
	}
	if _, err := os.Stat(at(agentapi.AptKeyDir + "docker.asc")); err != nil {
		t.Errorf("a key that is not Iglu's was touched: %v", err)
	}
	if len(*ran) != 0 {
		t.Errorf("apt reads keys when it runs, yet ran %v", *ran)
	}

	for what, p := range map[string]agentapi.PackageFile{
		"a private key":  {Path: key.Path, Content: strings.ReplaceAll(testAptKey, "PUBLIC", "PRIVATE")},
		"not a key":      {Path: key.Path, Content: "hello"},
		"another name":   {Path: agentapi.AptKeyDir + "docker.asc", Content: testAptKey},
		"a path outside": {Path: agentapi.AptKeyDir + "iglu-../evil.asc", Content: testAptKey},
	} {
		if _, err := f.apply(agentapi.Config{Packages: []agentapi.PackageFile{p}}); err == nil {
			t.Errorf("%s was accepted", what)
		}
	}
}

// testAptKey is a throwaway ed25519 public key made with gpg for these tests.
const testAptKey = `-----BEGIN PGP PUBLIC KEY BLOCK-----

mDMEayfE0xYJKwYBBAHaRw8BAQdAFwgS7SySod6ppUk8UMOO2VNCDNyujO0ttMKG
ZwNwQuq0G0Zpcm0gYXB0IDxhcHRAZmlybS5leGFtcGxlPoiTBBMWCgA7FiEEpmKo
GH1PJgQfHX/dZl8uMpYgf/UFAmsnxNMCGwMFCwkIBwICIgIGFQoJCAsCBBYCAwEC
HgcCF4AACgkQZl8uMpYgf/VqsQEAvmofmehvCrsa62RsapA8WD0+ebzbXrObtqGZ
z7QwyMgBAP9bDCt2Y93U9Y8HP8w3gmHq63Rs+XeG7hKxSOzKQuYJ
=qbvD
-----END PGP PUBLIC KEY BLOCK-----
`

func TestTheGradleInitScriptGoesInDevsGradleHomeWithoutTakingItOver(t *testing.T) {
	f, _ := testFiles(t)
	home := filepath.Join(f.Root, "home/dev")
	if err := os.MkdirAll(home, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(home, 1000, 1000); err != nil {
		t.Skip("needs root to set owners:", err)
	}
	// Left by an older agent at a path Gradle never read: removed.
	old := filepath.Join(f.Root, "etc/gradle/init.d/iglu.gradle")
	if err := os.MkdirAll(filepath.Dir(old), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("// old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.apply(agentapi.Config{Packages: []agentapi.PackageFile{{Path: agentapi.GradleInit, Content: "// iglu\n"}}}); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(f.Root, agentapi.GradleInit)); err != nil || string(raw) != "// iglu\n" {
		t.Fatalf("init script %q, %v", raw, err)
	}
	// Gradle writes its caches in ~/.gradle, so the folders stay dev's.
	for _, d := range []string{".gradle", ".gradle/init.d"} {
		info, err := os.Stat(filepath.Join(home, d))
		if err != nil || info.Sys().(*syscall.Stat_t).Uid != 1000 {
			t.Errorf("%s: %v owned by %v", d, err, info)
		}
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the old init script was left: %v", err)
	}
}

func TestSettingsHoldingCredentialsAreLinksToTmpfsAndOnlyThere(t *testing.T) {
	f, _ := testFiles(t)
	at := func(p string) string { return filepath.Join(f.Root, p) }
	maven := agentapi.PackageFile{Path: "/etc/maven/settings.xml", Link: agentapi.CredsDir + "/maven"}
	if _, err := f.apply(agentapi.Config{Packages: []agentapi.PackageFile{maven}}); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(at(maven.Path)); err != nil || to != maven.Link {
		t.Fatalf("link %q, %v", to, err)
	}
	// Again: nothing changes. Then a plain file replaces the link.
	if _, err := f.apply(agentapi.Config{Packages: []agentapi.PackageFile{maven}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.apply(agentapi.Config{Packages: []agentapi.PackageFile{{Path: maven.Path, Content: "<settings/>\n"}}}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(at(maven.Path)); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("not a file again: %v %v", info, err)
	}
	for _, bad := range []agentapi.PackageFile{
		{Path: "/etc/pip.conf", Link: agentapi.CredsDir + "/netrc"},
		{Path: maven.Path, Link: "/etc/shadow"},
		{Path: maven.Path, Link: agentapi.CredsDir + "/nuget"},
	} {
		if _, err := f.apply(agentapi.Config{Packages: []agentapi.PackageFile{bad}}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
