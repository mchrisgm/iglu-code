package agent

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const quickPassword = "Correct-Horse-7-Battery"

func TestMain(m *testing.M) {
	switch os.Getenv("QUICK") {
	case "wrap": // as runBehind does
		cmd := exec.Command(os.Getenv("QUICK_R"), "--vanilla")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		signal.Notify(make(chan os.Signal, 1), os.Interrupt)
		_ = cmd.Run()
		os.Exit(0)
	case "leak":
		t, _, err := signIn("quick", quickPassword)
		fmt.Println("leak:", t != 0, err)
		if os.Getenv("QUICK_RUN") != "" {
			c := exec.Command(`C:\Windows\System32\cmd.exe`, "/c", "reg add HKCU\\Software\\quick /f")
			c.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(t), CreationFlags: windows.CREATE_NO_WINDOW}
			out, err := c.CombinedOutput()
			fmt.Printf("ran: %s %v\n", out, err)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestQuickR(t *testing.T) {
	r := os.Getenv("QUICK_R")
	self, _ := os.Executable()
	busy := func(on bool) func() {
		stop := make(chan struct{})
		if on {
			for range 2 * runtime.NumCPU() {
				go func() {
					for {
						select {
						case <-stop:
							return
						default:
						}
					}
				}()
			}
		}
		return func() { close(stop) }
	}
	for _, load := range []bool{false, true} {
		for _, v := range []struct {
			name  string
			wrap  bool
			blank bool
		}{{"plain R", false, false}, {"plain R, an empty line first", false, true}, {"behind a wrapper", true, false}, {"behind a wrapper, an empty line first", true, true}} {
			end := busy(load)
			near, far := net.Pipe()
			cmd := &exec.Cmd{Path: r, Env: os.Environ(), SysProcAttr: &syscall.SysProcAttr{CmdLine: `"` + r + `" --vanilla`}}
			if v.wrap {
				cmd.Path, cmd.Env, cmd.SysProcAttr.CmdLine = self, append(os.Environ(), "QUICK=wrap"), `"`+self+`"`
			}
			sizes := make(chan ConsoleSize, 1)
			sizes <- ConsoleSize{Columns: 200, Rows: 50}
			go func() { _, err := inConsole(cmd, far, sizes); _ = far.Close(); t.Log("ended:", err) }()
			came := make(chan string, 1000)
			go func() {
				b := make([]byte, 4096)
				for {
					n, err := near.Read(b)
					if n > 0 {
						came <- string(b[:n])
					}
					if err != nil {
						close(came)
						return
					}
				}
			}()
			wait := func(what string, long time.Duration) (string, bool) {
				var shown string
				after := time.After(long)
				for {
					if strings.Contains(shown, what) {
						return shown, true
					}
					select {
					case s, ok := <-came:
						if !ok {
							return shown, false
						}
						shown += s
					case <-after:
						return shown, false
					}
				}
			}
			say := func(s string) { _, _ = io.WriteString(near, s) }
			if s, ok := wait("to quit R", 60*time.Second); !ok {
				t.Errorf("%s: %q", v.name, s)
				continue
			}
			lost, first := 0, ""
			const times = 40
			for n := range times {
				say("repeat { cat(40+2); Sys.sleep(1) }\r")
				if s, ok := wait("42", 15*time.Second); !ok {
					t.Errorf("%s, %d: no 42: %q", v.name, n, s)
					break
				}
				say("\x03")
				if s, ok := wait(">", 15*time.Second); !ok {
					t.Errorf("%s, %d: no prompt: %q", v.name, n, s)
					break
				}
				if v.blank {
					say("\r")
					wait(">", 5*time.Second)
				}
				say("cat(50+5)\r")
				if s, ok := wait("55", 3*time.Second); !ok {
					lost++
					first = fmt.Sprintf("%q", s)
					say("cat(50+5)\r")
					if s, ok := wait("55", 5*time.Second); !ok {
						t.Errorf("%s, %d: lost twice: %q", v.name, n, s)
					}
				}
			}
			t.Logf("RESULT %s, busy %t: %d of %d lost %s", v.name, load, lost, times, first)
			say("q()\r")
			close(sizes)
			time.Sleep(time.Second)
			_ = near.Close()
			end()
		}
	}
}

func TestQuickHive(t *testing.T) {
	out, err := exec.Command("net", "user", "quick", quickPassword, "/add").CombinedOutput()
	t.Logf("%s %v", out, err)
	sid, _, _, err := windows.LookupSID("", "quick")
	if err != nil {
		t.Fatal(err)
	}
	id := sid.String()
	state := func(when string) bool {
		t.Helper()
		var s []string
		for range 4 {
			_, a := registry.OpenKey(registry.USERS, id, registry.QUERY_VALUE)
			_, b := registry.OpenKey(registry.USERS, id+"_Classes", registry.QUERY_VALUE)
			_ = a
			s = append(s, fmt.Sprintf("%t/%t", a == nil, b == nil))
			time.Sleep(1500 * time.Millisecond)
		}
		t.Logf("HIVE %s: user/classes loaded %v", when, s)
		return !strings.HasPrefix(s[len(s)-1], "false/false")
	}
	loaded := func(when string) bool { // without a handle of our own
		t.Helper()
		var s string
		for range 4 {
			a := exec.Command("reg", "query", `HKU\`+id).Run() == nil
			b := exec.Command("reg", "query", `HKU\`+id+"_Classes").Run() == nil
			s += fmt.Sprintf(" %t/%t", a, b)
			time.Sleep(1500 * time.Millisecond)
		}
		t.Logf("HIVE %s: user/classes loaded%s", when, s)
		return !strings.HasSuffix(s, "false/false")
	}
	_ = state
	who := func() {
		t.Helper()
		out, _ := exec.Command(`C:\iglu-test\handle64.exe`, "-accepteula", "-nobanner", "-a", id).CombinedOutput()
		t.Logf("WHO holds it:\n%s", out)
		out, _ = exec.Command("reg", "query", `HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\`+id).CombinedOutput()
		t.Logf("%s", out)
	}
	self, _ := os.Executable()
	leak := func(env ...string) {
		t.Helper()
		c := exec.Command(self)
		c.Env = append(append(os.Environ(), "QUICK=leak"), env...)
		out, err := c.CombinedOutput()
		t.Logf("%s %v", out, err)
	}

	loaded("before")
	_, end, err := signIn("quick", quickPassword)
	if err != nil {
		t.Fatal(err)
	}
	loaded("signed in")
	end()
	loaded("after our own end")

	leak()
	loaded("after a process that left without unloading")
	who()
	leak("QUICK_RUN=1")
	loaded("after another, which ran something")

	_, end, err = signIn("quick", quickPassword)
	if err != nil {
		t.Fatal(err)
	}
	end()
	if !loaded("after signing in and out ourselves") {
		return
	}
	who()
	for _, hive := range []string{id + "_Classes", id} {
		out, err := exec.Command("reg", "unload", `HKU\`+hive).CombinedOutput()
		t.Logf("reg unload %s: %s %v", hive, out, err)
	}
	if !loaded("after reg unload") {
		return
	}
	for n := range 4 {
		tok, err := token("quick", quickPassword, logonInteractive)
		if err != nil {
			t.Fatal(err)
		}
		k, err := registry.OpenKey(registry.USERS, id, registry.ALL_ACCESS)
		if err != nil {
			t.Log("open", err)
			break
		}
		r, _, err := procUnloadProfile.Call(uintptr(tok), uintptr(k))
		t.Logf("UnloadUserProfile once more: %d %v", r, err)
		_ = tok.Close()
		if !loaded(fmt.Sprintf("after %d more", n+1)) {
			return
		}
	}
	who()
	err = winio.RunWithPrivileges(overAll, func() error {
		for _, hive := range []string{id + "_Classes", id} {
			name, _ := windows.NewNTUnicodeString(`\REGISTRY\USER\` + hive)
			at := windows.OBJECT_ATTRIBUTES{ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE}
			at.Length = uint32(unsafe.Sizeof(at))
			r, _, _ := windows.NewLazySystemDLL("ntdll.dll").NewProc("NtUnloadKey2").Call(uintptr(unsafe.Pointer(&at)), 1)
			t.Logf("NtUnloadKey2 %s: %x", hive, r)
		}
		return nil
	})
	t.Log(err)
	loaded("after NtUnloadKey2")
}
