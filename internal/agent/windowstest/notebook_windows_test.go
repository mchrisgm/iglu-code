package windowstest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// notebook tries papermill with the paths that Iglu gives it.
func notebook(t *testing.T, c *agentapi.Client, i *iglu) {
	t.Run("a notebook", func(t *testing.T) {
		pythons, _ := filepath.Glob(`C:\hostedtoolcache\windows\Python\3.14*\x64\python.exe`)
		all, _ := filepath.Glob(`C:\hostedtoolcache\windows\Python\*\x64\python.exe`)
		t.Logf("pythons: %q", all)
		if len(pythons) == 0 {
			pythons = all
		}
		python := pythons[len(pythons)-1]
		run(t, python, "-m", "pip", "install", "--quiet", "--disable-pip-version-check", "papermill==2.7.0", "ipykernel==7.4.0")
		must(t, os.WriteFile(filepath.Join(work, "reports", "daily x.ipynb"), []byte(`{"cells":[{"cell_type":"code","execution_count":null,"id":"a","metadata":{"tags":["parameters"]},"outputs":[],"source":["desk = 'none'"]},{"cell_type":"code","execution_count":null,"id":"b","metadata":{},"outputs":[],"source":["import os\n","print('desk is', desk, os.getcwd())"]}],"metadata":{"kernelspec":{"display_name":"Python 3","language":"python","name":"python3"}},"nbformat":4,"nbformat_minor":5}`), 0o644))
		j := powershellJob('6', "")
		dir := agentapi.JobWork + "/reports"
		j.MemoryBytes, j.Workdir = 2<<30, dir
		j.Argv = []string{filepath.Join(filepath.Dir(python), "Scripts", "papermill.exe"), dir + "/daily x.ipynb", dir + "/daily x-1.ipynb", "--cwd", dir, "--log-output", "--no-progress-bar", "-r", "desk", "fx rates"}
		must(t, c.StartJob(t.Context(), j))
		e := i.jobEnd(t, j.ID)
		log, err := c.JobLog(t.Context(), j.ID)
		t.Logf("ended as %+v\n%s %v", e, log, err)
		if e.Result != "succeeded" || !strings.Contains(string(log), `desk is fx rates C:\Users\iglu\work\reports`) {
			t.Error("it did not work")
		}
	})
}
