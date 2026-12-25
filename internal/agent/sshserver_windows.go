package agent

import (
	"cmp"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// ServeSSH answers Iglu's SSH gateway (iglu-agent ssh), as the user.
func ServeSSH() error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", agentapi.SSHPort)) //nolint:gosec,noctx // G102: Windows' firewall opens it to Iglu alone
	if err != nil {
		return err
	}
	return SSHServer{Folder: agentapi.WindowsPublic + `\ssh`, SFTP: filepath.Join(dir, `OpenSSH\sftp-server.exe`), Console: inConsole,
		Program: func(line string) (*exec.Cmd, error) {
			cmd, err := userProgram(line)
			if err == nil {
				cmd.SysProcAttr.CreationFlags = windows.CREATE_NO_WINDOW
			}
			return cmd, err
		}}.Serve(ln)
}

// inConsole is SSHServer.Console.
// Source: https://learn.microsoft.com/en-us/windows/console/creating-a-pseudoconsole-session
func inConsole(cmd *exec.Cmd, screen io.ReadWriter, sizes <-chan ConsoleSize) (int, error) {
	var typed, keys, picture, shown windows.Handle
	if err := windows.CreatePipe(&typed, &keys, nil, 0); err != nil {
		return 0, err
	}
	in := os.NewFile(uintptr(keys), "keys")
	defer func() { _ = in.Close() }()
	defer func() { _ = windows.CloseHandle(typed) }()
	if err := windows.CreatePipe(&shown, &picture, nil, 0); err != nil {
		return 0, err
	}
	out := os.NewFile(uintptr(shown), "screen")
	defer func() { _ = out.Close() }()
	var console windows.Handle
	err := windows.CreatePseudoConsole(coordinates(<-sizes), typed, picture, 0, &console)
	var pi windows.ProcessInformation
	if err == nil {
		if err = startIn(console, cmd, &pi); err != nil {
			windows.ClosePseudoConsole(console)
		}
	}
	_ = windows.CloseHandle(picture) // the console has its own, so that out ends with it
	if err != nil {
		return 0, err
	}
	defer func() { _ = windows.CloseHandle(pi.Process) }()
	_ = windows.CloseHandle(pi.Thread)

	drained, ended := make(chan struct{}), make(chan struct{})
	go func() {
		_, _ = io.Copy(screen, out)
		_, _ = io.Copy(io.Discard, out) // or the console never closes
		close(drained)
	}()
	go func() { _, _ = io.Copy(in, screen) }()
	go func() { _, _ = windows.WaitForSingleObject(pi.Process, windows.INFINITE); close(ended) }()
	for open := true; open; {
		select {
		case size, more := <-sizes:
			if open = more; more {
				_ = windows.ResizePseudoConsole(console, coordinates(size))
			}
		case <-ended:
			open = false
		}
	}
	windows.ClosePseudoConsole(console) // it ends what still runs in it
	<-drained
	<-ended
	var code uint32
	err = windows.GetExitCodeProcess(pi.Process, &code)
	return int(code), err
}

// startIn starts a program in a console.
func startIn(console windows.Handle, cmd *exec.Cmd, pi *windows.ProcessInformation) error {
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return err
	}
	defer attrs.Delete()
	// The console is the value itself, not where it is.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&console)), unsafe.Sizeof(console)); err != nil {
		return err
	}
	line, err := windows.UTF16PtrFromString(cmd.SysProcAttr.CmdLine)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		return err
	}
	env := utf16.Encode([]rune(strings.Join(cmd.Env, "\x00") + "\x00\x00"))
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb, si.Flags = uint32(unsafe.Sizeof(si)), windows.STARTF_USESTDHANDLES // none, or it writes to those of this program
	return windows.CreateProcess(name, line, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT, &env[0], nil, &si.StartupInfo, pi)
}

// coordinates are a size as Windows has it. A client without a terminal of its own says 0.
func coordinates(s ConsoleSize) windows.Coord {
	return windows.Coord{X: int16(cmp.Or(min(s.Columns, 1000), 80)), Y: int16(cmp.Or(min(s.Rows, 1000), 25))} //nolint:gosec // G115: at most 1000
}
