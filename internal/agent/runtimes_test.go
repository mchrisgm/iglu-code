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
	"strconv"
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
		RProfile: rProfile,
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
	if strings.Join(links, "; ") != "mise link --force python@3.12.8; mise link --force python@3.13.1; mise reshim" {
		t.Errorf("mise: %s", strings.Join(links, "; "))
	}
	config, _ := os.ReadFile(rt.MiseConfig)
	if !strings.Contains(string(config), "[tools]\n\"python\" = \"3.12.8\"\n") {
		t.Errorf("mise config %s", config)
	}
	profile, _ := os.ReadFile(rt.Profile)
	for _, want := range []string{"export MISE_DATA_DIR=/opt/iglu/mise", "export MISE_AUTO_INSTALL=0", "export DOTNET_ROOT=" + rt.Root + "/dotnet/10.0.405", "export R_PROFILE=/usr/lib/R/etc/Rprofile.site",
		`PATH="` + rt.Root + "/.wrappers:" + rt.Root + "/dotnet/10.0.405:" + rt.Root + "/r/4.6.2/bin:" + rt.Root + "/rust/1.92.0/bin:/opt/iglu/mise/shims:$PATH\""} {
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

func TestRDotnetAndRustRunTheVersionTheRepositorySelected(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("needs tar")
	}
	store := map[string][]byte{}
	add := func(b []byte) string { s := sum(b); store[s] = b; return s }
	r462 := add(tarball(t, map[string]string{"4.6.2/bin/R": "#!/bin/sh\necho R 4.6.2 \"$@\"\n", "4.6.2/bin/Rscript": "#!/bin/sh\necho Rscript 4.6.2\n"}))
	r441 := add(tarball(t, map[string]string{"4.4.1/bin/R": "#!/bin/sh\necho R 4.4.1 \"$@\"\n", "4.4.1/bin/Rscript": "#!/bin/sh\necho Rscript 4.4.1\n"}))
	net := add(tarball(t, map[string]string{"dotnet": "#!/bin/sh\necho dotnet \"$DOTNET_ROOT\"\n"}))
	// Rust's cargo runs the rustc on PATH from other folders than the repository's.
	rust := func(version string) string {
		return add(tarball(t, map[string]string{"rust/install.sh": `for a; do case $a in --prefix=*) p=${a#--prefix=};; esac; done
mkdir -p "$p/bin" && printf '#!/bin/sh\necho rustc ` + version + `\n' > "$p/bin/rustc" && printf '#!/bin/sh\ncd / && rustc "$@"\n' > "$p/bin/cargo" && chmod +x "$p"/bin/*
`}))
	}
	rust101, rust99 := rust("1.101.0"), rust("1.99.0")
	root := t.TempDir()
	rt := Runtimes{
		Root: filepath.Join(root, "runtimes"), MiseConfig: filepath.Join(root, "mise.toml"), Profile: filepath.Join(root, "profile"),
		Kernels: filepath.Join(root, "kernels"), Pins: filepath.Join(root, "pins"), WorkDir: filepath.Join(root, "work"),
		Fetch: func(_ context.Context, s string) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(store[s])), nil
		},
		Run: func(ctx context.Context, dir string, argv []string, _ ...string) ([]byte, error) {
			if argv[0] != "tar" && argv[0] != "sh" {
				return nil, nil // mise, and the kernel packages
			}
			cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // tar and sh in a test folder
			cmd.Dir = dir
			return cmd.CombinedOutput()
		},
	}
	req := agentapi.RuntimesRequest{
		Runtimes: []agentapi.Runtime{rtm("r", "4.6.2", r462), rtm("r", "4.4.1", r441), rtm("dotnet", "10.0.405", net), rtm("rust", "1.101.0", rust101), rtm("rust", "1.99.0", rust99)},
		Defaults: map[string]string{"r": "4.6.2", "rust": "1.101.0"},
		Selected: []agentapi.Override{{Dir: "app", Lang: "r", Version: "4.4.1", Pinned: "4.2.0"}, {Dir: "app", Lang: "dotnet", Version: "10.0.405"}, {Dir: "app", Lang: "rust", Version: "1.99.0"}},
	}
	if _, err := rt.apply(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"work/app/src", "work/other"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	run := func(dir, program string, args ...string) (string, string) {
		t.Helper()
		cmd := exec.Command(filepath.Join(rt.Root, ".wrappers", program), args...) //nolint:gosec // a test wrapper
		cmd.Dir = filepath.Join(root, dir)
		cmd.Env = []string{"PWD=" + cmd.Dir, "PATH=/usr/bin:/bin"}
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s in %s: %v %s", program, dir, err, errOut.String())
		}
		return strings.TrimSpace(out.String()), strings.TrimSpace(errOut.String())
	}
	if out, warn := run("work/app/src", "R", "--version"); out != "R 4.4.1 --version" || warn != "Iglu: app pins r 4.2.0, which your firm's policy does not allow; 4.4.1 is used." {
		t.Errorf("R in the repository: %q, %q", out, warn)
	}
	if out, warn := run("work/other", "Rscript"); out != "Rscript 4.6.2" || warn != "" {
		t.Errorf("Rscript elsewhere: %q, %q", out, warn)
	}
	if out, _ := run("work/app", "dotnet"); out != "dotnet "+rt.Root+"/dotnet/10.0.405" {
		t.Errorf("dotnet in the repository: %q", out)
	}
	for dir, want := range map[string]string{"work/app": "rustc 1.99.0", "work/other": "rustc 1.101.0"} {
		if out, warn := run(dir, "cargo"); out != want || warn != "" {
			t.Errorf("cargo in %s: %q, %q", dir, out, warn)
		}
	}
	bad := req
	bad.Selected = []agentapi.Override{{Dir: "../etc", Lang: "r", Version: "4.4.1"}}
	if _, err := rt.apply(context.Background(), bad); !errors.As(err, new(badRequest)) {
		t.Errorf("a folder outside the work folder: %v", err)
	}
	bad.Selected = []agentapi.Override{{Dir: "app", Lang: "python", Version: "4.4.1"}}
	if _, err := rt.apply(context.Background(), bad); !errors.As(err, new(badRequest)) {
		t.Errorf("a language mise switches: %v", err)
	}
}

func TestEachRVersionGetsTheRStudioAddinWhenTheTemplateShipsIt(t *testing.T) {
	root := t.TempDir()
	addin := filepath.Join(root, "igluaddin.tar.gz")
	if err := os.WriteFile(addin, []byte("tarball"), 0o600); err != nil {
		t.Fatal(err)
	}
	var ran [][]string
	rt := Runtimes{Root: filepath.Join(root, "runtimes"), RAddin: addin,
		Run: func(_ context.Context, _ string, argv []string, _ ...string) ([]byte, error) {
			ran = append(ran, argv)
			if strings.Contains(argv[len(argv)-1], "requireNamespace") {
				return nil, errors.New("exit status 1") // not installed yet
			}
			return nil, nil
		}}
	rt.addin(context.Background(), []agentapi.Runtime{rtm("r", "4.6.2", ""), rtm("python", "3.12.8", "")}, false)
	if len(ran) != 2 || ran[1][0] != filepath.Join(rt.Root, "r", "4.6.2", "bin", "R") || !strings.Contains(ran[1][3], strconv.Quote(addin)) || !strings.Contains(ran[1][3], `"jsonlite", "rstudioapi"`) {
		t.Errorf("ran %q", ran)
	}

	ran = nil
	rt.RAddin = filepath.Join(root, "missing.tar.gz")
	rt.addin(context.Background(), []agentapi.Runtime{rtm("r", "4.6.2", "")}, false)
	if len(ran) != 0 {
		t.Errorf("a template without the addin ran %q", ran)
	}
}

// A template build unpacks the exported defaults with the agent's marker,
// so the first apply in an igloo skips them (spec §12.7).
func TestBakeUnpacksExportedRuntimesWithTheMarker(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("needs tar")
	}
	dir, root := t.TempDir(), t.TempDir()
	art := tarball(t, map[string]string{"python/bin/python3": "#!/bin/sh\n"})
	if err := os.WriteFile(filepath.Join(dir, sum(art)), art, 0o600); err != nil {
		t.Fatal(err)
	}
	list := "python 3.12.8 " + sum(art) + "\n"
	if err := os.WriteFile(filepath.Join(dir, agentapi.RuntimesList), []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := Runtimes{Root: root, Run: DefaultRuntimes("", "", nil).Run}
	if err := rt.Bake(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "python", "3.12.8", marker)) //nolint:gosec // a test folder
	if err != nil || strings.TrimSpace(string(got)) != sum(art) {
		t.Fatalf("marker %q %v", got, err)
	}
	// An artifact that is not what the list names is refused.
	if err := os.WriteFile(filepath.Join(dir, agentapi.RuntimesList), []byte("go 1.25.0 "+strings.Repeat("0", 64)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := rt.Bake(t.Context(), dir); err == nil {
		t.Fatal("a missing artifact was accepted")
	}
}

// What only Windows can show, such as R's real installer, is in windowstest.
func TestLanguagesInAWindowsIgloo(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("needs tar")
	}
	store := map[string][]byte{}
	add := func(b []byte) string { s := sum(b); store[s] = b; return s }
	python := add(tarball(t, map[string]string{"python/python.exe": "x"}))
	dotnet, newer := add(tarball(t, map[string]string{"dotnet.exe": "10", "x": ""})), add(tarball(t, map[string]string{"dotnet.exe": "11", "x": ""}))
	rust := add(tarball(t, map[string]string{"rust-1.92.0/install.sh": `for a; do case $a in --prefix=*) p=${a#--prefix=};; esac; done
mkdir -p "$p/bin" && : >"$p/bin/cargo.exe"
`}))
	r := add([]byte("R's installer"))
	root := t.TempDir()
	var ran []string
	rt := Runtimes{
		Root: filepath.Join(root, "runtimes"), MiseConfig: filepath.Join(root, "public/mise/config.toml"), Kernels: filepath.Join(root, "kernels"), Pins: filepath.Join(root, "pins"),
		WorkDir: filepath.Join(root, "work"), RProfile: `C:\Rprofile.site`, Program: filepath.Join(root, "iglu-agent.exe"),
		Fetch: func(_ context.Context, s string) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(store[s])), nil
		},
	}
	rt.Run = func(ctx context.Context, dir string, argv []string, _ ...string) ([]byte, error) {
		line := strings.ReplaceAll(strings.Join(argv, " "), rt.Root+"/", "")
		switch {
		case argv[0] == "tar", argv[0] == "sh":
			cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // in a test folder
			cmd.Dir = dir
			return cmd.CombinedOutput()
		case strings.Contains(line, "/DIR="): // R's installer
			if b, err := os.ReadFile(argv[0]); err != nil || string(b) != "R's installer" {
				t.Errorf("the installer has %q, %v", b, err)
			}
			_, to, _ := strings.Cut(argv[len(argv)-1], "=")
			line = "setup" + line[strings.Index(line, ".exe"):]
			if err := errors.Join(os.MkdirAll(filepath.Join(to, "bin"), 0o700), os.WriteFile(filepath.Join(to, "bin", "R.exe"), nil, 0o600), os.WriteFile(filepath.Join(to, "unins000.exe"), nil, 0o600)); err != nil {
				return nil, err
			}
		}
		ran = append(ran, line)
		return nil, nil
	}
	if err := os.WriteFile(rt.Program, []byte("the agent"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := agentapi.RuntimesRequest{
		Runtimes: []agentapi.Runtime{rtm("python", "3.12.8", python), rtm("dotnet", "10.0.405", dotnet), rtm("dotnet", "11.0.100", newer), rtm("r", "4.6.2", r), rtm("rust", "1.92.0", rust)},
		Defaults: map[string]string{"python": "3.12.8", "dotnet": "10.0.405", "r": "4.6.2"},
		Selected: []agentapi.Override{{Dir: "app", Lang: "dotnet", Version: "11.0.100", Pinned: "11.0.1"}},
	}
	got, err := rt.apply(t.Context(), req)
	if err != nil || strings.Join(got.Installed, " ") != "python@3.12.8 dotnet@10.0.405 dotnet@11.0.100 r@4.6.2 rust@1.92.0" || strings.Join(got.Kernels, " ") != "python@3.12.8 r@4.6.2" {
		t.Fatalf("applied %+v, %v", got, err)
	}
	all := strings.Join(ran, "\n")
	for _, want := range []string{"setup.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /TASKS= /COMPONENTS=main,x64,translations /DIR=r/4.6.2\n", "python.exe -I -c import sys", " python/3.12.8/python.exe ", "mise link --force python@3.12.8 python/3.12.8\n",
		"python/3.12.8/python.exe -c import ipykernel", "r/4.6.2/bin/R.exe --no-echo"} {
		if !strings.Contains(all, want) {
			t.Errorf("%q did not run:\n%s", want, all)
		}
	}
	if b, err := os.ReadFile(filepath.Join(rt.Kernels, "r-4.6.2/kernel.json")); err != nil || !strings.Contains(string(b), `"R_PROFILE": "C:\\Rprofile.site"`) || !strings.Contains(string(b), "bin/R.exe") {
		t.Errorf("R's kernel is %s, %v", b, err)
	}

	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
	link := func(name string) string { return filepath.Join(rt.Root, ".wrappers", name+".exe") }
	is := func(name string) bool {
		a, err := os.Stat(link(name))
		b, _ := os.Stat(rt.Program)
		return err == nil && os.SameFile(a, b)
	}
	if !is("R") || !is("Rscript") || !is("dotnet") || !is("cargo") || !is("rustc") {
		t.Error("a program has no link to the agent")
	}
	for _, c := range []struct{ name, ext, in, program, env, says string }{
		{"R", "EXE", "work/app/x", "r/4.6.2/bin/R.exe", "", ""}, // as cmd.exe starts it
		{"dotnet", "exe", "", "dotnet/10.0.405/dotnet.exe", "DOTNET_ROOT=" + rt.Root + "/dotnet/10.0.405", ""},
		{"DotNet", "exe", "work", "dotnet/10.0.405/dotnet.exe", "DOTNET_ROOT=" + rt.Root + "/dotnet/10.0.405", ""},
		{"dotnet", "exe", "work/app/src", "dotnet/11.0.100/dotnet.exe", "DOTNET_ROOT=" + rt.Root + "/dotnet/11.0.100", "Iglu: app pins dotnet 11.0.1, which your firm's policy does not allow; 11.0.100 is used."},
		{"cargo", "exe", "work/app", "rust/1.92.0/bin/cargo.exe", "PATH=" + rt.Root + "/rust/1.92.0/bin:" + os.Getenv("PATH"), ""},
	} {
		program, vars, says, err := rt.behind(strings.TrimSuffix(link(c.name), "exe")+c.ext, filepath.Join(root, c.in))
		env := ""
		for k, v := range vars {
			env += k + "=" + v
		}
		if err != nil || program != filepath.Join(rt.Root, c.program) || env != c.env || says != c.says {
			t.Errorf("%s in %q is %s with %s, %q, %v", c.name, c.in, program, env, says, err)
		}
	}
	if _, _, _, err := rt.behind(link("tar"), root); err == nil {
		t.Error("tar is a program of a language")
	}

	// A new agent, and R goes: its uninstaller runs, and so does a folder that no version is.
	ran = nil
	if err := errors.Join(os.Remove(rt.Program), os.WriteFile(rt.Program, []byte("a newer agent"), 0o600), os.MkdirAll(filepath.Join(rt.Root, "node", ".unpack-1"), 0o700)); err != nil {
		t.Fatal(err)
	}
	req.Runtimes, req.Remove = slices.Delete(req.Runtimes, 3, 4), []agentapi.Runtime{{Lang: "r", Version: "4.6.2"}}
	delete(req.Defaults, "r")
	if got, err := rt.apply(t.Context(), req); err != nil || strings.Join(got.Removed, " ") != "r@4.6.2" || !strings.HasPrefix(strings.Join(ran, "\n"), "r/4.6.2/unins000.exe /VERYSILENT") {
		t.Errorf("without R: %+v, %v, ran %q", got, err, ran)
	}
	if !is("cargo") || exists(link("R")) || exists(filepath.Join(rt.Root, "r", "4.6.2")) {
		t.Error("the links are not those of the new agent, or R is still there")
	}
	rt.Sweep(t.Context())
	if exists(filepath.Join(rt.Root, "node", ".unpack-1")) || !exists(filepath.Join(rt.Root, "python", "3.12.8", marker)) {
		t.Error("the sweep left what an install did, or took a version")
	}
	// The routes of a Windows igloo stand beside the common ones, and are fewer with an old template.
	(&Server{Windows: &Windows{Languages: rt.Root}}).Handler()
	(&Server{Windows: &Windows{}}).Handler()
}
