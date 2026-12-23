package scripts_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/scripts"
)

// storageCfg is a Proxmox /etc/pve/storage.cfg with one storage of each kind
// the check knows.
const storageCfg = `dir: local
	path /var/lib/vz
	content iso,vztmpl

zfspool: igloos
	pool rpool/igloos
	content rootdir,images
	sparse 1

zfspool: plain
	pool rpool/plain

zfspool: mixed
	pool rpool/mixed

zfspool: locked
	pool rpool/locked

zfspool: onluks
	pool tank/data

lvmthin: thin
	thinpool data
	vgname crypted

lvmthin: halfthin
	thinpool data
	vgname half

lvmthin: gone
	thinpool data
	vgname missing

lvmthin: nullthin
	thinpool data
	vgname nullvg

pbs: backups
	datastore main
	server pbs.example
	encryption-key a9:ee:c8:02
	username iglu@pbs

pbs: openbackups
	datastore main
	server pbs.example

nfs: share
	server nas.example
	export /igloos

zfspool: elsewhere
	pool rpool/igloos
	nodes pve8,pve9
`

// fakes are the host's commands, answering as their manual pages say.
var fakes = map[string]string{
	"uname": `echo pve1.firm.example`,
	"zfs": `
for last; do :; done
case "$* " in
*-r*rpool/igloos*) printf 'aes-256-gcm\naes-256-gcm\n' ;;
*-r*rpool/mixed*) printf 'aes-256-gcm\noff\n' ;;
*-r*) exit 0 ;;
*keystatus*rpool/locked*) echo unavailable ;;
*keystatus*) echo available ;;
*encryption*rpool/plain* | *encryption*tank/data*) echo off ;;
*encryption*rpool/*) echo aes-256-gcm ;;
*) echo "cannot open '$last': dataset does not exist" >&2; exit 1 ;;
esac`,
	"zpool": `
case "$*" in
*tank*) printf '  pool: tank\n\tNAME STATE\n\ttank ONLINE\n\t  mirror-0 ONLINE\n\t    /dev/mapper/crypta ONLINE 0 0 0\n\t    /dev/mapper/cryptb ONLINE 0 0 0\n' ;;
*) printf '\trpool ONLINE\n\t  /dev/sda3 ONLINE 0 0 0\n' ;;
esac`,
	"vgs": `
for last; do :; done
case $last in
crypted) echo '  /dev/mapper/crypta' ;;
half) printf '  /dev/mapper/crypta\n  /dev/sda3\n' ;;
nullvg) echo '  /dev/mapper/nothing' ;;
*) echo "  Volume group \"$last\" not found" >&2; exit 5 ;;
esac`,
	"cryptsetup": `
case $2 in
nothing) printf '%s is active.\n  type:    LUKS1\n  cipher:  cipher_null-ecb\n' "$2" ;;
*) printf '/dev/mapper/%s is active and is in use.\n  type:    LUKS2\n  cipher:  aes-xts-plain64\n  keysize: 512 bits\n' "$2" ;;
esac`,
	"findmnt": `
for last; do :; done
case $last in
*/luks) echo "ext4 /dev/mapper/crypta" ;;
*/onlv) echo "xfs /dev/mapper/vg-data" ;;
*/zfs) echo "zfs rpool/igloos/iglu" ;;
*/btrfs) echo "btrfs /dev/mapper/crypta" ;;
*/nfs) echo "nfs4 nas:/export" ;;
*) echo "ext4 /dev/sda3" ;;
esac`,
	// readlink -f /dev/mapper/<name> gives the kernel's name for it.
	"readlink": `
case $2 in
*crypta) echo /dev/dm-0 ;;
*cryptb) echo /dev/dm-1 ;;
*vg-data) echo /dev/dm-2 ;;
*nothing) echo /dev/dm-3 ;;
*) echo "$2" ;;
esac`,
}

type item struct {
	ID, Type, Path, Cipher, Detail, Marker string
	Encrypted                              bool
	KeysLoaded                             bool `json:"keys_loaded"`
}

type report struct {
	Version   int
	Node      string
	CheckedAt string `json:"checked_at"`
	Storages  []item
	Paths     []item
}

// host is a machine the script can look at: the commands above, storage.cfg
// and the kernel's view of its disks.
func host(t *testing.T) (root string, check func(args ...string) report) {
	t.Helper()
	root = t.TempDir()
	file := func(name, text string, mode os.FileMode) {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range fakes {
		file("bin/"+name, "#!/bin/sh\n"+body+"\n", 0o700)
	}
	file("pve/storage.cfg", storageCfg, 0o600)
	file("pve/priv/storage/backups.enc", "{}", 0o600)
	for dev, uuid := range map[string]string{"dm-0": "CRYPT-LUKS2-aa-crypta", "dm-1": "CRYPT-LUKS2-bb-cryptb", "dm-2": "LVM-cc", "dm-3": "CRYPT-LUKS1-dd-nothing"} {
		file("sys/"+dev+"/dm/uuid", uuid+"\n", 0o600)
		file("sys/"+dev+"/dm/name", uuid[strings.LastIndex(uuid, "-")+1:]+"\n", 0o600)
	}
	file("sys/dm-2/slaves/dm-0/x", "", 0o600)
	file("sys/dm-0/slaves/sda4/x", "", 0o600)
	file("sys/sda3/partition", "3\n", 0o600)
	return root, func(args ...string) report {
		t.Helper()
		cmd := exec.Command("/bin/sh", append([]string{"-c", scripts.CheckStorageEncryption, "check-storage-encryption"}, args...)...) //nolint:gosec // the repository's own script
		cmd.Env = []string{"PATH=" + root + "/bin:/usr/bin:/bin", "IGLU_CHECK_PVE=" + root + "/pve", "IGLU_CHECK_SYS=" + root + "/sys",
			"IGLU_CHECK_DRIVES=" + root + "/drives", "PVE_STORAGE=igloos", "PVE_ARCHIVE_STORAGE=backups", "ENCRYPTED_PATHS=" + root + "/srv/luks"}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		var r report
		if err := json.Unmarshal(out, &r); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return r
	}
}

func TestStorageEncryptionCheck(t *testing.T) {
	_, check := host(t)
	for id, want := range map[string]item{
		"igloos":      {Type: "zfspool", Encrypted: true, Cipher: "aes-256-gcm", KeysLoaded: true, Detail: "ZFS dataset rpool/igloos"},
		"plain":       {Type: "zfspool", Detail: "ZFS dataset rpool/plain is not encrypted"},
		"mixed":       {Type: "zfspool", Detail: "datasets under rpool/mixed that are not encrypted: 1"},
		"locked":      {Type: "zfspool", Encrypted: true, Cipher: "aes-256-gcm", Detail: "ZFS dataset rpool/locked"},
		"onluks":      {Type: "zfspool", Encrypted: true, Cipher: "aes-xts-plain64", KeysLoaded: true, Detail: "LUKS device cryptb"},
		"thin":        {Type: "lvmthin", Encrypted: true, Cipher: "aes-xts-plain64", KeysLoaded: true, Detail: "LUKS device crypta"},
		"halfthin":    {Type: "lvmthin", Detail: "/dev/sda3 is not encrypted"},
		"gone":        {Type: "lvmthin", Detail: "the volume group missing is not there; if it is on LUKS, it may still be locked"},
		"nullthin":    {Type: "lvmthin", Detail: "the LUKS device nothing does not encrypt"},
		"local":       {Type: "dir", Detail: "/var/lib/vz is not a folder on this machine"},
		"backups":     {Type: "pbs", Encrypted: true, Cipher: "aes-256-gcm", KeysLoaded: true, Detail: "client-side encryption"},
		"openbackups": {Type: "pbs", Detail: "client-side encryption is off"},
		"share":       {Type: "nfs", Detail: "a storage of type nfs cannot be checked from the node"},
		"nosuch":      {Detail: "Proxmox has no storage of this name"},
	} {
		r := check("--storage", id)
		want.ID = id
		if len(r.Storages) != 1 || r.Storages[0] != want || len(r.Paths) != 0 || r.Node != "pve1" || r.Version != 1 || !strings.HasSuffix(r.CheckedAt, "Z") {
			t.Errorf("%s: %+v\nwant %+v", id, r, want)
		}
	}
	if r := check("--storage", "elsewhere"); len(r.Storages) != 0 {
		t.Errorf("a storage other nodes have: %+v", r.Storages)
	}
}

func TestFolderEncryptionCheck(t *testing.T) {
	root, check := host(t)
	marker := "0123456789abcdef0123456789abcdef"
	var args []string
	for _, d := range []string{"luks", "onlv", "zfs", "btrfs", "nfs", `quote"back\slash`} {
		dir := filepath.Join(root, "srv", d)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--path", dir)
	}
	for name, text := range map[string]string{"luks": marker + "\n", "onlv": "not a marker"} {
		if err := os.WriteFile(filepath.Join(root, "srv", name, ".iglu-volume"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := check(args...)
	want := []item{
		{Encrypted: true, Cipher: "aes-xts-plain64", KeysLoaded: true, Detail: "LUKS device crypta", Marker: marker},
		{Encrypted: true, Cipher: "aes-xts-plain64", KeysLoaded: true, Detail: "LUKS device crypta"}, // through a logical volume
		{Encrypted: true, Cipher: "aes-256-gcm", KeysLoaded: true, Detail: "ZFS dataset rpool/igloos/iglu"},
		{Detail: "a btrfs file system cannot be checked: it may span more disks"},
		{Detail: "a nfs4 file system cannot be checked from this machine"},
		{Detail: "/dev/sda3 is not encrypted"},
	}
	if len(got.Paths) != len(want) || len(got.Storages) != 0 {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		want[i].Path = args[2*i+1]
		if got.Paths[i] != want[i] {
			t.Errorf("got  %+v\nwant %+v", got.Paths[i], want[i])
		}
	}
}

// Without arguments the check covers what the environment names, and a
// node's drive folder when there is one.
func TestEncryptionCheckFromTheEnvironment(t *testing.T) {
	root, check := host(t)
	for _, d := range []string{"drives", "srv/luks"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	r := check()
	if len(r.Storages) != 2 || r.Storages[0].ID != "igloos" || r.Storages[1].ID != "backups" {
		t.Errorf("storages: %+v", r.Storages)
	}
	if len(r.Paths) != 2 || r.Paths[0].Path != root+"/srv/luks" || r.Paths[1].Path != root+"/drives" || r.Paths[1].Encrypted {
		t.Errorf("paths: %+v", r.Paths)
	}
}

func TestEncryptionCheckRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, args := range [][]string{{"--storage"}, {"--storage", "a;b"}, {"--path", "relative"}, {"--what", "x"}} {
		cmd := exec.Command("/bin/sh", append([]string{"-c", scripts.CheckStorageEncryption, "check-storage-encryption"}, args...)...) //nolint:gosec // the repository's own script
		if out, err := cmd.CombinedOutput(); err == nil || cmd.ProcessState.ExitCode() != 2 {
			t.Errorf("%v: exit %d\n%s", args, cmd.ProcessState.ExitCode(), out)
		}
	}
}

// The forced command lets a node's key report on that node alone.
func TestTheForcedCommandNamesTheNode(t *testing.T) {
	dir := t.TempDir()
	raw, err := os.ReadFile("import-scan-ssh.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "import-scan-ssh.sh")
	for name, body := range map[string]string{
		script:                           strings.ReplaceAll(string(raw), "/etc/iglu/admin.env", filepath.Join(dir, "admin.env")),
		filepath.Join(dir, "admin.env"):  "IGLU_DATABASE_URL=x\n",
		filepath.Join(dir, "iglu-admin"): "#!/bin/sh\necho \"$*\"\n",
	} {
		if err := os.WriteFile(name, []byte(body), 0o700); err != nil { //nolint:gosec // programs of the test
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ node, asks, runs string }{
		{"pve1", "storage-check", "storage import-check --node pve1"},
		{"pve1", "storage-check --node pve2", ""},
		{"", "storage-check", ""},
		{"-x", "storage-check", ""},
		{"", "--id base --version 2026.12.1", "template import-scan --id base --version 2026.12.1"},
		{"pve1", "--id base --version 2026.12.1", "template import-scan --id base --version 2026.12.1"},
		{"pve1", "rotate-keys", ""},
	} {
		args := []string{script}
		if c.node != "" {
			args = append(args, c.node)
		}
		cmd := exec.Command("sh", args...) //nolint:gosec // the test's own arguments
		cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "SSH_ORIGINAL_COMMAND=" + c.asks}
		out, err := cmd.Output()
		if got := strings.TrimSpace(string(out)); got != c.runs || (err == nil) != (c.runs != "") {
			t.Errorf("%q asking %q ran %q, %v", c.node, c.asks, got, err)
		}
	}
}
