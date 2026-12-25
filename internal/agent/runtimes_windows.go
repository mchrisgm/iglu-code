package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Where a Windows igloo has mise's own files, and the versions. deploy/packer/windows/setup.ps1
// names both to everybody in the machine's variables.
const (
	windowsMise = `C:\ProgramData\Iglu\mise`
	windowsRoot = `C:\ProgramData\Iglu\runtimes`
	// windowsJupyter is where Jupyter looks for everybody's kernels.
	// Source: https://docs.jupyter.org/en/latest/use/jupyter-directories.html
	windowsJupyter = `C:\ProgramData\jupyter`

	miseProgram = agentapi.WindowsPrograms + `\mise\mise.exe`
)

// PrepareLanguages makes the folders that WindowsRuntimes writes to, for everybody to
// read. One that has its permissions is left alone: giving them again changes every
// file of every version, at every start.
func PrepareLanguages() error {
	if _, err := os.Stat(miseProgram); err != nil {
		return nil // a template from before the catalogue
	}
	var errs error
	for _, dir := range []string{windowsMise, windowsRoot, windowsJupyter} {
		if sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION); err == nil {
			if control, _, err := sd.Control(); err == nil && control&windows.SE_DACL_PROTECTED != 0 {
				continue
			}
		}
		errs = errors.Join(errs, Readable(dir))
	}
	return errs
}

// WindowsRuntimes is DefaultRuntimes for a Windows igloo, and has no Root in one whose
// template has no mise.
func WindowsRuntimes(iglu, state string, hc *http.Client, w *Windows) Runtimes {
	const public = agentapi.WindowsPublic
	system, err := windows.GetSystemDirectory()
	if err != nil {
		system = `C:\Windows\System32`
	}
	programs := map[string]string{"tar": filepath.Join(system, "tar.exe"), "sh": `C:\` + windowsBash, "mise": miseProgram}
	if _, err := os.Stat(miseProgram); err != nil {
		return Runtimes{}
	}
	return Runtimes{
		Root: windowsRoot, MiseConfig: public + `\mise\config.toml`, Kernels: windowsJupyter + `\kernels`,
		Pins: public + `\pins`, WorkDir: agentapi.WindowsHome + `\work`, RProfile: public + `\Rprofile.site`,
		Program: agentapi.WindowsPrograms + `\iglu-agent.exe`, Fetch: Fetch(iglu+"/internal/runtimes/", state, hc),
		Run: func(ctx context.Context, dir string, argv []string, env ...string) ([]byte, error) {
			if dir == "/" {
				// Not C:\, where everybody may make folders: Python looks for modules in the
				// folder it starts in, and this one runs as the machine itself.
				dir = windowsRoot
			}
			cmd := exec.CommandContext(ctx, cmp.Or(programs[argv[0]], argv[0]), argv[1:]...) //nolint:gosec // argv is one of the fixed commands in runtimes.go
			cmd.Dir = dir
			cmd.Env = slices.Concat(os.Environ(), []string{"MISE_DATA_DIR=" + windowsMise, "MISE_SYSTEM_CONFIG_DIR=" + public + `\mise`, "MISE_AUTO_INSTALL=0", "MISE_OFFLINE=1"}, w.proxyVars(), env)
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
			return cmd.CombinedOutput()
		},
	}
}

// Wrapped runs what this program stands in for, when it was started as a link to it, and
// does not return then: the version of R, .NET or Rust that the current folder asks for
// (.wrappers), or Prettier. A .cmd file would have cmd.exe read the names of a
// repository's files, which the firm's checks hand to Prettier, for commands of its own.
func Wrapped(args []string) {
	link, err := os.Executable()
	if err != nil {
		return
	}
	var code int
	switch {
	case filepath.Base(filepath.Dir(link)) == ".wrappers":
		code, err = runBehind(link, args)
	case strings.EqualFold(filepath.Base(link), "prettier.exe"):
		folder := filepath.Join(filepath.Dir(link), "..", "prettier")
		code, err = instead(filepath.Join(folder, "node.exe"), append([]string{filepath.Join(folder, "bin", "prettier.cjs")}, args...))
	default:
		return
	}
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "Iglu:", err)
		code = 1
	}
	os.Exit(code)
}

func runBehind(link string, args []string) (int, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return 0, err
	}
	program, env, warning, err := WindowsRuntimes("", "", nil, &Windows{}).behind(link, cwd)
	if err != nil {
		return 0, err
	}
	if warning != "" {
		_, _ = fmt.Fprintln(os.Stderr, warning)
	}
	for k, v := range env {
		if err := os.Setenv(k, v); err != nil {
			return 0, err
		}
	}
	return instead(program, args)
}

// instead runs a program in place of this one.
func instead(program string, args []string) (int, error) {
	cmd := exec.Command(program, args...) //nolint:gosec,noctx // the person's own command, as themselves
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	signal.Notify(make(chan os.Signal, 1), os.Interrupt) // Ctrl+C is for that program: R stops its calculation alone
	// An editor that ends this program means the one behind it. What that one started
	// goes on, as it would without this one, such as .NET's build servers.
	job, err := endsWithThis()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	if err := cmd.Process.WithHandle(func(h uintptr) { err = windows.AssignProcessToJobObject(job, windows.Handle(h)) }); err != nil {
		return 0, err
	}
	if werr := cmd.Wait(); err == nil || errors.Is(err, windows.ERROR_ACCESS_DENIED) { // it had ended already
		err = werr
	}
	if ended, ok := errors.AsType[*exec.ExitError](err); ok {
		return ended.ExitCode(), nil
	}
	return 0, err
}

// endsWithThis is a job object whose one process ends with this program.
func endsWithThis() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
		LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK}}
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	return job, err
}
