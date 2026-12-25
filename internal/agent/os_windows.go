package agent

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// What os_unix.go has for Linux igloos. A Windows igloo has one user, whose
// profile hands its access rights down to every file made in it, so the agent
// changes no owners; git is told so in the template (safe.directory).

// os.Root refuses links that lead out of it, and Windows has no pipes among its
// files, so these flags have nothing to add.
const (
	noFollow   = 0
	onlyFolder = 0
)

// GitSocket is where the agent answers git-credential-iglu (spec §10), in a
// folder that only the igloo's user may use.
const GitSocket = agentapi.WindowsRun + `\git.sock`

func ownerOf(fs.FileInfo) (uid, gid int, ok bool) { return 0, 0, true }

// ownedByAgent leaves it to the file's content: every file in the profile is
// the user's to change, and what changed is put back.
func ownedByAgent(fs.FileInfo) bool { return true }

func changedAt(info fs.FileInfo) time.Time { return info.ModTime() }

func lchown(*os.Root, string, int, int) error { return nil }

func lchownPath(string, int, int) error { return nil }

func chown(*os.File, int, int) error { return nil }

// shortName is the form of the second name that Windows gives a file: .git is
// GIT~1 as well.
var shortName = regexp.MustCompile(`^[^.]{1,6}~[0-9]+(\.[^.]{0,3})?$`).MatchString

// editorUser is VS Code's own User folder, for code-server's in a Linux igloo.
// Source: https://code.visualstudio.com/docs/configure/settings#_settings-file-locations
const editorUser = "AppData/Roaming/Code/User"

// onDisk is where a path that Iglu names is. Iglu names a Linux igloo's, whose
// home folder has its counterpart in Windows; the rest is under root.
func onDisk(root, name string) string {
	if name == devHome {
		return agentapi.WindowsHome
	}
	if rel, ok := inHome(name); ok {
		return filepath.Join(agentapi.WindowsHome, filepath.FromSlash(rel))
	}
	return filepath.Join(root, name)
}

func deviceOf(string) (uint64, bool) { return 0, false }

func diskSpace(root string) (total, used uint64) {
	name, err := windows.UTF16PtrFromString(root)
	var free uint64
	if err != nil || windows.GetDiskFreeSpaceEx(name, nil, &total, &free) != nil {
		return 0, 0
	}
	return total, total - free
}

func allocated(info fs.FileInfo) uint64 { return uint64(info.Size()) } //nolint:gosec // sizes are never negative

// immutable makes a file read-only, which tools and editors keep to. Its user can
// take that away, as Windows has nothing here that only the agent could.
func immutable(f *os.File, on bool) error {
	if on {
		return f.Chmod(0o444)
	}
	return f.Chmod(0o644)
}

func onTmpfs(dir string) error { return fmt.Errorf("%s: %w", dir, errors.ErrUnsupported) }

// System is Windows as the agent's service, which runs as LocalSystem, sees it.
type System struct {
	// Program is the agent itself, which a session runs with "announce".
	Program string
	// Units is the folder that remembers the units (units_windows.go).
	Units string

	mu    sync.Mutex
	own   windows.Token // the user's sign-in without a desktop; 0 before SignIn
	leave func()        // ends it
}

var (
	//go:embed windows/account.ps1
	accountScript string
	//go:embed windows/updates.ps1
	updatesScript string
	//go:embed windows/grow.ps1
	growScript string
	//go:embed windows/leave.ps1
	leaveScript string
)

// powershell runs one of the scripts above with in as JSON on its input, so no
// value is on a command line.
func powershell(ctx context.Context, script string, in any) ([]byte, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	units := utf16.Encode([]rune(script))
	b := make([]byte, 0, 2*len(units))
	for _, u := range units {
		b = append(b, byte(u), byte(u>>8)) //nolint:gosec // G115: UTF-16 in little-endian bytes
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(dir, `WindowsPowerShell\v1.0\powershell.exe`), //nolint:gosec // Windows' own program with the agent's script
		"-NoLogo", "-NoProfile", "-NonInteractive", "-OutputFormat", "Text", "-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	var out, errOut strings.Builder
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(string(raw)), &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, tail([]byte(errOut.String())))
	}
	return []byte(out.String()), nil
}

// Welcomed says whether Windows' first start is over. Until then Windows 11 has an account
// of its own signed in to the screen, and lets nobody else sign in without a question.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/oobenotification/nf-oobenotification-oobecomplete
func Welcomed() bool {
	if os.Getenv("IGLU_GATE") == "api" || gate == "api" {
		var done uint32
		known, _, err := kernel32.NewProc("OOBEComplete").Call(uintptr(unsafe.Pointer(&done)))
		slog.Info("the first start", "known", known, "done", done, "error", err)
		return known == 0 || done != 0
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\Setup`, registry.QUERY_VALUE)
	if err != nil {
		slog.Info("the first start", "error", err)
		return true
	}
	defer k.Close()
	n, _, err := k.GetIntegerValue("OOBEInProgress")
	slog.Info("the first start", "in progress", n, "error", err)
	return n == 0
}

var gate string

// GrowDisk gives drive C: the room that Iglu added to the igloo's disk while it
// was off. Linux igloos have cloud-init do this at each start.
func GrowDisk(ctx context.Context) {
	if _, err := powershell(ctx, growScript, nil); err != nil {
		slog.Warn("drive C: could not grow", "error", err.Error())
	}
}

// Account implements Machine. The user's folders are made with the account:
// Windows makes them at the first sign-in, and Iglu clones before that.
func (*System) Account(ctx context.Context, user, password string, admin bool) error {
	if _, err := powershell(ctx, accountScript, map[string]any{"user": user, "password": password, "admin": admin}); err != nil {
		return fmt.Errorf("the account %s: %w", user, err)
	}
	if password == "" {
		return nil
	}
	if err := makeProfile(user); err != nil {
		return err
	}
	return moveIn(filepath.Join(agentapi.WindowsState, keptHome), agentapi.WindowsHome)
}

var (
	advapi32 = windows.NewLazySystemDLL("advapi32.dll")
	userenv  = windows.NewLazySystemDLL("userenv.dll")
	mpr      = windows.NewLazySystemDLL("mpr.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")

	procLogonUser        = advapi32.NewProc("LogonUserW")
	procEncryptFile      = advapi32.NewProc("EncryptFileW")
	procLoadProfile      = userenv.NewProc("LoadUserProfileW")
	procUnloadProfile    = userenv.NewProc("UnloadUserProfile")
	procRegCreateKeyEx   = advapi32.NewProc("RegCreateKeyExW")
	procCreateProfile    = userenv.NewProc("CreateProfile")
	procAddConnection    = mpr.NewProc("WNetAddConnection2W")
	procCancelConnection = mpr.NewProc("WNetCancelConnection2W")
	procGetConnection    = mpr.NewProc("WNetGetConnectionW")
	procSendMessage      = user32.NewProc("SendMessageTimeoutW")
)

// makeProfile makes the user's folders unless they are there.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/userenv/nf-userenv-createprofile
func makeProfile(user string) error {
	sid, _, _, err := windows.LookupSID("", user)
	if err != nil {
		return err
	}
	id, _ := windows.UTF16PtrFromString(sid.String())
	name, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return err
	}
	at := make([]uint16, windows.MAX_PATH)
	r, _, _ := procCreateProfile.Call(uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&at[0])), uintptr(len(at)))
	if hr := windows.Errno(r & 0xffff); r != 0 && hr != windows.ERROR_ALREADY_EXISTS {
		return fmt.Errorf("the folders of %s: %w", user, hr)
	}
	return os.MkdirAll(filepath.Join(agentapi.WindowsHome, "work"), 0o755) //nolint:gosec // the user's own folder
}

// Update implements Machine.
func (*System) Update(ctx context.Context) (agentapi.Patched, error) {
	ctx, cancel := context.WithTimeout(ctx, agentapi.PatchTimeout-30*time.Second)
	defer cancel()
	out, err := powershell(ctx, updatesScript, struct{}{})
	if ctx.Err() != nil {
		return agentapi.Patched{}, errors.New("Windows is still installing updates; they go on by themselves")
	}
	var got agentapi.Patched
	if err == nil {
		err = json.Unmarshal(out, &got)
	}
	return got, err
}

// WinHTTP implements Machine.
// Source: https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/netsh-winhttp
func (*System) WinHTTP(ctx context.Context, proxy, bypass string) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	args := []string{"winhttp", "reset", "proxy"}
	if proxy != "" {
		args = []string{"winhttp", "set", "proxy", "proxy-server=" + proxy, "bypass-list=" + bypass}
	}
	if out, err := exec.CommandContext(ctx, filepath.Join(dir, "netsh.exe"), args...).CombinedOutput(); err != nil { //nolint:gosec // fixed words and checked proxy settings
		return fmt.Errorf("netsh winhttp: %w: %s", err, tail(out))
	}
	return nil
}

// SetValues implements Machine.
func (*System) SetValues(key string, values map[string]any) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, key, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf(`HKLM\%s: %w`, key, err)
	}
	defer func() { _ = k.Close() }()
	return setValues(k, values)
}

func setValues(k registry.Key, values map[string]any) error {
	var errs []error
	for name, v := range values {
		var err error
		switch v := v.(type) {
		case nil:
			if err = k.DeleteValue(name); errors.Is(err, registry.ErrNotExist) {
				err = nil
			}
		case uint32:
			err = k.SetDWordValue(name, v)
		case string:
			err = k.SetStringValue(name, v)
		default:
			err = fmt.Errorf("a %T is no registry value", v)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// Value implements Machine.
func (*System) Value(key, name string) (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = k.Close() }()
	v, kind, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err == nil && kind == registry.EXPAND_SZ {
		v, err = registry.ExpandString(v)
	}
	return v, err
}

// Subkeys implements Machine.
func (*System) Subkeys(key string) ([]string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = k.Close() }()
	return k.ReadSubKeyNames(-1)
}

// DeleteKey implements Machine.
func (*System) DeleteKey(key string) error {
	err := registry.DeleteKey(registry.LOCAL_MACHINE, key)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

// ownKey is where the agent remembers which roots it added.
const ownKey = `SOFTWARE\Iglu`

// roots opens the machine's trusted roots.
func roots() (windows.Handle, error) {
	name, _ := windows.UTF16PtrFromString("ROOT")
	return windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM, 0, 0, windows.CERT_SYSTEM_STORE_LOCAL_MACHINE, uintptr(unsafe.Pointer(name)))
}

// eachRoot calls fn with every certificate in the store.
func eachRoot(store windows.Handle, fn func(c *windows.CertContext, der []byte) error) error {
	var c *windows.CertContext
	for {
		next, err := windows.CertEnumCertificatesInStore(store, c) // frees c
		if next == nil {
			if errors.Is(err, windows.Errno(windows.CRYPT_E_NOT_FOUND)) {
				err = nil
			}
			return err
		}
		c = next
		if err := fn(c, slices.Clone(unsafe.Slice(c.EncodedCert, c.Length))); err != nil {
			_ = windows.CertFreeCertificateContext(c)
			return err
		}
	}
}

// Trust implements Machine.
func (m *System) Trust(ders [][]byte) error {
	want := map[string][]byte{}
	for _, der := range ders {
		want[agentapi.Fingerprint(der)] = der
	}
	before, err := m.Value(ownKey, "TrustedRoots")
	if err != nil {
		return err
	}
	mine := strings.Fields(before)
	// First what it is about to add, so that nothing is forgotten if this ends midway.
	sums := slices.Collect(func(yield func(string) bool) {
		for sum := range want {
			if !yield(sum) {
				return
			}
		}
	})
	slices.Sort(sums)
	if err := m.SetValues(ownKey, map[string]any{"TrustedRoots": strings.Join(append(slices.Clone(mine), sums...), " ")}); err != nil {
		return err
	}
	store, err := roots()
	if err != nil {
		return err
	}
	defer func() { _ = windows.CertCloseStore(store, 0) }()
	for _, der := range want {
		c, err := windows.CertCreateCertificateContext(windows.X509_ASN_ENCODING, &der[0], uint32(len(der))) //nolint:gosec // a certificate of a few KB
		if err != nil {
			return err
		}
		err = windows.CertAddCertificateContextToStore(store, c, windows.CERT_STORE_ADD_REPLACE_EXISTING, nil)
		_ = windows.CertFreeCertificateContext(c)
		if err != nil {
			return err
		}
	}
	var gone []*windows.CertContext
	err = eachRoot(store, func(c *windows.CertContext, der []byte) error {
		if sum := agentapi.Fingerprint(der); slices.Contains(mine, sum) && want[sum] == nil {
			gone = append(gone, windows.CertDuplicateCertificateContext(c))
		}
		return nil
	})
	for _, c := range gone {
		err = errors.Join(err, windows.CertDeleteCertificateFromStore(c)) // frees c
	}
	if err != nil {
		return err
	}
	return m.SetValues(ownKey, map[string]any{"TrustedRoots": strings.Join(sums, " ")})
}

// Roots implements Machine.
func (*System) Roots() ([]byte, error) {
	store, err := roots()
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CertCloseStore(store, 0) }()
	var all []string
	err = eachRoot(store, func(_ *windows.CertContext, der []byte) error {
		all = append(all, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
		return nil
	})
	slices.Sort(all)
	return []byte(strings.Join(all, "")), err
}

// Sessions implements Machine.
func (m *System) Sessions(user string) ([]uint32, error) {
	sid, _, _, err := windows.LookupSID("", user)
	if errors.Is(err, windows.ERROR_NONE_MAPPED) {
		return nil, nil // no account yet
	}
	if err != nil {
		return nil, err
	}
	var first *windows.WTS_SESSION_INFO
	var n uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &first, &n); err != nil {
		return nil, err
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(first)))
	var out []uint32
	if t, err := m.tokenOf(noDesktop); err == nil {
		out = append(out, noDesktop)
		_ = t.Close()
	}
	for _, s := range unsafe.Slice(first, n) {
		if s.State != windows.WTSActive && s.State != windows.WTSDisconnected {
			continue
		}
		var t windows.Token
		if windows.WTSQueryUserToken(s.SessionID, &t) != nil {
			continue // nobody is signed in there
		}
		who, err := t.GetTokenUser()
		_ = t.Close()
		if err == nil && who.User.Sid.Equals(sid) {
			out = append(out, s.SessionID)
		}
	}
	return out, nil
}

// given names the variables Iglu gave a session, among them.
const given = "IGLU_VARIABLES"

// SetVars implements Machine. They go into the Volatile Environment of the user's
// part of the registry, which Windows keeps in memory only and empties when the
// user signs out.
func (m *System) SetVars(session uint32, vars map[string]string) error {
	t, err := m.tokenOf(session)
	if err != nil {
		return err
	}
	defer func() { _ = t.Close() }()
	who, err := t.GetTokenUser()
	if err != nil {
		return err
	}
	k, err := volatileKey(who.User.Sid.String() + `\Volatile Environment`)
	if err != nil {
		return err
	}
	defer func() { _ = k.Close() }()
	old, _, err := k.GetStringValue(given)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	values, names := map[string]any{}, []string{}
	for _, name := range strings.Fields(old) {
		values[name] = nil
	}
	for name, v := range vars {
		values[name] = v
		names = append(names, name)
	}
	slices.Sort(names)
	values[given] = strings.Join(names, " ")
	if err := setValues(k, values); err != nil || session == noDesktop { // where each program reads them when it starts
		return err
	}
	return m.announce(t)
}

// volatileKey opens a key of HKEY_USERS that is never written to the disk, and
// refuses one that would be.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/winreg/nf-winreg-regcreatekeyexw
func volatileKey(path string) (registry.Key, error) {
	const (
		optionVolatile = 1
		openedExisting = 2
	)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var h windows.Handle
	var how uint32
	r, _, _ := procRegCreateKeyEx.Call(uintptr(registry.USERS), uintptr(unsafe.Pointer(name)), 0, 0, optionVolatile,
		registry.QUERY_VALUE|registry.SET_VALUE|registry.CREATE_SUB_KEY, 0, uintptr(unsafe.Pointer(&h)), uintptr(unsafe.Pointer(&how)))
	if r != 0 {
		return 0, fmt.Errorf(`HKU\%s: %w`, path, windows.Errno(r))
	}
	k := registry.Key(h)
	if how != openedExisting {
		return k, nil
	}
	// A lasting key cannot be made in a volatile one, which tells them apart.
	probe, _, err := registry.CreateKey(k, "iglu-probe", registry.QUERY_VALUE)
	if err == nil {
		_ = probe.Close()
		_ = registry.DeleteKey(k, "iglu-probe")
		_ = k.Close()
		return 0, fmt.Errorf(`HKU\%s would be written to the disk`, path)
	}
	return k, nil
}

// announce has the session's programs read their variables again. Only a program
// on the user's own desktop can say so to the others there, so the agent starts
// itself on it; it is given nothing.
func (m *System) announce(t windows.Token) error {
	program, err := windows.UTF16PtrFromString(m.Program)
	if err != nil {
		return err
	}
	line, err := windows.UTF16PtrFromString(syscall.EscapeArg(m.Program) + " announce")
	if err != nil {
		return err
	}
	desktop, _ := windows.UTF16PtrFromString(`winsta0\default`)
	si := windows.StartupInfo{Desktop: desktop}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcessAsUser(t, program, line, nil, nil, false, windows.CREATE_NO_WINDOW, nil, nil, &si, &pi); err != nil {
		return fmt.Errorf("the session was not told of its variables: %w", err)
	}
	return errors.Join(windows.CloseHandle(pi.Thread), windows.CloseHandle(pi.Process))
}

// Announce tells the programs on this desktop that the variables changed.
// Source: https://learn.microsoft.com/en-us/windows/win32/winmsg/wm-settingchange
func Announce() {
	const (
		broadcast     = 0xffff
		settingChange = 0x001a
		abortIfHung   = 0x0002
	)
	name, _ := windows.UTF16PtrFromString("Environment")
	_, _, _ = procSendMessage.Call(broadcast, settingChange, 0, uintptr(unsafe.Pointer(name)), abortIfHung, 5000, 0)
}

// asUser runs fn as the user of the session: drive letters belong to one sign-in.
func (m *System) asUser(session uint32, fn func() error) error {
	t, err := m.tokenOf(session)
	if err != nil {
		return err
	}
	defer func() { _ = t.Close() }()
	return as(t, fn)
}

// as runs fn as the user that t stands for.
func as(t windows.Token, fn func() error) error {
	var self windows.Token
	if err := windows.DuplicateTokenEx(t, windows.TOKEN_QUERY|windows.TOKEN_IMPERSONATE, nil, windows.SecurityImpersonation, windows.TokenImpersonation, &self); err != nil {
		return err
	}
	defer func() { _ = self.Close() }()
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends with this goroutine, whatever RevertToSelf did
		if err := windows.SetThreadToken(nil, self); err != nil {
			done <- err
			return
		}
		err := fn()
		done <- errors.Join(err, windows.RevertToSelf())
	}()
	return <-done
}

// SecretFiles implements Machine. Windows has no folder in memory, so its own
// Encrypting File System keeps the files: Windows makes the key and locks it with
// the user's password, which is not on the disk. A new password can lock an old key
// away for good, so it comes with a new key and the files are always written anew.
//
// shortcut: an old key stays in the user's folder, with its certificate about 3 KB
// for each start. Remove them when somebody minds.
func (*System) SecretFiles(user, password string, newKey bool, dirs map[string]map[string]string) error {
	sid, _, _, err := windows.LookupSID("", user)
	if err != nil {
		return err
	}
	var t windows.Token
	for dir, files := range dirs {
		if t == 0 && len(files) > 0 {
			var end func()
			if t, end, err = signIn(user, password); err != nil {
				return err
			}
			defer end()
			if newKey {
				if err := encryptionKey(t); err != nil {
					return err
				}
			}
		}
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		if len(files) == 0 {
			continue
		}
		if err := folder(dir, ownACL+"(A;OICI;0x1301bf;;;"+sid.String()+")"); err != nil { // the user may change what is in it
			return err
		}
		if err := as(t, func() error { return encrypted(dir, files) }); err != nil {
			return errors.Join(err, os.RemoveAll(dir))
		}
	}
	return nil
}

// encryptionKey makes the user a new key for encrypted files.
func encryptionKey(t windows.Token) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(dir, "cipher.exe"), "/k") //nolint:gosec,noctx // Windows' own program, which takes 0.1 s
	if cmd.Env, err = t.Environ(false); err != nil {
		return err
	}
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(t), HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("a new key for encrypted files: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// encrypted fills a folder with files that only whoever calls it can read.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-encryptfilew
func encrypted(dir string, files map[string]string) error {
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	if r, _, err := procEncryptFile.Call(uintptr(unsafe.Pointer(name))); r == 0 {
		return fmt.Errorf("Windows does not encrypt %s: %w", dir, err)
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // a checked name in the agent's folder
		if err != nil {
			return err
		}
		// Before anything is in it: a file in an encrypted folder is encrypted from the start.
		var info windows.ByHandleFileInformation
		if err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err == nil && info.FileAttributes&windows.FILE_ATTRIBUTE_ENCRYPTED == 0 {
			err = fmt.Errorf("%s would be readable on the disk", path)
		}
		if err == nil {
			_, err = f.WriteString(content)
		}
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return nil
}

// signIn signs the user in as at the machine itself, with their part of the
// registry, which their keys need. end signs them out.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/userenv/nf-userenv-loaduserprofilew
func signIn(user, password string) (t windows.Token, end func(), err error) {
	const noUI = 1
	if t, err = token(user, password, logonInteractive); err != nil {
		return 0, nil, err
	}
	name, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return 0, nil, errors.Join(err, t.Close())
	}
	info := profileInfo{flags: noUI, user: name}
	info.size = uint32(unsafe.Sizeof(info))
	if r, _, err := procLoadProfile.Call(uintptr(t), uintptr(unsafe.Pointer(&info))); r == 0 {
		return 0, nil, errors.Join(fmt.Errorf("the profile of %s: %w", user, err), t.Close())
	}
	return t, func() {
		_, _, _ = procUnloadProfile.Call(uintptr(t), uintptr(info.profile))
		_ = t.Close()
	}, nil
}

// profileInfo is PROFILEINFOW.
type profileInfo struct {
	size, flags                                 uint32
	user, profilePath, defaultPath, server, pol *uint16
	profile                                     windows.Handle
}

// netResource is NETRESOURCEW.
type netResource struct {
	scope, kind, displayType, usage uint32
	local, remote, comment, by      *uint16
}

// Map implements Machine.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/winnetwk/nf-winnetwk-wnetaddconnection2w
func (m *System) Map(session uint32, d Drive) error {
	const (
		disk           = 1
		temporary      = 0x4 // Windows does not write it down
		requirePrivacy = 0x8000
	)
	return m.asUser(session, func() error {
		switch now := connected(d.Letter); {
		case strings.EqualFold(now, d.Share):
			return nil
		case now != "":
			if err := cancel(d.Letter); err != nil {
				return err
			}
		}
		local, err := windows.UTF16PtrFromString(d.Letter)
		if err != nil {
			return err
		}
		remote, err := windows.UTF16PtrFromString(d.Share)
		if err != nil {
			return err
		}
		user, err := windows.UTF16PtrFromString(d.User)
		if err != nil {
			return errors.New("the user name cannot be used")
		}
		password, err := windows.UTF16PtrFromString(d.Password)
		if err != nil {
			return errors.New("the password cannot be used")
		}
		flags := uintptr(temporary)
		if d.Encrypt {
			flags |= requirePrivacy
		}
		r, _, _ := procAddConnection.Call(uintptr(unsafe.Pointer(&netResource{kind: disk, local: local, remote: remote})),
			uintptr(unsafe.Pointer(password)), uintptr(unsafe.Pointer(user)), flags)
		if r != 0 {
			return fmt.Errorf("%s: %w", d.Share, windows.Errno(r))
		}
		return nil
	})
}

// Unmap implements Machine.
func (m *System) Unmap(session uint32, letter string) error {
	return m.asUser(session, func() error {
		if connected(letter) == "" {
			return nil
		}
		return cancel(letter)
	})
}

// connected is the share a letter stands for, or "".
func connected(letter string) string {
	name, err := windows.UTF16PtrFromString(letter)
	if err != nil {
		return ""
	}
	out := make([]uint16, 1024)
	n := uint32(len(out)) //nolint:gosec // G115: 1024
	if r, _, _ := procGetConnection.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&out[0])), uintptr(unsafe.Pointer(&n))); r != 0 {
		return ""
	}
	return windows.UTF16ToString(out)
}

// cancel ends a connection even when files on it are open: the access has ended.
func cancel(letter string) error {
	name, err := windows.UTF16PtrFromString(letter)
	if err != nil {
		return err
	}
	if r, _, _ := procCancelConnection.Call(uintptr(unsafe.Pointer(name)), 0, 1); r != 0 {
		return fmt.Errorf("%s: %w", letter, windows.Errno(r))
	}
	return nil
}

// How the user is signed in without a desktop.
const (
	logonInteractive = 2 // with the keys that their password opens
	logonNetwork     = 3 // needs no right that a policy may have taken away, and opens nothing of theirs
)

// token signs the user in without a desktop, for what the agent does as them.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-logonuserw
func token(user, password string, kind uintptr) (windows.Token, error) {
	const providerDefault = 0
	name, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return 0, err
	}
	here, _ := windows.UTF16PtrFromString(".")
	secret, err := windows.UTF16PtrFromString(password)
	if err != nil {
		return 0, err
	}
	var t, primary windows.Token
	if r, _, err := procLogonUser.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(here)), uintptr(unsafe.Pointer(secret)), kind, providerDefault, uintptr(unsafe.Pointer(&t))); r == 0 {
		return 0, fmt.Errorf("%s could not be signed in: %w", user, err)
	}
	defer func() { _ = t.Close() }()
	err = windows.DuplicateTokenEx(t, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &primary)
	return primary, err
}

// WindowsGit runs git, and the test of a data source, as the igloo's user.
func WindowsGit(w *Windows) Git {
	work := filepath.Join(w.Home, "work")
	return Git{WorkDir: work, Owner: func() (int, int, error) { return 0, 0, nil }, Run: func(ctx context.Context, argv, env []string, watch io.Writer) ([]byte, error) {
		password := w.Password()
		if password == "" {
			return nil, errors.New("the user has no password from Iglu yet")
		}
		t, err := token(agentapi.DesktopUser, password, logonNetwork)
		if err != nil {
			return nil, err
		}
		defer func() { _ = t.Close() }()
		own, err := t.Environ(false)
		if err != nil {
			return nil, err
		}
		program := `C:\` + windowsBash
		if argv[0] != "sh" { // which Git keeps to itself
			program, err = exec.LookPath(argv[0])
		}
		if err != nil {
			return nil, err
		}
		cmd := exec.CommandContext(ctx, program, argv[1:]...) //nolint:gosec // argv is built by the agent from a checked request
		cmd.Dir = work
		// The profile is not loaded for this kind of sign-in, so its places are named.
		cmd.Env = append(own, "USERPROFILE="+w.Home, "HOMEDRIVE="+filepath.VolumeName(w.Home), "HOMEPATH="+strings.TrimPrefix(w.Home, filepath.VolumeName(w.Home)),
			"APPDATA="+filepath.Join(w.Home, `AppData\Roaming`), "LOCALAPPDATA="+filepath.Join(w.Home, `AppData\Local`),
			"TEMP="+filepath.Join(w.Home, `AppData\Local\Temp`), "TMP="+filepath.Join(w.Home, `AppData\Local\Temp`))
		for _, kv := range env {
			if !strings.HasPrefix(kv, "PATH=") { // of a Linux igloo
				cmd.Env = append(cmd.Env, kv)
			}
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(t), HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		var out strings.Builder
		both := io.Writer(&out)
		if watch != nil {
			both = io.MultiWriter(&out, watch)
		}
		cmd.Stdout, cmd.Stderr = both, both // one writer for both, as in DefaultGit
		cmd.WaitDelay = 2 * time.Second     // a program it left running keeps the output open; that is not waited for
		if err = cmd.Run(); errors.Is(err, exec.ErrWaitDelay) {
			err = nil
		}
		return []byte(out.String()), err
	}}
}

// The machine itself and its administrators have everything in the agent's
// folders. Windows would let every user add files to a folder in ProgramData.
const ownACL = "D:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

// Private makes dir for the agent alone. With sockets, the user's programs may
// use what is in it, but not change what is there: they are in Remote Desktop
// Users, whose one member is the user.
func Private(dir string, sockets bool) error {
	if sockets {
		return folder(dir, ownACL+"(A;;GRGX;;;RD)(A;OIIO;GRGWGX;;;RD)")
	}
	return folder(dir, ownACL)
}

// Readable makes dir for the agent, which everybody may read.
func Readable(dir string) error { return folder(dir, ownACL+"(A;OICI;GRGX;;;BU)") }

// Spool makes dir for what the user's programs leave for the agent: whoever may sign
// in to the desktop, which is the user alone, may write files there.
func Spool(dir string) error { return folder(dir, ownACL+"(A;OICI;GRGWGX;;;RD)") }

func folder(dir, sddl string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// Flush writes what Windows still holds of the system disk to it.
func Flush() {
	name, _ := windows.UTF16PtrFromString(`\\.\C:`)
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return
	}
	_ = windows.FlushFileBuffers(h)
	_ = windows.CloseHandle(h)
}
