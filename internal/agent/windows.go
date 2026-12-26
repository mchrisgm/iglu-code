package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Windows is what the agent does its own way in a Windows igloo (spec §12.18).
// What it asks of Windows goes through Machine, so that the rest is tested
// anywhere.
//
// Everything the user's programs need, such as the proxy, the attached sources
// and the secrets, reaches them as variables of their session. Those are in a
// part of the registry that Windows keeps in memory, and secrets that are files are
// encrypted, so save points and backups copy no secret that anyone can read.
type Windows struct {
	Machine Machine
	// Public is agentapi.WindowsPublic, Run agentapi.WindowsRun, Home the user's
	// own folder and State the agent's folder.
	Public, Run, Home, State string
	// Desktop is the address of the machine's own remote desktop service.
	Desktop string
	// Languages is where the language versions are (Runtimes.Root).
	Languages string
	// Publishes is false in an igloo whose template cannot make a team template.
	Publishes bool
	// Broker asks Iglu for a drive's sign-in (Server.Broker).
	Broker func(ctx context.Context, r agentapi.DataCredentialRequest) (status int, body []byte, err error)

	// applying is held while the igloo's settings change, and connecting while
	// its drives do, which waits for file servers. mu guards the fields below,
	// which are only written with it held.
	applying, connecting sync.Mutex
	keyed                string // the password that locks the key of the secret files; under applying

	mu       sync.Mutex
	password string
	cfg      agentapi.Config
	secrets  agentapi.Secrets
	sources  []agentapi.DataSource
	given    map[string]bool   // what Iglu gave since the agent started, of agentapi.DesktopParts
	drives   map[string]string // what went wrong with drives, by slug
}

// Machine is Windows itself.
type Machine interface {
	// Account gives the user a new password, makes the account when it is
	// missing, has it among the administrators only if admin, and lets it and
	// nobody else sign in over remote desktop. An empty password leaves the
	// one there is, and makes no account.
	Account(ctx context.Context, user, password string, admin bool) error
	// SetValues changes values of a key of HKEY_LOCAL_MACHINE: a string, a
	// uint32, or nil to remove one.
	SetValues(key string, values map[string]any) error
	// Value reads a string, "" when it is not there.
	Value(key, name string) (string, error)
	// Subkeys are the names of the keys in a key; DeleteKey removes one.
	Subkeys(key string) ([]string, error)
	DeleteKey(key string) error
	// Trust makes these the only certificates that Iglu added to the machine's
	// trusted roots, and Roots gives all of those as PEM.
	Trust(ders [][]byte) error
	Roots() ([]byte, error)
	// WinHTTP sets the proxy of the machine's services, none for "".
	WinHTTP(ctx context.Context, proxy, bypass string) error
	// Sessions are the sessions the user is signed in to.
	Sessions(user string) ([]uint32, error)
	// SetVars makes these the only variables Iglu gave the session, and tells
	// its programs.
	SetVars(session uint32, vars map[string]string) error
	// Map connects a drive letter in the session, and Unmap disconnects it.
	Map(session uint32, d Drive) error
	Unmap(session uint32, letter string) error
	// SecretFiles makes each folder hold these files alone, by name, encrypted so
	// that only the user can read them, on the disk's copies too, with a new key if
	// newKey. A folder without any goes.
	SecretFiles(user, password string, newKey bool, dirs map[string]map[string]string) error
	// Update installs the security updates there are.
	Update(ctx context.Context) (agentapi.Patched, error)
	// SignIn signs the user in without a desktop, and says so unless they are, as
	// an administrator or not. That is one more of their sessions until the igloo
	// stops, and units run in it. Those of a sign-in with other rights end.
	SignIn(user, password string, admin bool) (bool, error)
	// StartUnit starts a unit unless it runs, with its output going to out if that is
	// not nil. StopUnit stops it if it runs, and forgets how it ended.
	StartUnit(name string, u Unit, out *os.File) error
	StopUnit(name string) error
	// UnitState says whether a unit runs, and if not how it ended: nil when the
	// igloo stopped first, or nothing is known of it.
	UnitState(name string) (running bool, end *UnitEnd)
	// FreezeUnit stops what a unit runs where it stands.
	FreezeUnit(name string) error
	// EndUser ends what the user runs and signs them out for good, and gives the
	// agent and the user of the next igloo all rights to what is in home.
	EndUser(ctx context.Context, user, home string) error
	// RemoveUser removes the account and what is left of its folders and tasks. The
	// next user's programs are looked for where this one's were. ca, a certificate,
	// takes the place of the one of Iglu that the template brought.
	RemoveUser(ctx context.Context, user, home, ca string) error
	// Contents lists what is installed.
	Contents(ctx context.Context) (*agentapi.Contents, error)
	// Generalise has Windows forget what must not be the same in two igloos, with
	// Sysprep. The next start is that of a new igloo.
	Generalise(ctx context.Context) error
	// Overwrite empties the event logs and writes over what was deleted from the disk.
	Overwrite(ctx context.Context) error
}

// Unit is a program that runs as the user until it ends or the agent stops it.
// Like a unit of systemd it goes on while the agent restarts.
type Unit struct {
	Args    []string
	Dir     string
	Env     map[string]string // besides the user's own
	Again   bool              // whenever it ends
	Timeout time.Duration     // none for 0
	Memory  int64             // the most bytes it may use, no limit for 0
}

// UnitEnd is how a unit ended by itself.
type UnitEnd struct {
	Code       uint32 `json:"code"`
	TimedOut   bool   `json:"timed_out,omitempty"`
	NotStarted bool   `json:"not_started,omitempty"` // its output says why
}

// Drive is one drive letter for a folder of a file server.
type Drive struct {
	Letter         string // such as "Z:"
	Share          string // such as `\\files\research\q3`
	User, Password string
	Encrypt        bool // the source asks for SMB encryption
}

// routes are the agent's routes that a Windows igloo has. Iglu asks it for
// nothing else: what is missing here is for Linux only (docs/admin/windows-igloos.md).
func (w *Windows) routes(s *Server, mux *http.ServeMux) {
	mux.HandleFunc("POST /sync", func(rw http.ResponseWriter, r *http.Request) {
		s.Commands.Drain(r.Context()) // the igloo may stop next
		s.Sync()
		rw.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /desktop", w.setDesktop)
	mux.HandleFunc("POST /apply-config", func(rw http.ResponseWriter, r *http.Request) {
		apply := func(ctx context.Context, cfg agentapi.Config) error {
			if s.SSH != nil { // before signIn starts it
				if err := s.SSH.apply(ctx, cfg); err != nil {
					return err
				}
			}
			if err := w.applyConfig(ctx, cfg); err != nil {
				return err
			}
			return errors.Join(s.setLock(cfg.PackagesLocked), s.Commands.set(cfg.CommandAudit, cfg.CommandRedaction))
		}
		give(w, rw, r, 4<<20, agentapi.DesktopConfig, apply, func(c agentapi.Config) { w.cfg = c })
	})
	mux.HandleFunc("POST /apply-secrets", func(rw http.ResponseWriter, r *http.Request) {
		give(w, rw, r, 1<<20, agentapi.DesktopSecrets, w.applySecrets, func(in agentapi.Secrets) { w.secrets = in })
	})
	mux.HandleFunc("POST /apply-data", func(rw http.ResponseWriter, r *http.Request) {
		give(w, rw, r, 1<<20, agentapi.DesktopData, w.applyData, func(d agentapi.Data) { w.sources = d.Sources })
	})
	mux.HandleFunc("GET /logs/stream", s.logStream)
	mux.HandleFunc("POST /apps/apply", w.applyApps)
	if w.Languages != "" { // without the route Iglu knows that the template is too old
		mux.HandleFunc("POST /runtimes/apply", func(rw http.ResponseWriter, r *http.Request) {
			s.applyRuntimes(rw, r)
			w.applying.Lock()
			defer w.applying.Unlock()
			if err := w.setVars(); err != nil { // the default .NET is one
				slog.Error("the sessions did not get their variables", "event", "agent.session_failed", "error", err.Error())
			}
		})
	}
	if s.CodeQuality != "" { // as for the languages
		mux.HandleFunc("POST /hooks/apply", s.applyHooks)
	}
	if w.Publishes {
		mux.HandleFunc("POST /sanitise", s.sanitise)
	}
	mux.HandleFunc("POST /patch", w.update(s))
}

// bad is a request that Iglu should not have sent.
type bad struct{ error }

// give reads what Iglu gives, keeps to it, and brings it to the sessions that
// are open. Errors never hold a value.
func give[T any](w *Windows, rw http.ResponseWriter, r *http.Request, most int64, part string, apply func(ctx context.Context, in T) error, set func(in T)) {
	var in T
	dec := json.NewDecoder(http.MaxBytesReader(rw, r.Body, most))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		http.Error(rw, "the request cannot be read", http.StatusBadRequest)
		return
	}
	w.applying.Lock()
	defer w.applying.Unlock()
	err := apply(r.Context(), in)
	if err == nil {
		w.keep(part, func() { set(in) })
		err = w.setVars()
	}
	if err == nil && part == agentapi.DesktopData {
		go w.connect(context.WithoutCancel(r.Context()))
	}
	var refused bad
	switch {
	case errors.As(err, &refused):
		http.Error(rw, err.Error(), http.StatusBadRequest)
	case err != nil:
		slog.Error("what Iglu gave was not applied", "event", "agent.apply_failed", "part", part, "error", err.Error())
		http.Error(rw, "the "+part+" could not be applied", http.StatusInternalServerError)
	case part == agentapi.DesktopConfig:
		rw.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(rw).Encode(agentapi.Applied{Restarted: []string{}})
	default:
		rw.WriteHeader(http.StatusNoContent)
	}
}

// keep notes that Iglu gave the part, and has set write down what it was.
func (w *Windows) keep(part string, set func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.given == nil {
		w.given = map[string]bool{}
	}
	w.given[part] = true
	set()
}

// state is the Windows part of GET /status.
func (w *Windows) state() *agentapi.DesktopState {
	w.mu.Lock()
	defer w.mu.Unlock()
	st := &agentapi.DesktopState{Drives: maps.Clone(w.drives)}
	for _, p := range agentapi.DesktopParts {
		if !w.given[p] {
			st.Missing = append(st.Missing, p)
		}
	}
	return st
}

// Password is the user's password, for starting programs as them; "" until Iglu
// gives it.
func (w *Windows) Password() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.password
}

// secretValues are what a log or a list of programs must not show.
func (w *Windows) secretValues() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := []string{w.password}
	for _, s := range w.secrets.Secrets {
		out = append(out, s.Value)
	}
	return out
}

// setDesktop is POST /desktop: the user gets the new password, and the answer
// names the certificate that the remote desktop service shows.
func (w *Windows) setDesktop(rw http.ResponseWriter, r *http.Request) {
	var in agentapi.Desktop
	dec := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || len(in.Password) < 16 {
		http.Error(rw, "the request cannot be read", http.StatusBadRequest)
		return
	}
	w.applying.Lock()
	err := w.Machine.Account(r.Context(), agentapi.DesktopUser, in.Password, in.Sudo)
	if err == nil && in.ActivationServer != "" {
		err = w.Machine.SetValues(activation, map[string]any{"KeyManagementServiceName": in.ActivationServer, "KeyManagementServicePort": nil})
	}
	if err == nil {
		w.keep(agentapi.DesktopPassword, func() { w.password = in.Password })
		err = errors.Join(w.secretFiles(w.secrets), // the last password opens them
			w.signIn(r.Context(), in.Sudo))
	}
	w.applying.Unlock()
	var sum string
	if err == nil {
		sum, err = w.certificate(r.Context())
	}
	if err != nil {
		slog.Error("the desktop is not ready", "event", "agent.desktop_failed", "error", err.Error())
		http.Error(rw, "the desktop is not ready", http.StatusInternalServerError)
		return
	}
	rw.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(rw).Encode(agentapi.DesktopReady{CertSHA256: sum})
}

// signIn has the user signed in without a desktop, with the rights they have now,
// for the terminal and the SSH server. The caller holds applying.
func (w *Windows) signIn(ctx context.Context, admin bool) error {
	password := w.Password()
	if password == "" {
		return nil
	}
	again, err := w.Machine.SignIn(agentapi.DesktopUser, password, admin)
	if err != nil {
		return err
	}
	if again {
		go w.connect(context.WithoutCancel(ctx)) // drives belong to one sign-in
	}
	return errors.Join(w.terminal(), w.ssh())
}

// As runs a program as the user, as a unit, and returns the last of what it printed
// (Server.Dev). What it left running ends with it, and all of it when ctx does.
func (w *Windows) As(ctx context.Context, dir string, argv []string) ([]byte, error) {
	out, err := os.CreateTemp(w.State, "as-user-")
	if err != nil {
		return nil, err
	}
	unit := filepath.Base(out.Name())
	defer func() {
		if err := errors.Join(w.Machine.StopUnit(unit), out.Close(), os.Remove(out.Name())); err != nil {
			slog.Warn("a program's output was not removed", "error", err.Error())
		}
	}()
	if err := w.Machine.StartUnit(unit, Unit{Dir: dir, Args: argv}, out); err != nil {
		return nil, err
	}
	running, end := true, (*UnitEnd)(nil)
	for running && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
		running, end = w.Machine.UnitState(unit)
	}
	size, err := out.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	printed, err := io.ReadAll(io.NewSectionReader(out, max(0, size-64<<10), 64<<10))
	switch {
	case err != nil:
	case running:
		err = ctx.Err()
	case end == nil:
		err = errors.New("it was stopped")
	case end.Code != 0 || end.NotStarted:
		err = fmt.Errorf("exit status %d", max(end.Code, 1))
	}
	return printed, err
}

// ssh runs the server for Iglu's SSH gateway if Iglu last asked for it (spec §26.3).
func (w *Windows) ssh() error {
	if _, err := os.Stat(filepath.Join(w.Public, "ssh", sshHostKey)); err != nil {
		return nil //nolint:nilerr // SSH.apply made none
	}
	return w.Machine.StartUnit(sshWinUnit, Unit{Again: true, Dir: w.Home, Args: []string{agentapi.WindowsPrograms + `\iglu-agent.exe`, "ssh"}}, nil)
}

// certificate waits for the remote desktop service, which Windows starts late.
func (w *Windows) certificate(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, agentapi.DesktopTimeout-20*time.Second)
	defer cancel()
	for {
		sum, err := DesktopCertificate(ctx, w.Desktop)
		if err == nil {
			return sum, nil
		}
		select {
		case <-ctx.Done():
			return "", err
		case <-time.After(3 * time.Second):
		}
	}
}

// applyApps runs the terminal or stops it. Windows runs the desktop's service
// itself.
func (w *Windows) applyApps(rw http.ResponseWriter, r *http.Request) {
	var req agentapi.AppsRequest
	if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(rw, "the request cannot be read", http.StatusBadRequest)
		return
	}
	raw, err := json.Marshal(req)
	if err == nil {
		_, err = replace(w.appsFile(), raw, 0o600)
	}
	if err == nil {
		w.applying.Lock()
		err = w.terminal()
		w.applying.Unlock()
	}
	if err != nil {
		slog.Error("the workspace apps were not applied", "error", err.Error())
		http.Error(rw, "the workspace apps were not applied", http.StatusInternalServerError)
		return
	}
	rw.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(rw).Encode(agentapi.AppsApplied{Apps: w.apps(r.Context())})
}

func (w *Windows) appsFile() string { return filepath.Join(w.State, "apps.json") }

// hasTerminal says whether Iglu last asked for the terminal in the browser.
func (w *Windows) hasTerminal() bool {
	raw, err := os.ReadFile(w.appsFile())
	var req agentapi.AppsRequest
	return err == nil && json.Unmarshal(raw, &req) == nil && slices.Contains(req.Apps, "terminal")
}

// terminal makes the terminal in the browser what Iglu last asked for (spec
// §12.15): ttyd, as in a Linux igloo, with PowerShell in it. It waits for the
// user's password. The caller holds applying.
func (w *Windows) terminal() error {
	if !w.hasTerminal() {
		return w.Machine.StopUnit("terminal")
	}
	if w.Password() == "" {
		return nil
	}
	work := filepath.Join(w.Home, "work")
	return w.Machine.StartUnit("terminal", Unit{Again: true, Dir: work, Args: []string{
		agentapi.WindowsPrograms + `\ttyd.exe`, "--port", strconv.Itoa(agentapi.AppPorts["terminal"]), "--writable",
		"--check-origin", // websites open in browsers on the desktop
		"--cwd", work,    // it crashes without
		agentapi.WindowsPrograms + `\iglu-agent.exe`, "shell"}}, nil)
}

func (w *Windows) apps(ctx context.Context) []agentapi.AppState {
	out := []agentapi.AppState{appState(ctx, "desktop", w.Desktop, "Windows' remote desktop service does not answer")}
	if w.hasTerminal() {
		out = append(out, appState(ctx, "terminal", net.JoinHostPort("127.0.0.1", strconv.Itoa(agentapi.AppPorts["terminal"])), "the terminal does not answer"))
	}
	return out
}

func appState(ctx context.Context, app, address, problem string) agentapi.AppState {
	st := agentapi.AppState{App: app}
	c, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", address)
	if err == nil {
		_ = c.Close()
		st.Active = true
	} else {
		st.Error = problem
	}
	return st
}

func (w *Windows) update(s *Server) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		s.patching.Add(1)
		defer s.patching.Add(-1)
		changed, err := w.Machine.Update(r.Context())
		if err != nil {
			slog.Error("the security updates failed", "event", "agent.patch_failed", "error", err.Error())
			http.Error(rw, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		rw.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(rw).Encode(changed)
	}
}

// The registry keys that hold the igloo's settings.
const (
	internetPolicy   = `SOFTWARE\Policies\Microsoft\Windows\CurrentVersion\Internet Settings`
	internetSettings = `SOFTWARE\Microsoft\Windows\CurrentVersion\Internet Settings`
	codePolicy       = `SOFTWARE\Policies\Microsoft\VSCode`
	odbcKey          = `SOFTWARE\ODBC\ODBC.INI`
	odbcNames        = odbcKey + `\ODBC Data Sources`
	odbcDriversKey   = `SOFTWARE\ODBC\ODBCINST.INI`
	// Where Windows finds its activation server, which it asks by itself.
	// Source: https://learn.microsoft.com/previous-versions/windows/it-pro/windows-server-2012-r2-and-2012/dn502532(v=ws.11)
	activation = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\SoftwareProtectionPlatform`
)

// windowsPackages is where on drive C: the package managers of Windows read the
// machine's settings, by the path Iglu writes on Linux. The rest of
// PackagePaths has no use here.
var windowsPackages = map[string]string{
	"/etc/pip.conf":                      `ProgramData\pip\pip.ini`,
	"/etc/uv/uv.toml":                    `ProgramData\uv\uv.toml`,
	"/etc/conda/.condarc":                `ProgramData\conda\.condarc`,
	"/etc/npmrc":                         `ProgramData\Iglu\public\npmrc`,
	"/etc/opt/NuGet/Config/NuGet.Config": `Program Files (x86)\NuGet\Config\NuGet.Config`,
	"/etc/maven/settings.xml":            `ProgramData\Iglu\public\maven.xml`,
	"/usr/lib/R/etc/Rprofile.site":       `ProgramData\Iglu\public\Rprofile.site`,
	// cargo reads it for any project below that folder, which only administrators
	// may change, unlike C:\ itself.
	"/.cargo/config.toml": `Users\.cargo\config.toml`,
}

// windowsExtensions is on drive C: what agentapi.TemplateExtensions is on Linux.
const windowsExtensions = `Program Files\Iglu\extensions`

// The command line of VS Code, and the bash of Git for Windows, on drive C:.
const (
	windowsEditor = `Program Files\Microsoft VS Code\bin\code.cmd`
	windowsBash   = `Program Files\Git\bin\bash.exe`
)

// onDrive is where a path of drive C: is.
func (w *Windows) onDrive(name string) string {
	return filepath.Join(w.Public, "../../..", filepath.FromSlash(strings.ReplaceAll(name, `\`, "/")))
}

// onWindows puts the places of a Windows igloo into text made for Linux.
func (w *Windows) onWindows(s string) string {
	public, run := filepath.ToSlash(w.Public), filepath.ToSlash(w.Run)
	return strings.NewReplacer(
		"cat "+agentapi.CredsDir+"/cargo", "cmd /c type "+strings.ReplaceAll(run, "/", `\\`)+`\\creds\\cargo`, // in TOML
		agentapi.CredsDir, run+"/creds",
		systemCAs, public+"/ca.pem",
		"/etc/iglu/data/", public+"/data/",
		"/etc/iglu/data", public+"/data",
		"/home/dev/", filepath.ToSlash(w.Home)+"/",
		odbcDrivers["postgres"], "PostgreSQL Unicode(x64)",
		odbcDrivers["mysql"], "MariaDB ODBC 3.2 Driver",
		oracleDriver, "Oracle in instantclient_23_26", // its installer names it after its folder
		dataHelper, `"`+strings.ReplaceAll(agentapi.WindowsPrograms, `\`, "/")+`/iglu-data.exe"`,
		`"$IGLU_DATA_`, `"$env:IGLU_DATA_`, `,$IGLU_DATA_`, `,$env:IGLU_DATA_`,
	).Replace(s)
}

func (w *Windows) applyConfig(ctx context.Context, cfg agentapi.Config) error {
	if !proxyURL.MatchString(cfg.Proxy) || !noProxyList.MatchString(cfg.NoProxy) {
		return bad{errors.New("the proxy settings are not a plain http URL and host list")}
	}
	if err := agentapi.CheckEnv(cfg.Env); err != nil {
		return bad{err}
	}
	var ders [][]byte
	for _, p := range cfg.Packages {
		if !agentapi.CAPath.MatchString(p.Path) {
			continue
		}
		if !onlyCertificates(p.Content) {
			return bad{fmt.Errorf("%s is not a certificate", p.Path)}
		}
		for rest := []byte(p.Content); ; {
			var b *pem.Block
			if b, rest = pem.Decode(rest); b == nil {
				break
			}
			ders = append(ders, b.Bytes)
		}
	}
	if err := w.Machine.Trust(ders); err != nil {
		return err
	}
	roots, err := w.Machine.Roots()
	if err == nil {
		_, err = replace(filepath.Join(w.Public, "ca.pem"), roots, 0o644)
	}
	if err != nil {
		return err
	}
	if err := w.packages(cfg); err != nil {
		return err
	}
	if err := w.proxy(ctx, cfg); err != nil {
		return err
	}
	allowed := any(nil)
	if cfg.ExtensionsAllowed != nil {
		b, err := allowlist(cfg.ExtensionsAllowed, w.onDrive(windowsExtensions))
		if err != nil {
			return err
		}
		allowed = string(b)
	}
	// code.visualstudio.com/docs/enterprise/policies
	if err := w.Machine.SetValues(codePolicy, map[string]any{"AllowedExtensions": allowed, "TelemetryLevel": "off"}); err != nil {
		return err
	}
	if err := w.Machine.Account(ctx, agentapi.DesktopUser, "", cfg.Sudo); err != nil {
		return err
	}
	return w.signIn(ctx, cfg.Sudo)
}

func (w *Windows) packages(cfg agentapi.Config) error {
	for from, to := range windowsPackages {
		name := w.onDrive(to)
		i := slices.IndexFunc(cfg.Packages, func(p agentapi.PackageFile) bool { return p.Path == from })
		var err error
		if i < 0 {
			_, err = remove(name)
		} else if to := cfg.Packages[i].Link; to != "" {
			if agentapi.PackageLinks[from] != to {
				return bad{fmt.Errorf("%s may not link to %s", from, to)}
			}
			_, err = link(name, filepath.FromSlash(w.onWindows(to)))
		} else if _, err = unlinked(name); err == nil {
			_, err = replace(name, []byte(w.onWindows(cfg.Packages[i].Content)), 0o644)
		}
		if err != nil {
			return err
		}
	}
	if err := w.gradle(cfg); err != nil { // the user may have made something else of the folder, as in a Linux igloo
		slog.Warn("Gradle's init script was not written", "error", err.Error())
	}
	return nil
}

// gradle writes the init script in the user's Gradle home, so through its os.Root (#320).
func (w *Windows) gradle(cfg agentapi.Config) error {
	home, err := os.OpenRoot(w.Home)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	rel, _ := inHome(agentapi.GradleInit)
	i := slices.IndexFunc(cfg.Packages, func(p agentapi.PackageFile) bool { return p.Path == agentapi.GradleInit })
	if i < 0 {
		_, err = removeIn(home, rel)
	} else if err = home.MkdirAll(path.Dir(rel), 0o755); err == nil {
		_, err = replaceIn(home, rel, []byte(w.onWindows(cfg.Packages[i].Content)), 0o644)
	}
	return err
}

// proxy sends the machine's own services and the user's programs through Iglu's
// egress proxy: WinHTTP for the first, the Internet settings, the same for every
// user, for the rest, and variables for what reads neither.
func (w *Windows) proxy(ctx context.Context, cfg agentapi.Config) error {
	host, bypass := strings.TrimPrefix(cfg.Proxy, "http://"), bypassList(cfg.NoProxy)
	if host == "" {
		bypass = ""
	}
	if err := w.Machine.WinHTTP(ctx, host, bypass); err != nil {
		return err
	}
	settings := map[string]any{"ProxyEnable": uint32(0), "ProxyServer": nil, "ProxyOverride": nil}
	if host != "" {
		settings = map[string]any{"ProxyEnable": uint32(1), "ProxyServer": host, "ProxyOverride": bypass}
	}
	return errors.Join(
		w.Machine.SetValues(internetPolicy, map[string]any{"ProxySettingsPerUser": uint32(0)}),
		w.Machine.SetValues(internetSettings, settings))
}

// proxyVars are the proxy's variables for programs the agent starts itself.
func (w *Windows) proxyVars() (out []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for k, v := range upperProxyVars(w.cfg) {
		out = append(out, k+"="+v)
	}
	return out
}

// upperProxyVars leaves out the names in small letters, which are the same
// variables to Windows.
func upperProxyVars(cfg agentapi.Config) map[string]string {
	vars := proxyVars(cfg)
	maps.DeleteFunc(vars, func(k, _ string) bool { return k != strings.ToUpper(k) })
	return vars
}

// sessionEnv is what a session of the user has, for a program that the agent
// starts as them.
func (w *Windows) sessionEnv() (out []string) {
	w.applying.Lock()
	defer w.applying.Unlock()
	for k, v := range w.vars() {
		out = append(out, k+"="+v)
	}
	return out
}

// bypassList turns a NO_PROXY list into Windows' own, which knows host names
// with *, addresses with * and <local>, and no network in CIDR form.
// shortcut: a network that does not end at a dot is left out, so it is reached through the proxy.
func bypassList(noProxy string) string {
	out := []string{"<local>"}
	for _, h := range strings.Split(noProxy, ",") {
		h = strings.TrimSpace(h)
		p, err := netip.ParsePrefix(h)
		switch {
		case h == "":
			continue
		case err == nil && p.Addr().Is4() && p.Bits() > 0 && p.Bits()%8 == 0:
			parts := strings.Split(p.Masked().Addr().String(), ".")[:p.Bits()/8]
			h = strings.Join(parts, ".")
			if p.Bits() < 32 {
				h += ".*"
			}
		case err == nil:
			continue
		case strings.HasPrefix(h, "."):
			h = "*" + h
		}
		out = append(out, h)
	}
	return strings.Join(slices.Compact(out), ";")
}

func (w *Windows) applySecrets(_ context.Context, in agentapi.Secrets) error {
	if err := errors.Join(checkSecrets(in.Secrets), checkCreds(in.Creds)); err != nil {
		return bad{err}
	}
	return w.secretFiles(in)
}

// secretFiles writes the secrets that are files, and the registry sign-ins, where
// Linux igloos have them under /run/iglu.
func (w *Windows) secretFiles(in agentapi.Secrets) error {
	personal, creds, scan := map[string]string{}, map[string]string{}, map[string]string{}
	for _, sec := range in.Secrets {
		if sec.File {
			personal[sec.Name] = sec.Value
		}
	}
	for _, c := range in.Creds {
		creds[c.Name] = c.Content
	}
	if c := personalScan(in.Secrets); c != "" { // for the scan of commits (codequality.go)
		scan["gitleaks.toml"] = strings.ReplaceAll(c, agentapi.CodeQualityDir, filepath.ToSlash(filepath.Join(w.Public, "code-quality")))
	}
	password := w.Password()
	err := w.Machine.SecretFiles(agentapi.DesktopUser, password, w.keyed != password, map[string]map[string]string{
		filepath.Join(w.Run, "personal"): personal, filepath.Join(w.Run, "creds"): creds, filepath.Join(w.Run, "scan"): scan})
	if err == nil && len(personal)+len(creds)+len(scan) > 0 {
		w.keyed = password
	}
	return err
}

func (w *Windows) applyData(_ context.Context, in agentapi.Data) error {
	for _, src := range in.Sources {
		if p := src.Problem(); p != "" {
			return bad{errors.New(p)}
		}
	}
	files := dataFiles(in.Sources)
	for _, s := range in.Sources {
		if s.Type == "oracle" { // Linux igloos have its TNS name alone
			name := slugEnv(s.Slug)
			files[odbcINI] += fmt.Sprintf("[IGLU_%s]\nDescription = %s\nDriver = %s\nServerName = IGLU_%s\n", name, s.Name, oracleDriver, name)
		}
	}
	if err := w.dsns(files[odbcINI]); err != nil {
		return err
	}
	home, err := os.OpenRoot(w.Home)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	for _, dir := range []string{"data", ".iglu", ".iglu/data"} {
		if err := home.Mkdir(dir, 0o755); err != nil && !errors.Is(err, os.ErrExist) { //nolint:gosec // the user's own folders
			return err
		}
	}
	for _, name := range []string{pgService, tnsNames, awsConfig, dataProfile} {
		at := filepath.Join(w.Public, "data", filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(name, "/etc/iglu/data"), path.Dir(dataProfile))))
		if files[name] == "" {
			_, err = remove(at)
		} else {
			_, err = replace(at, []byte(w.onWindows(files[name])), 0o644)
		}
		if err != nil {
			return err
		}
	}
	// In the user's own folder, so through its os.Root (#320).
	old, err := home.Open(".iglu/data")
	if err != nil {
		return err
	}
	names, err := old.Readdirnames(-1)
	if err := errors.Join(err, old.Close()); err != nil {
		return err
	}
	for _, n := range names {
		if files[path.Join(dataJSONDir, n)] == "" {
			if _, err := removeIn(home, filepath.Join(".iglu", "data", n)); err != nil {
				return err
			}
		}
	}
	letters, err := w.letters(in.Sources)
	if err != nil {
		return err
	}
	for p, content := range files {
		rel, mine := inHome(p)
		if !mine {
			continue
		}
		if p == dataReadme {
			content = driveLines(content, in.Sources, letters)
		}
		if _, err := replaceIn(home, filepath.FromSlash(rel), []byte(w.onWindows(content)), 0o644); err != nil {
			return err
		}
	}
	if files[dataReadme] == "" {
		if _, err := removeIn(home, filepath.Join("data", "README.md")); err != nil {
			return err
		}
	}
	return nil
}

// driveLines names each drive's letters where Linux igloos have a folder.
func driveLines(readme string, sources []agentapi.DataSource, letters map[string]string) string {
	for _, s := range sources {
		var at []string
		for _, share := range shares(s) {
			if letter := letters[share.key]; letter != "" {
				at = append(at, "`"+letter+"`")
			}
		}
		if len(shares(s)) > 0 {
			readme = strings.Replace(readme, fmt.Sprintf("- Drive: `/mnt/drives/%s`, also `~/drives/%s`, after the igloo's next restart\n", s.Slug, s.Slug),
				"- Drive: "+cmp.Or(strings.Join(at, ", "), "none, as no letter is left")+"\n", 1)
		}
	}
	return readme
}

// dsns writes the ODBC data sources, which Windows keeps in the registry, from
// the odbc.ini that Linux igloos have. Only those named IGLU_… are Iglu's.
func (w *Windows) dsns(ini string) error {
	want := map[string]map[string]any{}
	var in map[string]any
	for line := range strings.Lines(w.onWindows(ini)) {
		line = strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(line, "["); ok {
			in = map[string]any{}
			want[strings.TrimSuffix(name, "]")] = in
		} else if k, v, ok := strings.Cut(line, " = "); ok && in != nil && !strings.HasPrefix(line, "#") {
			in[k] = v
		}
	}
	have, err := w.Machine.Subkeys(odbcKey)
	if err != nil {
		return err
	}
	for _, name := range have {
		if strings.HasPrefix(name, "IGLU_") {
			if err := errors.Join(w.Machine.DeleteKey(odbcKey+`\`+name), w.Machine.SetValues(odbcNames, map[string]any{name: nil})); err != nil {
				return err
			}
		}
	}
	for name, values := range want {
		driver := values["Driver"].(string)
		dll, err := w.Machine.Value(odbcDriversKey+`\`+driver, "Driver")
		if err != nil {
			return err
		}
		// Without the driver the data source is still listed, and says which it needs.
		values["Driver"] = cmp.Or(dll, driver)
		if err := errors.Join(w.Machine.SetValues(odbcKey+`\`+name, values), w.Machine.SetValues(odbcNames, map[string]any{name: driver})); err != nil {
			return err
		}
	}
	return nil
}

// packageVar is a line of packages.env, as internal/packages writes them.
var packageVar = regexp.MustCompile(`(?m)^([A-Z][A-Z0-9_]*)='?([^'\n]*)'?$`)

// vars are the variables of the user's sessions. As in a Linux igloo, what Iglu
// sets wins over what the repository's file says, and secrets over both.
func (w *Windows) vars() map[string]string {
	out := maps.Clone(w.cfg.Env)
	if out == nil {
		out = map[string]string{}
	}
	maps.Copy(out, upperProxyVars(w.cfg))
	if v, err := os.ReadFile(filepath.Join(w.Languages, ".wrappers", "dotnet"+defaultVersion)); err == nil { // for programs made with it
		out["DOTNET_ROOT"] = filepath.Join(w.Languages, "dotnet", string(v))
	}
	for _, p := range w.cfg.Packages {
		switch p.Path {
		case packageEnv:
			for _, m := range packageVar.FindAllStringSubmatch(p.Content, -1) {
				if m[1] != "EXTENSIONS_GALLERY" {
					out[m[1]] = w.path(m[2])
				}
			}
		case "/etc/npmrc":
			out["NPM_CONFIG_GLOBALCONFIG"] = filepath.Join(w.Public, "npmrc")
		case "/etc/maven/settings.xml": // where Maven has its own settings depends on who installed it
			at := filepath.Join(w.Public, "maven.xml")
			if p.Link != "" {
				at = w.path(p.Link)
			}
			out["MAVEN_ARGS"] = "-gs " + at
		case "/usr/lib/R/etc/Rprofile.site":
			out["R_PROFILE"] = filepath.Join(w.Public, "Rprofile.site")
		}
	}
	for _, v := range dataVars(w.sources, dataFiles(w.sources)) {
		out[v[0]] = w.path(v[1])
	}
	for _, sec := range w.secrets.Secrets {
		if !sec.File {
			out[sec.Name] = sec.Value
		}
	}
	return out
}

// path is a variable's value on Windows, with Windows' own separator when it is
// one of the places onWindows knows.
func (w *Windows) path(v string) string {
	if to := w.onWindows(v); to != v {
		return strings.ReplaceAll(to, "/", `\`)
	}
	return v
}

// Bring gives the user's open sessions what they should have now: the service
// calls it when somebody signs in, and every few minutes for drives that could
// not be connected.
func (w *Windows) Bring(ctx context.Context) {
	w.applying.Lock()
	err := w.setVars()
	w.applying.Unlock()
	if err != nil {
		slog.Error("the desktop session did not get its variables", "event", "agent.session_failed", "error", err.Error())
	}
	w.connect(ctx)
}

func (w *Windows) setVars() error {
	sessions, err := w.Machine.Sessions(agentapi.DesktopUser)
	if err != nil || len(sessions) == 0 {
		return err
	}
	vars, errs := w.vars(), []error(nil)
	for _, id := range sessions {
		errs = append(errs, w.Machine.SetVars(id, vars))
	}
	return errors.Join(errs...)
}

// connect gives the open sessions their drives, takes those away that are not
// attached any more, and notes what went wrong. It answers whether there was a
// session.
func (w *Windows) connect(ctx context.Context) bool {
	w.connecting.Lock()
	defer w.connecting.Unlock()
	w.mu.Lock()
	sources := w.sources
	w.mu.Unlock()
	sessions, err := w.Machine.Sessions(agentapi.DesktopUser)
	var letters map[string]string
	if err == nil && len(sessions) > 0 {
		letters, err = w.letters(sources)
	}
	if err != nil {
		slog.Error("the network drives were not connected", "event", "agent.drives_failed", "error", err.Error())
	}
	if err != nil || len(sessions) == 0 {
		return false
	}
	drives, problems := w.signIns(ctx, sources, letters)
	for _, id := range sessions {
		for slug, list := range drives {
			for _, d := range list {
				if err := w.Machine.Map(id, d); err != nil {
					slog.Warn("a drive was not connected", "event", "agent.drive_failed", "source", slug, "letter", d.Letter, "error", err.Error())
					problems[slug] = err.Error()
				}
			}
		}
		for _, letter := range w.unused(letters) {
			if err := w.Machine.Unmap(id, letter); err != nil {
				slog.Error("a drive was not disconnected", "event", "agent.drive_failed", "letter", letter, "error", err.Error())
			}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.drives = problems
	return true
}

// testDrive tries an attached drive (GET /data/test), and says false for a
// source that is not one.
func (w *Windows) testDrive(ctx context.Context, slug string) (agentapi.DataTest, bool) {
	w.mu.Lock()
	i := slices.IndexFunc(w.sources, func(s agentapi.DataSource) bool { return s.Slug == slug && len(shares(s)) > 0 })
	w.mu.Unlock()
	if i < 0 {
		return agentapi.DataTest{}, false
	}
	if !w.connect(ctx) {
		return agentapi.DataTest{Detail: "A network drive is connected while the desktop is open. Open the desktop, then test again."}, true
	}
	if p := w.state().Drives[slug]; p != "" {
		return agentapi.DataTest{Detail: p}, true
	}
	return agentapi.DataTest{OK: true, Check: "Connection of the drive"}, true
}

// signIns asks Iglu for the sign-in of each attached drive, and says which it
// refused.
func (w *Windows) signIns(ctx context.Context, sources []agentapi.DataSource, letters map[string]string) (drives map[string][]Drive, problems map[string]string) {
	drives, problems = map[string][]Drive{}, map[string]string{}
	for _, s := range sources {
		list := shares(s)
		if len(list) == 0 {
			continue
		}
		user, password, problem := driveSignIn(ctx, w.Broker, s.Slug)
		if problem != "" {
			problems[s.Slug] = problem
			continue
		}
		if d := s.Settings["domain"]; d != "" && !strings.ContainsAny(user, `\@`) {
			user = d + `\` + user
		}
		for _, share := range list {
			if letters[share.key] == "" {
				problems[s.Slug] = "There is no drive letter left. Detach another network drive."
				continue
			}
			drives[s.Slug] = append(drives[s.Slug], Drive{Letter: letters[share.key], Share: share.path, User: user, Password: password, Encrypt: s.Settings["seal"] == "true"})
		}
	}
	return drives, problems
}

// share is one folder of a file server that becomes a drive, and the key its
// letter is remembered under.
type share struct{ key, path string }

// shares are the folders of an attached SMB source: those it allows, or the
// whole share. Iglu sends them with slashes, which the agent turns round.
func shares(s agentapi.DataSource) (out []share) {
	if s.Type != "smb" || s.Settings["unc"] == "" {
		return nil
	}
	root := strings.ReplaceAll(s.Settings["unc"], "/", `\`)
	paths := strings.Split(s.Settings["paths"], "|")
	for _, p := range paths {
		p = strings.Trim(strings.ReplaceAll(p, "/", `\`), `\`)
		at := share{key: s.Slug, path: root}
		if p != "" {
			at = share{key: s.Slug + `\` + p, path: root + `\` + p}
		}
		out = append(out, at)
	}
	return out
}

// lettersFile remembers which letter a drive has, so that it keeps it.
func (w *Windows) lettersFile() string { return filepath.Join(w.State, "drives.json") }

// letters gives each attached drive its letter: the one it had, else the last
// free one from Z back to G, which leaves the first for the machine's own disks.
// When all are in use the rest get none.
func (w *Windows) letters(sources []agentapi.DataSource) (map[string]string, error) {
	all := map[string]string{}
	raw, err := os.ReadFile(w.lettersFile())
	if err == nil {
		err = json.Unmarshal(raw, &all)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	now := map[string]string{}
	var without []string
	for _, s := range sources {
		for _, at := range shares(s) {
			if now[at.key] = all[at.key]; now[at.key] == "" {
				without = append(without, at.key)
			}
		}
	}
	if len(without) == 0 {
		return now, nil
	}
	of := map[string]string{} // whose each letter is
	for key, l := range all {
		of[l] = key
	}
	free := func() string {
		for _, gone := range []bool{false, true} { // else one of a drive that is not attached any more
			for l := 'Z'; l >= 'G'; l-- {
				letter := string(l) + ":"
				if key, used := of[letter]; !used || gone && now[key] == "" {
					delete(all, key)
					return letter
				}
			}
		}
		return ""
	}
	for _, key := range without {
		if letter := free(); letter != "" {
			now[key], all[key], of[letter] = letter, letter, key
		}
	}
	if raw, err = json.Marshal(all); err != nil {
		return nil, err
	}
	return now, writeFile(w.lettersFile(), raw)
}

// unused are the letters of drives that are not attached any more. Their file
// keeps them, in case the drive comes back.
func (w *Windows) unused(now map[string]string) (out []string) {
	all := map[string]string{}
	if raw, err := os.ReadFile(w.lettersFile()); err != nil || json.Unmarshal(raw, &all) != nil {
		return nil
	}
	for key, letter := range all {
		if now[key] == "" {
			out = append(out, letter)
		}
	}
	slices.Sort(out)
	return out
}
