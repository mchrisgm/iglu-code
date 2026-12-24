package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/guac"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
	"github.com/mchrisgm/iglu-code/internal/tunnel"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

// fixture is Alice's Windows igloo, with a practice guacd in front of it. It
// answers for the igloos, the sessions and the rules.
type fixture struct {
	*Service
	pool    *pgxpool.Pool
	tunnels *tunnel.Service
	folder  string
	igloo   string
	people  map[string]string // ids by name

	mu       sync.Mutex
	asked    map[string]string // what guacd was asked for last
	change   func(asked map[string]string)
	signIn   igloos.SignIn
	noSignIn error
	renewed  int
	record   bool
	support  string            // who may open igloos that are not theirs
	guest    workspace.Visitor // what Bob is in the igloo, if he is a guest
	out      bool              // signed out
	used     []string          // whose session was in use
	events   []audit.Event
}

func (f *fixture) DesktopSignIn(context.Context, store.Igloo) (igloos.SignIn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.signIn, f.noSignIn
}

func (f *fixture) RenewDesktop(context.Context, store.Igloo) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renewed++
	return nil
}

func (f *fixture) SessionRecording(context.Context, store.Igloo) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.record, nil
}

func (f *fixture) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (f *fixture) one(t *testing.T, sql string, args ...any) (out string) {
	t.Helper()
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool, err := store.Open(t.Context(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	f := &fixture{Service: New(pool), pool: pool, tunnels: tunnel.New(pool), folder: t.TempDir(), people: map[string]string{}, signIn: igloos.SignIn{Password: "aA1-made-up", CertSHA256: strings.Repeat("ab", 32)}}
	for _, name := range []string{"Alice", "Bob"} {
		f.people[name] = f.one(t, `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name)
	}
	f.igloo = f.one(t, `INSERT INTO igloos (owner_id, name, status, ip, workspace_kind, settings_json) VALUES ($1, 'risk', 'running', '10.0.0.9', 'vm_windows', '{}') RETURNING id::text`, f.people["Alice"])
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		_ = (&guac.Fake{Every: 10 * time.Millisecond, Asked: func(asked map[string]string) {
			f.set(func() {
				f.asked = map[string]string{}
				for k, v := range asked {
					f.asked[k] = v
				}
				if f.change != nil {
					f.change(asked)
				}
			})
		}}).Serve(ctx, ln)
	}()
	f.Igloos, f.Tunnels = f, f.tunnels
	f.Settings = func() (string, string, error) { return ln.Addr().String(), f.folder, nil }
	f.May = func(_ context.Context, session identity.Session, ig store.Igloo) (workspace.Visitor, bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch session.UserID {
		case ig.OwnerID.String():
			return workspace.Visitor{Role: workspace.Owner, Runs: true}, true, nil
		case f.support:
			return workspace.Visitor{Role: workspace.Support, Runs: true}, true, nil
		case f.people["Bob"]:
			return f.guest, f.guest.Role != "", nil
		}
		return workspace.Visitor{}, false, nil
	}
	f.Session = func(_ context.Context, key []byte) (identity.Session, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.out {
			return identity.Session{}, identity.ErrNoSession
		}
		return identity.Session{UserID: string(key)}, nil
	}
	f.Used = func(_ context.Context, key []byte) error {
		f.set(func() { f.used = append(f.used, string(key)) })
		return nil
	}
	f.CheckFile = func(_ context.Context, _, name string, body io.Reader) (downloads.Passed, error) {
		b, err := io.ReadAll(body)
		if err != nil || strings.Contains(name, "secret") {
			return downloads.Passed{Refused: "It holds a secret."}, err
		}
		return downloads.Passed{Body: io.NopCloser(bytes.NewReader(b)), Size: int64(len(b))}, nil
	}
	return f
}

func (f *fixture) session(name string) identity.Session {
	return identity.Session{UserID: f.people[name], Key: []byte(f.people[name])}
}

// browser takes the place of the page.
type browser struct {
	send   chan []byte
	closed chan struct{}
	once   sync.Once
	mu     sync.Mutex
	got    [][]string
}

func (b *browser) Read() ([]byte, error) {
	select {
	case m := <-b.send:
		return m, nil
	case <-b.closed:
		return nil, io.EOF
	}
}

func (b *browser) Write(message []byte) error {
	in, err := guac.Split(message)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, i := range in {
		args, err := guac.Args(i.Raw)
		if err != nil {
			return err
		}
		b.got = append(b.got, append([]string{i.Opcode}, args...))
	}
	return nil
}

func (b *browser) Close() { b.once.Do(func() { close(b.closed) }) }

// ended is the code of Iglu's own ending, or empty.
func (b *browser) ended() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, i := range b.got {
		if i[0] == guac.Notice && i[1] == "ended" {
			return i[2]
		}
	}
	return ""
}

func (b *browser) has(opcode string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.ContainsFunc(b.got, func(i []string) bool { return i[0] == opcode })
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for late := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(late) {
			t.Fatalf("%s did not happen", what)
		}
	}
}

// open starts a desktop for a person. done is closed when Serve returned.
func (f *fixture) open(t *testing.T, name string) (b *browser, done chan struct{}) {
	t.Helper()
	ig, err := f.Find(t.Context(), f.session(name), f.igloo)
	if err != nil {
		t.Fatal(err)
	}
	b, done = &browser{send: make(chan []byte, 64), closed: make(chan struct{})}, make(chan struct{})
	go func() {
		defer close(done)
		f.Serve(t.Context(), Visitor{Session: f.session(name), Screen: Screen{Width: 1280, Height: 800, DPI: 96, Timezone: "Europe/London"},
			Audit: func(_ context.Context, e audit.Event) { f.set(func() { f.events = append(f.events, e) }) }}, ig, b)
	}()
	t.Cleanup(func() { b.Close(); <-done })
	return b, done
}

func (f *fixture) shown(t *testing.T, name string) (*browser, chan struct{}) {
	t.Helper()
	b, done := f.open(t, name)
	eventually(t, "a picture", func() bool { return b.has("cfill") })
	return b, done
}

func (f *fixture) settings(t *testing.T, download, upload string) {
	t.Helper()
	f.exec(t, `UPDATE igloos SET settings_json = jsonb_build_object('features.file_download', $1::text, 'features.file_upload', $2::text)`, download, upload)
}

func (f *fixture) pass(t *testing.T) {
	t.Helper()
	f.tunnels.Recheck()
	if err := f.tunnels.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// Spec §34: the desktop tunnel requires ownership.
func TestADesktopIsForItsOwner(t *testing.T) {
	f := newFixture(t)
	linux := f.one(t, `INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'linux', 'running') RETURNING id::text`, f.people["Alice"])
	for _, c := range []struct {
		name, id string
		want     error
	}{
		{"Alice", f.igloo, nil}, {"Bob", f.igloo, ErrNotFound}, {"Alice", linux, ErrNotFound},
		{"Alice", "00000000-0000-0000-0000-000000000000", ErrNotFound}, {"Alice", "nonsense", ErrNotFound},
	} {
		if _, err := f.Find(t.Context(), f.session(c.name), c.id); !errors.Is(err, c.want) {
			t.Errorf("%s opens %s: %v", c.name, c.id, err)
		}
	}
}

// Spec §34: the desktop tunnel maps clipboard and drive options from policy.
func TestThePoliciesDecideWhatADesktopMayDo(t *testing.T) {
	for _, c := range []struct {
		who, download, upload           string
		noCopy, noPaste, drive, recordd string
		told                            string
	}{
		{"Alice", "on", "on", "false", "false", "true", "", "copy paste files"},
		{"Alice", "on", "off", "false", "true", "false", "", "copy"},
		{"Alice", "off", "on", "true", "false", "false", "", "paste"},
		{"Alice", "approval", "on", "true", "false", "false", "", "paste"},
		{"Alice", "approval", "off", "true", "true", "false", "recorded", "recorded"},
		{"Bob", "on", "on", "true", "true", "false", "recorded", "recorded"},
	} {
		t.Run(c.who+" "+c.download+" "+c.upload, func(t *testing.T) {
			f := newFixture(t)
			f.settings(t, c.download, c.upload)
			f.support, f.record = f.people["Bob"], c.recordd != ""
			b, done := f.shown(t, c.who)
			f.mu.Lock()
			got := []string{f.asked["disable-copy"], f.asked["disable-paste"], f.asked["enable-drive"]}
			recorded := f.asked["recording-name"] != ""
			host, password := f.asked["hostname"], f.asked["password"]
			f.mu.Unlock()
			if want := []string{c.noCopy, c.noPaste, c.drive}; !slices.Equal(got, want) || recorded != f.record {
				t.Errorf("no copy, no paste, drive = %q, want %q; recorded %t", got, want, recorded)
			}
			if host != "10.0.0.9" || password != "aA1-made-up" {
				t.Errorf("guacd was sent to %s with %s", host, password)
			}
			b.Close()
			<-done
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.events) != 2 || f.events[0].Action != "desktop_session.open" || f.events[1].Action != "desktop_session.close" || f.events[1].Details["reason"] != tunnel.Finished {
				t.Fatalf("audited %+v", f.events)
			}
			if d := f.events[0].Details; d["recorded"] != f.record || (d["support"] == true) != (c.who == "Bob") {
				t.Errorf("audited %v", d)
			}
			if got, want := b.got[1], append([]string{guac.Notice, "opened", "risk"}, strings.Fields(c.told)...); !slices.Equal(got, want) {
				t.Errorf("the page was told %q, want %q", got, want)
			}
			for _, i := range b.got {
				if strings.Contains(strings.Join(i, " "), "aA1-made-up") {
					t.Fatalf("the browser got the password in %q", i)
				}
			}
		})
	}
}

func TestADesktopThatCannotOpenSaysWhy(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(t *testing.T, f *fixture)
		want string
	}{
		{"stopped", func(t *testing.T, f *fixture) { f.exec(t, `UPDATE igloos SET status = 'stopped'`) }, "not_running"},
		{"starting", func(t *testing.T, f *fixture) { f.exec(t, `UPDATE igloos SET status = 'starting'`) }, "not_ready"},
		{"quarantined", func(t *testing.T, f *fixture) { f.exec(t, `UPDATE igloos SET status = 'quarantined'`) }, "quarantined"},
		{"no password yet", func(_ *testing.T, f *fixture) { f.noSignIn = igloos.ErrNoDesktop }, "not_ready"},
		{"nowhere to record", func(_ *testing.T, f *fixture) { f.record, f.folder = true, "" }, tunnel.NotRecorded},
		{"guacd cannot record", func(_ *testing.T, f *fixture) {
			f.record, f.Wait = true, 50*time.Millisecond
			f.change = func(asked map[string]string) { asked["recording-path"] = "/nowhere" }
		}, tunnel.NotRecorded},
		{"no guacd", func(_ *testing.T, f *fixture) {
			f.Settings = func() (string, string, error) { return "127.0.0.1:1", f.folder, nil }
		}, "gateway"},
		{"broken settings", func(_ *testing.T, f *fixture) {
			f.Settings = func() (string, string, error) { return "", "", errors.New("no database") }
		}, tunnel.Unreachable},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			c.set(t, f)
			b, done := f.open(t, "Alice")
			<-done
			if got := b.ended(); got != c.want {
				t.Errorf("ended with %q, want %q", got, c.want)
			}
			if b.has("cfill") {
				t.Error("it showed a picture")
			}
			if n := f.one(t, `SELECT (SELECT count(*) FROM desktop_sessions) || ' ' || (SELECT count(*) FROM tunnels WHERE closed_at IS NULL)`); n != "0 0" {
				t.Errorf("left recordings and tunnels: %s", n)
			}
		})
	}
}

func TestAnOpenDesktopIsCut(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(t *testing.T, f *fixture)
		want string
	}{
		{"signed out", func(_ *testing.T, f *fixture) { f.set(func() { f.out = true }) }, tunnel.SignedOut},
		{"downloads turned off", func(t *testing.T, f *fixture) { f.settings(t, "off", "on") }, tunnel.Changed},
		{"must be recorded now", func(_ *testing.T, f *fixture) { f.set(func() { f.record = true }) }, tunnel.Changed},
		{"given to someone else", func(t *testing.T, f *fixture) { f.exec(t, `UPDATE igloos SET owner_id = $1`, f.people["Bob"]) }, tunnel.NotAllowed},
		{"quarantined", func(t *testing.T, f *fixture) { f.exec(t, `UPDATE igloos SET status = 'quarantined'`) }, "quarantined"},
		{"stopped", func(t *testing.T, f *fixture) { f.exec(t, `UPDATE igloos SET status = 'stopped'`) }, "not_running"},
		{"restarted", func(t *testing.T, f *fixture) { f.exec(t, `UPDATE igloos SET status = 'starting'`) }, "not_ready"},
		{"killed", func(t *testing.T, f *fixture) { f.exec(t, `UPDATE tunnels SET killed_at = now()`) }, "killed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.settings(t, "on", "on")
			b, done := f.shown(t, "Alice")
			f.pass(t)
			if got := b.ended(); got != "" {
				t.Fatalf("cut for %s before anything changed", got)
			}
			c.set(t, f)
			f.pass(t)
			<-done
			if got := b.ended(); got != c.want {
				t.Errorf("ended with %q, want %q", got, c.want)
			}
			if endings[c.want] == "" {
				t.Errorf("no words for %s", c.want)
			}
		})
	}
}

// Spec §12.19: a guest sees the desktop that the owner has open, types in it if
// they may, takes nothing out of it, and leaves with its owner.
func TestAGuestJoinsTheOwnersDesktop(t *testing.T) {
	f := newFixture(t)
	f.settings(t, "on", "on")
	f.record = true
	f.guest = workspace.Visitor{Role: workspace.Pair, Runs: true}
	early, over := f.open(t, "Bob")
	<-over
	if got := early.ended(); got != ownerAway {
		t.Fatalf("before the owner opened it: %q", got)
	}
	alice, left := f.shown(t, "Alice")
	pair, done := f.shown(t, "Bob")
	if got, want := pair.got[1], []string{guac.Notice, "opened", "risk", "recorded", "joined"}; !slices.Equal(got, want) {
		t.Errorf("the page was told %q, want %q", got, want)
	}
	for _, i := range [][]string{{"key", "97", "1"}, {"key", "65507", "1"}, {"key", "99", "1"}} { // a, Ctrl+C
		pair.send <- guac.Encode(i...)
	}
	eventually(t, "the owner has what was typed", func() bool { return alice.has("clipboard") })
	if n := f.one(t, `SELECT count(*)::text FROM desktop_sessions`); n != "1" {
		t.Errorf("%s recordings of one desktop", n)
	}

	// As a watcher, or without shared terminals, nothing they press goes in.
	f.set(func() { f.guest.Runs = false })
	f.pass(t)
	<-done
	if got := pair.ended(); got != tunnel.Changed {
		t.Errorf("a changed part ended with %q", got)
	}
	watcher, done := f.shown(t, "Bob")
	if got, want := watcher.got[1], []string{guac.Notice, "opened", "risk", "recorded", "joined", "watch"}; !slices.Equal(got, want) {
		t.Errorf("the page was told %q, want %q", got, want)
	}
	f.mu.Lock()
	if f.asked["read-only"] != "true" {
		t.Errorf("guacd was asked for %v", f.asked)
	}
	f.mu.Unlock()
	alice.Close()
	<-left
	<-done
	if got := watcher.ended(); got != tunnel.OwnerLeft {
		t.Errorf("when the owner left it ended with %q", got)
	}
	if pair.has("clipboard") || watcher.has("clipboard") || watcher.has("error") {
		t.Error("a guest got what was copied")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var opened []string
	for _, e := range f.events {
		if e.Action == "desktop_session.open" {
			opened = append(opened, fmt.Sprint(e.Details["guest"], " ", e.Details["watches"], " ", e.Details["support"], " ", e.Details["owner"] == f.people["Alice"]))
		}
	}
	if want := []string{"<nil> <nil> <nil> false", "pair false <nil> true", "pair true <nil> true"}; !slices.Equal(opened, want) {
		t.Errorf("audited %q, want %q", opened, want)
	}
}

// A desktop that another server holds is gone from the table when it closes.
func TestAGuestLeavesWithAnOwnerOnAnotherServer(t *testing.T) {
	f := newFixture(t)
	f.guest = workspace.Visitor{Role: workspace.Watch}
	f.shown(t, "Alice")
	watcher, done := f.shown(t, "Bob")
	f.pass(t)
	if got := watcher.ended(); got != "" {
		t.Fatalf("ended with %q while the owner is there", got)
	}
	f.exec(t, `UPDATE tunnels SET closed_at = now() WHERE joined_id IS NULL`)
	f.pass(t)
	<-done
	if got := watcher.ended(); got != tunnel.OwnerLeft {
		t.Errorf("ended with %q", got)
	}
}

// drives lists what is left in the folder shared with guacd.
func (f *fixture) left(t *testing.T, folder string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.folder, folder))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestFilesGoThroughTheRulesAndDoNotStay(t *testing.T) {
	f := newFixture(t)
	f.settings(t, "on", "on")
	b, done := f.shown(t, "Alice")
	for i, name := range []string{"plan.txt", "secret.txt"} {
		n := strconv.Itoa(i)
		for _, m := range [][]string{{"file", n, "text/plain", name}, {"blob", n, base64.StdEncoding.EncodeToString([]byte("hello"))}, {"end", n}} {
			b.send <- guac.Encode(m...)
		}
		eventually(t, "the file inside", func() bool {
			got, err := os.ReadFile(filepath.Join(f.folder, "drives", f.left(t, "drives")[0], name)) //nolint:gosec // G304: the test's own folder
			return err == nil && string(got) == "hello"
		})
		b.send <- guac.Encode("mouse", "30", "30", "1")
		eventually(t, "the answer about "+name, func() bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return slices.ContainsFunc(f.events, func(e audit.Event) bool {
				return e.Action == "download.direct" && e.Details["file"] == name && e.Details["app"] == App && (e.Outcome == audit.Denied) == (name == "secret.txt")
			})
		})
	}
	b.Close()
	<-done
	if left := f.left(t, "drives"); len(left) > 0 {
		t.Errorf("left on the drive: %q", left)
	}
	// Spec §4.1: working in the desktop is use of the session, said once a minute.
	if want := []string{f.people["Alice"]}; !slices.Equal(f.used, want) {
		t.Errorf("sessions in use: %q, want %q", f.used, want)
	}
}

func TestADriveThatFillsEndsTheDesktop(t *testing.T) {
	f := newFixture(t)
	f.settings(t, "on", "on")
	f.Every, f.mostDrive = 10*time.Millisecond, 100
	b, done := f.shown(t, "Alice")
	if err := os.WriteFile(filepath.Join(f.folder, "drives", f.left(t, "drives")[0], "big"), make([]byte, 101), 0o600); err != nil {
		t.Fatal(err)
	}
	<-done
	if b.ended() != tunnel.TooMuch || len(f.left(t, "drives")) > 0 {
		t.Errorf("ended with %q, left %q", b.ended(), f.left(t, "drives"))
	}
}

func TestARecordedDesktopIsKeptUntilItsRowGoes(t *testing.T) {
	f := newFixture(t)
	f.record = true
	b, done := f.shown(t, "Alice")
	time.Sleep(50 * time.Millisecond) // some pictures
	b.Close()
	<-done
	file := f.one(t, `SELECT file FROM desktop_sessions WHERE ended_at IS NOT NULL AND bytes > 0 AND igloo_name = 'risk' AND user_id = owner_id`)
	if got, err := os.ReadFile(file); err != nil || !bytes.Contains(got, []byte("cfill")) || filepath.Dir(file) != filepath.Join(f.folder, "recordings") { //nolint:gosec // G304: the test's own folder
		t.Fatalf("%s holds %.80q, %v", file, got, err)
	}
	if err := f.Tend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("Tend removed a recording that is kept: %v", err)
	}
	f.exec(t, `DELETE FROM desktop_sessions`)
	if err := f.Tend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file is still there: %v", err)
	}
	if n := f.one(t, `SELECT count(*)::text FROM desktop_files_gone`); n != "0" {
		t.Errorf("%s files are still to go", n)
	}
}

func TestADesktopEndsWhenItsRecordingStops(t *testing.T) {
	f := newFixture(t)
	f.record, f.Every = true, 30*time.Millisecond
	b, done := f.shown(t, "Alice")
	time.Sleep(150 * time.Millisecond)
	if got := b.ended(); got != "" {
		t.Fatalf("ended with %s while it was recorded", got)
	}
	file := f.one(t, `SELECT file FROM desktop_sessions`)
	if err := errors.Join(os.Rename(file, file+".away"), os.WriteFile(file, []byte("4.sync,1.5;"), 0o600)); err != nil {
		t.Fatal(err)
	}
	<-done
	if got := b.ended(); got != tunnel.NotRecorded {
		t.Errorf("ended with %q", got)
	}
}

// A file that stands still is a fault only when the browser saw more than it.
func TestARecordingHoldsWhatWasSeen(t *testing.T) {
	file := filepath.Join(t.TempDir(), "r")
	body := "4.sync,2.50;" + strings.Repeat("4.nest,1.1;", 200_000) + "4.sync,3.100,1.1;" + strings.Repeat("3.nop;", 300_000)
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	size := int64(len(body))
	for _, c := range []struct {
		name       string
		size, seen int64
		ok         bool
	}{{"it grew", size - 1, 500, true}, {"nothing was seen", size, 0, true}, {"all is in it", size, 100, true}, {"a later picture is not", size, 101, false}} {
		if now, err := holds(file, c.size, c.seen); (err == nil) != c.ok || now != size {
			t.Errorf("%s: %d, %v", c.name, now, err)
		}
	}
	if _, err := holds(file+"x", 0, 0); err == nil {
		t.Error("a missing file holds everything")
	}
}

func TestADesktopThatRefusesItsPasswordGetsANewOne(t *testing.T) {
	f := newFixture(t)
	f.signIn.Password = "" // the practice guacd answers as if it were wrong
	b, done := f.open(t, "Alice")
	<-done
	if !b.has("error") || b.ended() != "" {
		t.Errorf("the page got %q", b.got)
	}
	eventually(t, "a new password", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.renewed == 1 })
}

func TestTendFinishesWhatAServerLeft(t *testing.T) {
	f := newFixture(t)
	f.settings(t, "on", "on")
	f.record = true
	_, _ = f.shown(t, "Alice")
	open := f.left(t, "drives")[0]
	tunnelOf := func(closed any) string {
		return f.one(t, `INSERT INTO tunnels (kind, user_id, igloo_id, opened_at, seen_at, closed_at) VALUES ('desktop', $1, $2, now(), now(), $3) RETURNING id::text`, f.people["Alice"], f.igloo, closed)
	}
	lost := tunnelOf(time.Now())
	recording, other := filepath.Join(f.folder, "recordings", lost), filepath.Join(f.folder, "keep", lost)
	for _, dir := range []string{"drives/" + lost, "drives/not-iglus", "keep"} {
		if err := os.MkdirAll(filepath.Join(f.folder, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.WriteFile(recording, []byte("1234"), 0o600), os.WriteFile(other, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO desktop_sessions (id, igloo_id, igloo_name, owner_id, user_id, started_at, file) VALUES ($1, $2, 'risk', $3, $3, now(), $4)`, lost, f.igloo, f.people["Alice"], recording)
	f.exec(t, `INSERT INTO desktop_files_gone (file) VALUES ($1)`, other)
	if err := f.Tend(t.Context()); err == nil || !strings.Contains(err.Error(), "is no recording") {
		t.Errorf("Tend took a file that is not a recording: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("it deleted that file: %v", err)
	}
	if got := f.one(t, `SELECT bytes || ' ' || (ended_at IS NOT NULL) FROM desktop_sessions WHERE id = $1`, lost); got != "4 true" {
		t.Errorf("the lost recording is %s", got)
	}
	want := []string{open, "not-iglus"}
	slices.Sort(want)
	if got := f.left(t, "drives"); !slices.Equal(got, want) {
		t.Errorf("drives left %q, want %q", got, want)
	}
}

// Spec §34: session recording follows the requirement; §12.18: only a command
// auditor reads one, and each read is in the audit log before it is answered.
func TestEachReadOfARecordingIsAuditedFirst(t *testing.T) {
	f := newFixture(t)
	f.record = true
	b, done := f.shown(t, "Alice")
	id := f.one(t, `SELECT id::text FROM desktop_sessions`)
	var wrote []audit.Event
	write := func(_ context.Context, e ...audit.Event) error { wrote = append(wrote, e...); return nil }
	f.Log = write
	q := Query{Igloo: f.igloo, From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Hour), Limit: 50, Reason: "Incident 4711, ask of security"}
	if _, err := f.Play(t.Context(), id, q.Reason, audit.Event{}); !errors.As(err, new(Invalid)) {
		t.Errorf("an open session plays: %v", err)
	}
	b.Close()
	<-done
	for name, change := range map[string]func(q *Query){
		"no reason": func(q *Query) { q.Reason = "  short  " }, "everyone": func(q *Query) { q.Igloo = "" },
		"no period": func(q *Query) { q.To = q.From }, "no id": func(q *Query) { q.User = "x" }, "too many": func(q *Query) { q.Limit = 201 },
	} {
		bad := q
		change(&bad)
		if _, err := f.List(t.Context(), bad, audit.Event{}); !errors.As(err, new(Invalid)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := f.Play(t.Context(), id, "short", audit.Event{}); !errors.As(err, new(Invalid)) {
		t.Errorf("plays without a reason: %v", err)
	}
	f.Log = func(context.Context, ...audit.Event) error { return errors.New("no audit log") }
	if rows, err := f.List(t.Context(), q, audit.Event{}); err == nil || rows != nil {
		t.Errorf("an unaudited list: %v, %v", rows, err)
	}
	if r, err := f.Play(t.Context(), id, q.Reason, audit.Event{}); err == nil || r.Body != nil {
		t.Errorf("an unaudited recording: %v", err)
	}
	if len(wrote) != 0 {
		t.Fatalf("refused reads are in the log: %+v", wrote)
	}
	f.Log = write
	rows, err := f.List(t.Context(), q, audit.Event{})
	if err != nil || len(rows) != 1 || rows[0].OwnerName != "Alice" {
		t.Fatalf("List = %+v, %v", rows, err)
	}
	r, err := f.Play(t.Context(), id, q.Reason, audit.Event{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	got, err := io.ReadAll(r.Body)
	if err != nil || int64(len(got)) != r.Size || !bytes.Contains(got, []byte("4.sync,")) {
		t.Errorf("%d bytes of %d, %v", len(got), r.Size, err)
	}
	if len(wrote) != 2 || wrote[0].Action != "session_recording.list" || wrote[1].Action != "session_recording.read" || wrote[1].TargetID != id || wrote[1].Details["reason"] != q.Reason {
		t.Errorf("audited %+v", wrote)
	}
	if err := os.Remove(rowFile(t, f, id)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Play(t.Context(), id, q.Reason, audit.Event{}); !errors.Is(err, ErrNoFile) {
		t.Errorf("a missing file: %v", err)
	}
}

// Spec §21.1: with a command auditor's yes, recordings join an export. One that
// shows someone else as well is only listed.
func TestAnExportHoldsThePersonsOwnRecordings(t *testing.T) {
	f := newFixture(t)
	folder := t.TempDir()
	f.exec(t, `INSERT INTO desktop_sessions (id, igloo_id, igloo_name, owner_id, user_id, started_at, ended_at, file)
		SELECT v.id::uuid, $1::uuid, v.name, o.id, u.id, now() - v.age::interval, CASE WHEN v.done THEN now() END, $2 || '/' || v.id
		FROM (VALUES ('00000000-0000-0000-0000-000000000001', 'mine', 'Alice', 'Alice', '1 day', true), ('00000000-0000-0000-0000-000000000002', 'helped', 'Alice', 'Bob', '2 days', true),
			('00000000-0000-0000-0000-000000000003', 'theirs', 'Bob', 'Alice', '3 days', true), ('00000000-0000-0000-0000-000000000004', 'open', 'Alice', 'Alice', '4 days', false),
			('00000000-0000-0000-0000-000000000005', 'big', 'Alice', 'Alice', '5 days', true), ('00000000-0000-0000-0000-000000000006', 'lost', 'Alice', 'Alice', '6 days', true),
			('00000000-0000-0000-0000-000000000007', 'not hers', 'Bob', 'Bob', '7 days', true)) v (id, name, owner, visitor, age, done)
		JOIN users o ON o.display_name = v.owner JOIN users u ON u.display_name = v.visitor`, f.igloo, folder)
	for n, size := range map[int]int64{1: 10, 2: 10, 3: 10, 4: 10, 5: mostBytes, 7: 10} {
		file, err := os.Create(fmt.Sprintf("%s/00000000-0000-0000-0000-%012d", folder, n))
		if err == nil {
			err = errors.Join(file.Truncate(size), file.Close()) // takes no room on the disk
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	var wrote []audit.Event
	f.Log = func(_ context.Context, e ...audit.Event) error { wrote = append(wrote, e...); return nil }
	alice := f.one(t, "SELECT id::text FROM users WHERE display_name = 'Alice'")
	why := map[string]any{"for": "personal data export"}
	h, err := f.ForExport(t.Context(), alice, why, audit.Event{})
	if err != nil {
		t.Fatal(err)
	}
	const file = "00000000-0000-0000-0000-000000000001"
	if want := map[string]string{"session_recordings/" + file + ".guac": filepath.Join(folder, file)}; !maps.Equal(h.Files, want) {
		t.Errorf("files %v, want %v", h.Files, want)
	}
	if h.LeftOut != "2 recordings also show another person; 1 recordings did not fit; a command auditor can play them in Iglu; 2 recordings are still being made, or their files are missing" {
		t.Errorf("left out %q", h.LeftOut)
	}
	var listed []map[string]any
	if err := json.Unmarshal(h.Sessions, &listed); err != nil || len(listed) != 6 || listed[0]["igloo"] != "mine" || listed[1]["used_by_them"] != false || listed[2]["own_igloo"] != false || strings.Contains(string(h.Sessions), "Bob") {
		t.Errorf("sessions %s, %v", h.Sessions, err)
	}
	if len(wrote) != 1 || wrote[0].Action != "session_recording.read" || wrote[0].TargetID != alice || wrote[0].Details["count"] != 1 || len(why) != 1 {
		t.Errorf("audited %+v, why %v", wrote, why)
	}
	f.Log = func(context.Context, ...audit.Event) error { return errors.New("no audit log") }
	if h, err := f.ForExport(t.Context(), alice, why, audit.Event{}); err == nil || h.Files != nil {
		t.Errorf("an unaudited export: %+v, %v", h, err)
	}
}

func rowFile(t *testing.T, f *fixture, id string) string {
	t.Helper()
	var key pgtype.UUID
	if err := key.Scan(id); err != nil {
		t.Fatal(err)
	}
	row, err := store.New(f.pool).DesktopSession(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	return row.File
}

func TestAScreenIsMadeToFit(t *testing.T) {
	if got := (Screen{Width: 0, Height: 99999, DPI: 1000, Timezone: "a,b;c"}).fitted(); got != (Screen{Width: 320, Height: 4320, DPI: 288}) {
		t.Errorf("fitted %+v", got)
	}
	want := Screen{Width: 1280, Height: 800, DPI: 96, Timezone: "America/Argentina/Buenos_Aires"}
	if got := want.fitted(); got != want {
		t.Errorf("fitted %+v", got)
	}
}
