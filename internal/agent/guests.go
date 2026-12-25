package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// guestUID is the user of the first guest's editor. Nothing else in the
// igloo has these numbers, so a guest reaches no file of the owner's or of
// another guest.
const guestUID = 60600

// Guests runs what people beside the owner get of their own in the igloo
// (spec §12.19, §20): an editor that holds nothing of the igloo but what the
// owner's editor shows it, and a terminal whose commands are theirs. Each is
// a systemd unit that ends with the agent.
type Guests struct {
	// Dir holds a folder for each person, with their sockets and what their
	// editor writes. It is emptied when they leave.
	Dir string
	// Proxy is the igloo's proxy file, through which the collaboration
	// server is reached.
	Proxy string
	// Rules is what the owner's editor reads of what it must not show
	// (deploy/template/collab/guard.js).
	Rules string
	// Run runs systemd-run and systemctl, on the units below only.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Own gives a folder and what is in it to a user (ownAll outside tests).
	Own func(dir string, uid, gid int) error
	// Dev is the igloo's user (DevOwner outside tests).
	Dev func() (uid, gid int, err error)
	// Listen opens an editor's port (loopback outside tests).
	Listen func(port int) (net.Listener, error)
	// Kernel says why no guest's editor can start here, if so (EditorKernel
	// outside tests).
	Kernel func() error

	changing sync.Mutex // one apply at a time
	mu       sync.Mutex
	last     agentapi.Collab
	hash     string
	slots    map[string]int // by person
	relay    *collabRelay
	windows  map[int64]time.Time // the owner's, by when they opened, with when they last asked
}

// DefaultGuests runs the real systemd.
func DefaultGuests() *Guests {
	return &Guests{Dir: "/var/lib/iglu-guests", Proxy: "/etc/iglu/proxy.env", Rules: "/etc/iglu/collab.json", Own: ownAll, Dev: DevOwner, Listen: loopback,
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput() //nolint:gosec // systemd-run and systemctl with fixed options
		}}
}

// ownAll never follows a link: what the agent has just made has none.
func ownAll(dir string, uid, gid int) error {
	return filepath.WalkDir(dir, func(name string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return lchownPath(name, uid, gid)
	})
}

const unitPrefix = "iglu-guest-"

func guestUnit(app, person string) string { return unitPrefix + app + "-" + person + ".service" }

func (s *Server) setCollab(w http.ResponseWriter, r *http.Request) {
	var req agentapi.Collab
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	if err := checkCollab(req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Guests.apply(r.Context(), req); err != nil {
		slog.Error("the igloo's guests were not applied", "error", err.Error())
		http.Error(w, "the igloo's guests were not applied", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// tokenText is a signed token as it may stand in a header.
var tokenText = regexp.MustCompile(`^[A-Za-z0-9._-]*$`)

func tokenLike(s string) bool { return len(s) <= 4096 && tokenText.MatchString(s) }

func checkCollab(req agentapi.Collab) error {
	if req.Server != "" {
		u, err := url.Parse(req.Server)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" {
			return errors.New("the collaboration server's address is not one")
		}
	}
	if len(req.People) > agentapi.MaxCollabPeople || !tokenLike(req.Token) {
		return errors.New("too many people, or a bad token")
	}
	seen := map[string]bool{}
	for _, p := range req.People {
		if !agentapi.SiteID.MatchString(p.ID) || seen[p.ID] || !tokenLike(p.Token) || !slices.Contains([]string{agentapi.CollabPair, agentapi.CollabWatch, agentapi.CollabSupport}, p.Role) {
			return errors.New("a person is not one, or is named twice")
		}
		if p.Terminal && p.Role == agentapi.CollabWatch {
			return errors.New("someone who watches gets no terminal")
		}
		seen[p.ID] = true
	}
	return nil
}

// apply makes the people in the igloo those of req: what they no longer have
// is stopped and removed before anything new starts.
func (g *Guests) apply(ctx context.Context, req agentapi.Collab) error {
	g.changing.Lock()
	defer g.changing.Unlock()
	g.mu.Lock()
	before, relay, first := g.last, g.relay, g.slots == nil
	g.hash = "changing" // until all is as asked; "" would say that nobody was ever here
	g.mu.Unlock()
	if first {
		if err := g.clear(ctx); err != nil {
			return err
		}
	}
	anew := relay == nil || before.Server != req.Server || before.Token != req.Token
	var gone []string
	kept := map[string]agentapi.CollabPerson{}
	for _, p := range g.present() {
		i := slices.IndexFunc(req.People, func(q agentapi.CollabPerson) bool { return q.ID == p })
		j := slices.IndexFunc(before.People, func(q agentapi.CollabPerson) bool { return q.ID == p })
		// A guest's editor starts again with the relay that it goes through.
		if i >= 0 && j >= 0 && req.People[i] == before.People[j] && (!anew || req.People[i].Token == "") {
			kept[p] = req.People[i]
			continue
		}
		gone = append(gone, p)
	}
	if anew {
		g.mu.Lock()
		g.relay = nil
		g.mu.Unlock()
		relay.close()
	}
	var errs []error
	for _, p := range gone {
		errs = append(errs, g.remove(ctx, p))
	}
	if err := errors.Join(errs...); err != nil {
		return err // whoever should have left may still be in: Iglu asks again
	}
	rules, err := json.Marshal(map[string]any{"hidden": append([]string{}, req.Hidden...)})
	if err == nil {
		_, err = replace(g.Rules, rules, 0o644)
	}
	if err != nil {
		return err
	}
	g.mu.Lock()
	g.last = agentapi.Collab{Server: req.Server, Token: req.Token, Hidden: req.Hidden}
	if anew && req.Server != "" {
		relay, err := newCollabRelay(req.Server, g.Proxy)
		if err == nil {
			relay.listen = g.Listen
			err = relay.serve(agentapi.CollabPort, req.Token, true)
		}
		if err != nil {
			g.mu.Unlock()
			return err
		}
		g.relay = relay
	}
	g.mu.Unlock()
	for _, p := range req.People {
		if _, ok := kept[p.ID]; !ok {
			if err := g.add(ctx, p); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", p.ID, err))
				continue
			}
		}
		g.mu.Lock()
		g.last.People = append(g.last.People, p)
		g.mu.Unlock()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	g.hash = agentapi.CollabHash(req)
	return nil
}

// present are the people who have a slot, in no order.
func (g *Guests) present() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Collect(maps.Keys(g.slots))
}

// clear removes what an agent that ended badly left.
func (g *Guests) clear(ctx context.Context) error {
	if out, err := g.Run(ctx, "systemctl", "stop", unitPrefix+"*"); err != nil {
		return fmt.Errorf("systemctl stop: %w: %s", err, tail(out))
	}
	if err := os.RemoveAll(g.Dir); err != nil {
		return err
	}
	if err := os.MkdirAll(g.Dir, 0o711); err != nil { //nolint:gosec // G301: each person's folder below is theirs alone
		return err
	}
	g.mu.Lock()
	g.slots = map[string]int{}
	g.mu.Unlock()
	return os.Chmod(g.Dir, 0o711) //nolint:gosec // G302: as above, whatever the umask
}

// add starts what p has. Its folder is made anew.
func (g *Guests) add(ctx context.Context, p agentapi.CollabPerson) error {
	g.mu.Lock()
	slot := 0
	for used := slices.Collect(maps.Values(g.slots)); slices.Contains(used, slot); {
		slot++
	}
	g.slots[p.ID] = slot
	relay := g.relay
	g.mu.Unlock()
	dir := filepath.Join(g.Dir, p.ID)
	if err := os.Mkdir(dir, 0o711); err != nil { //nolint:gosec // G301: the folders inside are closed
		return err
	}
	if p.Terminal {
		if err := g.terminal(ctx, p, filepath.Join(dir, "terminal")); err != nil {
			return err
		}
	}
	if !p.Editor {
		return nil
	}
	if p.Role == agentapi.CollabSupport {
		return g.supportEditor(ctx, p, filepath.Join(dir, "editor"))
	}
	if relay == nil || p.Token == "" {
		return nil
	}
	port := agentapi.CollabGuestPorts + slot
	if err := relay.serve(port, p.Token, false); err != nil {
		return err
	}
	return g.editor(ctx, p, filepath.Join(dir, "editor"), slot, port)
}

// guestSettings are a guest's editor's. What matters is refused elsewhere:
// by the sandbox, and by the owner's editor.
func guestSettings(port int) []byte {
	out, _ := json.MarshalIndent(map[string]any{
		"oct.serverUrl": "http://127.0.0.1:" + strconv.Itoa(port), "oct.alwaysAskToOverrideServerUrl": false,
		"security.workspace.trust.enabled": false, "workbench.startupEditor": "none", "workbench.enableExperiments": false,
		"extensions.autoUpdate": false, "extensions.autoCheckUpdates": false, "telemetry.telemetryLevel": "off", "git.enabled": false,
		"chat.disableAIFeatures": true, "update.mode": "none", "window.menuBarVisibility": "compact",
	}, "", "  ") // text and numbers: it cannot fail
	return out
}

// editor starts a guest's own editor, inside GuestEditor's sandbox.
func (g *Guests) editor(ctx context.Context, p agentapi.CollabPerson, dir string, slot, port int) error {
	for _, d := range []string{"editor/User", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return err
		}
	}
	uid := guestUID + slot
	if err := errors.Join(writeFile(filepath.Join(dir, "editor/User/settings.json"), guestSettings(port)),
		writeFile(filepath.Join(dir, "code-server.yaml"), []byte("auth: none\n")), g.Own(dir, uid, uid)); err != nil {
		return err
	}
	return g.start(ctx, guestUnit("editor", p.ID), "VS Code", []string{"MemoryMax=2G", "TasksMax=300", "NoNewPrivileges=yes"},
		"/usr/local/bin/iglu-agent", "guest-editor", "-dir", dir, "-uid", strconv.Itoa(uid), "-port", strconv.Itoa(port), "-role", p.Role)
}

// asDevEnv is what programs that dev runs find.
func asDevEnv(p agentapi.CollabPerson) []string {
	return []string{"EnvironmentFile=-/etc/iglu/proxy.env", "EnvironmentFile=-/etc/iglu/packages.env", "WorkingDirectory=/home/dev/work",
		"Environment=HOME=/home/dev USER=dev LOGNAME=dev IGLU_SESSION_USER=" + p.ID}
}

// Units have neutral descriptions, because everyone in the igloo can list them
// and an investigation is not told to its owner (spec §20).
//
// supportEditor starts an editor for support staff: the igloo's own, as its
// user, so that what they type in its terminals is recorded as theirs.
func (g *Guests) supportEditor(ctx context.Context, p agentapi.CollabPerson, dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	uid, gid, err := g.Dev()
	if err == nil {
		err = g.Own(dir, uid, gid)
	}
	if err != nil {
		return err
	}
	return g.start(ctx, guestUnit("editor", p.ID), "VS Code", append(asDevEnv(p), "User=dev", "Group=dev"),
		"/usr/bin/code-server", "--config", filepath.Join(dir, "code-server.yaml"), "--auth", "none", "--socket", filepath.Join(dir, "editor.sock"), "--user-data-dir", filepath.Join(dir, "editor"),
		"--disable-telemetry", "--disable-update-check", "--disable-workspace-trust", "--disable-file-downloads", "/home/dev/work")
}

// terminal starts a terminal of the person's own. ttyd opens its socket as
// root, in a folder that dev cannot enter, and then becomes dev: nobody else
// in the igloo can type in it.
func (g *Guests) terminal(ctx context.Context, p agentapi.CollabPerson, dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	uid, gid, err := g.Dev()
	if err != nil {
		return err
	}
	return g.start(ctx, guestUnit("terminal", p.ID), "Terminal", asDevEnv(p),
		"/usr/local/bin/ttyd", "--interface", filepath.Join(dir, "terminal.sock"), "--uid", strconv.Itoa(uid), "--gid", strconv.Itoa(gid), "--writable", "bash", "-l")
}

func (g *Guests) start(ctx context.Context, unit, about string, properties []string, argv ...string) error {
	args := []string{"--quiet", "--collect", "--service-type=exec", "--unit=" + unit, "--description=" + about,
		"--property=BindsTo=iglu-agent.service", "--property=After=iglu-agent.service", "--property=Restart=on-failure", "--property=RestartSec=2"}
	for _, p := range properties {
		args = append(args, "--property="+p)
	}
	if out, err := g.Run(ctx, "systemd-run", append(append(args, "--"), argv...)...); err != nil {
		return fmt.Errorf("systemd-run %s: %w: %s", unit, err, tail(out))
	}
	return nil
}

// remove stops what person has and deletes their folder.
func (g *Guests) remove(ctx context.Context, person string) error {
	g.mu.Lock()
	slot, relay := g.slots[person], g.relay
	g.mu.Unlock()
	for _, app := range []string{"editor", "terminal"} {
		// A unit that is not there, or has ended, cannot be stopped.
		if out, err := g.Run(ctx, "systemctl", "stop", guestUnit(app, person)); err != nil && !strings.Contains(string(out), "not loaded") {
			return fmt.Errorf("systemctl stop %s: %w: %s", guestUnit(app, person), err, tail(out))
		}
	}
	relay.drop(agentapi.CollabGuestPorts + slot)
	if err := os.RemoveAll(filepath.Join(g.Dir, person)); err != nil {
		return err
	}
	g.mu.Lock()
	delete(g.slots, person)
	g.mu.Unlock()
	return nil
}

// Hash names what was last applied, for GET /status.
func (g *Guests) Hash() string {
	if g == nil {
		return ""
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.hash
}

// shares says whether the owner's editor is to be shared from window now: the
// guests are in one of the owner's windows, the newest that still asks.
func (g *Guests) shares(window int64, now time.Time) bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	maps.DeleteFunc(g.windows, func(_ int64, asked time.Time) bool { return now.Sub(asked) > 15*time.Second })
	if g.windows == nil {
		g.windows = map[int64]time.Time{}
	}
	g.windows[window] = now
	return window == slices.Max(slices.Collect(maps.Keys(g.windows))) && g.relay != nil && slices.ContainsFunc(g.last.People, func(p agentapi.CollabPerson) bool { return p.Editor && p.Token != "" })
}

// socketOf is the socket of a person's own app, or nothing.
func (g *Guests) socketOf(person, app string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, p := range g.last.People {
		switch {
		case p.ID != person:
		case app == "vscode" && p.Editor:
			var err error
			if p.Role != agentapi.CollabSupport { // whose editor has no sandbox
				err = g.Kernel()
			}
			return filepath.Join(g.Dir, p.ID, "editor", "editor.sock"), err
		case app == "terminal" && p.Terminal:
			return filepath.Join(g.Dir, p.ID, "terminal", "terminal.sock"), nil
		}
	}
	return "", nil
}

// collabConnect is POST /collab/connect?person=&app=.
func (s *Server) collabConnect(w http.ResponseWriter, r *http.Request) {
	path, err := s.Guests.socketOf(r.URL.Query().Get("person"), r.URL.Query().Get("app"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusPreconditionFailed)
		return
	}
	if path == "" {
		http.Error(w, "that person has no such app here", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	for {
		var d net.Dialer
		conn, err := d.DialContext(ctx, "unix", path)
		if err == nil {
			agentapi.ServeStream(w, r, conn)
			return
		}
		select { // an editor takes a few seconds to start
		case <-ctx.Done():
			slog.Warn("a guest's app does not answer", "app", r.URL.Query().Get("app"), "error", err.Error())
			http.Error(w, "the app does not answer", http.StatusNotFound)
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// guestOf finds the person in a unit's name.
var guestOf = regexp.MustCompile(unitPrefix + `(?:editor|terminal)-([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})\.service`)

// typedBy is whose terminal tty is, by the unit its programs run in, which
// nothing they run can change; empty for the owner's own.
// shortcut: it reads every process for each command typed; keep the terminals known if that ever shows in the agent's use of the processor.
func typedBy(proc string, tty string) string {
	device, ok := deviceOf(tty)
	if !ok {
		return ""
	}
	pids, err := os.ReadDir(proc)
	if err != nil {
		return ""
	}
	for _, d := range pids {
		if _, err := strconv.Atoi(d.Name()); err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join(proc, d.Name(), "stat")) //nolint:gosec // G304: /proc
		if err != nil {
			continue
		}
		// The name, in brackets, may hold anything; the rest is numbers: state, ppid, pgrp, session, tty.
		f := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		if len(f) < 5 || f[4] != strconv.FormatUint(device, 10) {
			continue
		}
		group, err := os.ReadFile(filepath.Join(proc, d.Name(), "cgroup")) //nolint:gosec // G304: as above
		if err != nil {
			continue
		}
		if m := guestOf.FindSubmatch(group); m != nil {
			return string(m[1])
		}
		return ""
	}
	return ""
}
