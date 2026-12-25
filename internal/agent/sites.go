package agent

import (
	"archive/tar"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Sites serves the igloo's hosted sites (spec §24.1, §24.2): a relay from
// the relay port to an app bound to 127.0.0.1, a static server for a live
// folder, and a systemd unit for a managed process. The relay and static
// listeners accept only Iglu's address, as the firewall does.
type Sites struct {
	// Root prefixes unit and state paths; "/" in an igloo.
	Root string
	// Systemctl runs systemctl on iglu-site-* units only.
	Systemctl func(ctx context.Context, args ...string) ([]byte, error)
	// Machine runs the units in a Windows igloo, in place of Systemctl. It is nil in
	// a Linux one.
	Machine Machine
	// Listen opens a site's listener; Dial reaches a port on this machine.
	Listen func(port int) (net.Listener, error)
	Dial   func(ctx context.Context, port int) (net.Conn, error)
	// From holds the only addresses the listeners accept.
	From *Callers

	applying sync.Mutex
	mu       sync.Mutex
	running  map[string]*served
}

type served struct {
	spec    agentapi.SiteSpec
	ln      net.Listener
	srv     *http.Server
	mu      sync.Mutex
	open    map[net.Conn]struct{}
	stopped bool
}

// stop closes the listener and every connection through it, so a site
// that ends is cut off at once.
func (sv *served) stop() {
	_ = sv.ln.Close()
	if sv.srv != nil {
		_ = sv.srv.Close()
	}
	sv.mu.Lock()
	defer sv.mu.Unlock()
	sv.stopped = true
	for c := range sv.open {
		_ = c.Close()
	}
}

func (sv *served) track(c net.Conn, on bool) {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if sv.open == nil {
		sv.open = map[net.Conn]struct{}{}
	}
	if on && sv.stopped {
		_ = c.Close()
	} else if on {
		sv.open[c] = struct{}{}
	} else {
		delete(sv.open, c)
	}
}

// DefaultSites runs real listeners and systemctl.
func DefaultSites(from *Callers) *Sites {
	return &Sites{Root: "/", From: from,
		Systemctl: func(ctx context.Context, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, "systemctl", args...).CombinedOutput() //nolint:gosec // fixed verbs and checked unit names
		},
		Listen: func(port int) (net.Listener, error) { return net.Listen("tcp", fmt.Sprintf(":%d", port)) },
		Dial: func(ctx context.Context, port int) (net.Conn, error) {
			var d net.Dialer
			c, err := d.DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if err != nil {
				// Tools that bind to "localhost" may get only the IPv6 loopback.
				if six, err := d.DialContext(ctx, "tcp", fmt.Sprintf("[::1]:%d", port)); err == nil {
					return six, nil
				}
			}
			return c, err
		},
	}
}

// WindowsSites serves the sites of a Windows igloo, with its files in state.
func WindowsSites(from *Callers, state string, m Machine) *Sites {
	st := DefaultSites(from)
	st.Root, st.Machine = state, m
	return st
}

// sitesState keeps the last request, so a restarted agent serves the same.
const sitesState = "etc/iglu/sites.json"

const unitDir = "etc/systemd/system"

const workDir = "/home/dev/work"

func underWork(p string) bool { return inDir(p, workDir) }

func inDir(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/") && path.Clean(p) == p
}

// check refuses a request the agent will not serve.
func checkSites(req agentapi.SitesRequest) error {
	seen := map[string]bool{}
	ports := map[int]bool{}
	for _, s := range req.Sites {
		switch {
		case !agentapi.SiteID.MatchString(s.ID) || seen[s.ID]:
			return fmt.Errorf("site %q is not an id, or is named twice", s.ID)
		case s.Type == "live_port" && (s.Port < 1 || s.Port > 65535 || s.Relay < agentapi.RelayFirst || s.Relay > agentapi.RelayLast || ports[s.Relay]):
			return fmt.Errorf("site %s: port %d or relay %d is not allowed", s.ID, s.Port, s.Relay)
		case s.Type == "static_live" && (!underWork(s.Folder) || s.Static < agentapi.StaticFirst || s.Static > agentapi.StaticLast || ports[s.Static] || s.Process != nil):
			return fmt.Errorf("site %s: folder %q or port %d is not allowed", s.ID, s.Folder, s.Static)
		case s.Index != "" && !agentapi.IndexName.MatchString(s.Index):
			return fmt.Errorf("site %s: index file %q is not a file name", s.ID, s.Index)
		case s.Type != "live_port" && s.Type != "static_live":
			return fmt.Errorf("site %s: type %q is not served by the agent", s.ID, s.Type)
		}
		if p := s.Process; p != nil {
			if err := agentapi.CheckJobCommand(p.Argv, cmp.Or(p.Workdir, workDir), p.Env); err != nil {
				return fmt.Errorf("site %s: %w", s.ID, err)
			}
		}
		seen[s.ID], ports[s.Relay+s.Static] = true, true
	}
	return nil
}

// quote is one word of a systemd command line.
func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `$$`, `%`, `%%`, "\n", `\n`, "\r", `\r`)
	return `"` + r.Replace(s) + `"`
}

// siteUnit is a managed process's unit: as dev, restarted with backoff, logs
// in the journal. env starts the program, so that nothing in its name means
// anything to systemd, where a leading + runs it as root, and so that the
// folder and the variables are quoted as arguments are. Debian 12's systemd
// knows no RestartSteps and tries again every two seconds.
func siteUnit(s agentapi.SiteSpec) []byte {
	p := s.Process
	var b strings.Builder
	fmt.Fprintf(&b, "# Written by iglu-agent (spec §24.2); changes here are replaced.\n[Unit]\nDescription=Hosted site %s\nAfter=network-online.target\n"+
		"StartLimitIntervalSec=0\n\n[Service]\nUser=dev\nGroup=dev\nEnvironmentFile=-/etc/iglu/proxy.env\nEnvironment=HOME=/home/dev USER=dev\n", s.ID)
	words := []string{"/usr/bin/env", "-C", quote(cmp.Or(p.Workdir, workDir)), "--"}
	for _, k := range slices.Sorted(maps.Keys(p.Env)) {
		words = append(words, quote(k+"="+p.Env[k]))
	}
	for _, a := range p.Argv {
		words = append(words, quote(a))
	}
	fmt.Fprintf(&b, "ExecStart=%s\nRestart=on-failure\nRestartSec=2\nRestartSteps=6\nRestartMaxDelaySec=120\n\n[Install]\nWantedBy=multi-user.target\n", strings.Join(words, " "))
	return []byte(b.String())
}

func (s *Server) listeningPorts(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(agentapi.Ports{Ports: s.listeners()})
}

func (s *Server) applySites(w http.ResponseWriter, r *http.Request) {
	var req agentapi.SitesRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || checkSites(req) != nil {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	got, err := s.Sites.apply(r.Context(), req)
	if err != nil {
		slog.Error("the hosted sites were not applied", "error", err.Error())
		http.Error(w, "the hosted sites were not applied", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(got)
}

// Restore serves the sites of the last request, after the agent restarts.
func (st *Sites) Restore(ctx context.Context) {
	raw, err := os.ReadFile(filepath.Join(st.Root, sitesState)) //nolint:gosec // the agent's own file
	var req agentapi.SitesRequest
	if err != nil || json.Unmarshal(raw, &req) != nil || checkSites(req) != nil {
		return
	}
	if _, err := st.apply(ctx, req); err != nil {
		slog.Error("the hosted sites were not restored", "error", err.Error())
	}
}

// apply brings the sites served in line with req and reports their health.
func (st *Sites) apply(ctx context.Context, req agentapi.SitesRequest) (agentapi.SitesApplied, error) {
	if err := st.processes(ctx, req); err != nil {
		return agentapi.SitesApplied{}, err
	}
	st.mu.Lock()
	if st.running == nil {
		st.running = map[string]*served{}
	}
	want := map[string]agentapi.SiteSpec{}
	for _, s := range req.Sites {
		want[s.ID] = s
	}
	for id, sv := range st.running {
		if w, ok := want[id]; !ok || !reflect.DeepEqual(listenerOf(w), listenerOf(sv.spec)) {
			sv.stop()
			delete(st.running, id)
		}
	}
	out := agentapi.SitesApplied{Sites: []agentapi.SiteState{}}
	var errs []error
	for _, s := range req.Sites {
		if sv := st.running[s.ID]; sv != nil {
			sv.spec = s
			continue
		}
		port := s.Relay + s.Static
		ln, err := st.Listen(port)
		if err != nil {
			errs = append(errs, fmt.Errorf("site %s: port %d: %w", s.ID, port, err))
			continue
		}
		ln = &onlyFrom{Listener: ln, from: st.From}
		sv := &served{spec: s, ln: ln}
		st.running[s.ID] = sv
		if s.Type == "static_live" {
			sv.srv = &http.Server{Handler: staticFolder(st.Root, s.Folder, cmp.Or(s.Index, "index.html"), !s.NoFallback), ReadHeaderTimeout: 10 * time.Second}
			go func() { _ = sv.srv.Serve(ln) }()
		} else {
			go st.relay(sv, s.Port)
		}
	}
	st.mu.Unlock()
	for _, s := range req.Sites {
		out.Sites = append(out.Sites, st.health(ctx, s, errs))
	}
	return out, nil
}

// processes brings the units in line with req and keeps it, one request at a time.
func (st *Sites) processes(ctx context.Context, req agentapi.SitesRequest) error {
	st.applying.Lock()
	defer st.applying.Unlock()
	if err := st.units(ctx, req); err != nil {
		return err
	}
	raw, err := json.Marshal(req)
	if err == nil {
		_, err = replace(filepath.Join(st.Root, sitesState), raw, 0o600)
	}
	return err
}

// listenerOf is what a site's listener depends on: a change restarts it.
func listenerOf(s agentapi.SiteSpec) [6]any {
	return [6]any{s.Type, s.Port, s.Relay + s.Static, s.Folder, s.Index, s.NoFallback}
}

// units writes, enables and restarts managed processes' units, and removes
// those of sites no longer served.
func (st *Sites) units(ctx context.Context, req agentapi.SitesRequest) error {
	if st.Machine != nil {
		return st.windowsUnits(req)
	}
	dir := filepath.Join(st.Root, unitDir)
	wanted, changed := map[string]bool{}, []string{}
	for _, s := range req.Sites {
		if s.Process == nil {
			continue
		}
		unit := "iglu-site-" + s.ID + ".service"
		wanted[unit] = true
		did, err := replace(filepath.Join(dir, unit), siteUnit(s), 0o644)
		if err != nil {
			return err
		}
		if did {
			changed = append(changed, unit)
		}
	}
	have, _ := filepath.Glob(filepath.Join(dir, "iglu-site-*.service"))
	var gone []string
	for _, f := range have {
		if unit := filepath.Base(f); !wanted[unit] {
			gone = append(gone, unit)
		}
	}
	for _, unit := range gone {
		_, _ = st.Systemctl(ctx, "disable", "--now", unit) // a unit already stopped is fine
		if err := os.Remove(filepath.Join(dir, unit)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if len(changed)+len(gone) > 0 {
		if out, err := st.Systemctl(ctx, "daemon-reload"); err != nil {
			return fmt.Errorf("systemctl daemon-reload: %w: %s", err, out)
		}
	}
	for _, unit := range slices.Sorted(maps.Keys(wanted)) {
		args := []string{"enable", "--now", unit}
		if slices.Contains(changed, unit) {
			_, _ = st.Systemctl(ctx, "enable", unit)
			args = []string{"restart", unit}
		}
		if out, err := st.Systemctl(ctx, args...); err != nil {
			slog.Warn("a hosted site's process did not start", "unit", unit, "error", err.Error(), "output", string(out))
		}
	}
	return nil
}

// siteLog is a managed process's output in a Windows igloo, which has no journal.
func (st *Sites) siteLog(unit string) string { return filepath.Join(st.Root, "sites", unit+".log") }

// maxSiteLog is the most that such a log grows to before it starts again.
const maxSiteLog = 10 << 20

// windowsUnits is units in a Windows igloo. Iglu calls every pass, so a process
// starts once the user is signed in.
func (st *Sites) windowsUnits(req agentapi.SitesRequest) error {
	var last agentapi.SitesRequest
	if raw, err := os.ReadFile(filepath.Join(st.Root, sitesState)); err == nil { //nolint:gosec // the agent's own file
		_ = json.Unmarshal(raw, &last)
	}
	old := map[string]*agentapi.SiteProcess{}
	for _, s := range last.Sites {
		if s.Process != nil {
			old["iglu-site-"+s.ID] = s.Process
		}
	}
	for _, s := range req.Sites {
		if s.Process == nil {
			continue
		}
		unit := "iglu-site-" + s.ID
		if was := old[unit]; was != nil && !reflect.DeepEqual(was, s.Process) {
			if err := st.Machine.StopUnit(unit); err != nil {
				return err
			}
		}
		delete(old, unit)
		if err := st.windowsUnit(unit, s.Process); err != nil {
			slog.Warn("a hosted site's process did not start", "unit", unit, "error", err.Error())
		}
	}
	for unit := range old {
		if err := st.Machine.StopUnit(unit); err != nil {
			return err
		}
		if _, err := remove(st.siteLog(unit)); err != nil {
			return err
		}
	}
	return nil
}

func (st *Sites) windowsUnit(unit string, p *agentapi.SiteProcess) error {
	name := st.siteLog(unit)
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	if info, err := os.Stat(name); err == nil && info.Size() > maxSiteLog {
		if err := os.Truncate(name, 0); err != nil {
			return err
		}
	}
	log, err := os.OpenFile(name, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600) //nolint:gosec // the agent's own folder, and a checked id
	if err != nil {
		return err
	}
	return errors.Join(st.Machine.StartUnit(unit, Unit{Args: p.Argv, Dir: onDisk(st.Root, cmp.Or(p.Workdir, workDir)), Env: p.Env, Again: true}, log), log.Close())
}

// health says whether something answers for the site.
func (st *Sites) health(ctx context.Context, s agentapi.SiteSpec, errs []error) agentapi.SiteState {
	for _, err := range errs {
		if strings.HasPrefix(err.Error(), "site "+s.ID+":") {
			return agentapi.SiteState{ID: s.ID, Error: err.Error()}
		}
	}
	if s.Type == "static_live" {
		folder, err := openBelow(onDisk(st.Root, devHome), onDisk(st.Root, s.Folder))
		if err != nil {
			return agentapi.SiteState{ID: s.ID, Error: "the folder " + s.Folder + " does not exist"}
		}
		_ = folder.Close()
		return agentapi.SiteState{ID: s.ID, Up: true}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	c, err := st.Dial(ctx, s.Port)
	if err != nil {
		return agentapi.SiteState{ID: s.ID, Error: fmt.Sprintf("nothing answers on port %d", s.Port)}
	}
	_ = c.Close()
	return agentapi.SiteState{ID: s.ID, Up: true}
}

// relay forwards each connection to the app on 127.0.0.1:port.
func (st *Sites) relay(sv *served, port int) {
	for {
		c, err := sv.ln.Accept()
		if err != nil {
			return
		}
		sv.track(c, true)
		go func() {
			defer sv.track(c, false)
			defer func() { _ = c.Close() }()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			up, err := st.Dial(ctx, port)
			cancel()
			if err != nil {
				return
			}
			defer func() { _ = up.Close() }()
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(up, c); closeWrite(up); done <- struct{}{} }()
			go func() { _, _ = io.Copy(c, up); closeWrite(c); done <- struct{}{} }()
			<-done
			<-done
		}()
	}
}

func closeWrite(c net.Conn) {
	if t, ok := c.(interface{ CloseWrite() error }); ok {
		_ = t.CloseWrite()
	}
}

// onlyFrom drops connections from anyone but Iglu.
type onlyFrom struct {
	net.Listener
	from *Callers
}

func (l *onlyFrom) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if ap, err := netip.ParseAddrPort(c.RemoteAddr().String()); err == nil && l.from.Has(ap.Addr()) {
			return c, nil
		}
		_ = c.Close()
	}
}

// staticFolder serves a live folder (spec §24.2): the index file for a folder,
// and, with fallback, the root one for a missing path without an extension
// (single-page apps); no listings, no dotfiles, and no symlink out of the folder, which
// is itself reached through an os.Root on dev's home under igloo (#331).
func staticFolder(igloo, folder, index string, fallback bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		for _, part := range strings.Split(name, "/") {
			if strings.HasPrefix(part, ".") || shortName(part) {
				http.NotFound(w, r)
				return
			}
		}
		if _, err := filepath.Localize(cmp.Or(name, ".")); err != nil { // Windows has \ between folders too
			http.NotFound(w, r)
			return
		}
		root, err := openBelow(onDisk(igloo, devHome), onDisk(igloo, folder))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer func() { _ = root.Close() }()
		f, fi, err := openFile(root, cmp.Or(name, "."), index)
		if fallback && errors.Is(err, fs.ErrNotExist) && path.Ext(name) == "" {
			f, fi, err = openFile(root, index, index)
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer func() { _ = f.Close() }()
		http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
	})
}

// openFile opens a regular file in root, or a folder's index file.
func openFile(root *os.Root, name, index string) (*os.File, fs.FileInfo, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe there is not waited on
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err == nil && fi.IsDir() {
		_ = f.Close()
		return openFile(root, path.Join(name, index), index)
	}
	if err == nil && !fi.Mode().IsRegular() {
		err = fs.ErrNotExist
	}
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, fi, nil
}

// inWork says whether folder, as Iglu names it, is in the work folder.
func (s *Server) inWork(folder string) bool {
	if s.Windows != nil {
		return underWork(folder)
	}
	return inDir(folder, s.Work.Dir)
}

// snapshot streams a live folder for a published snapshot (spec §24.2): its
// regular files under their paths, skipping dotfiles and symlinks, or a 413
// before anything is sent when it is over the request's limits.
func (s *Server) snapshot(w http.ResponseWriter, r *http.Request) {
	var req agentapi.SnapshotRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || !s.inWork(req.Folder) || req.MaxBytes <= 0 || req.MaxFiles <= 0 {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	home, _ := filepath.EvalSymlinks(filepath.Dir(s.Work.Dir))
	folder := req.Folder
	if s.Windows != nil {
		folder = onDisk("", folder)
	}
	real, err := filepath.EvalSymlinks(folder)
	work, _ := filepath.EvalSymlinks(s.Work.Dir)
	if err != nil || !inDir(filepath.ToSlash(real), filepath.ToSlash(work)) {
		http.Error(w, "The folder "+req.Folder+" does not exist in the work folder.", http.StatusUnprocessableEntity)
		return
	}
	// dev can swap a part of real for a link after the check, or make ~/work
	// one, so it is opened through the home.
	root, err := openBelow(home, real)
	if err != nil {
		http.Error(w, "The folder "+req.Folder+" cannot be read.", http.StatusUnprocessableEntity)
		return
	}
	defer func() { _ = root.Close() }()
	type file struct {
		name string
		size int64
	}
	var files []file
	var total int64
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case name != "." && strings.HasPrefix(d.Name(), "."):
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case !d.Type().IsRegular():
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files, total = append(files, file{name, info.Size()}), total+info.Size()
		if len(files) > req.MaxFiles || total > req.MaxBytes {
			return errTooLarge
		}
		return nil
	})
	if errors.Is(err, errTooLarge) {
		http.Error(w, fmt.Sprintf("The folder holds more than %d files or %d MB. Publish a smaller folder.", req.MaxFiles, req.MaxBytes>>20), agentapi.SnapshotTooLarge)
		return
	}
	if err != nil {
		http.Error(w, "The folder cannot be read: "+err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	tw := tar.NewWriter(w)
	for _, f := range files {
		if err := copyIn(tw, root, f.name, f.name, f.size); err != nil {
			slog.Error("a snapshot could not be streamed", "event", "agent.snapshot_failed", "error", err.Error())
			panic(http.ErrAbortHandler) // the status is sent: a cut stream is how Iglu learns
		}
	}
	if err := tw.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

var errTooLarge = errors.New("over the snapshot's limits")

// copyIn adds one file, with at most the size the walk saw.
func copyIn(tw *tar.Writer, root *os.Root, name, as string, size int64) error {
	f, err := regular(root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)) // dev can swap it after the walk
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := tw.WriteHeader(&tar.Header{Name: as, Mode: 0o644, Size: size, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err = io.CopyN(tw, f, size)
	return err
}
