package hostd

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"strings"
	"testing"
)

func TestSavePointSizesAddUpEachContainersDisks(t *testing.T) {
	s := server(t)
	s.Output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "zfs" || strings.Join(args, " ") != "list -H -p -t filesystem,volume -o name,usedbysnapshots,used" {
			t.Fatalf("ran %s %v", name, args)
		}
		return []byte("rpool\t0\t9\nrpool/data\t4096\t9\nrpool/data/basevol-9000-disk-0\t8192\t9\n" +
			"rpool/data/subvol-20001-disk-0\t3000000000\t9\nrpool/data/subvol-20001-disk-1\t5\t9\n" +
			"rpool/data/subvol-20002-disk-0\t0\t9\nrpool/data/vm-20003-disk-0\t77\t9\nrpool/data/vm-20003-cloudinit\t9\t9\n" +
			"rpool/data/vm-20003-state-save-20261218-093000\t0\t400\ntank/x\t-\t9\n"), nil
	}
	rec := post(t, s.Handler(), "save_point_sizes", struct{}{})
	if want := `[{"vmid":20001,"bytes":3000000005},{"vmid":20003,"bytes":477}]` + "\n"; rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Errorf("save_point_sizes: %d %s", rec.Code, rec.Body)
	}
}

func TestSavePointSizesOnANodeWithoutZFS(t *testing.T) {
	s := server(t)
	for _, tc := range []struct {
		err  error
		want int
	}{
		{&exec.Error{Name: "zfs", Err: exec.ErrNotFound}, http.StatusOK},
		{errors.New("exit status 1: The ZFS modules cannot be auto-loaded."), http.StatusOK},
		{errors.New("exit status 1: pool I/O is currently suspended"), http.StatusBadGateway},
	} {
		s.Output = func(context.Context, string, ...string) ([]byte, error) { return nil, tc.err }
		if rec := post(t, s.Handler(), "save_point_sizes", struct{}{}); rec.Code != tc.want {
			t.Errorf("%v: %d %s, want %d", tc.err, rec.Code, rec.Body, tc.want)
		}
	}
}

// A command that fails says why on stderr: a node without the gateway's nft
// table or without ZFS is told apart from one in trouble by those words.
func TestOutputGivesBackWhatAFailedCommandSaid(t *testing.T) {
	_, err := Output(t.Context(), "sh", "-c", "echo half; echo 'Error: No such file or directory' >&2; exit 1")
	if err == nil || !strings.Contains(err.Error(), "No such file or directory") {
		t.Errorf("error %v", err)
	}
}
