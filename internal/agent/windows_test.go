package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// fakeMachine is a Windows of maps.
type fakeMachine struct {
	mu       sync.Mutex
	password string
	admin    bool
	keys     map[string]map[string]any
	trusted  [][]byte
	winHTTP  string
	sessions []uint32
	vars     map[uint32]map[string]string
	drives   map[string]Drive
	mapErr   error
	files    map[string]map[string]string // secret files by folder
	opens    string                       // the password that opens them
	newKeys  int                          // how many times they got a new key
	units    map[string]Unit
	rights   bool // of the sign-in that they run in
	starts   int
	ends     map[string]*UnitEnd
	frozen   []string
	run      func(u Unit, out *os.File) *UnitEnd // units end at once, if set

	publishing []string // the steps of a team template
	unready    error
}

func (m *fakeMachine) SignIn(_, _ string, admin bool) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.Contains(m.sessions, 0) && m.rights == admin {
		return false, nil
	}
	if !slices.Contains(m.sessions, 0) {
		m.sessions = append(m.sessions, 0)
	}
	m.rights, m.units = admin, map[string]Unit{}
	return true, nil
}

func (m *fakeMachine) StartUnit(name string, u Unit, out *os.File) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains(m.sessions, 0) {
		return errors.New("the user is not signed in")
	}
	if m.run != nil {
		m.ends = map[string]*UnitEnd{name: m.run(u, out)}
		return nil
	}
	if _, ok := m.units[name]; !ok {
		m.units[name] = u
		m.starts++
	}
	return nil
}

func (m *fakeMachine) StopUnit(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.units, name)
	delete(m.ends, name)
	return nil
}

func (m *fakeMachine) UnitState(name string) (bool, *UnitEnd) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, running := m.units[name]
	return running, m.ends[name]
}

func (m *fakeMachine) FreezeUnit(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.frozen = append(m.frozen, name)
	return nil
}

func (m *fakeMachine) Account(_ context.Context, _, password string, admin bool) error {
	m.password, m.admin = password, admin
	return nil
}

func (m *fakeMachine) SetValues(key string, values map[string]any) error {
	if m.keys[key] == nil {
		m.keys[key] = map[string]any{}
	}
	for k, v := range values {
		if v == nil {
			delete(m.keys[key], k)
		} else {
			m.keys[key][k] = v
		}
	}
	return nil
}

func (m *fakeMachine) Value(key, name string) (string, error) {
	v, _ := m.keys[key][name].(string)
	return v, nil
}

func (m *fakeMachine) Subkeys(key string) (out []string, _ error) {
	for k := range m.keys {
		if name, ok := strings.CutPrefix(k, key+`\`); ok {
			out = append(out, name)
		}
	}
	return out, nil
}

func (m *fakeMachine) DeleteKey(key string) error {
	delete(m.keys, key)
	return nil
}

func (m *fakeMachine) Trust(ders [][]byte) error {
	m.trusted = ders
	return nil
}
func (m *fakeMachine) Roots() ([]byte, error) { return []byte("all roots"), nil }

func (m *fakeMachine) WinHTTP(_ context.Context, proxy, bypass string) error {
	m.winHTTP = proxy + " except " + bypass
	return nil
}

func (m *fakeMachine) Sessions(string) ([]uint32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions, nil
}

func (m *fakeMachine) SetVars(session uint32, vars map[string]string) error {
	m.vars[session] = vars
	return nil
}

func (m *fakeMachine) Map(_ uint32, d Drive) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mapErr != nil {
		return m.mapErr
	}
	m.drives[d.Letter] = d
	return nil
}

func (m *fakeMachine) Unmap(_ uint32, letter string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.drives, letter)
	return nil
}

func (m *fakeMachine) SecretFiles(_, password string, newKey bool, dirs map[string]map[string]string) error {
	m.files, m.opens = dirs, password
	if newKey {
		m.newKeys++
	}
	return nil
}

func (m *fakeMachine) Update(context.Context) (agentapi.Patched, error) {
	return agentapi.Patched{Changed: []agentapi.PackageChange{{Name: "Security update", To: "KB5000001"}}, Restart: true}, nil
}

// signIn opens a session of the user.
func (m *fakeMachine) signIn(id uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions = []uint32{id}
}

func (m *fakeMachine) mapped() map[string]Drive {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.drives)
}

// windowsIgloo is the Windows part of an agent, and a way to call it.
func windowsIgloo(t *testing.T) (*Windows, *fakeMachine, func(path string, in any) (int, string)) {
	t.Helper()
	dir := t.TempDir()
	m := &fakeMachine{keys: map[string]map[string]any{}, vars: map[uint32]map[string]string{}, drives: map[string]Drive{}, units: map[string]Unit{}}
	w := &Windows{Machine: m, Public: filepath.Join(dir, "ProgramData/Iglu/public"), Run: filepath.Join(dir, "ProgramData/Iglu/run"), Home: filepath.Join(dir, "Users/iglu"), State: filepath.Join(dir, "ProgramData/Iglu/state")}
	for _, d := range []string{w.Public, w.Home, w.State} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	server := &Server{SSH: &SSH{State: filepath.Join(w.Public, "ssh"), Now: time.Now, Machine: m}}
	w.routes(server, mux)
	mux.HandleFunc("POST /ssh/session", server.sshSession)
	return w, m, func(path string, in any) (int, string) {
		t.Helper()
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw)))
		return rec.Code, rec.Body.String()
	}
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name) //nolint:gosec // under the test's own folder
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestAWindowsIglooGetsItsSettings(t *testing.T) {
	w, m, post := windowsIgloo(t)
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	firm := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	cfg := agentapi.Config{
		Proxy: "http://10.77.0.1:3128", NoProxy: "localhost,10.77.0.1,10.20.0.0/16,.firm.example,10.4.0.0/14",
		Env: map[string]string{"STAGE": "dev", "PIP_INDEX_URL": "https://elsewhere.example"},
		Packages: []agentapi.PackageFile{
			{Path: "/usr/local/share/ca-certificates/iglu/firm-1.crt", Content: firm},
			{Path: "/etc/pip.conf", Content: "[global]\nindex-url = https://pypi.firm.example/simple\ncert = " + systemCAs + "\n"},
			{Path: "/etc/npmrc", Content: "registry=https://npm.firm.example/\n"},
			{Path: packageEnv, Content: "PIP_INDEX_URL='https://pypi.firm.example/simple'\nNETRC='" + agentapi.CredsDir + "/netrc'\nREQUESTS_CA_BUNDLE='" + systemCAs + "'\n"},
		},
		ExtensionsAllowed: map[string]bool{"ms-python.python": true},
		Sudo:              true,
	}
	m.signIn(2)
	shipped := filepath.Join(w.Public, "../../..", filepath.FromSlash(strings.ReplaceAll(windowsExtensions, `\`, "/")))
	if err := errors.Join(os.MkdirAll(filepath.Dir(shipped), 0o750), os.WriteFile(shipped, []byte("iglu.iglu\r\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if code, body := post("/apply-config", cfg); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if len(m.trusted) != 1 || !bytes.Equal(m.trusted[0], cert.Certificate[0]) || readFile(t, filepath.Join(w.Public, "ca.pem")) != "all roots" {
		t.Errorf("the firm's certificate is not trusted: %d", len(m.trusted))
	}
	const except = "<local>;localhost;10.77.0.1;10.20.*;*.firm.example"
	if m.winHTTP != "10.77.0.1:3128 except "+except {
		t.Errorf("WinHTTP uses %q", m.winHTTP)
	}
	if got := m.keys[internetSettings]; got["ProxyEnable"] != uint32(1) || got["ProxyServer"] != "10.77.0.1:3128" || got["ProxyOverride"] != except || m.keys[internetPolicy]["ProxySettingsPerUser"] != uint32(0) {
		t.Errorf("the Internet settings are %v, %v", got, m.keys[internetPolicy])
	}
	if got := m.keys[codePolicy]; got["AllowedExtensions"] != `{"iglu.iglu":true,"ms-python.python":true}` || got["TelemetryLevel"] != "off" {
		t.Errorf("VS Code's policy is %v", got)
	}
	if !m.admin || m.password != "" {
		t.Errorf("admin %v, and the password was changed to %q", m.admin, m.password)
	}
	pip := readFile(t, filepath.Join(filepath.Dir(filepath.Dir(w.Public)), "pip/pip.ini"))
	if !strings.Contains(pip, "index-url = https://pypi.firm.example/simple") || !strings.Contains(pip, "cert = "+w.Public+"/ca.pem") {
		t.Errorf("pip.ini:\n%s", pip)
	}

	code, body := post("/apply-secrets", agentapi.Secrets{Secrets: []agentapi.Secret{{Name: "API_KEY", Value: "s3cret-value"}, {Name: "STAGE", Value: "prod"}, {Name: "KEY_FILE", Value: "x", File: true}}})
	if code != http.StatusNoContent {
		t.Fatalf("%d %s", code, body)
	}
	vars := m.vars[2]
	for name, want := range map[string]string{
		"PIP_INDEX_URL": "https://pypi.firm.example/simple", "HTTPS_PROXY": "http://10.77.0.1:3128", // Iglu's win over the repository's
		"STAGE": "prod", "API_KEY": "s3cret-value",
		"REQUESTS_CA_BUNDLE":      strings.ReplaceAll(w.Public, "/", `\`) + `\ca.pem`,
		"NPM_CONFIG_GLOBALCONFIG": filepath.Join(w.Public, "npmrc"),
		"NETRC":                   strings.ReplaceAll(w.Run, "/", `\`) + `\creds\netrc`,
	} {
		if vars[name] != want {
			t.Errorf("%s is %q, not %q", name, vars[name], want)
		}
	}
	if _, there := vars["KEY_FILE"]; there {
		t.Error("a secret that is a file is a variable too")
	}

	// Without a proxy nothing goes through one any more, and the file of a
	// package manager that is gone goes too.
	if code, body := post("/apply-config", agentapi.Config{}); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if got := m.keys[codePolicy]["AllowedExtensions"]; got != nil {
		t.Errorf("without a list, VS Code may have only %v", got)
	}
	if got := m.keys[internetSettings]; m.winHTTP != " except " || got["ProxyEnable"] != uint32(0) || got["ProxyServer"] != nil || m.admin {
		t.Errorf("WinHTTP uses %q, the Internet settings are %v, admin %v", m.winHTTP, got, m.admin)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(w.Public)), "pip/pip.ini")); !os.IsNotExist(err) {
		t.Errorf("pip.ini is still there: %v", err)
	}
	if _, there := m.vars[2]["HTTPS_PROXY"]; there {
		t.Error("the session still has the proxy")
	}
	if vars := m.vars[2]; vars["API_KEY"] != "s3cret-value" {
		t.Error("the secrets went with the settings")
	}
}

func TestAWindowsIglooHasSecretsAsFiles(t *testing.T) {
	w, m, post := windowsIgloo(t)
	w.Desktop, _ = fakeRDP(t)
	m.signIn(2)
	secrets := agentapi.Secrets{
		Secrets: []agentapi.Secret{{Name: "KEY_FILE", Value: "the key", File: true}, {Name: "API_KEY", Value: "s3cret-value", Personal: true}},
		Creds:   []agentapi.Cred{{Name: "nuget", Content: "<configuration/>"}, {Name: "cargo", Content: "token"}},
	}
	for _, password := range []string{"a-long-password-1!", "a-long-password-2!"} { // at the next start, or when the desktop refused the first
		if code, body := post("/desktop", agentapi.Desktop{Password: password}); code != http.StatusOK {
			t.Fatalf("%d %s", code, body)
		}
		if code, body := post("/apply-secrets", secrets); code != http.StatusNoContent {
			t.Fatalf("%d %s", code, body)
		}
		scan := strings.ReplaceAll(personalScan(secrets.Secrets), agentapi.CodeQualityDir, w.Public+"/code-quality")
		if want := (map[string]map[string]string{filepath.Join(w.Run, "scan"): {"gitleaks.toml": scan}, filepath.Join(w.Run, "personal"): {"KEY_FILE": "the key"}, filepath.Join(w.Run, "creds"): {"nuget": "<configuration/>", "cargo": "token"}}); !reflect.DeepEqual(m.files, want) || m.opens != password {
			t.Errorf("%s opens the files %v", m.opens, m.files)
		}
	}
	m.newKeys = 0
	if code, _ := post("/apply-secrets", secrets); code != http.StatusNoContent || m.newKeys != 0 {
		t.Errorf("%d: the same password got %d new keys", code, m.newKeys)
	}
	if code, _ := post("/desktop", agentapi.Desktop{Password: "a-long-password-3!"}); code != http.StatusOK || m.opens != "a-long-password-3!" || len(m.files) != 3 || m.newKeys != 1 {
		t.Errorf("%d: a new password does not open the files, %s does", code, m.opens)
	}

	cfg := agentapi.Config{Packages: []agentapi.PackageFile{
		{Path: "/etc/opt/NuGet/Config/NuGet.Config", Link: agentapi.CredsDir + "/nuget"}, {Path: "/etc/maven/settings.xml", Link: agentapi.CredsDir + "/maven"},
		{Path: "/.cargo/config.toml", Content: `credential-provider = "cargo:token-from-stdout cat ` + agentapi.CredsDir + `/cargo"`},
		{Path: agentapi.GradleInit, Content: "new File('" + agentapi.CredsDir + "/gradle')"}, {Path: "/usr/lib/R/etc/Rprofile.site", Content: "options()"},
	}}
	if code, body := post("/apply-config", cfg); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	drive, nuget := filepath.Join(w.Public, "../../.."), "Program Files (x86)/NuGet/Config/NuGet.Config"
	if to, err := os.Readlink(filepath.Join(drive, nuget)); err != nil || to != filepath.Join(w.Run, "creds/nuget") {
		t.Errorf("NuGet's settings lead to %q, %v", to, err)
	}
	creds := strings.ReplaceAll(w.Run, "/", `\\`) + `\\creds\\cargo`
	if got := readFile(t, filepath.Join(drive, "Users/.cargo/config.toml")); got != `credential-provider = "cargo:token-from-stdout cmd /c type `+creds+`"` {
		t.Errorf("cargo asks with %s", got)
	}
	if got := readFile(t, filepath.Join(w.Home, ".gradle/init.d/iglu.init.gradle")); got != "new File('"+w.Run+"/creds/gradle')" {
		t.Errorf("Gradle has %s", got)
	}
	if vars := m.vars[2]; vars["MAVEN_ARGS"] != "-gs "+strings.ReplaceAll(w.Run, "/", `\`)+`\creds\maven` || vars["R_PROFILE"] != filepath.Join(w.Public, "Rprofile.site") || readFile(t, vars["R_PROFILE"]) != "options()" {
		t.Errorf("Maven and R have %q, %q", vars["MAVEN_ARGS"], vars["R_PROFILE"])
	}
	cfg.Packages[0].Link = agentapi.CredsDir + "/cargo"
	if code, _ := post("/apply-config", cfg); code != http.StatusBadRequest {
		t.Errorf("a link to another file: %d", code)
	}
	if code, _ := post("/apply-config", agentapi.Config{}); code != http.StatusOK || readFile(t, filepath.Join(w.Home, ".gradle/init.d/iglu.init.gradle")) != "" {
		t.Error("Gradle's script stayed")
	}
	if _, err := os.Lstat(filepath.Join(drive, nuget)); !os.IsNotExist(err) {
		t.Errorf("NuGet's link stayed: %v", err)
	}
}

func TestAWindowsIglooRefusesWhatIsNotPlain(t *testing.T) {
	_, m, post := windowsIgloo(t)
	for path, in := range map[string]any{
		"/apply-config":  agentapi.Config{Proxy: `http://10.77.0.1:3128" bypass-list="*`},
		"/apply-secrets": agentapi.Secrets{Secrets: []agentapi.Secret{{Name: "PATH=x", Value: "y"}}},
		"/apply-data":    agentapi.Data{Sources: []agentapi.DataSource{{Slug: "../x", Type: "smb"}}},
		"/desktop":       agentapi.Desktop{Password: "short"},
	} {
		if code, body := post(path, in); code != http.StatusBadRequest {
			t.Errorf("%s answered %d %s", path, code, body)
		}
	}
	if code, _ := post("/apply-config", map[string]any{"proxy": "", "unknown": 1}); code != http.StatusBadRequest {
		t.Errorf("an unknown setting was taken: %d", code)
	}
	if len(m.keys) != 0 || m.password != "" {
		t.Errorf("Windows was changed: %v", m.keys)
	}
}

func TestIgluLearnsThatAWindowsIglooHasNothingYet(t *testing.T) {
	w, m, post := windowsIgloo(t)
	fake, sum := fakeRDP(t)
	w.Desktop = fake
	if got := w.state().Missing; !slices.Equal(got, agentapi.DesktopParts) {
		t.Errorf("an agent that just started lacks only %v", got)
	}
	code, body := post("/desktop", agentapi.Desktop{Password: "a-long-password-1!", Sudo: true})
	if code != http.StatusOK || !strings.Contains(body, sum) {
		t.Fatalf("%d %s", code, body)
	}
	if m.password != "a-long-password-1!" || !m.admin || w.Password() != m.password {
		t.Errorf("the user has the password %q, admin %v", m.password, m.admin)
	}
	for path, in := range map[string]any{"/apply-config": agentapi.Config{}, "/apply-secrets": agentapi.Secrets{}, "/apply-data": agentapi.Data{}} {
		if len(w.state().Missing) == 0 {
			t.Errorf("without %s the agent says that it has everything", path)
		}
		if code, body := post(path, in); code >= 300 {
			t.Fatalf("%s: %d %s", path, code, body)
		}
	}
	if got := w.state().Missing; len(got) > 0 {
		t.Errorf("the agent says that it lacks %v", got)
	}
	if m.keys[activation] != nil {
		t.Errorf("activation was changed: %v", m.keys[activation])
	}
	if code, body := post("/desktop", agentapi.Desktop{Password: "a-long-password-1!", ActivationServer: "10.0.0.20"}); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if got := m.keys[activation]["KeyManagementServiceName"]; got != "10.0.0.20" {
		t.Errorf("the activation server is %v", got)
	}
	if apps := w.apps(t.Context()); len(apps) != 1 || apps[0].App != "desktop" || !apps[0].Active {
		t.Errorf("apps %+v", apps)
	}
}

func TestATerminalRunsInWindowsWhileIgluAsksForIt(t *testing.T) {
	w, m, post := windowsIgloo(t)
	w.Desktop, _ = fakeRDP(t)
	desktop := agentapi.Desktop{Password: "a-long-password-1!"}
	with := agentapi.AppsRequest{Apps: []string{"desktop", "terminal"}}
	if code, body := post("/desktop", desktop); code != http.StatusOK || m.units["terminal"].Args != nil {
		t.Fatalf("%d %s, units %v", code, body, m.units)
	}
	if code, body := post("/apps/apply", with); code != http.StatusOK || !strings.Contains(body, `"app":"terminal","active":false`) { // nothing listens here
		t.Errorf("%d %s", code, body)
	}
	if u := m.units["terminal"]; !u.Again || u.Dir != filepath.Join(w.Home, "work") || !slices.Contains(u.Args, "8084") {
		t.Errorf("the terminal is %+v", u)
	}
	// After a restart of the igloo it waits for the user's sign-in.
	m.sessions, m.units, w.password = nil, map[string]Unit{}, ""
	if code, body := post("/apps/apply", with); code != http.StatusOK || len(m.units) > 0 {
		t.Errorf("%d %s, units %v", code, body, m.units)
	}
	if code, body := post("/desktop", desktop); code != http.StatusOK || len(m.units) != 1 {
		t.Errorf("%d %s, units %v", code, body, m.units)
	}
	// Rights that change count at once, in a terminal that starts again.
	if code, body := post("/apply-config", agentapi.Config{Sudo: true}); code != http.StatusOK || !m.rights || len(m.units) != 1 {
		t.Errorf("%d %s, an administrator's sign-in: %v, units %v", code, body, m.rights, m.units)
	}
	if code, body := post("/apps/apply", agentapi.AppsRequest{Apps: []string{"desktop"}}); code != http.StatusOK || len(m.units) > 0 || strings.Contains(body, "terminal") {
		t.Errorf("%d %s, units %v", code, body, m.units)
	}
}

func TestTheSSHServerRunsInWindowsWhileALocalEditorMayConnect(t *testing.T) {
	w, m, post := windowsIgloo(t)
	w.Desktop, _ = fakeRDP(t)
	key := agentapi.SSHSession{PublicKey: sessionPublicKey(t)}
	desktop := agentapi.Desktop{Password: "a-long-password-1!"}
	if code, body := post("/apply-config", agentapi.Config{SSH: true}); code != http.StatusOK || len(m.units) > 0 {
		t.Fatalf("%d %s, units %v", code, body, m.units) // the user is not signed in yet
	}
	if code, _ := post("/ssh/session", key); code != http.StatusConflict {
		t.Errorf("a session of a server that does not run: %d", code)
	}
	if code, body := post("/desktop", desktop); code != http.StatusOK || !slices.Contains(m.units[sshWinUnit].Args, "ssh") || !m.units[sshWinUnit].Again {
		t.Fatalf("%d %s, units %v", code, body, m.units)
	}
	code, body := post("/ssh/session", key)
	if host := readFile(t, filepath.Join(w.Public, "ssh", sshHostKey)); code != http.StatusOK || !strings.Contains(body, `"host_key":"ssh-ed25519 `) || !strings.Contains(host, "PRIVATE KEY") {
		t.Errorf("%d %s", code, body)
	}
	if keys := readFile(t, filepath.Join(w.Public, "ssh", sshKeysName)); !strings.HasPrefix(keys, `restrict,pty,from="192.0.2.1",expiry-time="`) {
		t.Errorf("the keys are %q", keys)
	}
	if code, body := post("/apply-config", agentapi.Config{SSH: true}); code != http.StatusOK || m.starts != 1 {
		t.Errorf("%d %s, started %d times", code, body, m.starts)
	}
	if code, body := post("/apply-config", agentapi.Config{}); code != http.StatusOK || len(m.units) > 0 {
		t.Errorf("%d %s, units %v", code, body, m.units)
	}
	if left, err := os.ReadDir(filepath.Join(w.Public, "ssh")); err != nil || len(left) > 0 {
		t.Errorf("left behind: %v, %v", left, err)
	}
}

func TestAProgramRunsAsTheUserOfAWindowsIgloo(t *testing.T) {
	w, m, post := windowsIgloo(t)
	w.Desktop, _ = fakeRDP(t)
	if _, err := w.As(t.Context(), w.Home, []string{"whoami"}); err == nil {
		t.Error("it ran before the user was signed in")
	}
	if code, body := post("/desktop", agentapi.Desktop{Password: "a-long-password-1!"}); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	for want, end := range map[string]*UnitEnd{"": {}, "exit status 3": {Code: 3}, "exit status 1": {NotStarted: true}, "it was stopped": nil} {
		m.run = func(u Unit, out *os.File) *UnitEnd {
			_, _ = fmt.Fprintf(out, "%s%s in %s", strings.Repeat("x", 70<<10), u.Args[0], u.Dir)
			return end
		}
		out, err := w.As(t.Context(), w.Home, []string{"whoami"})
		if (err == nil) != (want == "") || err != nil && err.Error() != want || len(out) != 64<<10 || !strings.HasSuffix(string(out), "xwhoami in "+w.Home) {
			t.Errorf("%q: %v, %d bytes", want, err, len(out))
		}
	}
	m.run = nil // now it stays
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := w.As(ctx, w.Home, []string{"ping", "-t"}); !errors.Is(err, context.DeadlineExceeded) || len(m.units) > 0 {
		t.Errorf("%v, units %v", err, m.units)
	}
	if left, _ := filepath.Glob(filepath.Join(w.State, "as-user-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestDataSourcesOnWindowsAreInTheRegistry(t *testing.T) {
	w, m, post := windowsIgloo(t)
	m.keys[odbcDriversKey+`\`+odbcDrivers["mssql"]] = map[string]any{"Driver": `C:\Windows\system32\msodbcsql18.dll`}
	m.keys[odbcKey+`\Own`] = map[string]any{"Driver": "x"}
	m.signIn(1)
	sources := []agentapi.DataSource{
		{Slug: "sales-dw", Name: "Sales warehouse", Type: "mssql", Environment: "prod", Classification: "confidential", Mode: "read", AuthMode: "entra_token",
			Host: "sql01.firm.example", Port: 1433, Database: "Sales"},
		{Slug: "risk", Name: "Risk", Type: "postgres", Environment: "uat", Classification: "internal", Mode: "read_write", AuthMode: "user_password",
			Host: "pg.firm.example", Port: 5432, Database: "risk"},
		{Slug: "ledger", Name: "Ledger", Type: "oracle", Environment: "prod", Classification: "internal", Mode: "read", AuthMode: "user_password",
			Host: "ora.firm.example", Port: 1521, Database: "LEDGER"},
		{Slug: "prices", Name: "Prices", Type: "http_api", Environment: "prod", Classification: "public", Mode: "read", AuthMode: "anonymous", URLs: []string{"https://prices.firm.example/v1"}},
	}
	if code, body := post("/apply-data", agentapi.Data{Sources: sources}); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, body)
	}
	got := m.keys[odbcKey+`\IGLU_SALES_DW`]
	if got["Driver"] != `C:\Windows\system32\msodbcsql18.dll` || got["Server"] != "tcp:sql01.firm.example,1433" || got["ApplicationIntent"] != "ReadOnly" || m.keys[odbcNames]["IGLU_SALES_DW"] != odbcDrivers["mssql"] {
		t.Errorf("the data source is %v, listed as %v", got, m.keys[odbcNames])
	}
	public := filepath.ToSlash(w.Public)
	if got := m.keys[odbcKey+`\IGLU_RISK`]; got["Driver"] != "PostgreSQL Unicode(x64)" || got["pqopt"] != "sslrootcert="+public+"/ca.pem" {
		t.Errorf("the PostgreSQL data source is %v", got)
	}
	if got := m.keys[odbcKey+`\IGLU_LEDGER`]; got["Driver"] != "Oracle in instantclient_23_26" || got["ServerName"] != "IGLU_LEDGER" || !strings.HasSuffix(m.vars[1]["TNS_ADMIN"], `\data\oracle`) ||
		!strings.Contains(readFile(t, filepath.Join(w.Public, "data/oracle/tnsnames.ora")), "IGLU_LEDGER =") {
		t.Errorf("the Oracle data source is %v, its names are in %s", got, m.vars[1]["TNS_ADMIN"])
	}
	if pg := readFile(t, filepath.Join(w.Public, "data/pg_service.conf")); !strings.Contains(pg, "sslrootcert="+public+"/ca.pem\n") {
		t.Errorf("pg_service.conf:\n%s", pg)
	}
	if env := readFile(t, filepath.Join(w.Public, "data/iglu-data.sh")); !strings.Contains(env, "IGLU_DATA_RISK_HOST='pg.firm.example'") {
		t.Errorf("iglu-data.sh:\n%s", env)
	}
	if vars := m.vars[1]; vars["IGLU_DATA_RISK_HOST"] != "pg.firm.example" || vars["PGSERVICEFILE"] != strings.ReplaceAll(public, "/", `\`)+`\data\pg_service.conf` {
		t.Errorf("the session has %v", vars)
	}
	readme := readFile(t, filepath.Join(w.Home, "data/README.md"))
	if !strings.Contains(readme, "Sales warehouse") || strings.Contains(readme, "/home/dev") || strings.Contains(readme, "/etc/") {
		t.Errorf("README.md:\n%s", readme)
	}

	if code, body := post("/apply-data", agentapi.Data{Sources: sources[1:2]}); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, body)
	}
	if m.keys[odbcKey+`\IGLU_SALES_DW`] != nil || m.keys[odbcNames]["IGLU_SALES_DW"] != nil || m.keys[odbcKey+`\Own`] == nil {
		t.Errorf("a detached source is still there, or the person's own is gone: %v", m.keys)
	}
	if _, there := m.vars[1]["IGLU_DATA_SALES_DW_HOST"]; there {
		t.Error("the session still has a detached source")
	}
	if code, body := post("/apply-data", agentapi.Data{}); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, body)
	}
	for _, name := range []string{filepath.Join(w.Public, "data/pg_service.conf"), filepath.Join(w.Home, "data/README.md")} {
		if s := readFile(t, name); s != "" {
			t.Errorf("%s is still there:\n%s", name, s)
		}
	}
}

// eventually waits for what the agent does after its answer.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func TestNetworkDrivesOnWindowsGetLetters(t *testing.T) {
	w, m, post := windowsIgloo(t)
	refuse := ""
	w.Broker = func(_ context.Context, r agentapi.DataCredentialRequest) (int, []byte, error) {
		if r.Purpose != agentapi.DriveMountPurpose {
			t.Errorf("the agent asked for %q", r.Purpose)
		}
		if r.Source == refuse {
			return http.StatusForbidden, []byte(`{"message":"Your access to this source has ended."}`), nil
		}
		return http.StatusOK, []byte(`{"username":"svc-iglu","password":"drive-pass"}`), nil
	}
	drive := func(slug, share, paths string) agentapi.DataSource {
		return agentapi.DataSource{Slug: slug, Name: slug, Type: "smb", Environment: "prod", Classification: "internal", Mode: "read", AuthMode: "service",
			Settings: map[string]string{"unc": "//files.firm.example/" + share, "paths": paths, "domain": "FIRM", "seal": "true"}}
	}
	research, legal := drive("research", "research", "q3|q4/drafts"), drive("legal", "legal", "")
	if code, body := post("/apply-data", agentapi.Data{Sources: []agentapi.DataSource{research, legal}}); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, body)
	}
	if readme := readFile(t, filepath.Join(w.Home, "data/README.md")); !strings.Contains(readme, "- Drive: `Z:`, `Y:`") || !strings.Contains(readme, "- Drive: `X:`") {
		t.Errorf("README.md:\n%s", readme)
	}
	if res, isDrive := w.testDrive(t.Context(), "research"); !isDrive || res.OK || !strings.Contains(res.Detail, "Open the desktop") {
		t.Errorf("with the desktop closed the test says %+v", res)
	}
	if len(m.mapped()) != 0 {
		t.Error("a drive was connected with nobody signed in")
	}

	m.signIn(3)
	w.Bring(t.Context())
	got := m.mapped()
	want := Drive{Letter: "Y:", Share: `\\files.firm.example\research\q4\drafts`, User: `FIRM\svc-iglu`, Password: "drive-pass", Encrypt: true}
	if len(got) != 3 || got["Y:"] != want || got["Z:"].Share != `\\files.firm.example\research\q3` || got["X:"].Share != `\\files.firm.example\legal` {
		t.Errorf("the drives are %+v", got)
	}
	if res, _ := w.testDrive(t.Context(), "research"); !res.OK {
		t.Errorf("the test says %+v", res)
	}

	// Detached, its drives go at once; attached again, it has its letters again.
	if code, body := post("/apply-data", agentapi.Data{Sources: []agentapi.DataSource{legal}}); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, body)
	}
	eventually(t, "a detached drive is still connected", func() bool { return slices.Equal(slices.Collect(maps.Keys(m.mapped())), []string{"X:"}) })
	refuse = "legal"
	if code, body := post("/apply-data", agentapi.Data{Sources: []agentapi.DataSource{legal, research}}); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, body)
	}
	eventually(t, "the drive did not come back with its letter", func() bool { return m.mapped()["Z:"].Share == `\\files.firm.example\research\q3` })
	eventually(t, "the refusal is not in the status", func() bool { return w.state().Drives["legal"] == "Your access to this source has ended." })
	// Letters run out: those of drives that are gone are given again, and what is
	// too much gets none, while the rest goes on.
	many := []agentapi.DataSource{legal}
	for i := range 20 {
		many = append(many, drive(fmt.Sprintf("s%02d", i), "s", ""))
	}
	if code, body := post("/apply-data", agentapi.Data{Sources: many}); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, body)
	}
	eventually(t, "20 drives are not connected", func() bool { return len(m.mapped()) == 20 && w.state().Drives["s19"] != "" })
	if got := w.state().Drives; got["s18"] != "" || !strings.Contains(got["s19"], "no drive letter left") || m.mapped()["Z:"].Share == `\\files.firm.example\research\q3` {
		t.Errorf("problems %v", got)
	}
	if code, body := post("/apply-data", agentapi.Data{Sources: []agentapi.DataSource{legal, research}}); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, body)
	}
	eventually(t, "the first drives did not come back", func() bool { return len(m.mapped()) == 3 && w.state().Drives["s19"] == "" })
	if raw := readFile(t, w.lettersFile()); strings.Contains(raw, "drive-pass") {
		t.Error("the password is on the disk")
	}
	m.mu.Lock()
	m.mapErr = os.ErrPermission
	m.mu.Unlock()
	if res, _ := w.testDrive(t.Context(), "research"); res.OK || res.Detail != os.ErrPermission.Error() {
		t.Errorf("the test says %+v", res)
	}
}

// fakeRDP answers like Windows' remote desktop service until TLS stands, and
// gives its address and its certificate's SHA-256.
func fakeRDP(t *testing.T) (addr, sum string) {
	t.Helper()
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				ask := make([]byte, 19)
				if _, err := io.ReadFull(c, ask); err != nil || int(binary.BigEndian.Uint16(ask[2:])) != len(ask) {
					return
				}
				_, _ = c.Write([]byte{3, 0, 0, 19, 14, 0xd0, 0, 0, 0, 0, 0, 2, 0, 8, 0, 2, 0, 0, 0})
				_ = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}).Handshake()
			}()
		}
	}()
	return l.Addr().String(), agentapi.Fingerprint(cert.Certificate[0])
}

func TestTheDesktopsCertificateIsRead(t *testing.T) {
	addr, sum := fakeRDP(t)
	if got, err := DesktopCertificate(t.Context(), addr); err != nil || got != sum {
		t.Errorf("%q, %v", got, err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		_, _ = io.ReadFull(c, make([]byte, 19))
		_, _ = c.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n"))
		_ = c.Close()
	}()
	if got, err := DesktopCertificate(t.Context(), l.Addr().String()); err == nil {
		t.Errorf("a web server's answer gave %q", got)
	}
}

func TestTheUsersProgramsGetNoDrivePassword(t *testing.T) {
	s := &Server{Broker: func(context.Context, agentapi.DataCredentialRequest) (int, []byte, error) {
		return http.StatusOK, []byte(`{"username":"svc-iglu","password":"drive-pass"}`), nil
	}}
	for purpose, want := range map[string]int{agentapi.DriveMountPurpose: http.StatusBadRequest, "connect": http.StatusOK} {
		rec := httptest.NewRecorder()
		s.Socket().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/data-credential", strings.NewReader(`{"source":"research","purpose":"`+purpose+`"}`)))
		if rec.Code != want {
			t.Errorf("purpose %q answered %d %s", purpose, rec.Code, rec.Body)
		}
	}
}

// A policy's lock holds in a Windows igloo too: for the tools that have a
// system-wide file there, and with what was changed put back and reported.
func TestAWindowsIgloosLockedPackageSettingsAreCheckedAgain(t *testing.T) {
	w, _, _ := windowsIgloo(t)
	s := &Server{Windows: w, Files: Files{Home: w.Home, Windows: true}}
	mux := http.NewServeMux()
	w.routes(s, mux)
	give := func(cfg agentapi.Config) {
		t.Helper()
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		if mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/apply-config", bytes.NewReader(raw))); rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	mine := filepath.Join(w.Home, "AppData/Roaming/pip/pip.ini")
	if err := os.MkdirAll(filepath.Dir(mine), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("[global]\nindex-url = https://pypi.org/simple\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := agentapi.Config{PackagesLocked: true, Packages: []agentapi.PackageFile{{Path: "/etc/opt/NuGet/Config/NuGet.Config", Content: "<configuration/>"}}}
	give(cfg)
	for _, o := range windowsOverrides {
		if got := readFile(t, filepath.Join(w.Home, o.path)); got != o.content {
			t.Errorf("%s has %q", o.path, got)
		}
	}
	if got := readFile(t, filepath.Join(w.Public, "../../../Program Files (x86)/NuGet/Config/NuGet.Config")); got != "<configuration/>" {
		t.Errorf("NuGet's file for the computer has %q", got)
	}
	if err := os.Remove(filepath.Join(w.Home, ".npmrc")); err != nil {
		t.Fatal(err)
	}
	s.RecheckLocks()
	if got := s.takeDrift(); !slices.Equal(got, []string{"~/.npmrc"}) {
		t.Errorf("changed settings: %v", got)
	}

	cfg.PackagesLocked = false
	give(cfg)
	if got := readFile(t, mine); !strings.Contains(got, "pypi.org") {
		t.Errorf("the user's own settings did not come back: %q", got)
	}
	if got := readFile(t, filepath.Join(w.Home, ".npmrc")); got != "" {
		t.Errorf("the lock left %q", got)
	}
}

func TestAWindowsIglooStreamsTheAgentsLog(t *testing.T) {
	w, _, post := windowsIgloo(t)
	if code, body := post("/apply-secrets", agentapi.Secrets{Secrets: []agentapi.Secret{{Name: "API_KEY", Value: "s3cr3t-value"}}}); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, body)
	}
	name := filepath.Join(w.State, LogFile)
	add := func(text string) {
		t.Helper()
		f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // under the test's own folder
		if err == nil {
			_, err = f.WriteString(text)
			_ = f.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	add("time=2026-12-25T10:00:00.000+02:00 level=INFO msg=\"the agent is serving\" addr=:8081\n" +
		"time=2026-12-25T10:00:05.000+02:00 level=ERROR msg=\"a drive was not connected\" error=\"s3cr3t-value was refused\"\n")
	mux := http.NewServeMux()
	w.routes(&Server{Windows: w}, mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	read := func(query string) (*json.Decoder, int) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/logs/stream?"+query, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = res.Body.Close() })
		return json.NewDecoder(res.Body), res.StatusCode
	}
	next := func(d *json.Decoder) (l agentapi.LogLine) {
		t.Helper()
		if err := d.Decode(&l); err != nil && err != io.EOF {
			t.Fatal(err)
		}
		return l
	}

	d, _ := read("unit=iglu-agent")
	if l := next(d); l.Level != "INFO" || l.Unit != "iglu-agent" || !l.TS.Equal(time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)) || l.Msg != `msg="the agent is serving" addr=:8081` {
		t.Errorf("the first line is %+v", l)
	}
	if l := next(d); l.Level != "ERROR" || !strings.Contains(l.Msg, "[masked] was refused") {
		t.Errorf("the second line is %+v", l)
	}
	if l := next(d); l.Msg != "" {
		t.Errorf("the stream goes on with %+v", l)
	}
	d, _ = read("unit=iglu-agent&follow=1&since=2026-12-25T08:00:03Z")
	if l := next(d); l.Level != "ERROR" {
		t.Errorf("the first line since then is %+v", l)
	}
	add("time=2026-12-25T10:01:00.000+02:00 level=WARN msg=later\n")
	if l := next(d); l.Level != "WARN" || l.Msg != "msg=later" {
		t.Errorf("what was added is %+v", l)
	}
	if _, code := read("unit=code-server"); code != http.StatusBadRequest {
		t.Errorf("a unit that Windows does not have: %d", code)
	}
}
