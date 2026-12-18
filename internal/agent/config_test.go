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
		Sudoers: filepath.Join(dir, "sudoers.d/iglu-dev"),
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
