package windowstest

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/repoconfig"
)

// builds are what an admin imports for Windows igloos (docs/admin/runtimes.md), two
// versions of what mise switches and of what Iglu does.
var builds = map[string]string{
	"python 3.12.16": "https://github.com/astral-sh/python-build-standalone/releases/download/20261215/cpython-3.12.16%2B20261215-x86_64-pc-windows-msvc-install_only.tar.gz",
	"python 3.13.18": "https://github.com/astral-sh/python-build-standalone/releases/download/20261215/cpython-3.13.18%2B20261215-x86_64-pc-windows-msvc-install_only.tar.gz",
	"node 24.24.0":   "https://nodejs.org/dist/v24.24.0/node-v24.24.0-win-x64.zip",
	"rust 1.101.0":   "https://static.rust-lang.org/dist/2026-12-24/rust-1.101.0-x86_64-pc-windows-gnu.tar.xz",
	"dotnet 9.0.321": "https://builds.dotnet.microsoft.com/dotnet/Sdk/9.0.321/dotnet-sdk-9.0.321-win-x64.zip",
	"r 4.5.3":        "https://cloud.r-project.org/bin/windows/base/old/4.5.3/R-4.5.3-win.exe",
	"r 4.6.2":        "https://cloud.r-project.org/bin/windows/base/old/4.6.2/R-4.6.2-win.exe",
}

// bakedIn are in the template already.
var bakedIn = []string{"python 3.12.16", "r 4.5.3"}

// store downloads the builds, for the agent to ask Iglu for by their SHA-256.
func (i *iglu) store(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	var all sync.WaitGroup
	for name, url := range builds {
		all.Go(func() {
			file := filepath.Join(dir, name)
			if out, err := exec.CommandContext(t.Context(), "curl.exe", "--fail", "--silent", "--show-error", "--location", "--retry", "3", "--output", file, url).CombinedOutput(); err != nil {
				t.Errorf("%s: %v, %s", url, err, out)
				return
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Error(err)
				return
			}
			hash := sha256.Sum256(raw)
			sum := hex.EncodeToString(hash[:])
			i.mu.Lock()
			defer i.mu.Unlock()
			i.sums[name], i.releases[sum] = sum, file
		})
	}
	all.Wait()
	if t.Failed() {
		t.FailNow()
	}
}

func (i *iglu) language(name string) agentapi.Runtime {
	lang, version, _ := strings.Cut(name, " ")
	return agentapi.Runtime{Lang: lang, Version: version, SHA256: i.sums[name]}
}

// bake is what iglu-admin runtimes export --windows writes.
func (i *iglu) bake(t *testing.T, dir string) {
	t.Helper()
	must(t, os.Mkdir(dir, 0o700))
	list := ""
	for _, name := range bakedIn {
		raw, err := os.ReadFile(i.releases[i.sums[name]])
		must(t, errors.Join(err, os.WriteFile(filepath.Join(dir, i.sums[name]), raw, 0o600)))
		list += name + " " + i.sums[name] + "\n"
	}
	must(t, os.WriteFile(filepath.Join(dir, agentapi.RuntimesList), []byte(list), 0o600))
}

// answers runs lines of PowerShell as the user, as a job in the work folder, and gives
// what each answers.
func (i *iglu) answers(t *testing.T, c *agentapi.Client, id byte, lines ...string) string {
	t.Helper()
	script := "function Ask([string]$line) { $says = try { (Invoke-Expression $line) 2>&1 | ForEach-Object { \"$_\" } } catch { \"$_\" }; \"[$line] $($says -join ' | ') ($LASTEXITCODE)\" }\n"
	for _, line := range lines {
		script += "Ask '" + strings.ReplaceAll(line, "'", "''") + "'\n"
	}
	j := powershellJob(id, script)
	j.TimeoutSeconds = 600
	must(t, c.StartJob(t.Context(), j))
	i.jobEnd(t, j.ID)
	log, err := c.JobLog(t.Context(), j.ID)
	must(t, err)
	t.Logf("%s", log)
	return string(log)
}

// languages tries the catalogue of language versions (spec §12.22), a repository's own
// pins, and its setup steps (§11.1). The clone app is there.
func languages(t *testing.T, i *iglu, c *agentapi.Client, settings agentapi.Config) {
	t.Helper()
	ctx, app := t.Context(), filepath.Join(work, "app")
	req := agentapi.RuntimesRequest{
		Defaults:  map[string]string{"python": "3.13.18", "node": "24.24.0", "rust": "1.101.0", "dotnet": "9.0.321", "r": "4.6.2"},
		Overrides: []agentapi.Override{{Dir: "app", Lang: "python", Version: "3.12.16", Pinned: "3.11.2"}},
		Selected:  []agentapi.Override{{Dir: "app", Lang: "r", Version: "4.5.3", Pinned: "4.1.0"}},
	}
	for name := range builds {
		req.Runtimes = append(req.Runtimes, i.language(name))
	}
	t.Run("language versions", func(t *testing.T) {
		// A firm that lets its igloos use the public registries, through the proxy.
		open := settings
		open.PackagesLocked, open.CommandAudit = false, true
		open.Packages = []agentapi.PackageFile{{Path: "/usr/lib/R/etc/Rprofile.site", Content: `options(repos = c(CRAN = "https://cloud.r-project.org"))`}}
		_, err := c.ApplyConfig(ctx, open)
		must(t, err)
		proxy(t, i)
		must(t, os.WriteFile(filepath.Join(app, ".python-version"), []byte("3.11.2\n"), 0o644))
		if pins, err := c.Pins(ctx); err != nil || len(pins.Repos) != 1 {
			t.Errorf("the pins are %+v, %v", pins, err)
		}
		got, err := c.ApplyRuntimes(ctx, req)
		must(t, err)
		t.Logf("%+v", got)
		slices.Sort(got.Present)
		if strings.Join(got.Present, " ") != "python@3.12.16 r@4.5.3" || len(got.Installed) != 5 || len(got.Kernels) != 4 || !slices.Equal(got.Overridden, []string{"app/python"}) {
			t.Errorf("applied %+v", got)
		}

		says := i.answers(t, c, '7', "python --version", "python3 --version", "pip --version", "node --version", "npm --version", "rustc --version", "dotnet --version", `Rscript -e "cat(R.version.string)"`,
			"$env:DOTNET_ROOT", "(Get-Command R.exe).Source", "python -c 'import sys; sys.exit(7)'", `Rscript -e "quit(status = 9)"`, "'cat(6*7)' | R.exe --no-echo --vanilla", "'print(6*7)' | python -",
			"cargo new --quiet hello; cd hello; cargo run --quiet; cd ..", "New-Item C:\\ProgramData\\Iglu\\runtimes\\x -ErrorAction Stop", "New-Item C:\\ProgramData\\Iglu\\mise\\shims\\x -ErrorAction Stop",
			"New-Item C:\\ProgramData\\jupyter\\x -ErrorAction Stop", "cd app", "python --version", `Rscript -e "cat(R.version.string)"`, "git status --short", "cd ..")
		for _, want := range []string{"[python --version] Python 3.13.18 (0)", "(python 3.13)", "[node --version] v24.24.0 (0)", "[rustc --version] rustc 1.101.0", "[dotnet --version] 9.0.321 (0)",
			`[Rscript -e "cat(R.version.string)"] R version 4.6.2`, `[$env:DOTNET_ROOT] C:\ProgramData\Iglu\runtimes\dotnet\9.0.321`, `runtimes\.wrappers\R.exe`, "sys.exit(7)']  (7)", "quit(status = 9)\"]  (9)", "--vanilla] 42 (0)", "| python -] 42 (0)",
			"cd ..] Hello, world! (0)", "[python --version] Python 3.12.16 (0)", "Iglu: app pins r 4.1.0, which your firm's policy does not allow; 4.5.3 is used.", "R version 4.5.3", "[git status --short] ?? .python-version (0)"} {
			if !strings.Contains(says, want) {
				t.Errorf("no %q", want)
			}
		}
		if n := strings.Count(says, "denied"); n < 3 {
			t.Errorf("the user may write to %d of the folders", 3-n)
		}
	})

	t.Run("kernels", func(t *testing.T) {
		must(t, os.WriteFile(filepath.Join(work, "py.ipynb"), []byte(notebook("import sys; print('kernel', sys.version_info[:3])")), 0o644))
		must(t, os.WriteFile(filepath.Join(work, "r.ipynb"), []byte(notebook("cat('kernel', R.version.string)")), 0o644))
		i.answers(t, c, '8', "papermill --no-progress-bar -k python-3.12.16 py.ipynb py-out.ipynb", "papermill --no-progress-bar -k r-4.6.2 r.ipynb r-out.ipynb")
		for file, want := range map[string]string{"py-out.ipynb": "kernel (3, 12, 16)", "r-out.ipynb": "kernel R version 4.6.2"} {
			if raw, err := os.ReadFile(filepath.Join(work, file)); err != nil || !strings.Contains(string(raw), want) {
				t.Errorf("%s: %v\n%s", file, err, raw)
			}
		}
	})

	t.Run("a terminal says which pin is not allowed", func(t *testing.T) {
		got := typed(t, "work>", "cd app\r", "Edit settings", "cd ..\r", "work>", "cd app\r", "app>", "'end='+(1+1)\r", "end=2")
		if strings.Contains(got, "is pinned") {
			t.Errorf("it says so twice: %q", got)
		}
	})

	t.Run("setup steps", func(t *testing.T) {
		for n, line := range []string{"python --version && echo \"set up in $PWD\"", "python --version; echo \"code $?\"; type -a python; cat \"$(command -v python)\" | head -c 600; echo \"$PATH\"; ls -la /c/ProgramData/Iglu/mise/shims", "echo \"set up in $PWD\"", "python --version && echo and"} {
			j := powershellJob('0', "")
			j.ID, j.Argv = "0000000"+string(rune('1'+n))+j.ID[8:], []string{"/bin/sh", "-xc", line}
			must(t, c.StartJob(ctx, j))
			e := i.jobEnd(t, j.ID)
			log, _ := c.JobLog(ctx, j.ID)
			code := -1
			if e.ExitCode != nil {
				code = *e.ExitCode
			}
			t.Logf("DEBUG %s: %s %d %s\n%s", line, e.Result, code, e.Reason, log)
		}
		for _, f := range []struct {
			id         byte
			name, body string
		}{
			{'9', ".iglu.yml", "version: 1\nsetup:\n  - { name: a file, run: [python, -c, \"import sys; print('set up by', sys.version_info[:2])\"] }\n"},
			{'a', repoconfig.Devcontainer, `{"postCreateCommand": "python --version && echo \"set up in $PWD\""}`},
		} {
			must(t, os.MkdirAll(filepath.Dir(filepath.Join(app, f.name)), 0o755))
			must(t, os.WriteFile(filepath.Join(app, f.name), []byte(f.body), 0o644))
			step := agentapi.SetupStep{ID: powershellJob(f.id, "").ID, Dir: "app", File: f.name, SHA256: repoconfig.Digest([]byte(f.body)), MemoryBytes: 1 << 30}
			must(t, c.RunSetup(ctx, step))
			e := i.jobEnd(t, step.ID)
			log, err := c.JobLog(ctx, step.ID)
			if want := map[string]string{".iglu.yml": "set up by (3, 12)", repoconfig.Devcontainer: "set up in /c/Users/iglu/work/app"}[f.name]; err != nil || e.Result != "succeeded" || !strings.Contains(string(log), want) {
				t.Errorf("%s: %+v, %v\n%s", f.name, e, err, log)
				if e.ExitCode != nil {
					t.Errorf("exit code %d", *e.ExitCode)
				}
			}
		}
	})

	t.Run("a language version goes", func(t *testing.T) {
		gone := []string{"python 3.13.18", "r 4.6.2", "dotnet 9.0.321"}
		less := agentapi.RuntimesRequest{Defaults: map[string]string{"python": "3.12.16", "node": "24.24.0", "rust": "1.101.0", "r": "4.5.3"}, Selected: []agentapi.Override{{Dir: "app", Lang: "r", Version: "4.5.3"}}}
		for name := range builds {
			if slices.Contains(gone, name) {
				less.Remove = append(less.Remove, i.language(name))
			} else {
				less.Runtimes = append(less.Runtimes, i.language(name))
			}
		}
		got, err := c.ApplyRuntimes(ctx, less)
		must(t, err)
		if len(got.Removed) != 3 || len(got.Installed) != 0 {
			t.Errorf("applied %+v", got)
		}
		for _, v := range less.Remove {
			if _, err := os.Stat(filepath.Join(`C:\ProgramData\Iglu\runtimes`, v.Lang, v.Version)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s %s is there: %v", v.Lang, v.Version, err)
			}
		}
		says := i.answers(t, c, 'b', "python --version", `Rscript -e "cat(R.version.string)"`, "Get-Command dotnet -All | ForEach-Object Source")
		if !strings.Contains(says, "Python 3.12.16 (0)") || !strings.Contains(says, "R version 4.5.3") || strings.Contains(says, `.wrappers\dotnet.exe`) {
			t.Error("the versions that are left do not run")
		}
	})
	_, err := c.ApplyConfig(ctx, settings)
	must(t, err)
}

// notebook has one cell.
func notebook(code string) string {
	return `{"cells":[{"cell_type":"code","execution_count":null,"id":"a","metadata":{},"outputs":[],"source":["` + code + `"]}],"metadata":{},"nbformat":4,"nbformat_minor":5}`
}
