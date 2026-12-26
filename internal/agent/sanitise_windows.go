package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// publishFiles is what the template brings for its team templates: the last steps of its
// own build, Windows' answers for the first start, and syft.
const publishFiles = agentapi.WindowsPrograms + `\publish`

// CanPublish says whether this igloo's template brings them.
func CanPublish() bool {
	_, err := os.Stat(publishFiles + `\unattend.xml`)
	return err == nil
}

var (
	wtsapi32 = windows.NewLazySystemDLL("wtsapi32.dll")

	procLogoff       = wtsapi32.NewProc("WTSLogoffSession")
	procRegLoadKey   = advapi32.NewProc("RegLoadKeyW")
	procRegUnloadKey = advapi32.NewProc("RegUnLoadKeyW")
)

// overAll are the rights that let the agent reach what a program closed to everybody
// but its user, and open the registry's files.
var overAll = []string{winio.SeBackupPrivilege, winio.SeRestorePrivilege}

// EndUser implements Machine.
func (m *System) EndUser(ctx context.Context, user, home string) error {
	sessions, err := m.Sessions(user)
	if err != nil {
		return err
	}
	for _, id := range sessions {
		if id != noDesktop {
			_, _, _ = procLogoff.Call(0, uintptr(id), 1) // what stays is ended below
		}
	}
	m.mu.Lock()
	err = m.signOut()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if _, err := powershell(ctx, leaveScript, map[string]any{"user": user}); err != nil {
		return fmt.Errorf("the programs of %s: %w", user, err)
	}
	return winio.RunWithPrivileges(overAll, func() error { return opened(home) })
}

// opened gives what is in dir to the administrators, and all rights to them and to the
// user, whoever that is: Remote Desktop Users has nobody else in it. Links are changed
// themselves, not what they lead to.
func opened(dir string) error {
	const rights = "(A;%[1]s;FA;;;SY)(A;%[1]s;FA;;;BA)(A;%[1]s;FA;;;RD)"
	file, err := windows.SecurityDescriptorFromString("O:BAD:" + fmt.Sprintf(rights, ""))
	if err != nil {
		return err
	}
	folder, err := windows.SecurityDescriptorFromString("O:BAD:" + fmt.Sprintf(rights, "OICI"))
	if err != nil {
		return err
	}
	return filepath.WalkDir(`\\?\`+dir, func(name string, d fs.DirEntry, err error) error { // so that names may be long
		if d == nil {
			return err
		}
		at, nameErr := windows.UTF16PtrFromString(name)
		if nameErr != nil {
			return nameErr
		}
		h, openErr := windows.CreateFile(at, windows.WRITE_DAC|windows.WRITE_OWNER, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
			windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if openErr != nil {
			return fmt.Errorf("%s: %w", name, openErr)
		}
		sd := file
		if d.IsDir() {
			sd = folder
		}
		setErr := windows.SetKernelObjectSecurity(h, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION, sd)
		return errors.Join(err, setErr, windows.CloseHandle(h))
	})
}

// RemoveUser implements Machine.
func (*System) RemoveUser(ctx context.Context, user, home, ca string) error {
	err := winio.EnableProcessPrivileges(overAll)
	if err == nil {
		err = keepPath(home)
	}
	if err != nil {
		return fmt.Errorf("the folders of programs of %s: %w", user, err)
	}
	if _, err := powershell(ctx, leaveScript, map[string]any{"user": user, "remove": true, "ca": ca}); err != nil {
		return fmt.Errorf("the account %s stays: %w", user, err)
	}
	return nil
}

// keepPath gives every new account the list of folders that this one's programs are in.
// The rest of a person's part of the registry is not looked at.
func keepPath(home string) error {
	var path string
	var kind uint32
	err := inHive(filepath.Join(home, "NTUSER.DAT"), func(k registry.Key) (err error) {
		if path, kind, err = k.GetStringValue("Path"); errors.Is(err, registry.ErrNotExist) {
			err = nil
		}
		return err
	})
	if err != nil || path == "" {
		return err
	}
	return inHive(filepath.Join(filepath.Dir(home), `Default\NTUSER.DAT`), func(k registry.Key) error {
		if kind == registry.SZ {
			return k.SetStringValue("Path", path)
		}
		return k.SetExpandStringValue("Path", path)
	})
}

// inHive opens the Environment key of an account that nobody is signed in to.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/winreg/nf-winreg-regloadkeyw
func inHive(file string, fn func(k registry.Key) error) (err error) {
	const at = "iglu-hive"
	name, _ := windows.UTF16PtrFromString(at)
	from, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	if r, _, _ := procRegLoadKey.Call(uintptr(registry.USERS), uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(from))); r != 0 {
		return fmt.Errorf("%s: %w", file, windows.Errno(r))
	}
	defer func() {
		if r, _, _ := procRegUnloadKey.Call(uintptr(registry.USERS), uintptr(unsafe.Pointer(name))); r != 0 {
			err = errors.Join(err, fmt.Errorf("%s stays open: %w", file, windows.Errno(r)))
		}
	}()
	k, _, err := registry.CreateKey(registry.USERS, at+`\Environment`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	return errors.Join(fn(k), k.Close())
}

// Contents implements Machine.
func (*System) Contents(ctx context.Context) (*agentapi.Contents, error) {
	// In base64, because the console's own encoding loses letters.
	out, err := powershell(ctx, `$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'
$has = & ([scriptblock]::Create([IO.File]::ReadAllText('`+publishFiles+`\inventory.ps1')))
[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes((ConvertTo-Json -Compress -Depth 5 $has)))`, struct{}{})
	var raw []byte
	if err == nil {
		raw, err = base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	}
	got := &agentapi.Contents{}
	if err == nil {
		err = json.Unmarshal(raw, got)
	}
	if err != nil {
		return nil, fmt.Errorf("what is installed cannot be listed: %w", err)
	}
	if got.SBOM, err = parts(ctx, `C:\`); err != nil { // the owners decide without a scan
		slog.Error("the parts of the programs cannot be listed", "error", err.Error())
	}
	return got, nil
}

// parts has syft list the packages inside the programs in dir, but for Windows itself,
// which Windows Update looks after. syft needs no list from the internet for this,
// where Trivy asks for one as soon as there is a program in Java.
func parts(ctx context.Context, dir string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, publishFiles+`\syft.exe`, "scan", "dir:"+dir, "--quiet", "--output", "cyclonedx-json", //nolint:gosec // the template's own program
		"--override-default-catalogers", "image", "--select-catalogers=-file", // what is installed, without a list of its files
		"--exclude", "./Windows/**", "--exclude", "./System Volume Information/**")
	cmd.Env = append(os.Environ(), "SYFT_CHECK_FOR_APP_UPDATE=false")
	var errOut strings.Builder
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: %s", err, tail([]byte(errOut.String())))
	case len(out) > agentapi.MaxSBOM:
		return nil, fmt.Errorf("the list is %d MB", len(out)>>20)
	}
	return out, nil
}

// Generalise implements Machine.
func (m *System) Generalise(ctx context.Context) error {
	script, err := os.ReadFile(publishFiles + `\sysprep.ps1`)
	if err == nil {
		_, err = powershell(ctx, "trap { [Console]::Error.WriteLine(\"$_\"); exit 1 }\n"+string(script), struct{}{})
	}
	if err != nil {
		return cannotClean{"Windows could not be made ready for new igloos. Restart the igloo, so that updates finish, save it and publish again. " + err.Error()}
	}
	return nil
}

// Overwrite implements Machine. Proxmox copies a virtual machine's disk block by block,
// and an administrator of an igloo made from it could read there what this one held.
// Zeros take no room on the storage.
func (*System) Overwrite(ctx context.Context) error {
	tmp, err := os.MkdirTemp(agentapi.WindowsState, "free-")
	if err == nil {
		err = errors.Join(fill(tmp), os.RemoveAll(tmp))
	}
	if err != nil {
		return fmt.Errorf("the free space: %w", err)
	}
	if _, err := powershell(ctx, `Optimize-Volume -DriveLetter C -ReTrim`, struct{}{}); err != nil {
		slog.Warn("the storage keeps the free space", "error", err.Error())
	}
	return nil
}

func fill(dir string) error {
	name := filepath.Join(dir, "zeros")
	big, err := os.Create(name) //nolint:gosec // G304: in the agent's own folder
	if err != nil {
		return err
	}
	for zeros := make([]byte, 4<<20); len(zeros) > 0; {
		if _, err := big.Write(zeros); err != nil {
			if !errors.Is(err, windows.ERROR_DISK_FULL) {
				return errors.Join(err, big.Close())
			}
			zeros = zeros[:len(zeros)/2]
		}
	}
	if err := errors.Join(big.Sync(), big.Close(), os.Remove(name)); err != nil {
		return err
	}
	// NTFS keeps small files, and the names of all, in its own list of files, and what
	// it did last in a log. So many small files that the list grows go over both. Not
	// while the disk is full: the list would grow into many small gaps, and Windows does
	// not start from a disk where it is in too many pieces.
	before, err := fileList()
	if err != nil {
		return err
	}
	small := make([]byte, 600)
	for i, now := 0, before; i < 100_000 || now == before; i++ {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), small, 0o600); errors.Is(err, windows.ERROR_DISK_FULL) {
			break // the list has taken what there was
		} else if err != nil {
			return err
		}
		if i%1000 == 0 {
			if now, err = fileList(); err != nil {
				return err
			}
		}
	}
	Flush()
	return nil
}

// fileList is how long NTFS's list of the files on drive C: is.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ns-winioctl-ntfs_volume_data_buffer
func fileList() (int64, error) {
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(`\\.\C:`), windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return 0, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var v struct {
		_                  [5]int64
		_                  [4]uint32
		MftValidDataLength int64
		_                  [4]int64
	}
	var n uint32
	err = windows.DeviceIoControl(h, windows.FSCTL_GET_NTFS_VOLUME_DATA, nil, 0, (*byte)(unsafe.Pointer(&v)), uint32(unsafe.Sizeof(v)), &n, nil)
	return v.MftValidDataLength, err
}
