package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// shared is Ada's igloo with Bob in it.
type shared struct {
	*fixture
	id, short string
	bob       string // user id
	guest     Guest  // what Bob may do
	in        bool
	cookies   map[string]*http.Cookie // by app
	events    []audit.Event
}

func newShared(t *testing.T, role string, apps ...string) *shared {
	t.Helper()
	f := &shared{fixture: newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"}), in: true, cookies: map[string]*http.Cookie{}}
	f.clock = time.Now()
	_, f.id, f.short = f.person(t, "Ada")
	bob, _, _ := f.person(t, "Bob")
	bob.DisplayName, f.bob = "Bob Brown", bob.UserID
	f.sessions.keys[string(bob.Key)] = bob
	if _, err := f.pool.Exec(t.Context(), `UPDATE igloos SET apps_json = '{"apps":["vscode","jupyterlab","rstudio","terminal"]}', settings_json = '{"features.file_download":"on"}' WHERE id = $1`, f.id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), `WITH c AS (INSERT INTO collab_sessions (igloo_id, started_at, ends_at) VALUES ($1, now(), now() + interval '1 hour') RETURNING id)
		INSERT INTO collab_participants (session_id, user_id, role, invited_at, ends_at, joined_at) SELECT id, $2, $3, now(), now() + interval '1 hour', now() FROM c`, f.id, f.bob, role); err != nil {
		t.Fatal(err)
	}
	f.guest = Guest{Role: role, Apps: apps, Until: f.clock.Add(time.Hour), Page: "/sessions/7"}
	f.Guest = func(_ context.Context, user string, igloo pgtype.UUID) (Guest, bool, error) {
		return f.guest, f.in && user == bob.UserID && igloo.String() == f.id, nil
	}
	f.Hidden = func() (func(string) bool, error) {
		return func(p string) bool { return strings.Contains(p, ".env") || strings.Contains(p, ".git") }, nil
	}
	f.Together = func(context.Context, pgtype.UUID) (Together, error) {
		return Together{Owner: "Ada", Guests: []Present{{ID: f.bob, Name: "Bob Brown", Role: role}, {ID: "9", Name: "Cy", Role: Watch}}}, nil
	}
	f.Record = func(_ context.Context, e audit.Event) error { f.events = append(f.events, e); return nil }
	for _, app := range apps {
		if app == "files" {
			continue
		}
		link, err := f.Open(t.Context(), bob, f.id, browser, app)
		if err != nil {
			t.Fatal(app, err)
		}
		f.cookies[app] = f.do("GET", link, nil).Result().Cookies()[0]
	}
	return f
}

func (f *shared) origin(app string) string { return f.Service.origin(site(f.short, app)) }

// ask sends a request of Bob's from the app's own page.
func (f *shared) ask(method, app, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, f.origin(app)+path, strings.NewReader(body))
	r.Header.Set("User-Agent", browser)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.AddCookie(f.cookies[app])
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, r)
	return rec
}

// Spec §12.19: a guest opens what their invitation gives, for as long as it
// lasts, in their own name, and takes no file and no port with them.
func TestAGuestOpensWhatTheirInvitationGives(t *testing.T) {
	ctx := t.Context()
	f := newShared(t, Pair, "files", "vscode", "jupyterlab")
	f.Hosting = func(context.Context, string) bool { return true }
	var reached []Visitor
	f.Upstream = func(_ store.Igloo, v Visitor) http.Handler {
		reached = append(reached, v)
		return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	}
	bob, _ := f.sessions.SessionByKey(ctx, slices.Collect(func(yield func([]byte) bool) {
		for k, s := range f.sessions.keys {
			if s.UserID == f.bob && !yield([]byte(k)) {
				return
			}
		}
	})[0])
	for app, want := range map[string]error{"terminal": ErrNoApp, "rstudio": ErrNoApp, "files": ErrNoApp} {
		if _, err := f.Open(ctx, bob, f.id, browser, app); !errors.Is(err, want) {
			t.Errorf("opening %s: %v", app, err)
		}
	}
	if len(f.events) != 2 || f.events[0].Actor.UserID != f.bob || f.events[0].Details["guest"] != Pair || f.events[0].Details["support"] != nil {
		t.Fatalf("the start says %+v", f.events)
	}
	for path, want := range map[string]int{"/": 200, "/proxy/3000/": 403, "/vscode-remote-resource?path=/home/dev/work/plan.csv": 403,
		"/vscode-remote-resource?path=/opt/iglu/collab/extensions/x/icon.png": 200, "/vscode-remote-resource?path=/opt/iglu/collab/extensions/../../secret": 403} {
		if got := f.ask("GET", "vscode", path, "").Code; got != want {
			t.Errorf("%s = %d, want %d", path, got, want)
		}
	}
	if want := (Visitor{ID: f.bob, Name: "Bob Brown", Role: Pair, App: "vscode"}); len(reached) == 0 || reached[0] != want {
		t.Errorf("the app was opened for %+v", reached)
	}

	// Their part narrows, then ends.
	f.guest.Apps = []string{"jupyterlab"}
	f.clock = f.clock.Add(socketRecheck)
	if got := f.ask("GET", "vscode", "/", "").Code; got != http.StatusNotFound {
		t.Errorf("an app that is no longer theirs = %d", got)
	}
	f.in = false
	f.clock = f.clock.Add(socketRecheck)
	if got := f.ask("GET", "jupyterlab", "/lab", "").Code; got != http.StatusNotFound {
		t.Errorf("after they left = %d", got)
	}
}

// The browser sends the cookie along from a sibling igloo's page, which is the
// same site, so a request that changes something names the page it is from.
func TestOnlyTheWorkspacesOwnPageChangesThings(t *testing.T) {
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	ada, id, short := f.person(t, "Ada")
	cookie, host := f.enter(t, ada, id), "https://"+short+".ws.example"
	for name, c := range map[string]struct {
		method string
		header http.Header
		want   int
	}{
		"reading":             {"GET", http.Header{"Sec-Fetch-Site": {"same-site"}}, 200},
		"its own page":        {"POST", http.Header{"Origin": {host}}, 200},
		"its page, no Origin": {"POST", http.Header{"Sec-Fetch-Site": {"same-origin"}}, 200},
		"a sibling's page":    {"POST", http.Header{"Origin": {"https://other.ws.example"}, "Sec-Fetch-Site": {"same-site"}}, 403},
		"nobody says":         {"DELETE", http.Header{}, 403},
	} {
		c.header.Set("Cookie", cookie.String())
		if got := f.do(c.method, host+"/api/kernels", c.header).Code; got != c.want {
			t.Errorf("%s = %d, want %d", name, got, c.want)
		}
	}
}

// Spec §12.19: a watch guest cannot edit, whichever way they ask JupyterLab.
func TestWhatAGuestMayDoInJupyterLab(t *testing.T) {
	watch, pair, runs := newShared(t, Watch, "jupyterlab"), newShared(t, Pair, "jupyterlab"), newShared(t, Pair, "jupyterlab")
	runs.guest.Runs = true
	runs.clock = runs.clock.Add(socketRecheck)
	all := map[string]*shared{"watch": watch, "pair": pair, "runs": runs}
	for _, c := range []struct {
		method, path, body string
		may                string // who may
	}{
		{"GET", "/lab", "", "watch pair runs"},
		{"GET", "/lab/tree/work/plan.ipynb", "", "watch pair runs"},
		{"GET", "/static/lab/main.js", "", "watch pair runs"},
		{"GET", "/api/contents", "", "watch pair runs"},
		{"GET", "/api/contents/work/plan.ipynb", "", "watch pair runs"},
		{"GET", "/api/contents/work/plan.ipynb/checkpoints", "", "watch pair runs"},
		{"PUT", "/api/collaboration/session/work/plan.ipynb", "{}", "watch pair runs"},
		{"PUT", "/lab/api/workspaces/default", "{}", "watch pair runs"}, // answered, and not kept
		{"POST", "/api/contents/work", `{"type":"notebook"}`, "pair runs"},
		{"POST", "/api/contents/work", `{"copy_from":"work/plan.ipynb"}`, "pair runs"},
		{"PATCH", "/api/contents/work/plan.ipynb", `{"path":"work/old.ipynb"}`, "pair runs"},
		{"DELETE", "/api/contents/work/plan.ipynb", "", "pair runs"},
		{"PUT", "/api/collaboration/undo_redo/json:notebook:1?action=undo", "", "runs"},
		{"PUT", "/api/collaboration/fork/json:notebook:1", "{}", "runs"},
		{"DELETE", "/api/collaboration/fork/2?merge=true", "", "runs"},
		{"POST", "/api/sessions", `{"path":"work/plan.ipynb"}`, "runs"},
		{"POST", "/api/kernels", "{}", "runs"},
		{"DELETE", "/api/kernels/1", "", "runs"},
		{"PUT", "/api/contents/work/upload.bin", "{}", ""},
		{"DELETE", "/api/contents/work", "", ""},
		{"GET", "/api/contents/.ssh/id_ed25519", "", ""},
		{"GET", "/api/contents/work/.env", "", ""},
		{"GET", "/api/contents/work/../.bashrc", "", ""},
		{"GET", "/api/contents/workshop", "", ""},
		{"POST", "/api/contents/work", `{"copy_from":".ssh/id_ed25519"}`, ""},
		{"POST", "/api/contents/work", `{"copy_from":"work/../.ssh/id_ed25519"}`, ""},
		{"PATCH", "/api/contents/work/plan.ipynb", `{"path":".bashrc","Path":"work/old.ipynb"}`, ""},
		{"PATCH", "/api/contents/work/plan.ipynb", `["work"]`, ""},
		{"PUT", "/api/collaboration/session/work/.env", "{}", ""},
		{"PUT", "/api/collaboration/session/.bashrc", "{}", ""},
		{"GET", "/api/terminals", "", "watch pair runs"},
		{"GET", "/api/terminals/1", "", ""},
		{"POST", "/api/terminals", "", ""},
		{"POST", "/iglu/finish", "{}", ""},
		{"GET", "/iglu/status", "", ""},
		{"POST", "/api/shutdown", "", ""},
		{"PUT", "/lab/api/settings/@jupyterlab/x", "{}", ""},
		{"GET", "/api/fileid/index?path=.bashrc", "", ""},
		{"GET", "/files/work/plan.csv", "", ""},
		{"GET", "/nbconvert/html/work/plan.ipynb", "", ""},
		{"GET", "/lab/../api/terminals", "", ""},
	} {
		for who, f := range all {
			want := 403
			if slices.Contains(strings.Fields(c.may), who) {
				want = 200
			}
			if got := f.ask(c.method, "jupyterlab", c.path, c.body); got.Code != want {
				t.Errorf("%s: %s %s %s = %d, want %d", who, c.method, c.path, c.body, got.Code, want)
			}
		}
	}
	// JupyterLab would follow a link out of what is shared.
	asked := map[string]bool{}
	pair.Linked = func(_ context.Context, ig store.Igloo, p string) (bool, error) {
		asked[p] = true
		if p == "silent" {
			return false, errors.New("no answer")
		}
		return strings.HasPrefix(p, "link"), nil
	}
	for _, c := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/api/contents/work/link/x.py", "", 403},
		{"GET", "/api/contents/work/link/checkpoints", "", 403},
		{"GET", "/api/contents/work/plan.ipynb/checkpoints/a-1", "", 200},
		{"PUT", "/api/collaboration/session/work/link", "{}", 403},
		{"POST", "/api/contents/work", `{"copy_from":"work/link/checkpoints"}`, 403},
		{"PATCH", "/api/contents/work/plan.ipynb", `{"path":"work/link/plan.ipynb"}`, 403},
		{"GET", "/api/contents/work/silent", "", 500},
	} {
		if got := pair.ask(c.method, "jupyterlab", c.path, c.body); got.Code != c.want {
			t.Errorf("%s %s %s = %d, want %d", c.method, c.path, c.body, got.Code, c.want)
		}
	}
	if !asked["plan.ipynb"] || !asked["link/checkpoints"] {
		t.Errorf("asked about %v", asked)
	}
	pair.Linked = nil
	// What a rename names is passed on as it was checked.
	pair.seen = nil
	pair.ask("PATCH", "jupyterlab", "/api/contents/work/plan.ipynb", `{"path":"work/old.ipynb","Path":".bashrc","more":1}`)
	if got, _ := io.ReadAll(pair.seen[0].Body); string(got) != `{"path":"work/old.ipynb"}` {
		t.Errorf("passed on: %s", got)
	}
}

// jupyter stands in for the igloo's own.
func (f *shared) jupyter(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	f.Upstream = func(ig store.Igloo, v Visitor) http.Handler { return f.proxyTo(target, ig, v) }
}

func TestAFolderShowsAGuestOnlyWhatIsShared(t *testing.T) {
	for _, role := range []string{Watch, Pair} {
		f := newShared(t, role, "jupyterlab")
		var who string
		f.jupyter(t, func(w http.ResponseWriter, r *http.Request) {
			who = r.Header.Get(agentapi.JupyterUser)
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/contents/work":
				_, _ = io.WriteString(w, `{"type":"directory","path":"work","writable":true,"content":[{"path":"work/a.py","writable":true,"size":12345678901234567},{"path":"work/.env"},{"path":"notes.md"},{}]}`)
			case "/api/contents/work/a.py":
				_, _ = io.WriteString(w, `{"type":"file","path":"work/a.py","writable":true,"content":"x"}`)
			default:
				_, _ = io.WriteString(w, `[{"id":"checkpoint"}]`)
			}
		})
		rec := f.ask("GET", "jupyterlab", "/api/contents/work", "")
		var folder struct {
			Content []struct {
				Path     string
				Writable bool
				Size     json.Number
			}
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &folder); err != nil || len(folder.Content) != 1 || folder.Content[0].Path != "work/a.py" ||
			folder.Content[0].Writable != (role == Pair) || folder.Content[0].Size != "12345678901234567" {
			t.Errorf("%s: the folder = %v %s", role, err, rec.Body)
		}
		if rec := f.ask("GET", "jupyterlab", "/api/contents/work/a.py", ""); strings.Contains(rec.Body.String(), `"writable":true`) != (role == Pair) {
			t.Errorf("%s: the file = %s", role, rec.Body)
		}
		if rec := f.ask("GET", "jupyterlab", "/api/contents/work/a.py/checkpoints", ""); rec.Body.String() != `[{"id":"checkpoint"}]` {
			t.Errorf("%s: the checkpoints = %s", role, rec.Body)
		}
		if who != f.bob+" Bob%20Brown" {
			t.Errorf("JupyterLab was told it is %q", who)
		}
	}
}

// Spec §12.19: nothing that a person who watches sends changes a document, and
// one who pairs without running code gets in only where JupyterLab guards it.
func TestWhatAGuestSendsToASharedDocument(t *testing.T) {
	all := []string{"\x00\x00a", "\x00\x01b", "\x00\x02c"}
	for name, c := range map[string]struct {
		role          string
		runs, guarded bool
		want          []string
		end           websocket.StatusCode
	}{
		"watch":                {Watch, false, false, []string{"\x00\x00a", "\x01e", "\x00\x00f"}, 4404},
		"pair":                 {Pair, false, true, all, 4404},
		"pair, not guarded":    {Pair, false, false, nil, 1003},
		"pair, and runs code":  {Pair, true, false, all, 4404},
		"watch, and runs code": {Watch, true, true, []string{"\x00\x00a", "\x01e", "\x00\x00f"}, 4404},
	} {
		f := newShared(t, c.role, "jupyterlab")
		f.guest.Runs = c.runs
		got := make(chan string, 9)
		f.jupyter(t, func(w http.ResponseWriter, r *http.Request) {
			if asked := r.Header.Get(agentapi.JupyterGuard) != ""; asked == (c.role == Pair && c.runs) {
				t.Errorf("%s: asked for a guard: %v", name, asked)
			}
			if c.guarded {
				w.Header().Set(agentapi.JupyterGuard, "1")
			}
			room, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = room.CloseNow() }()
			_ = room.Write(r.Context(), websocket.MessageBinary, []byte{0, 2, 'd', 'o', 'c'})
			for range 3 {
				if _, m, err := room.Read(r.Context()); err == nil {
					got <- string(m)
				}
			}
			_ = room.Close(4404, "gone")
		})
		front := httptest.NewServer(f.Service)
		defer front.Close()
		u, _ := url.Parse(f.origin("jupyterlab"))
		conn, resp, err := websocket.Dial(t.Context(), front.URL+"/api/collaboration/room/json:notebook:1?sessionId=2", &websocket.DialOptions{ //nolint:bodyclose // the library's answer has no body to close
			Host: u.Host, HTTPHeader: http.Header{"Origin": {u.String()}, "User-Agent": {browser}, "Cookie": {f.cookies["jupyterlab"].String()}}})
		if err != nil {
			t.Fatal(name, resp, err)
		}
		_, m, err := conn.Read(t.Context())
		if c.want == nil {
			if websocket.CloseStatus(err) != c.end {
				t.Errorf("%s: read %q %v", name, m, err)
			}
			continue
		}
		if err != nil || string(m) != "\x00\x02doc" {
			t.Errorf("%s: read %q %v", name, m, err)
		}
		// Ask, answer with changes, change, save, a long way to write a change, a cursor, ask.
		for _, m := range []string{"\x00\x00a", "\x00\x01b", "\x00\x02c", "\x02save", "\x80\x00\x02d", "\x01e", "\x00\x00f"} {
			if err := conn.Write(t.Context(), websocket.MessageBinary, []byte(m)); err != nil {
				t.Fatal(name, err)
			}
		}
		_, _, err = conn.Read(t.Context())
		if have := []string{<-got, <-got, <-got}; !reflect.DeepEqual(have, c.want) || websocket.CloseStatus(err) != c.end {
			t.Errorf("%s: passed on %q, closed %v", name, have, err)
		}
		_ = conn.CloseNow()
	}
}

// Spec §12.19: what a guest has open closes once they may do less in it.
func TestAGuestWhoMayDoLessLosesTheirConnection(t *testing.T) {
	for what, less := range map[string]func(*Guest){
		"watch":        func(g *Guest) { g.Role = Watch },
		"no terminals": func(g *Guest) { g.Runs = false },
		"app is gone":  func(g *Guest) { g.Apps = []string{"files"} },
	} {
		f := newShared(t, Pair, "jupyterlab")
		f.liveRecheck = 50 * time.Millisecond
		var may atomic.Pointer[Guest]
		may.Store(&Guest{Role: Pair, Runs: true, Apps: f.guest.Apps, Until: f.guest.Until})
		f.Guest = func(_ context.Context, user string, _ pgtype.UUID) (Guest, bool, error) {
			return *may.Load(), user == f.bob, nil
		}
		f.jupyter(t, func(w http.ResponseWriter, r *http.Request) {
			if c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}); err == nil {
				_ = c.Write(r.Context(), websocket.MessageBinary, []byte{0, 2})
				time.Sleep(200 * time.Millisecond) // re-checks pass while nothing changed
				_ = c.Write(r.Context(), websocket.MessageBinary, []byte{0, 2})
				_, _, _ = c.Read(r.Context())
			}
		})
		front := httptest.NewServer(f.Service)
		defer front.Close()
		u, _ := url.Parse(f.origin("jupyterlab"))
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		conn, _, err := websocket.Dial(ctx, front.URL+"/api/collaboration/room/json:notebook:1?sessionId=2", &websocket.DialOptions{ //nolint:bodyclose // the library's answer has no body to close
			Host: u.Host, HTTPHeader: http.Header{"Origin": {u.String()}, "User-Agent": {browser}, "Cookie": {f.cookies["jupyterlab"].String()}}})
		if err != nil {
			t.Fatal(what, err)
		}
		for range 2 {
			if _, _, err := conn.Read(ctx); err != nil {
				t.Fatal(what, err)
			}
		}
		now := *may.Load()
		less(&now)
		may.Store(&now)
		if _, _, err := conn.Read(ctx); err == nil || ctx.Err() != nil {
			t.Errorf("%s: the connection stayed open", what)
		}
		_ = conn.CloseNow()
	}
}

// Spec §12.19: guests and support staff have an editor and a terminal of
// their own, which start when the igloo hears of them.
func TestAGuestReachesTheirOwnEditor(t *testing.T) {
	f := newShared(t, Watch, "vscode")
	f.Upstream = f.proxy
	var asked []string
	var refuse error = &agentapi.Refused{Status: http.StatusNotFound}
	f.Person = func(_ context.Context, ig store.Igloo, person, app string) (agentapi.Stream, error) {
		asked = append(asked, ig.ID.String()+" "+person+" "+app)
		if refuse != nil {
			return nil, refuse
		}
		return agentapi.Pipe(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "Bob's "+r.URL.Path) })), nil //nolint:gosec // it is a test's
	}
	if rec := f.ask("GET", "vscode", "/", ""); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Your editor is starting") || !strings.Contains(rec.Body.String(), `http-equiv="refresh"`) {
		t.Errorf("before it runs = %d %s", rec.Code, rec.Body)
	}
	refuse = &agentapi.Refused{Status: http.StatusPreconditionFailed}
	if rec := f.ask("GET", "vscode", "/", ""); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "tell an Iglu admin") || strings.Contains(rec.Body.String(), "refresh") {
		t.Errorf("where it cannot run = %d %s", rec.Code, rec.Body)
	}
	refuse = net.ErrClosed
	if rec := f.ask("GET", "vscode", "/", ""); rec.Code != http.StatusBadGateway {
		t.Errorf("an igloo that cannot be reached = %d", rec.Code)
	}
	refuse, asked = nil, nil
	for _, path := range []string{"/one", "/two"} {
		if rec := f.ask("GET", "vscode", path, ""); rec.Code != http.StatusOK || rec.Body.String() != "Bob's "+path {
			t.Errorf("%s = %d %s", path, rec.Code, rec.Body)
		}
	}
	if want := []string{f.id + " " + f.bob + " vscode"}; !reflect.DeepEqual(asked, want) {
		t.Errorf("connections: %q, want one, kept open", asked)
	}
}

// Spec §12.19: every page of the apps says who is in the session.
func TestEveryAppSaysWhoIsIn(t *testing.T) {
	f := newShared(t, Watch, "jupyterlab")
	page := "<!DOCTYPE html><html><head lang=\"en\"><title>x</title></head><body></body></html>"
	f.jupyter(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		w.Header().Set("ETag", "x")
		_, _ = io.WriteString(w, page)
	})
	get := func(path, dest string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", f.origin("jupyterlab")+path, nil)
		r.Header.Set("User-Agent", browser)
		r.Header.Set("Sec-Fetch-Dest", dest)
		r.AddCookie(f.cookies["jupyterlab"])
		rec := httptest.NewRecorder()
		f.ServeHTTP(rec, r)
		return rec
	}
	with := strings.Replace(page, `<head lang="en">`, `<head lang="en"><script src="/__iglu/together.js" defer></script>`, 1)
	if rec := get("/lab", "document"); rec.Body.String() != with || rec.Header().Get("ETag") != "" {
		t.Errorf("the page: %s", rec.Body)
	}
	if rec := get("/lab", "iframe"); rec.Body.String() != page {
		t.Errorf("a frame: %s", rec.Body)
	}
	if rec := get("/__iglu/together.js", "script"); rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
		t.Errorf("the script = %d %v", rec.Code, rec.Header())
	}
	var said struct {
		Role, Link string
		Until      time.Time
		People     []Present
	}
	rec := get("/__iglu/together", "empty")
	if err := json.Unmarshal(rec.Body.Bytes(), &said); err != nil {
		t.Fatal(err)
	}
	if want := []Present{{Name: "Ada", Role: Owner}, {Name: "Cy", Role: Watch}}; said.Role != Watch || said.Link != "https://iglu.example/sessions/7" || said.Until.IsZero() || !reflect.DeepEqual(said.People, want) {
		t.Errorf("who is in: %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), f.bob) {
		t.Error("it tells ids")
	}
}
