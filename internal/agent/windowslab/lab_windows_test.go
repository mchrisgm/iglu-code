package windowslab

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/mchrisgm/iglu-code/internal/agent"
	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func inSession(t *testing.T, session uint32, command string) string {
	t.Helper()
	var token windows.Token
	must(t, windows.WTSQueryUserToken(session, &token))
	defer func() { _ = token.Close() }()
	out := filepath.Join(agentapi.WindowsHome, "iglu-test-out.txt")
	_ = os.Remove(out)
	cmd := exec.CommandContext(t.Context(), `C:\Windows\System32\cmd.exe`)
	env, err := token.Environ(false)
	must(t, err)
	cmd.Env, cmd.Dir = env, agentapi.WindowsHome
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(token), CmdLine: `cmd.exe /d /s /c "(` + command + `) > "` + out + `" 2>&1"`, CreationFlags: windows.CREATE_NO_WINDOW}
	runErr := cmd.Run()
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("%s: %v, %v", command, runErr, err)
	}
	return string(raw)
}

func onDisk(t *testing.T, path string) []byte {
	t.Helper()
	out, err := exec.Command("fsutil", "file", "queryextents", path).CombinedOutput()
	t.Logf("%s", out)
	must(t, err)
	m := regexp.MustCompile(`LCN: 0x([0-9a-f]+)`).FindSubmatch(out)
	if m == nil {
		t.Fatal("no extent")
	}
	lcn, err := strconv.ParseInt(string(m[1]), 16, 64)
	must(t, err)
	d, err := os.Open(`\\.\C:`)
	must(t, err)
	defer d.Close()
	b := make([]byte, 4096)
	_, err = d.ReadAt(b, lcn*4096)
	must(t, err)
	return b
}

func TestEFS(t *testing.T) {
	const one, two = "Not-A-Real-Pass-1!", "Not-A-Real-Pass-2!"
	m := agent.System{Program: `C:\Windows\System32\whoami.exe`}
	ctx := context.Background()
	must(t, m.Account(ctx, "iglu", one, false))
	must(t, agent.Private(agentapi.WindowsRun, true))
	personal, creds := agentapi.WindowsRun+`\personal`, agentapi.WindowsRun+`\creds`
	give := func(pass, value string) error {
		began := time.Now()
		err := m.SecretFiles("iglu", pass, map[string]map[string]string{personal: {"KEY": value}, creds: {"npmrc": "//x/:_authToken=" + value, "netrc": ""}})
		t.Logf("SecretFiles took %s: %v", time.Since(began), err)
		return err
	}
	must(t, give(one, "plain-text-one"))
	key := personal + `\KEY`
	if raw, err := os.ReadFile(key); err == nil {
		t.Errorf("SYSTEM reads %q", raw)
	} else {
		t.Logf("SYSTEM: %v", err)
	}
	if b := onDisk(t, key); bytes.Contains(b, []byte("plain-text-one")) {
		t.Error("the text is on the disk")
	} else {
		t.Logf("on the disk: %q", b[:64])
	}
	must(t, give(one, "plain-text-two")) // again with the same password

	must(t, os.MkdirAll(`C:\iglu-test`, 0o755))
	must(t, os.WriteFile(`C:\iglu-test\password`, []byte(one), 0o644))
	var session uint32
	for end := time.Now().Add(3 * time.Minute); ; time.Sleep(time.Second) {
		ids, err := m.Sessions("iglu")
		if err == nil && len(ids) > 0 {
			session = ids[0]
			break
		}
		if time.Now().After(end) {
			t.Fatal(errors.Join(errors.New("no session"), err))
		}
	}
	time.Sleep(15 * time.Second)
	t.Logf("in the session: %q", inSession(t, session, `type `+key+` & type `+creds+`\npmrc & cipher /c `+key))
	t.Logf("changes: %q", inSession(t, session, `echo x> `+personal+`\mine & dir `+personal+` & rmdir /s /q `+creds+` & mkdir `+agentapi.WindowsRun+`\evil`))
	must(t, give(one, "plain-text-three"))
	t.Logf("written while signed in: %q", inSession(t, session, `type `+key))
	must(t, m.Account(ctx, "iglu", two, false))
	if err := give(two, "plain-text-four"); err != nil {
		t.Errorf("after a new password: %v", err)
	}
	t.Logf("the open session after a new password: %q", inSession(t, session, `type `+key))
	out, _ := exec.Command("reg", "query", `HKU\`+sid(t)+`\Software\Microsoft\Windows NT\CurrentVersion\EFS`, "/s").CombinedOutput()
	t.Logf("%s", out)
	if err := give(two, "plain-text-five"); err != nil {
		t.Errorf("after a new password, again: %v", err)
	}
	for i := range 3 {
		pass := fmt.Sprintf("Not-A-Real-Pass-%d!", 10+i)
		must(t, m.Account(ctx, "iglu", pass, false))
		if err := give(pass, "more"); err != nil {
			t.Errorf("password %d: %v", i, err)
		}
	}
	must(t, m.SecretFiles("iglu", "", map[string]map[string]string{personal: {}, creds: nil}))
	if _, err := os.Stat(personal); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("still there: %v", err)
	}
}

func sid(t *testing.T) string {
	s, _, _, err := windows.LookupSID("", "iglu")
	must(t, err)
	return s.String()
}
