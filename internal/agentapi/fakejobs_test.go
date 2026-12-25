package agentapi

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const fakeRunID = "0198f1de-0000-7000-8000-000000000001"

func TestAMockJobEndsAsItsVariablesSay(t *testing.T) {
	for _, c := range []struct {
		name, exit, seconds, result string
		cancel                      bool
	}{
		{"succeeds", "", "0", "succeeded", false},
		{"fails", "3", "0", "failed", false},
		{"runs out of time", "", "5", "timed_out", false},
		{"is cancelled", "", "60", "cancelled", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			events := make(chan JobEvent, 10)
			f := Fake{Jobs: &FakeJobs{Report: func(e JobEvent) error { events <- e; return nil }}}
			limit := 1
			if c.cancel {
				limit = 600
			}
			req := JobStart{ID: fakeRunID, Argv: []string{"python", "a.py"}, Workdir: JobWork, TimeoutSeconds: limit, MemoryBytes: 1,
				Env: map[string]string{FakeJobSeconds: c.seconds, FakeJobExit: c.exit}}
			for range 2 { // asking again starts nothing
				if err := f.StartJob(t.Context(), req); err != nil {
					t.Fatal(err)
				}
			}
			if e := <-events; e.Event != JobStarted || e.Run != fakeRunID {
				t.Fatalf("first said %+v", e)
			}
			if c.cancel {
				if err := f.CancelJob(t.Context(), fakeRunID); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case e := <-events:
				if e.Event != JobEnded || e.Result != c.result {
					t.Errorf("then said %+v", e)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("it never ended")
			}
			log, err := f.JobLog(t.Context(), fakeRunID)
			if err != nil || !strings.HasPrefix(string(log), "$ python a.py\n") {
				t.Errorf("log %q, %v", log, err)
			}
			var streamed []string
			if err := f.LogStream(context.Background(), "iglu-job-"+fakeRunID, time.Time{}, true, func(l LogLine) error { streamed = append(streamed, l.Msg); return nil }); err != nil || len(streamed) < 2 {
				t.Errorf("streamed %q, %v", streamed, err)
			}
		})
	}
	var gone *Refused
	if _, err := (Fake{Jobs: &FakeJobs{}}).JobLog(t.Context(), fakeRunID); !errors.As(err, &gone) || gone.Status != 404 {
		t.Errorf("the log of a run it does not have: %v", err)
	}
}

func TestARunTheAgentMustNotStart(t *testing.T) {
	good := JobStart{ID: fakeRunID, Argv: []string{"python"}, Workdir: JobWork + "/a", TimeoutSeconds: 1, MemoryBytes: 1, Outputs: []string{"out/*.csv"}, Env: map[string]string{"A": "$HOME\n"}}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func(*JobStart){
		"an id that is a path":    func(j *JobStart) { j.ID = "../../etc" },
		"no time limit":           func(j *JobStart) { j.TimeoutSeconds = 0 },
		"no memory limit":         func(j *JobStart) { j.MemoryBytes = 0 },
		"an option as program":    func(j *JobStart) { j.Argv = []string{"-S", "x"} },
		"a variable as program":   func(j *JobStart) { j.Argv = []string{"LD_PRELOAD=x", "ls"} },
		"a NUL":                   func(j *JobStart) { j.Argv = []string{"ls", "a\x00b"} },
		"too many arguments":      func(j *JobStart) { j.Argv = slices.Repeat([]string{"a"}, 257) },
		"a folder outside":        func(j *JobStart) { j.Workdir = "/root" },
		"a folder beside work":    func(j *JobStart) { j.Workdir = JobWork + "-other" },
		"a folder that climbs":    func(j *JobStart) { j.Workdir = JobWork + "/../x" },
		"a folder with a newline": func(j *JobStart) { j.Workdir = JobWork + "/a\nb" },
		"a variable with a space": func(j *JobStart) { j.Env = map[string]string{"A B": ""} },
		"an output that climbs":   func(j *JobStart) { j.Outputs = []string{"../*"} },
	} {
		j := good
		if spoil(&j); j.Check() == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestPeopleNameFoldersInTheirOwnWay(t *testing.T) {
	for in, want := range map[string]string{
		"/home/dev/work/../.ssh": "/home/dev/.ssh", "/home/dev/work/a/": "/home/dev/work/a", "": JobWork, ".": JobWork, "reports/q3": JobWork + "/reports/q3",
		`reports\q3`: JobWork + "/reports/q3", `C:\Users\iglu\work\fx app`: JobWork + "/fx app", `c:/users/IGLU/work`: JobWork, `C:\Users\iglu\..\x`: "/home/x",
		"../.ssh": "/home/dev/.ssh", `D:\data`: "D:/data", `C:\Users\iglu2\work`: "C:/Users/iglu2/work",
		`C:\Users\iglu`: "/home/dev", `\\server\share\x`: "/server/share/x", `\Users\iglu\work`: "/Users/iglu/work",
	} {
		if got := InWork(in); got != want {
			t.Errorf("%q is %q, want %q", in, got, want)
		}
	}
}
