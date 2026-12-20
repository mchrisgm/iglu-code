package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func testFiles(t *testing.T) (Files, *[]string) {
	t.Helper()
	dir := t.TempDir()
	var restarted []string
	return Files{
		CodeServerConfig: filepath.Join(dir, "etc/iglu/code-server.yaml"), CodeServerUnit: "code-server.service",
		Sudoers:  filepath.Join(dir, "sudoers.d/iglu-dev"),
		ProxyEnv: filepath.Join(dir, "etc/iglu/proxy.env"), AptProxy: filepath.Join(dir, "apt.conf.d/80iglu-proxy"),
		Restart: func(unit string) error { restarted = append(restarted, unit); return nil },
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
