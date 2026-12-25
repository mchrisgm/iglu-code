package agent

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func refusedWith(t *testing.T, what string, err error, status int) {
	t.Helper()
	if no := (*agentapi.Refused)(nil); !errors.As(err, &no) || no.Status != status {
		t.Errorf("%s = %v, want %d", what, err, status)
	}
}

// over waits for a command to end, as Iglu does.
func over(t *testing.T, c *agentapi.Client, id string) agentapi.CommandState {
	t.Helper()
	for range 400 {
		st, err := c.CommandState(context.Background(), id, 0)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Running {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the command did not end")
	return agentapi.CommandState{}
}

func TestAnAssistantsCommandIsReadAsItGoesAndKeptOnceItEnded(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	log := &Commands{Root: root, on: true, Secrets: func() []string { return secretValues(root) }}
	jobs, m := testJobs(t, root)
	assisted := DefaultAssisted(root, log, nil)
	assisted.Root, assisted.Tmpfs, assisted.Launch, assisted.Systemctl, assisted.Poll = root, jobs.Tmpfs, jobs.Launch, jobs.Systemctl, jobs.Poll
	life, stop := context.WithCancel(context.Background())
	defer stop()
	assisted.Restore(life)
	c, ctx := jobClient(t, &Server{Jobs: jobs, Assisted: assisted}), context.Background()

	req := agentapi.JobStart{ID: jobID, Argv: []string{"bash", "-c", "make TOKEN=hunter2222"}, Workdir: agentapi.JobWork, TimeoutSeconds: 60, MemoryBytes: 1 << 30, KeepLogDays: 30}
	if err := c.StartCommand(ctx, req); err != nil {
		t.Fatal(err)
	}
	for m.mu.Lock(); m.log == nil; m.mu.Lock() {
		m.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	out := m.log
	m.mu.Unlock()
	if _, err := out.WriteString("10%\r100%\ncompiling AKIAIOSFODNN7EXAMPLE\nhalf a li"); err != nil {
		t.Fatal(err)
	}
	st, err := c.CommandState(ctx, jobID, 0)
	if err != nil || !st.Running || !strings.HasPrefix(st.Output, "100%\ncompiling ") || strings.Contains(st.Output, "AKIAIOSFODNN7EXAMPLE") || strings.Contains(st.Output, "half") {
		t.Fatalf("while it runs %+v, %v", st, err)
	}
	if _, err := out.WriteString("ne\n"); err != nil {
		t.Fatal(err)
	}
	if next, err := c.CommandState(ctx, jobID, st.Next); err != nil || next.Output != "half a line\n" || next.LeftOut != 0 {
		t.Errorf("what came since %+v, %v", next, err)
	}
	if _, err := out.WriteString(strings.Repeat("a line of a long log\n", 4000) + "the end"); err != nil {
		t.Fatal(err)
	}
	m.end("LoadState=loaded\nActiveState=failed\nResult=exit-code\nExecMainCode=1\nExecMainStatus=2\n", errors.New("exit status 2"))
	st = over(t, c, jobID)
	if st.Result != "failed" || st.ExitCode == nil || *st.ExitCode != 2 || !strings.HasSuffix(st.Output, "\nthe end") || len(st.Output) > agentapi.MaxCommandOutput || st.LeftOut == 0 {
		t.Errorf("ended %+v", st)
	}
	log.mu.Lock()
	if len(log.kept) != 1 || log.kept[0].TTY != "assistant" || log.kept[0].ExitCode != 2 || !strings.HasPrefix(log.kept[0].Command, "make TOKEN=") || strings.Contains(log.kept[0].Command, "hunter2222") {
		t.Errorf("command audit has %+v", log.kept)
	}
	log.mu.Unlock()

	// It is still there after the agent restarted, and gone a day later.
	stop()
	again := &Jobs{Root: root, State: assisted.State, Keep: true, Report: func(context.Context, agentapi.JobEvent) (int, error) {
		t.Error("the end was told twice")
		return http.StatusNoContent, nil
	}}
	again.Restore(t.Context())
	c = jobClient(t, &Server{Jobs: jobs, Assisted: again})
	if st, err := c.CommandState(ctx, jobID, 0); err != nil || st.Running || *st.ExitCode != 2 {
		t.Errorf("after a restart %+v, %v", st, err)
	}
	_, err = c.CommandState(ctx, "0b7d8f0a-3f0e-4c1b-9a55-6f1f2c3d4e50", 0)
	refusedWith(t, "a command that never was", err, http.StatusNotFound)
}

func TestAnAssistantsCommandRunsInAWindowsIgloo(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	log := &Commands{Root: root, on: true, Secrets: func() []string { return nil }}
	jobs, _ := testJobs(t, root)
	m := &fakeMachine{sessions: []uint32{0}, units: map[string]Unit{}, ends: map[string]*UnitEnd{}}
	assisted := DefaultAssisted(root, log, m)
	assisted.Root, assisted.Poll = root, jobs.Poll
	assisted.Restore(t.Context())
	c, ctx := jobClient(t, &Server{Windows: &Windows{Machine: m, State: root}, Jobs: jobs, Assisted: assisted}), context.Background()

	req := agentapi.JobStart{ID: jobID, Argv: agentapi.ShellCommand(true, "Get-Item x"), Workdir: agentapi.JobWork, TimeoutSeconds: 60, MemoryBytes: 1 << 30, KeepLogDays: 30}
	if err := errors.Join(c.StartCommand(ctx, req), c.FreezeJobs(ctx)); err != nil {
		t.Fatal(err)
	}
	unit := agentapi.JobUnit(jobID)
	eventually(t, "it runs", func() bool { running, _ := m.UnitState(unit); return running })
	m.mu.Lock()
	if got := m.units[unit]; got.Args[0] != "powershell" || !slices.Contains(got.Args, "Get-Item x") || got.Dir != filepath.Join(root, "home/dev/work") || !slices.Equal(m.frozen, []string{unit}) {
		t.Errorf("it runs %+v, frozen %v", got, m.frozen)
	}
	delete(m.units, unit)
	m.ends[unit] = &UnitEnd{Code: 0xC0000005}
	m.mu.Unlock()
	if st := over(t, c, jobID); st.Result != "failed" || st.ExitCode == nil || *st.ExitCode != 255 {
		t.Errorf("ended %+v", st)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	if len(log.kept) != 1 || log.kept[0].Command != "Get-Item x" || log.kept[0].ExitCode != 255 || log.kept[0].Dir != agentapi.JobWork {
		t.Errorf("command audit has %+v", log.kept)
	}
}

func TestAnAssistantsCommandIsStoppedAndFrozen(t *testing.T) {
	t.Parallel()
	jobs, _ := testJobs(t, t.TempDir())
	assisted, m := testJobs(t, t.TempDir())
	c, ctx := jobClient(t, &Server{Jobs: jobs, Assisted: assisted}), context.Background()
	if err := c.StartCommand(ctx, request()); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(c.FreezeJobs(ctx), c.StopCommand(ctx, jobID)); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.calls(), "; "); !strings.Contains(got, "kill --signal=SIGSTOP iglu-job-"+jobID) || !strings.Contains(got, "stop --no-block iglu-job-"+jobID) {
		t.Errorf("called %s", got)
	}
}

func TestAnAssistantChangesFilesAsDevCould(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	home := filepath.Join(root, "home/dev")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(home, "work/bin"), 0o750))
	must(os.WriteFile(filepath.Join(home, "work/bin/run.sh"), []byte("echo one\necho one\n"), 0o600))
	must(os.Chmod(filepath.Join(home, "work/bin/run.sh"), 0o755)) //nolint:gosec // a script
	must(os.WriteFile(filepath.Join(outside, "passwd"), []byte("root"), 0o600))
	must(os.Symlink(outside, filepath.Join(home, "work/away")))
	must(os.Symlink(filepath.Join(outside, "passwd"), filepath.Join(home, "work/link")))
	must(os.Symlink("bin", filepath.Join(home, "work/tools")))
	must(os.WriteFile(filepath.Join(home, "work/blob"), []byte{0xff, 0xfe}, 0o600))
	must(os.WriteFile(filepath.Join(home, "work/big"), make([]byte, agentapi.MaxChangedFile+1), 0o600))
	c, ctx := jobClient(t, &Server{Files: Files{Root: root}}), context.Background()
	read := func(rel string) string {
		raw, err := os.ReadFile(filepath.Join(home, rel)) //nolint:gosec // a test's own folder
		must(err)
		return string(raw)
	}

	if got, err := c.ChangeFile(ctx, agentapi.FileChange{Path: "work/new/deep/a.py", New: "print('é')\n"}); err != nil || got.Size != 12 || read("work/new/deep/a.py") != "print('é')\n" {
		t.Errorf("a new file in new folders %+v, %v", got, err)
	}
	if got, err := c.ChangeFile(ctx, agentapi.FileChange{Path: "work/tools/run.sh", Old: "echo one", New: "echo two", All: true}); err != nil || got.Replaced != 2 || read("work/bin/run.sh") != "echo two\necho two\n" {
		t.Errorf("an edit through a link inside the home %+v, %v", got, err)
	}
	if info, err := os.Stat(filepath.Join(home, "work/bin/run.sh")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the script is no longer one: %v, %v", info.Mode(), err)
	}
	for what, one := range map[string]struct {
		change agentapi.FileChange
		status int
	}{
		"text that is twice in it": {agentapi.FileChange{Path: "work/bin/run.sh", Old: "echo two", New: "x"}, http.StatusConflict},
		"text that is not in it":   {agentapi.FileChange{Path: "work/bin/run.sh", Old: "echo six", New: "x"}, http.StatusConflict},
		"an edit of no file":       {agentapi.FileChange{Path: "work/none", Old: "a", New: "b"}, http.StatusNotFound},
		"a link out":               {agentapi.FileChange{Path: "work/link", New: "x"}, http.StatusConflict},
		"a folder that leads out":  {agentapi.FileChange{Path: "work/away/passwd", New: "x"}, http.StatusNotFound},
		"a way out":                {agentapi.FileChange{Path: "../../etc/passwd", New: "x"}, http.StatusBadRequest},
		"a folder":                 {agentapi.FileChange{Path: "work/bin", New: "x"}, http.StatusConflict},
		"a file that is no text":   {agentapi.FileChange{Path: "work/blob", Old: "a", New: "b"}, http.StatusConflict},
		"a file that is too large": {agentapi.FileChange{Path: "work/big", Old: "a", New: "b"}, http.StatusRequestEntityTooLarge},
		"a name no file can have":  {agentapi.FileChange{Path: "work/" + strings.Repeat("x", 300), New: "x"}, http.StatusConflict},
	} {
		_, err := c.ChangeFile(ctx, one.change)
		refusedWith(t, what, err, one.status)
	}
	if raw, err := os.ReadFile(filepath.Join(outside, "passwd")); err != nil || string(raw) != "root" { //nolint:gosec // a test's own folder
		t.Errorf("a file outside the home is %q, %v", raw, err)
	}
	if os.Getuid() == 0 { // only root can make what belongs to somebody else
		must(os.Mkdir(filepath.Join(home, "system"), 0o755)) //nolint:gosec // as Iglu makes it
		must(os.WriteFile(filepath.Join(home, "system/locked.json"), []byte("{}"), 0o600))
		must(os.WriteFile(filepath.Join(home, "work/locked"), []byte("{}"), 0o600))
		for _, p := range []string{"", "work", "work/new", "work/bin"} {
			must(os.Chown(filepath.Join(home, p), 1000, 1000))
		}
		for _, p := range []string{"system/locked.json", "system/new/x", "work/locked"} {
			_, err := c.ChangeFile(ctx, agentapi.FileChange{Path: p, New: "x"})
			refusedWith(t, p, err, http.StatusForbidden)
		}
		must(second(c.ChangeFile(ctx, agentapi.FileChange{Path: "work/bin/made/by.txt", New: "x"})))
		for _, p := range []string{"work/bin/made", "work/bin/made/by.txt"} {
			info, err := os.Stat(filepath.Join(home, p))
			must(err)
			if uid, _, _ := ownerOf(info); uid != 1000 {
				t.Errorf("%s belongs to %d", p, uid)
			}
		}
	}
}

func second[T any](_ T, err error) error { return err }
