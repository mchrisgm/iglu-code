package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// noDesktop is the session of what runs as the user without a desktop, such as
// the terminal in the browser. Windows has its services in number 0, so no
// desktop ever has it.
const noDesktop = 0

// tokenOf stands for the user in a session. The caller closes it.
func (m *System) tokenOf(session uint32) (t windows.Token, err error) {
	if session != noDesktop {
		err = windows.WTSQueryUserToken(session, &t)
		return t, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.own == 0 {
		return 0, errors.New("the user is not signed in without a desktop")
	}
	err = windows.DuplicateTokenEx(m.own, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &t)
	return t, err
}

// SignIn implements Machine. An administrator gets their full rights, as over
// SSH: there is no desktop to ask them on.
func (m *System) SignIn(user, password string, admin bool) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.own == 0 {
		m.own = m.kept()
	}
	if m.own != 0 {
		if m.own.IsElevated() == admin {
			return false, nil
		}
		units, _ := filepath.Glob(m.unitFile("*"))
		for _, name := range units {
			if err := m.StopUnit(strings.TrimSuffix(filepath.Base(name), ".json")); err != nil {
				return false, err
			}
		}
		_ = m.own.Close()
		m.own = 0
	}
	t, _, err := signIn(user, password) // never signed out: it ends with the igloo
	if err != nil {
		return false, err
	}
	const limited = 3
	var kind, n uint32
	if err := windows.GetTokenInformation(t, windows.TokenElevationType, (*byte)(unsafe.Pointer(&kind)), uint32(unsafe.Sizeof(kind)), &n); err != nil {
		return false, err
	}
	if kind == limited {
		if t, err = t.GetLinkedToken(); err != nil {
			return false, err
		}
	}
	m.own = t
	return true, nil
}

// kept is the sign-in that a unit of the agent before this one still has.
func (m *System) kept() windows.Token {
	files, _ := filepath.Glob(m.unitFile("*"))
	for _, name := range files {
		at, h := readUnit(name)
		if h == 0 {
			continue
		}
		var t windows.Handle
		err := windows.DuplicateHandle(h, windows.Handle(at.Token), windows.CurrentProcess(), &t, 0, false, windows.DUPLICATE_SAME_ACCESS)
		_ = windows.CloseHandle(h)
		if err == nil {
			return windows.Token(t)
		}
	}
	return 0
}

// unitState finds the agent that looks after a unit again, with its number of the
// user's sign-in.
type unitState struct {
	PID   uint32  `json:"pid"`
	Began int64   `json:"began"` // as another process may get the number later
	Token uintptr `json:"token"`
}

// readUnit opens the process that looks after a unit, 0 when it has ended.
func readUnit(name string) (st unitState, h windows.Handle) {
	raw, err := os.ReadFile(name) //nolint:gosec // the agent's own folder
	if err != nil || json.Unmarshal(raw, &st) != nil {
		return st, 0
	}
	h, err = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.PROCESS_DUP_HANDLE|windows.SYNCHRONIZE, false, st.PID)
	if err != nil {
		return st, 0
	}
	if began, err := beganAt(h); err == nil && began == st.Began {
		if ev, err := windows.WaitForSingleObject(h, 0); err == nil && ev == uint32(windows.WAIT_TIMEOUT) {
			return st, h
		}
	}
	_ = windows.CloseHandle(h)
	return st, 0
}

func beganAt(process windows.Handle) (int64, error) {
	var began, ended, kernel, user windows.Filetime
	err := windows.GetProcessTimes(process, &began, &ended, &kernel, &user)
	return began.Nanoseconds(), err
}

func (m *System) unitFile(name string) string { return filepath.Join(m.Units, name+".json") }

// unitStart is what the agent tells the process that looks after a unit.
type unitStart struct {
	Unit
	Token uintptr
}

// StartUnit implements Machine. Another process of the agent looks after the
// program, so that both outlive this one.
func (m *System) StartUnit(name string, u Unit) error {
	if _, h := readUnit(m.unitFile(name)); h != 0 {
		return windows.CloseHandle(h)
	}
	t, err := m.tokenOf(noDesktop)
	if err != nil {
		return err
	}
	defer func() { _ = t.Close() }()
	if err := windows.SetHandleInformation(windows.Handle(t), windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		return err
	}
	raw, err := json.Marshal(unitStart{Unit: u, Token: uintptr(t)})
	if err != nil {
		return err
	}
	cmd := exec.Command(m.Program, "unit") //nolint:gosec,noctx // the agent itself
	cmd.Stdin = strings.NewReader(string(raw))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW, AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(t)}}
	if err := cmd.Start(); err != nil {
		return err
	}
	st := unitState{PID: uint32(cmd.Process.Pid), Token: uintptr(t)} //nolint:gosec // G115: Windows' numbers of processes have 32 bits
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, st.PID)
	if err == nil {
		st.Began, err = beganAt(h)
		_ = windows.CloseHandle(h)
	}
	if err == nil {
		raw, _ = json.Marshal(st) // numbers: it cannot fail
		if err = os.MkdirAll(m.Units, 0o700); err == nil {
			err = writeFile(m.unitFile(name), raw)
		}
	}
	if err != nil { // nobody could stop it later
		err = errors.Join(err, cmd.Process.Kill())
	}
	go func() { _ = cmd.Wait() }()
	return err
}

// StopUnit implements Machine.
func (m *System) StopUnit(name string) error {
	if _, h := readUnit(m.unitFile(name)); h != 0 {
		defer func() { _ = windows.CloseHandle(h) }()
		if err := windows.TerminateProcess(h, 1); err != nil {
			return fmt.Errorf("%s does not stop: %w", name, err)
		}
		_, _ = windows.WaitForSingleObject(h, 5000)
	}
	_, err := remove(m.unitFile(name))
	return err
}

// RunUnit looks after one unit (iglu-agent unit): it runs the program as the user,
// again if asked, and takes everything that the program started with it.
// Source: https://learn.microsoft.com/en-us/windows/win32/procthread/job-objects
func RunUnit(in io.Reader) error {
	var u unitStart
	if err := json.NewDecoder(in).Decode(&u); err != nil {
		return err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE}}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return err
	}
	// What it starts is in the job too. The one handle to it closes when this ends, however it does.
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		return err
	}
	t := windows.Token(u.Token)
	for {
		cmd := exec.Command(u.Args[0], u.Args[1:]...) //nolint:gosec,noctx // the agent's own choice
		if cmd.Env, err = t.Environ(false); err != nil {
			return err
		}
		cmd.Dir = u.Dir
		cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(t), HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		if err = cmd.Run(); !u.Again {
			return err
		}
		time.Sleep(5 * time.Second)
	}
}

// Shell is a terminal's shell (iglu-agent shell): PowerShell with the variables
// that the user has now, which the program around it does not know.
func Shell() error {
	var t windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &t); err != nil {
		return err
	}
	env, err := t.Environ(false)
	if err := errors.Join(err, t.Close()); err != nil {
		return err
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)                                        // Ctrl+C is for what runs in it
	cmd := exec.Command(filepath.Join(dir, `WindowsPowerShell\v1.0\powershell.exe`), "-NoLogo") //nolint:gosec,noctx // Windows' own program
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// PipeAccess lets the igloo's user write to a pipe of the agent, and read from it:
// they are in Remote Desktop Users, whose one member they are.
const PipeAccess = "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;RD)"

// listenCommands makes the pipe that PowerShell's hook sends to. Each Read is one
// message, and one connection.
func listenCommands(pipe string, _ int) (io.ReadCloser, error) {
	l, err := winio.ListenPipe(pipe, &winio.PipeConfig{SecurityDescriptor: PipeAccess})
	return commandPipe{l}, err
}

type commandPipe struct{ net.Listener }

func (p commandPipe) Read(b []byte) (int, error) {
	c, err := p.Accept()
	if err != nil {
		return 0, err
	}
	defer func() { _ = c.Close() }()
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second)) // for nobody to hold up the others
	n, err := io.ReadFull(c, b)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
	}
	return n, err
}
