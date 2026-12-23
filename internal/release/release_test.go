package release

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const platform = runtime.GOOS + "/" + runtime.GOARCH

// signed is an update as scripts/sign-release.sh would describe it.
func signed(t *testing.T, key ed25519.PrivateKey, program, version, platform string, body []byte) File {
	t.Helper()
	sum := sha256.Sum256(body)
	f := File{Program: program, Version: version, Platform: platform, SHA256: hex.EncodeToString(sum[:])}
	f.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, f.message()))
	return f
}

func TestInstallTakesOnlyWhatWasSigned(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	_, other, _ := ed25519.GenerateKey(nil)
	body := []byte("new program")
	good := signed(t, key, Agent, "v1.3.0", platform, body)
	renamed := good
	renamed.Version = "v1.4.0"
	for name, c := range map[string]struct {
		file    File
		body    string
		key     string
		runs    string
		refused string
	}{
		"right":                 {file: good},
		"another key":           {file: signed(t, other, Agent, "v1.3.0", platform, body), refused: "signature"},
		"no key":                {file: good, key: "none", refused: "without a release key"},
		"changed after signing": {file: renamed, refused: "signature"},
		"other bytes":           {file: good, body: "other program", refused: "not what was signed"},
		"other program":         {file: signed(t, key, Hostd, "v1.3.0", platform, body), refused: "is for iglu-hostd"},
		"other platform":        {file: signed(t, key, Agent, "v1.3.0", "plan9/arm", body), refused: "is for plan9/arm"},
		"older":                 {file: signed(t, key, Agent, "v1.1.9", platform, body), refused: "not newer than v1.2.0"},
		"the same":              {file: signed(t, key, Agent, "v1.2.0", platform, body), refused: "not newer than v1.2.0"},
		"does not run":          {file: good, runs: "Segmentation fault", refused: "does not run here"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "iglu-agent")
			if err := os.WriteFile(path, []byte("old program"), 0o755); err != nil { //nolint:gosec // stands for a program
				t.Fatal(err)
			}
			var planned []string
			p := Program{Name: Agent, Version: "v1.2.0", Path: path, Key: base64.StdEncoding.EncodeToString(pub), Units: t.TempDir(),
				Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
					if name == "systemctl" {
						planned = append(planned, strings.Join(args, " "))
						return nil, nil
					}
					if c.runs != "" {
						return []byte(c.runs), nil
					}
					return []byte(c.file.Version + "\n"), nil
				}}
			if c.key != "" {
				p.Key = ""
			}
			if c.body == "" {
				c.body = string(body)
			}
			err := p.Install(t.Context(), c.file, strings.NewReader(c.body), "127.0.0.1:8081")
			now, _ := os.ReadFile(path) //nolint:gosec // the test's own file
			if _, left := os.Stat(path + ".next"); left == nil {
				t.Error("the download was left behind")
			}
			if c.refused != "" {
				var r *Refused
				if !errors.As(err, &r) || !strings.Contains(err.Error(), c.refused) || string(now) != "old program" {
					t.Fatalf("Install = %v with %q in place, want it refused for %q", err, now, c.refused)
				}
				return
			}
			old, _ := os.ReadFile(p.Previous())
			if err != nil || string(now) != "new program" || string(old) != "old program" {
				t.Fatalf("Install = %v, with %q in place and %q kept", err, now, old)
			}
			service, _ := os.ReadFile(p.Units + "/iglu-agent-check.service") //nolint:gosec // the test's own file
			timer, _ := os.ReadFile(p.Units + "/iglu-agent-check.timer")     //nolint:gosec // the test's own file
			if !strings.Contains(string(service), "ExecStart="+p.Previous()+" restore iglu-agent 127.0.0.1:8081\n") || !strings.Contains(string(timer), "OnActiveSec=90\n") {
				t.Errorf("the check after the update is %s\nat %s", service, timer)
			}
			// Enabled too, for an igloo that stops before.
			if want := []string{"daemon-reload", "enable iglu-agent-check.timer", "restart iglu-agent-check.timer"}; !slices.Equal(planned, want) {
				t.Errorf("planned %q", planned)
			}
		})
	}
}

func TestTheReplacedProgramPutsItselfBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iglu-agent")
	var ran []string
	p := Program{Name: Agent, Path: path, Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return nil, nil
	}}
	files := func() {
		if err := errors.Join(os.WriteFile(path, []byte("new"), 0o600), os.WriteFile(p.Previous(), []byte("old"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	files()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	decided := "systemctl disable --now iglu-agent-check.timer"
	if err := p.Restore(t.Context(), addr, time.Millisecond); err != nil || strings.Join(ran, ",") != decided {
		t.Fatalf("with the new one up: %v, ran %q", err, ran)
	}
	ran = nil
	_ = l.Close()
	if err := p.Restore(t.Context(), addr, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(path); string(now) != "old" || strings.Join(ran, ",") != "systemctl restart iglu-agent,"+decided { //nolint:gosec // the test's own file
		t.Fatalf("with the new one down %q is in place, and it ran %q", now, ran)
	}
}

func TestNewer(t *testing.T) {
	order := []string{"dev", "v0.0.0-20261223050000-0123456789ab", "v0.9.0", "v1.0.0-rc.1", "v1.0.0", "v1.0.1-0.20261224050000-0123456789ab", "v1.0.1", "v1.10.0"}
	for i, a := range order {
		for j, b := range order {
			if got := Newer(a, b); got != (i > j) {
				t.Errorf("Newer(%s, %s) = %v", a, b, got)
			}
		}
	}
	if Newer("v1.0.0+dirty", "v1.0.0") || Newer("dev", "dev") {
		t.Error("a version is newer than itself")
	}
}
