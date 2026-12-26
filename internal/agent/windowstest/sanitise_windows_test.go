package windowstest

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// teamTemplate makes the igloo, which somebody has used and is signed in to, a team
// template, and starts an igloo of a colleague from it (spec §12.16). Sysprep has a
// stand-in, because the machine would lose its network with the rest.
func teamTemplate(t *testing.T, i *iglu, c *agentapi.Client, session uint32) {
	t.Helper()
	const (
		drafts = agentapi.WindowsHome + `\Documents\drafts.txt`
		draft  = "the price of the big one is 4711."
		small  = agentapi.WindowsHome + `\Documents\the small one.txt`
		note   = "the price of the small one is 42."
		tool   = agentapi.WindowsHome + `\AppData\Local\Programs\quote\quote.cmd`
		token  = agentapi.WindowsHome + `\AppData\Roaming\Quotes\token.txt`
		said   = "a command for the event log"
	)
	long := filepath.Join(work, strings.Repeat(`a long name for a folder\`, 12), "deep.txt")
	aside := `C:\iglu-test\aside`
	i.mu.Lock()
	mac := i.mac
	i.mu.Unlock()
	req := agentapi.SanitiseRequest{MAC: mac, KeepWork: true, BuildID: "team-quotes-1", EnrolKey: strings.Repeat("team-key", 5), CA: i.ca}
	ctx := t.Context()

	if !t.Run("a team template", func(t *testing.T) {
		old := userSID(t)
		must(t, os.MkdirAll(aside, 0o755))
		must(t, os.WriteFile(filepath.Join(aside, "other.txt"), []byte("not the user's"), 0o644))
		for _, line := range []string{
			`mkdir "` + filepath.Dir(tool) + `" "` + filepath.Dir(token) + `"`,
			`(echo @echo quoted) > "` + tool + `"`,
			`setx PATH "` + filepath.Dir(tool) + `"`, `setx QUOTES_KEY ` + "hush-4711",
			`(echo hush-4711) > "` + token + `" & icacls "` + token + `" /inheritance:r /grant iglu:F`,
			`(echo kept) > "` + work + `\kept.txt" & icacls "` + work + `\kept.txt" /inheritance:r /grant iglu:F`,
			`mklink /J "` + work + `\aside" "` + aside + `"`,
			`schtasks /create /tn quotes /sc daily /tr notepad.exe /f`,
			`powershell.exe -NoProfile -Command "'` + said + `'.Length"`,
		} {
			t.Log(inSession(t, session, line))
		}
		must(t, os.MkdirAll(`\\?\`+filepath.Dir(long), 0o755))
		must(t, os.WriteFile(`\\?\`+long, []byte("deep"), 0o644))
		must(t, os.WriteFile(drafts, bytes.Repeat([]byte(draft), 100_000), 0o644))
		must(t, os.WriteFile(small, []byte(note), 0o644)) // NTFS keeps this one in its list of files
		powershell(t, "Write-VolumeCache C")
		was := places(t, drafts)
		if raw := onDisk(t, was); !bytes.Contains(raw, []byte(draft)) {
			t.Fatal("the draft is not where it was looked for")
		}
		files := onDisk(t, places(t, `C:\$MFT`))
		if !bytes.Contains(files, []byte(note)) || !bytes.Contains(files, utf16le("the small one.txt")) {
			t.Fatal("the small file is not in the list of files")
		}
		if !bytes.Contains(onDisk(t, journal(t, files)), utf16le("the small one.txt")) {
			t.Fatal("the small file is not in the journal")
		}

		run(t, "wevtutil.exe", "cl", "Windows PowerShell") // which leaves the text of the events
		if !slices.Contains(eventLogs(t, said), "Windows PowerShell.evtx") {
			t.Fatal("the command is not in the event log")
		}

		must(t, os.Remove(`C:\Program Files\Iglu\publish\sysprep.ps1`)) // read-only, from the CD
		must(t, os.WriteFile(`C:\Program Files\Iglu\publish\sysprep.ps1`, []byte(`if (Get-LocalUser iglu -ErrorAction SilentlyContinue) { throw 'the user is still there' }
# Sysprep's own step for the event logs, which can fail if one of them met a full disk.
Add-Type -Namespace Iglu -Name Logs -MemberDefinition '[DllImport("wevtapi.dll")] public static extern uint EvtIntSysprepCleanup();'
$is = [Iglu.Logs]::EvtIntSysprepCleanup(); if ($is) { throw "Sysprep cannot clear the event logs: $is" }
$log = (Get-CimInstance Win32_Service -Filter "Name = 'EventLog'").ProcessId
Set-Content C:\iglu-test\sysprep.txt (Get-Process -Id $log).StartTime.ToUniversalTime().ToString('o')`), 0o600))
		filler(t, 3<<30)
		apart(t)
		restarted(t, session, old)
		began := time.Now()
		full := lastFull(t, `C:\iglu-test\sysprep.txt`)
		got, err := c.Sanitise(ctx, req)
		t.Logf("it took %s: %+v", time.Since(began).Round(time.Second), got.Items)
		must(t, err)
		if got.Contents == nil || len(got.Contents.Programs) < 5 || len(got.Contents.Pip) == 0 {
			t.Errorf("it lists %+v", got.Contents)
		} else {
			t.Logf("the list of parts has %d bytes", len(got.Contents.SBOM))
		}
		if raw, err := os.ReadFile(`C:\iglu-test\sysprep.txt`); err != nil {
			t.Error("Sysprep did not run")
		} else if started, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(raw))); err != nil || !started.After(full()) {
			t.Errorf("Sysprep met event logs from %s, and the disk was full until %s: %v", started, full(), err)
		}

		if _, err := os.Stat(agentapi.WindowsHome); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the user's folders: %v", err)
		}
		for _, line := range []string{`Get-LocalUser | Where-Object Name -eq iglu`, `Get-ScheduledTask | Where-Object TaskName -eq quotes`,
			`Get-ChildItem 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList' | Where-Object PSChildName -eq '` + old + `'`,
			`Get-ChildItem C:\Windows\Prefetch, C:\Windows\Temp | Where-Object Name -like '*quote*'`} {
			if got := powershell(t, line); got != "" {
				t.Errorf("%s: %s", line, got)
			}
		}
		if got := powershell(t, `(Get-ChildItem Cert:\LocalMachine\Root | Where-Object Subject -like '*Iglu internal CA*').Count`); got != "1" {
			t.Errorf("Iglu's certificate is there %q times", got)
		}
		if raw, err := os.ReadFile(filepath.Join(aside, "other.txt")); err != nil || string(raw) != "not the user's" {
			t.Errorf("a link's target: %q, %v", raw, err)
		}
		if raw := onDisk(t, was); bytes.Contains(raw, []byte(draft)) {
			t.Error("the disk still has the draft")
		}
		if still := eventLogs(t, said); still != nil {
			t.Errorf("the command is still in %q", still)
		}
		files = onDisk(t, places(t, `C:\$MFT`))
		for name, raw := range map[string][]byte{"list of files": files, "journal": onDisk(t, journal(t, files))} {
			if bytes.Contains(raw, []byte(note)) || bytes.Contains(raw, utf16le("the small one.txt")) {
				t.Errorf("the disk's %s still has the small file or its name", name)
			}
		}
	}) {
		return
	}

	t.Run("an igloo from it", func(t *testing.T) {
		i.mu.Lock()
		i.key, i.jobs = req.EnrolKey, nil // a new igloo has run nothing
		i.mu.Unlock()
		must(t, os.Remove(`C:\iglu-test\filler`))
		run(t, "sc.exe", "stop", "iglu-agent")
		until(t, 30*time.Second, "it does not stop", func() error {
			if got := run(t, "sc.exe", "query", "iglu-agent"); !strings.Contains(got, "STOPPED") {
				return errors.New(got)
			}
			return nil
		})
		// The next igloo has another network card, so the agent finds that its state is not its own.
		must(t, os.WriteFile(filepath.Join(agentapi.WindowsState, "mac"), []byte("02:00:00:00:00:01"), 0o600))
		run(t, "sc.exe", "start", "iglu-agent")
		until(t, time.Minute, "it does not enrol", func() error {
			i.mu.Lock()
			defer i.mu.Unlock()
			if i.enrolled != 2 {
				return fmt.Errorf("%d enrolments", i.enrolled)
			}
			return nil
		})
		c := i.client()
		until(t, time.Minute, "the agent does not answer", func() error { return c.Heartbeat(ctx) })
		_, err := c.SetDesktop(ctx, agentapi.Desktop{Password: userPassword + "3"})
		must(t, err)
		got := i.answers(t, c, '9', "quote", "Get-Content kept.txt", "Set-Content kept.txt mine; Get-Content kept.txt", "$env:QUOTES_KEY.Length", `(Get-ChildItem $env:APPDATA -Recurse -Filter token.txt).Count`,
			"[IO.File]::ReadAllText('"+`\\?\`+long+"')", "git -C app remote", "git -C app log --format=%s", "(Get-Acl app).Owner", `Get-ChildItem $HOME\Documents -Recurse -File`)
		for _, want := range []string{"[quote] quoted", "[Get-Content kept.txt] kept", "mine; Get-Content kept.txt] mine", "Length] 0 ", ".Count] 0 ", "] deep", "[git -C app remote]  (0)", "--format=%s] first (0)"} {
			if !strings.Contains(got, want) {
				t.Errorf("it lacks %q", want)
			}
		}
	})
}

// restarted lets go of the user's part of the registry once their session has ended.
// The agents before this one left it loaded until Windows restarts, which a copy of an
// igloo has just done, and this machine cannot.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/userenv/nf-userenv-unloaduserprofile
func restarted(t *testing.T, session uint32, sid string) {
	t.Helper()
	unload := windows.NewLazySystemDLL("userenv.dll").NewProc("UnloadUserProfile")
	var user, still windows.Token
	must(t, windows.WTSQueryUserToken(session, &user))
	go func() {
		defer func() { _ = user.Close() }()
		for t.Context().Err() == nil {
			time.Sleep(time.Second)
			if windows.WTSQueryUserToken(session, &still) == nil {
				_ = still.Close()
				continue
			}
			hive, err := registry.OpenKey(registry.USERS, sid, registry.READ)
			if err != nil {
				return
			}
			_, _, _ = unload.Call(uintptr(user), uintptr(hive))
		}
	}()
}

// filler takes the disk's free space but for some, without writing to it.
func filler(t *testing.T, leave uint64) {
	t.Helper()
	at, err := windows.UTF16PtrFromString(`C:\`)
	must(t, err)
	var free uint64
	must(t, windows.GetDiskFreeSpaceEx(at, &free, nil, nil))
	if free > leave {
		f, err := os.Create(`C:\iglu-test\filler`)
		must(t, err)
		must(t, errors.Join(f.Truncate(int64(free-leave)), f.Close()))
	}
}

// lastFull notes when the disk is full, until there is a file named by. A log that was open
// then makes Sysprep fail, but only in some of the rounds.
func lastFull(t *testing.T, by string) func() time.Time {
	t.Helper()
	at, err := windows.UTF16PtrFromString(`C:\`)
	must(t, err)
	var last atomic.Pointer[time.Time]
	go func() {
		for ; t.Context().Err() == nil; time.Sleep(20 * time.Millisecond) {
			var free uint64
			if _, err := os.Stat(by); err == nil {
				return
			}
			if now := time.Now(); windows.GetDiskFreeSpaceEx(at, &free, nil, nil) == nil && free < 1<<20 {
				last.Store(&now)
			}
		}
	}()
	return func() time.Time {
		if last.Load() == nil {
			t.Fatal("the disk was never full")
		}
		return *last.Load()
	}
}

// apart puts the biggest folders that no igloo has where nobody looks for programs:
// GitHub's machine has ten times the files of an igloo, and syft opens each.
func apart(t *testing.T) {
	t.Helper()
	aside := `C:\Windows\iglu-aside`
	must(t, os.MkdirAll(aside, 0o700))
	for n, from := range []string{`C:\ghcup`, `C:\hostedtoolcache`, `C:\mingw32`, `C:\mingw64`, `C:\Miniconda`, `C:\msys64`, `C:\npm`, `C:\rtools45`, `C:\Strawberry`, `C:\vcpkg`,
		`C:\Program Files\dotnet`, `C:\Program Files\Microsoft Visual Studio`, `C:\Program Files (x86)\Android`, `C:\Program Files (x86)\Microsoft SDKs`,
		`C:\Program Files (x86)\Microsoft Visual Studio`, `C:\Program Files (x86)\Windows Kits`, `C:\ProgramData\chocolatey`, `C:\ProgramData\Package Cache`} {
		to := filepath.Join(aside, strconv.Itoa(n))
		if err := os.Rename(from, to); err != nil {
			t.Log(err) // the test only takes longer
			if !errors.Is(err, fs.ErrNotExist) {
				t.Log(powershell(t, `C:\handle64.exe -accepteula -nobanner '`+from+`' | Out-String -Width 300`))
				t.Log(powershell(t, `Get-CimInstance Win32_Process | Where-Object CommandLine -match 'Code' | ForEach-Object { "$($_.ProcessId) $($_.CommandLine)" } | Out-String -Width 400`))
				if n > 0 {
					t.Log(powershell(t, `Stop-Process -Force -Name Code -ErrorAction SilentlyContinue; Start-Sleep 3; 'stopped'`))
					t.Log("again: ", os.Rename(from, to))
				}
			}
			continue
		}
		t.Cleanup(func() { must(t, os.Rename(to, from)) })
	}
}

// eventLogs are the files of Windows' event logs that hold the text.
func eventLogs(t *testing.T, text string) (found []string) {
	t.Helper()
	files, err := filepath.Glob(`C:\Windows\System32\winevt\Logs\*`)
	must(t, err)
	if len(files) == 0 {
		t.Fatal("Windows has no event logs")
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		must(t, err)
		if bytes.Contains(raw, utf16le(text)) {
			found = append(found, filepath.Base(f))
		}
	}
	return found
}

// journal is where NTFS keeps what it did last. The third record of its list of files
// has the place, and fsutil may not open the file itself.
// Source: https://learn.microsoft.com/en-us/windows/win32/devnotes/attribute-record-header
func journal(t *testing.T, files []byte) (out []place) {
	t.Helper()
	const cluster, data = 4096, 0x80
	number := func(b []byte) (n int64) { // little-endian, with a sign
		for i := len(b) - 1; i >= 0; i-- {
			n = n<<8 | int64(b[i])
		}
		return n << (64 - 8*len(b)) >> (64 - 8*len(b))
	}
	record := files[2*1024 : 3*1024]
	if string(record[:4]) != "FILE" {
		t.Fatalf("the list of files has other records: %q", record[:4])
	}
	for at := number(record[20:22]); number(record[at:at+4]) != -1; at += number(record[at+4 : at+8]) {
		if number(record[at:at+4]) != data {
			continue
		}
		var from int64
		for run := record[at+number(record[at+32:at+34]):]; run[0] != 0; {
			size, off := int(run[0]&15), int(run[0]>>4)
			from += number(run[1+size : 1+size+off])
			out = append(out, place{from * cluster, number(run[1:1+size]) * cluster})
			run = run[1+size+off:]
		}
	}
	if out == nil {
		t.Fatal("the journal has no place on the disk")
	}
	return out
}
