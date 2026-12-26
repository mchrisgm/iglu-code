package windowstest

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// assistant tries what an AI assistant does as the igloo's user (extension spec §53).
// The recording of commands must be on.
func assistant(t *testing.T, c *agentapi.Client, i *iglu) {
	t.Helper()
	ctx := t.Context()
	refused := func(t *testing.T, change agentapi.FileChange, status int) {
		t.Helper()
		_, err := c.ChangeFile(ctx, change)
		no, ok := errors.AsType[*agentapi.Refused](err)
		if !ok || no.Status != status {
			t.Errorf("%s: %v, not %d", change.Path, err, status)
		}
		t.Logf("%s: %v", change.Path, err)
	}
	ends := func(t *testing.T, id string) (st agentapi.CommandState) {
		t.Helper()
		until(t, 2*time.Minute, "command "+id+" does not end", func() (err error) {
			if st, err = c.CommandState(ctx, id, 0); err == nil && st.Running {
				err = errors.New("it runs")
			}
			return err
		})
		return st
	}
	command := func(n byte, line string) agentapi.JobStart {
		return agentapi.JobStart{ID: string(n) + "a7d8f0a-3f0e-4c1b-9a55-6f1f2c3d4e5f", Argv: agentapi.ShellCommand(true, line), Workdir: agentapi.JobWork, TimeoutSeconds: 120, MemoryBytes: 1 << 30, KeepLogDays: 30}
	}

	t.Run("an assistant's files", func(t *testing.T) {
		const name = "work/bot/deep/app.py"
		disk := filepath.Join(work, `bot\deep\app.py`)
		got, err := c.ChangeFile(ctx, agentapi.FileChange{Path: name, New: "print('é')\nprint('one')\n"})
		if must(t, err); got.Size != 25 {
			t.Errorf("written %+v", got)
		}
		got, err = c.ChangeFile(ctx, agentapi.FileChange{Path: name, Old: "'one'", New: "'two'"})
		if must(t, err); got.Replaced != 1 {
			t.Errorf("edited %+v", got)
		}
		if f, err := c.File(ctx, name); err != nil || f.Text != "print('é')\nprint('two')\n" {
			t.Errorf("read %+v, %v", f, err)
		}

		// Another program has it open, and shares it with nobody.
		path, err := windows.UTF16PtrFromString(disk)
		must(t, err)
		open, err := windows.CreateFile(path, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
		must(t, err)
		refused(t, agentapi.FileChange{Path: name, New: "x"}, http.StatusConflict)
		must(t, windows.CloseHandle(open))
		if list, err := c.Files(ctx, "work/bot/deep"); err != nil || len(list.Entries) != 1 {
			t.Errorf("beside it are %+v, %v", list, err)
		}

		outside := t.TempDir()
		run(t, "cmd.exe", "/c", "mklink", "/J", filepath.Join(work, "away"), outside)
		refused(t, agentapi.FileChange{Path: "work/away/x.txt", New: "x"}, http.StatusNotFound)
		refused(t, agentapi.FileChange{Path: "work/away", New: "x"}, http.StatusConflict)
		if left, err := os.ReadDir(outside); err != nil || len(left) > 0 {
			t.Errorf("a junction led out: %v, %v", left, err)
		}
		must(t, os.Remove(filepath.Join(work, "away")))
		for _, bad := range []string{"work/a:b", "work/a*b", "work/nul"} {
			refused(t, agentapi.FileChange{Path: bad, New: "x"}, http.StatusConflict)
		}
	})

	t.Run("an assistant's commands", func(t *testing.T) {
		for n, one := range []struct {
			line, output string
			code         int
		}{
			{`'who='+[Environment]::UserName; 'in='+(Get-Location).Path; 'key='+$env:API_KEY; cmd /c 'echo é'`, "who=iglu\nin=C:\\Users\\iglu\\work\nkey=" + agentapi.Masked + "\né\n", 0},
			{"cmd /c 'exit 3'", "", 3},
			{"cmd /c 'exit 3'; 'fine' # that was all", "fine\n", 0},
			{`cmd /c 'echo trouble 1>&2' 2>&1 | ForEach-Object { "$_".Trim() }`, "trouble\n", 0},
			{"cmd /c 'echo trouble 1>&2' 2>&1", "trouble", 0},
			{"Set-StrictMode -Version Latest; Get-Item nothing-here", "nothing-here", 1},
			{"cmd /c 'exit 0'; Get-Item nothing-here", "nothing-here", 1},
			{"throw 'no more'", "no more", 1},
			{"Write-Progress 'on it' -PercentComplete 5; $x = @'\nfirst\n\"second\"\n'@\n$x", "first\n\"second\"\n", 0},
			// What the agent wrote is the user's.
			{`$ErrorActionPreference = 'Stop'; Add-Content bot\deep\app.py '# mine'; (Get-Content bot\deep\app.py)[-1]; Remove-Item -Recurse bot; Test-Path bot`, "# mine\nFalse\n", 0},
		} {
			start := command(byte('0'+n), one.line)
			must(t, c.StartCommand(ctx, start))
			st := ends(t, start.ID)
			if st.ExitCode == nil || *st.ExitCode != one.code || !strings.Contains(st.Output, one.output) || strings.HasSuffix(one.output, "\n") && st.Output != one.output {
				t.Errorf("%s: %+v", one.line, st)
			}
			if st.ExitCode != nil {
				t.Logf("%s: %d, %q", one.line, *st.ExitCode, st.Output)
			}
		}

		server := command('a', strings.Join(counting('a', "assisted.txt").Argv[4:], " "))
		must(t, c.StartCommand(ctx, server))
		until(t, 30*time.Second, "it does not count", func() error {
			if !counts(t, "assisted.txt") {
				return errors.New("the number stays")
			}
			return nil
		})
		if st, err := c.CommandState(ctx, server.ID, 0); err != nil || !st.Running {
			t.Errorf("while it runs: %+v, %v", st, err)
		}
		must(t, c.StopCommand(ctx, server.ID))
		if st := ends(t, server.ID); st.Result != "cancelled" {
			t.Errorf("it ended as %+v", st)
		}
		if counts(t, "assisted.txt") {
			t.Error("what a stopped command started goes on")
		}

		until(t, 30*time.Second, "they are not recorded", func() error {
			i.mu.Lock()
			defer i.mu.Unlock()
			if !slices.ContainsFunc(i.commands, func(e agentapi.CommandEvent) bool {
				return e.TTY == "assistant" && e.Command == "cmd /c 'exit 3'" && e.ExitCode == 3 && e.Dir == work
			}) {
				return errors.New("one is missing")
			}
			return nil
		})
	})
}
