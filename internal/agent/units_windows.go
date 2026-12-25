package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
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
		m.leave = func() { _ = m.own.Close() }
	}
	if m.own != 0 {
		if m.own.IsElevated() == admin {
			return false, nil
		}
		if err := m.signOut(); err != nil {
			return false, err
		}
	}
	t, end, err := signIn(user, password)
	if err != nil {
		return false, err
	}
	const limited = 3
	var kind, n uint32
	own := t
	err = windows.GetTokenInformation(t, windows.TokenElevationType, (*byte)(unsafe.Pointer(&kind)), uint32(unsafe.Sizeof(kind)), &n)
	if err == nil && kind == limited {
		own, err = t.GetLinkedToken()
	}
	if err != nil {
		end()
		return false, err
	}
	m.own = own
	m.leave = func() {
		if own != t {
			_ = own.Close()
		}
		end()
	}
	return true, nil
}

// signOut ends the sign-in without a desktop and the units in it. The caller holds mu.
func (m *System) signOut() error {
	units, _ := filepath.Glob(m.unitFile("*"))
	for _, name := range units {
		if err := m.StopUnit(strings.TrimSuffix(filepath.Base(name), ".json")); err != nil {
			return err
		}
	}
	if m.own != 0 {
		m.leave()
		m.own = 0
	}
	return nil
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

// endFile is where the process that looks after a unit writes a UnitEnd.
func (m *System) endFile(name string) string { return filepath.Join(m.Units, name+".end") }

// unitStart is what the agent tells the process that looks after a unit.
type unitStart struct {
	Unit
	Name  string
	End   string
	Token uintptr
}

// unitJob names the job object of a unit for FreezeUnit.
func unitJob(name string) (*uint16, error) {
	return windows.UTF16PtrFromString(`Global\iglu-unit-` + name)
}

// StartUnit implements Machine. Another process of the agent looks after the
// program, so that both outlive this one.
func (m *System) StartUnit(name string, u Unit, out *os.File) error {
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
	raw, err := json.Marshal(unitStart{Unit: u, Name: name, End: m.endFile(name), Token: uintptr(t)})
	if err != nil {
		return err
	}
	if _, err := remove(m.endFile(name)); err != nil {
		return err
	}
	cmd := exec.Command(m.Program, "unit")     //nolint:gosec,noctx // the agent itself
	cmd.Stdin = strings.NewReader(string(raw)) // no file of it: Env may hold secrets
	if out != nil {
		cmd.Stdout = out
	}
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

// UnitState implements Machine.
func (m *System) UnitState(name string) (bool, *UnitEnd) {
	if _, h := readUnit(m.unitFile(name)); h != 0 {
		_ = windows.CloseHandle(h)
		return true, nil
	}
	var end UnitEnd
	raw, err := os.ReadFile(m.endFile(name)) //nolint:gosec // the agent's own folder
	if err != nil || json.Unmarshal(raw, &end) != nil {
		return false, nil
	}
	return false, &end
}

var (
	procOpenJob       = kernel32.NewProc("OpenJobObjectW")
	procSuspendThread = kernel32.NewProc("SuspendThread")
)

// FreezeUnit implements Machine. The process that looks after the unit goes on, and
// ends it in time.
// Source: https://learn.microsoft.com/en-us/windows/win32/api/processthreadsapi/nf-processthreadsapi-suspendthread
func (m *System) FreezeUnit(name string) error {
	st, h := readUnit(m.unitFile(name))
	if h == 0 {
		return nil // it ended
	}
	defer func() { _ = windows.CloseHandle(h) }()
	job, err := unitJob(name)
	if err != nil {
		return err
	}
	const query = 0x4 // JOB_OBJECT_QUERY
	r, _, err := procOpenJob.Call(query, 0, uintptr(unsafe.Pointer(job)))
	if r == 0 {
		return fmt.Errorf("the programs of %s: %w", name, err)
	}
	defer func() { _ = windows.CloseHandle(windows.Handle(r)) }()
	frozen := map[uint32]bool{}
	for { // until a look finds no thread that the look before it missed
		pids, err := processesOf(windows.Handle(r))
		if err != nil {
			return fmt.Errorf("the programs of %s: %w", name, err)
		}
		more, err := suspend(func(pid, thread uint32) bool {
			return pid != st.PID && slices.Contains(pids, uintptr(pid)) && !frozen[thread]
		})
		if err != nil {
			return err
		}
		if len(more) == 0 {
			return nil
		}
		for _, t := range more {
			frozen[t] = true
		}
	}
}

// processesOf lists the processes in a job object.
func processesOf(job windows.Handle) ([]uintptr, error) {
	for most := 64; ; most *= 4 {
		// JOBOBJECT_BASIC_PROCESS_ID_LIST: two DWORDs, the second of them how many follow.
		list := make([]uintptr, 1+most)
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&list[0])), uint32(len(list)*int(unsafe.Sizeof(list[0]))), nil) //nolint:gosec // G115: far below
		if errors.Is(err, windows.ERROR_MORE_DATA) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return list[1 : 1+list[0]>>32], nil
	}
}

// suspend stops the threads that which picks, and lists them.
func suspend(which func(pid, thread uint32) bool) (done []uint32, _ error) {
	all, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(all) }()
	var e windows.ThreadEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Thread32First(all, &e); err == nil; err = windows.Thread32Next(all, &e) {
		if !which(e.OwnerProcessID, e.ThreadID) {
			continue
		}
		t, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, e.ThreadID)
		if err != nil {
			continue // it ended
		}
		_, _, _ = procSuspendThread.Call(uintptr(t))
		_ = windows.CloseHandle(t)
		done = append(done, e.ThreadID)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return done, nil
}

// StopUnit implements Machine.
// shortcut: it ends the programs without a word, as Windows has no signal that most of them know; send Ctrl+Break first when a job needs to tidy up.
func (m *System) StopUnit(name string) error {
	if _, h := readUnit(m.unitFile(name)); h != 0 {
		defer func() { _ = windows.CloseHandle(h) }()
		if err := windows.TerminateProcess(h, 1); err != nil {
			return fmt.Errorf("%s does not stop: %w", name, err)
		}
		_, _ = windows.WaitForSingleObject(h, 5000)
	}
	_, err := remove(m.unitFile(name))
	_, endErr := remove(m.endFile(name))
	return errors.Join(err, endErr)
}

// RunUnit looks after one unit (iglu-agent unit): it runs the program as the user,
// again if asked, and takes everything that the program started with it.
// Source: https://learn.microsoft.com/en-us/windows/win32/procthread/job-objects
func RunUnit(in io.Reader) error {
	var u unitStart
	if err := json.NewDecoder(in).Decode(&u); err != nil {
		return err
	}
	name, err := unitJob(u.Name)
	if err != nil {
		return err
	}
	job, err := windows.CreateJobObject(nil, name)
	if err != nil {
		return err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE}}
	if u.Memory > 0 {
		limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_JOB_MEMORY
		limits.JobMemoryLimit = uintptr(u.Memory)
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return err
	}
	// What it starts is in the job too. The one handle to it closes when this ends, however it does.
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		return err
	}
	for {
		end, err := runOnce(u)
		if err != nil {
			return err
		}
		if !u.Again {
			raw, _ := json.Marshal(end) // numbers: it cannot fail
			return writeFile(u.End, raw)
		}
		time.Sleep(5 * time.Second)
	}
}

// runOnce runs the unit's program as the user, with the variables that they have now.
func runOnce(u unitStart) (end UnitEnd, _ error) {
	t := windows.Token(u.Token)
	env, err := t.Environ(false)
	if err != nil {
		return end, err
	}
	for k, v := range u.Env {
		env = append(env, k+"="+v)
	}
	os.Clearenv() // the program is looked for where the user has theirs
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			_ = os.Setenv(k, v)
		}
	}
	ctx := context.Background()
	if u.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, u.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, u.Args[0], u.Args[1:]...) //nolint:gosec // it runs as the user, whose igloo it is
	// Through a pipe, which this process copies: one can only append to a log, and Git's
	// Bash writes to no such file.
	log := struct{ io.Writer }{os.Stdout}
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = u.Dir, env, log, log
	cmd.WaitDelay = 2 * time.Second // for what it started and left behind, which ends with the unit
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(t), HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	err = cmd.Run()
	switch {
	case ctx.Err() != nil:
		end.TimedOut = true
	case cmd.ProcessState == nil:
		end.NotStarted = true
		_, _ = fmt.Fprintln(os.Stdout, "The program could not be started:", err)
	default:
		end.Code = uint32(cmd.ProcessState.ExitCode()) //nolint:gosec // G115: Windows' codes have 32 bits
	}
	return end, nil
}

// Shell is a terminal's shell (iglu-agent shell): PowerShell with the variables
// that the user has now, which the program around it does not know.
func Shell() error {
	cmd, err := userProgram("")
	if err != nil {
		return err
	}
	signal.Notify(make(chan os.Signal, 1), os.Interrupt) // Ctrl+C is for what runs in it
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// userProgram is PowerShell, or a line for Windows' command processor as its own SSH
// server has it, with the variables that the user has now.
func userProgram(line string) (*exec.Cmd, error) {
	var t windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &t); err != nil {
		return nil, err
	}
	defer func() { _ = t.Close() }()
	env, err := t.Environ(false)
	if err != nil {
		return nil, err
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	name, args := `WindowsPowerShell\v1.0\powershell.exe`, "powershell.exe -NoLogo"
	if line != "" {
		name, args = "cmd.exe", `cmd.exe /s /c "`+line+`"`
	}
	cmd := exec.Command(filepath.Join(dir, name)) //nolint:gosec,noctx // Windows' own program
	cmd.Env, cmd.SysProcAttr = env, &syscall.SysProcAttr{CmdLine: args}
	return cmd, nil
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
