package hostd

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// ran records the commands a mount or unmount would run.
type ran struct {
	cmds [][]string
	fail error
}

func (r *ran) run(_ context.Context, name string, args ...string) error {
	r.cmds = append(r.cmds, append([]string{name}, args...))
	return r.fail
}

func mounting(t *testing.T) (*Server, *ran) {
	t.Helper()
	s := server(t)
	r := &ran{}
	s.Run = r.run
	s.Root = filepath.Join(t.TempDir(), "drives")
	return s, r
}

const anIgloo = "7f3a9c1e-2b4d-4e6f-8a0b-1c2d3e4f5a6b"

func TestMountSourceBuildsTheSpecsOptions(t *testing.T) {
	for name, c := range map[string]struct {
		req  hostapi.MountRequest
		path string
		opts string
	}{
		"smb shared read-only": {
			hostapi.MountRequest{Drive: hostapi.Drive{Source: "research", Mode: "ro"}, Type: "smb", Remote: "//files.firm/research", Credential: "research-ro", SMBVersion: "3.1.1", Seal: true},
			"/shared/research/ro",
			"vers=3.1.1,seal,ro,credentials=CREDS/research-ro,uid=101000,gid=101000,file_mode=0640,dir_mode=0750,nosuid,nodev,noexec",
		},
		"smb per igloo read-write": {
			hostapi.MountRequest{Drive: hostapi.Drive{Source: "team", Igloo: anIgloo, Mode: "rw"}, Type: "smb", Remote: "//files.firm/team/q4", Credential: "team-" + anIgloo[:8], SMBVersion: "3.0"},
			"/igloo-" + anIgloo + "/team",
			"vers=3.0,sign,rw,credentials=CREDS/team-7f3a9c1e,uid=101000,gid=101000,file_mode=0660,dir_mode=0770,nosuid,nodev,noexec",
		},
		"smb subpath with a space, one argument": {
			hostapi.MountRequest{Drive: hostapi.Drive{Source: "team", Igloo: anIgloo, Mode: "ro", Sub: "q4-close"}, Type: "smb", Remote: "//files.firm/team/Q4 Close", Credential: "team-q4", SMBVersion: "3.1.1", NoDFS: true},
			"/igloo-" + anIgloo + "/team+q4-close",
			"vers=3.1.1,sign,nodfs,ro,credentials=CREDS/team-q4,uid=101000,gid=101000,file_mode=0640,dir_mode=0750,nosuid,nodev,noexec",
		},
		"nfs": {
			hostapi.MountRequest{Drive: hostapi.Drive{Source: "scratch", Mode: "rw"}, Type: "nfs", Remote: "nas1.firm:/export/scratch", NFSVersion: "4.1", Sec: "krb5"},
			"/shared/scratch/rw",
			"vers=4.1,sec=krb5,rw,nosuid,nodev,noexec",
		},
	} {
		s, r := mounting(t)
		if c.req.Credential != "" {
			if rec := post(t, s.Handler(), "put_credential", hostapi.Credential{ID: c.req.Credential, Content: "username=svc\n"}); rec.Code != http.StatusNoContent {
				t.Fatal(rec.Body)
			}
		}
		rec := post(t, s.Handler(), "mount_source", c.req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		path := s.Root + c.path
		fstype := map[string]string{"smb": "cifs", "nfs": "nfs"}[c.req.Type]
		want := "mount -t " + fstype + " -o " + strings.ReplaceAll(c.opts, "CREDS", s.Creds) + " " + c.req.Remote + " " + path
		if len(r.cmds) != 1 || strings.Join(r.cmds[0], " ") != want || r.cmds[0][5] != c.req.Remote {
			t.Errorf("%s:\n got %q\nwant %q", name, r.cmds, want)
		}
		if !strings.Contains(rec.Body.String(), `"path":"`+path+`"`) {
			t.Errorf("%s: answer %s", name, rec.Body)
		}
		if st, err := os.Stat(path); err != nil || !st.IsDir() {
			t.Errorf("%s: mount point %v", name, err)
		}
		if c.req.Credential != "" {
			if _, err := os.Stat(filepath.Join(s.Creds, c.req.Credential)); !os.IsNotExist(err) {
				t.Errorf("%s: the credential was kept after mounting: %v", name, err)
			}
		}
	}
}

func TestAFailedMountDropsItsCredentialAndSaysWhy(t *testing.T) {
	s, r := mounting(t)
	r.fail = errors.New("mount error(13): Permission denied")
	h := s.Handler()
	post(t, h, "put_credential", hostapi.Credential{ID: "research-ro", Content: "username=svc\n"})
	rec := post(t, h, "mount_source", hostapi.MountRequest{Drive: hostapi.Drive{Source: "research", Mode: "ro"}, Type: "smb", Remote: "//files.firm/research", Credential: "research-ro", SMBVersion: "3.1.1"})
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "Permission denied") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(s.Creds, "research-ro")); !os.IsNotExist(err) {
		t.Errorf("the credential was kept: %v", err)
	}
}

func TestMountSourceRefusesWhatCouldEscapeOrInjectOptions(t *testing.T) {
	ok := hostapi.MountRequest{Drive: hostapi.Drive{Source: "research", Mode: "ro"}, Type: "smb", Remote: "//files.firm/research", Credential: "c", SMBVersion: "3.1.1"}
	for name, change := range map[string]func(*hostapi.MountRequest){
		"a source with a path":        func(m *hostapi.MountRequest) { m.Source = "../../etc" },
		"a mode that is not ro or rw": func(m *hostapi.MountRequest) { m.Mode = "rw,suid" },
		"an igloo that is not an id":  func(m *hostapi.MountRequest) { m.Igloo = "../shared" },
		"an unknown type":             func(m *hostapi.MountRequest) { m.Type = "ext4" },
		"a comma in the remote":       func(m *hostapi.MountRequest) { m.Remote = "//files.firm/x,uid=0" },
		"a local device":              func(m *hostapi.MountRequest) { m.Remote = "/dev/sda1" },
		"an nfs remote for smb":       func(m *hostapi.MountRequest) { m.Remote = "nas:/export" },
		"a dot-dot in the share":      func(m *hostapi.MountRequest) { m.Remote = "//files.firm/../x" },
		"smb without a credential":    func(m *hostapi.MountRequest) { m.Credential = "" },
		"a credential id with a path": func(m *hostapi.MountRequest) { m.Credential = "../x" },
		"an old smb version":          func(m *hostapi.MountRequest) { m.SMBVersion = "1.0" },
		"an nfs version below 4.1": func(m *hostapi.MountRequest) {
			m.Type, m.Remote, m.Credential, m.SMBVersion, m.NFSVersion = "nfs", "nas:/export", "", "", "3"
		},
		"an nfs sec of its own": func(m *hostapi.MountRequest) {
			m.Type, m.Remote, m.Credential, m.SMBVersion, m.Sec = "nfs", "nas:/export", "", "", "none,suid"
		},
		"an nfs version for smb": func(m *hostapi.MountRequest) { m.NFSVersion = "4.2" },
		"nfs with a credential":  func(m *hostapi.MountRequest) { m.Type, m.Remote = "nfs", "nas:/export" },
	} {
		s, r := mounting(t)
		m := ok
		change(&m)
		if rec := post(t, s.Handler(), "mount_source", m); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
		if len(r.cmds) != 0 {
			t.Errorf("%s: ran %q", name, r.cmds)
		}
	}
}

func TestMountingWhatIsMountedAndUnmountingWhatIsNotAreFine(t *testing.T) {
	s, r := mounting(t)
	s.Root = "/srv/iglu/drives" // the test mount table's paths
	h := s.Handler()
	// shared/research/ro is in the mount table already.
	rec := post(t, h, "mount_source", hostapi.MountRequest{Drive: hostapi.Drive{Source: "research", Mode: "ro"}, Type: "smb", Remote: "//files.firm/research", Credential: "c", SMBVersion: "3.1.1"})
	if rec.Code != http.StatusOK || len(r.cmds) != 0 {
		t.Errorf("mount of a mounted drive: %d %s, ran %q", rec.Code, rec.Body, r.cmds)
	}
	if rec := post(t, h, "unmount_source", hostapi.Drive{Source: "other", Mode: "rw"}); rec.Code != http.StatusNoContent || len(r.cmds) != 0 {
		t.Errorf("unmount of a drive not mounted: %d %s, ran %q", rec.Code, rec.Body, r.cmds)
	}
	if rec := post(t, h, "unmount_source", hostapi.Drive{Source: "research", Mode: "ro"}); rec.Code != http.StatusNoContent {
		t.Fatalf("unmount: %d %s", rec.Code, rec.Body)
	}
	if len(r.cmds) != 1 || strings.Join(r.cmds[0], " ") != "umount /srv/iglu/drives/shared/research/ro" {
		t.Errorf("ran %q", r.cmds)
	}
}

func TestExecSaysWhatAFailedCommandPrinted(t *testing.T) {
	if err := Exec(context.Background(), "true"); err != nil {
		t.Errorf("true: %v", err)
	}
	if err := Exec(context.Background(), "ls", "/no/such/dir"); err == nil || !strings.Contains(err.Error(), "No such file") {
		t.Errorf("ls: %v", err)
	}
}
