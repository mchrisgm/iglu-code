package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// tarball is a .tar.gz of name → content; a name ending / is a folder.
func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if strings.HasSuffix(name, "/") {
			hdr.Typeflag, hdr.Size = tar.TypeDir, 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestRuntimesAreInstalledSideBySideAndSwitchedWithMise(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("needs tar")
	}
	store := map[string][]byte{}
	add := func(b []byte) string { s := sum(b); store[s] = b; return s }
	python := add(tarball(t, map[string]string{"python/": "", "python/bin/python3": "#!/bin/sh\necho 3.12.8\n"}))
	python13 := add(tarball(t, map[string]string{"python/bin/python3": "#!/bin/sh\necho 3.13.1\n"}))
	dotnet := add(tarball(t, map[string]string{"dotnet": "#!/bin/sh\n", "sdk/10.0.405/x": "x"}))
	r := add(tarball(t, map[string]string{"4.6.2/bin/R": "#!/bin/sh\n"}))
	rust := add(tarball(t, map[string]string{"rust-1.92.0/install.sh": `#!/bin/sh
for a; do case $a in --prefix=*) p=${a#--prefix=};; esac; done
mkdir -p "$p/bin" && printf '#!/bin/sh\n' > "$p/bin/rustc" && echo "$@" > "$p/args"
`}))
	evil := add(tarball(t, map[string]string{"../escape": "x"}))

	root := t.TempDir()
	var mise [][]string
	fetched := 0
	rt := Runtimes{
		Root: filepath.Join(root, "runtimes"), MiseConfig: filepath.Join(root, "etc/mise/config.toml"), Profile: filepath.Join(root, "etc/profile.d/iglu-runtimes.sh"),
		Fetch: func(_ context.Context, s string) (io.ReadCloser, error) {
			fetched++
			if s == strings.Repeat("0", 64) {
				return io.NopCloser(strings.NewReader("not what was named")), nil
			}
			b, ok := store[s]
			if !ok {
				return nil, errors.New("the runtime store answered 404 Not Found")
			}
			return io.NopCloser(bytes.NewReader(b)), nil
		},
		Kernels: filepath.Join(root, "kernels"),
		Run: func(ctx context.Context, dir string, argv []string, _ ...string) ([]byte, error) {
			if argv[0] == "mise" {
				mise = append(mise, argv)
				return nil, nil
			}
			cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // tar and sh in a test folder
			cmd.Dir = dir
			return cmd.CombinedOutput()
		},
	}
	req := agentapi.RuntimesRequest{
		Runtimes: []agentapi.Runtime{rtm("python", "3.12.8", python), rtm("python", "3.13.1", python13), rtm("dotnet", "10.0.405", dotnet), rtm("r", "4.6.2", r), rtm("rust", "1.92.0", rust)},
		Defaults: map[string]string{"python": "3.12.8", "dotnet": "10.0.405", "r": "4.6.2", "rust": "1.92.0"},
	}
	got, err := rt.apply(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Installed, " ") != "python@3.12.8 python@3.13.1 dotnet@10.0.405 r@4.6.2 rust@1.92.0" || len(got.Present) != 0 {
		t.Errorf("applied %+v", got)
	}
	// The test's Python and R answer every command, so each has its kernel package.
	if strings.Join(got.Kernels, " ") != "python@3.12.8 python@3.13.1 r@4.6.2" || len(got.NoKernel) != 0 {
		t.Errorf("kernels %v, none for %v", got.Kernels, got.NoKernel)
	}
	for file, want := range map[string]string{
		"python-3.12.8/kernel.json": `"` + rt.Root + `/python/3.12.8/bin/python3",` + "\n    \"-m\",\n    \"ipykernel_launcher\"",
		"r-4.6.2/kernel.json":       `"R_PROFILE": "/usr/lib/R/etc/Rprofile.site"`,
	} {
		b, err := os.ReadFile(filepath.Join(rt.Kernels, file)) //nolint:gosec // a test folder
		if err != nil || !strings.Contains(string(b), want) {
			t.Errorf("%s: %s, %v", file, b, err)
		}
	}
	for file, want := range map[string]string{
		"python/3.12.8/bin/python3": "echo 3.12.8", "python/3.13.1/bin/python3": "echo 3.13.1",
		"dotnet/10.0.405/dotnet": "#!/bin/sh", "r/4.6.2/bin/R": "#!/bin/sh", "rust/1.92.0/bin/rustc": "#!/bin/sh",
		"rust/1.92.0/args": "--without=rust-docs,rust-docs-json-preview --disable-ldconfig", "python/3.12.8/" + marker: python,
	} {
		b, err := os.ReadFile(filepath.Join(rt.Root, file)) //nolint:gosec // a test folder
		if err != nil || !strings.Contains(string(b), want) {
			t.Errorf("%s: %q, %v", file, b, err)
		}
	}
	var links []string
	for _, argv := range mise {
		links = append(links, strings.Join(argv[:min(4, len(argv))], " "))
	}
	if strings.Join(links, "; ") != "mise link --force python@3.12.8; mise link --force python@3.13.1; mise link --force rust@1.92.0; mise reshim" {
		t.Errorf("mise: %s", strings.Join(links, "; "))
	}
	config, _ := os.ReadFile(rt.MiseConfig)
	if !strings.Contains(string(config), "[tools]\n\"python\" = \"3.12.8\"\n\"rust\" = \"1.92.0\"\n") {
		t.Errorf("mise config %s", config)
	}
	profile, _ := os.ReadFile(rt.Profile)
	for _, want := range []string{"export MISE_DATA_DIR=/opt/iglu/mise", "export MISE_AUTO_INSTALL=0", "export DOTNET_ROOT=" + rt.Root + "/dotnet/10.0.405", "export R_PROFILE=/usr/lib/R/etc/Rprofile.site",
		`PATH="` + rt.Root + "/dotnet/10.0.405:" + rt.Root + "/r/4.6.2/bin:/opt/iglu/mise/shims:$PATH\""} {
		if !strings.Contains(string(profile), want) {
			t.Errorf("profile lacks %q:\n%s", want, profile)
		}
	}
	if out, err := exec.Command("sh", "-n", rt.Profile).CombinedOutput(); err != nil { //nolint:gosec // a test file
		t.Errorf("profile is not valid sh: %v %s", err, out)
	}

	// Again: nothing is downloaded.
	fetched = 0
	if got, err := rt.apply(context.Background(), req); err != nil || len(got.Installed) != 0 || len(got.Present) != 5 || fetched != 0 {
		t.Errorf("second apply %+v, %v, %d fetched", got, err, fetched)
	}

	// A wrong checksum, an archive that leaves its folder, a default that is not installed.
	for what, bad := range map[string]agentapi.RuntimesRequest{
		"wrong checksum": {Runtimes: []agentapi.Runtime{rtm("node", "22.12.0", strings.Repeat("0", 64))}},
		"escape":         {Runtimes: []agentapi.Runtime{rtm("node", "22.13.0", evil)}},
	} {
		if _, err := rt.apply(context.Background(), bad); err == nil {
			t.Errorf("%s: installed", what)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "escape")); err == nil {
		t.Error("the archive wrote outside its folder")
	}
	if left, _ := os.ReadDir(filepath.Join(rt.Root, "node")); len(left) != 0 {
		t.Errorf("a failed install left %v", left)
	}
	for what, bad := range map[string]agentapi.RuntimesRequest{
		"default not listed": {Runtimes: req.Runtimes, Defaults: map[string]string{"node": "22.12.0"}},
		"path in version":    {Runtimes: []agentapi.Runtime{rtm("node", "../x", python)}},
		"no checksum":        {Runtimes: []agentapi.Runtime{rtm("node", "22.12.0", "")}},
		"remove a kept one":  {Runtimes: req.Runtimes, Remove: []agentapi.Runtime{{Lang: "python", Version: "3.12.8"}}},
		"path in removal":    {Remove: []agentapi.Runtime{{Lang: "python", Version: "../.."}}},
	} {
		var b badRequest
		if _, err := rt.apply(context.Background(), bad); !errors.As(err, &b) {
			t.Errorf("%s: %v", what, err)
		}
	}

	// Taking 3.13.1 out drops its mise link, folder and kernel.
	mise = nil
	kept := agentapi.RuntimesRequest{Runtimes: slices.Delete(slices.Clone(req.Runtimes), 1, 2), Defaults: req.Defaults,
		Remove: []agentapi.Runtime{{Lang: "python", Version: "3.13.1"}}}
	if got, err := rt.apply(context.Background(), kept); err != nil || strings.Join(got.Removed, " ") != "python@3.13.1" {
		t.Fatalf("removal %+v, %v", got, err)
	}
	for _, gone := range []string{filepath.Join(rt.Root, "python/3.13.1"), filepath.Join(rt.Kernels, "python-3.13.1")} {
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there: %v", gone, err)
		}
	}
	if !slices.ContainsFunc(mise, func(a []string) bool { return strings.Join(a, " ") == "mise uninstall python@3.13.1" }) || strings.Join(mise[len(mise)-1], " ") != "mise reshim" {
		t.Errorf("mise: %v", mise)
	}
}

func TestApplyRuntimesOverTheAgentAPI(t *testing.T) {
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	rt := Runtimes{Root: root + "/rt", MiseConfig: root + "/config.toml", Profile: root + "/profile.sh",
		Fetch: func(context.Context, string) (io.ReadCloser, error) { return nil, errors.New("unused") },
		Run:   func(context.Context, string, []string, ...string) ([]byte, error) { return nil, nil }}
	s := &Server{Iglu: mustLoopback(), ControlHash: agentapi.Hash(control), Now: time.Now, Runtimes: rt}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	c := agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)
	if got, err := c.ApplyRuntimes(context.Background(), agentapi.RuntimesRequest{}); err != nil || got.Installed == nil || got.Present == nil {
		t.Errorf("nothing to install: %+v, %v", got, err)
	}
	if _, err := c.ApplyRuntimes(context.Background(), agentapi.RuntimesRequest{Runtimes: []agentapi.Runtime{rtm("python", "3.12.8", "nope")}}); err == nil {
		t.Error("a bad request was accepted")
	}
}

func rtm(lang, version, sha string) agentapi.Runtime {
	return agentapi.Runtime{Lang: lang, Version: version, SHA256: sha}
}

func TestAVersionWhoseKernelPackageCannotBeAddedHasNoKernel(t *testing.T) {
	root := t.TempDir()
	py := filepath.Join(root, "runtimes", "python", "3.12.8", "bin")
	if err := os.MkdirAll(py, 0o755); err != nil { //nolint:gosec // a test folder
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "proxy.env"), []byte("# proxy\nhttps_proxy=http://10.77.0.1:3128\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var ran [][]string
	var envs [][]string
	rt := Runtimes{Root: filepath.Join(root, "runtimes"), Kernels: filepath.Join(root, "kernels"), ProxyEnv: filepath.Join(root, "proxy.env"),
		Run: func(_ context.Context, _ string, argv []string, env ...string) ([]byte, error) {
			ran, envs = append(ran, argv), append(envs, env)
			return []byte("no index reachable"), errors.New("exit status 1")
		}}
	made, missing := rt.kernels(context.Background(), []agentapi.Runtime{rtm("python", "3.12.8", ""), rtm("node", "22.12.0", "")})
	if len(made) != 0 || strings.Join(missing, " ") != "python@3.12.8" {
		t.Errorf("made %v, missing %v", made, missing)
	}
	if len(ran) != 2 || strings.Join(ran[1][1:], " ") != "-m pip install --quiet ipykernel" || !slices.Contains(envs[1], "https_proxy=http://10.77.0.1:3128") {
		t.Errorf("ran %v with %v", ran, envs)
	}
	if _, err := os.Stat(filepath.Join(rt.Kernels, "python-3.12.8")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a kernel was registered without its package: %v", err)
	}
}
