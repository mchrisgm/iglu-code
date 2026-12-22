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
		if name != "zfs" || strings.Join(args, " ") != "list -H -p -t filesystem,volume -o name,usedbysnapshots" {
			t.Fatalf("ran %s %v", name, args)
		}
		return []byte("rpool\t0\nrpool/data\t4096\nrpool/data/basevol-9000-disk-0\t8192\n" +
			"rpool/data/subvol-20001-disk-0\t3000000000\nrpool/data/subvol-20001-disk-1\t5\n" +
			"rpool/data/subvol-20002-disk-0\t0\nrpool/data/vm-20003-disk-0\t77\nrpool/data/vm-20003-cloudinit\t9\ntank/x\t-\n"), nil
	}
	rec := post(t, s.Handler(), "save_point_sizes", struct{}{})
	if want := `[{"vmid":20001,"bytes":3000000005},{"vmid":20003,"bytes":77}]` + "\n"; rec.Code != http.StatusOK || rec.Body.String() != want {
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
		{&exec.ExitError{Stderr: []byte("The ZFS modules cannot be auto-loaded.\n")}, http.StatusOK},
		{errors.New("exit status 1: pool I/O is currently suspended"), http.StatusBadGateway},
	} {
		s.Output = func(context.Context, string, ...string) ([]byte, error) { return nil, tc.err }
		if rec := post(t, s.Handler(), "save_point_sizes", struct{}{}); rec.Code != tc.want {
			t.Errorf("%v: %d %s, want %d", tc.err, rec.Code, rec.Body, tc.want)
		}
	}
}
