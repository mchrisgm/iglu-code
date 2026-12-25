//go:build unix

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

const (
	anna = "aaaaaaaa-0000-4000-8000-000000000001"
	ben  = "bbbbbbbb-0000-4000-8000-000000000002"
	cara = "cccccccc-0000-4000-8000-000000000003"
)

// guestsIn is a Guests over a scratch folder; ran has the units it started
// and stopped.
func guestsIn(t *testing.T) (g *Guests, ran *[]string, fails *string) {
	t.Helper()
	dir := t.TempDir()
	ran, fails = new([]string), new(string)
	g = &Guests{
		Dir: filepath.Join(dir, "guests"), Proxy: filepath.Join(dir, "proxy.env"), Rules: filepath.Join(dir, "collab.json"),
		Own: func(string, int, int) error { return nil }, Dev: func() (int, int, error) { return 1000, 1000, nil },
		// A template keeps the guests' ports free; this machine may be using one.
		Listen: func(port int) (net.Listener, error) {
			if port != agentapi.CollabPort {
				port = 0
			}
			return loopback(port)
		},
		Kernel: func() error { return nil },
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			line := strings.Join(append([]string{name}, args...), " ")
			if *fails != "" && strings.Contains(line, *fails) {
				return []byte("no"), errors.New("exit status 1")
			}
			*ran = append(*ran, line)
			return nil, nil
		},
	}
	t.Cleanup(func() { g.relay.close() })
	return g, ran, fails
}

// about are the lines of ran that name person.
func about(ran *[]string, person string) (out []string) {
	for _, l := range *ran {
		if strings.Contains(l, person) {
			out = append(out, l)
		}
	}
	return out
}

func TestGuestsGetWhatTheirRoleGives(t *testing.T) {
	g, ran, _ := guestsIn(t)
	req := agentapi.Collab{Server: "http://collab.firm.internal:8100", Token: "own.er.x", Hidden: []string{"*.pem"}, People: []agentapi.CollabPerson{
		{ID: anna, Role: agentapi.CollabPair, Editor: true, Terminal: true, Token: "an.na.x"},
		{ID: ben, Role: agentapi.CollabWatch, Editor: true, Token: "be.n.x"},
		{ID: cara, Role: agentapi.CollabSupport, Editor: true, Terminal: true},
	}}
	if err := g.apply(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if g.Hash() != agentapi.CollabHash(req) || !g.shares(1, now) {
		t.Errorf("hash %q, shares %v", g.Hash(), g.shares(1, now))
	}
	// The owner's newest window has the guests; an older one, once it is closed.
	if !g.shares(5, now) || g.shares(1, now.Add(10*time.Second)) || !g.shares(1, now.Add(20*time.Second)) {
		t.Error("the owner's older window shares beside the newer one, or never again")
	}
	for person, want := range map[string][]string{
		anna: {"--unit=iglu-guest-terminal-" + anna, "IGLU_SESSION_USER=" + anna, "--uid 1000", "guest-editor", "-role pair"},
		ben:  {"guest-editor", "-uid 60601", "-role watch", "-port 41981"},
		cara: {"--unit=iglu-guest-editor-" + cara, "--property=User=dev", "/usr/bin/code-server", "--disable-file-downloads", "IGLU_SESSION_USER=" + cara, "ttyd"},
	} {
		got := strings.Join(about(ran, person), "\n")
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s has no %q in\n%s", person, w, got)
			}
		}
	}
	if got := strings.Join(about(ran, ben), "\n"); strings.Contains(got, "ttyd") || strings.Contains(got, "User=dev") {
		t.Errorf("someone who watches got more than an editor of their own:\n%s", got)
	}
	if strings.Contains(strings.Join(*ran, "\n"), "an.na.x") {
		t.Error("a token is in a command line")
	}
	if got, err := os.ReadFile(g.Rules); err != nil || string(got) != `{"hidden":["*.pem"]}` {
		t.Errorf("the owner's editor reads %q, %v", got, err)
	}
	for _, c := range []struct{ person, app, want string }{
		{anna, "terminal", filepath.Join(g.Dir, anna, "terminal", "terminal.sock")}, {anna, "vscode", filepath.Join(g.Dir, anna, "editor", "editor.sock")},
		{ben, "terminal", ""}, {"nobody", "vscode", ""}, {anna, "jupyterlab", ""},
	} {
		if got, err := g.socketOf(c.person, c.app); got != c.want || err != nil {
			t.Errorf("%s's %s is at %q, %v", c.person, c.app, got, err)
		}
	}
	// On a node without Landlock, a guest hears so; support's editor needs none.
	g.Kernel = func() error { return errors.New("no Landlock") }
	w := httptest.NewRecorder()
	(&Server{Guests: g}).collabConnect(w, httptest.NewRequest(http.MethodPost, "/collab/connect?person="+ben+"&app=vscode", nil))
	if _, err := g.socketOf(cara, "vscode"); err != nil || w.Code != http.StatusPreconditionFailed || !strings.Contains(w.Body.String(), "no Landlock") {
		t.Errorf("without Landlock: %d %s, support: %v", w.Code, w.Body, err)
	}

	// Ben may now edit, Anna leaves, Cara is left alone.
	*ran = nil
	req.People = []agentapi.CollabPerson{{ID: ben, Role: agentapi.CollabPair, Editor: true, Token: "be.n.y"}, req.People[2]}
	if err := g.apply(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if got := about(ran, cara); got != nil {
		t.Errorf("someone who stays was touched: %v", got)
	}
	if got := about(ran, anna); len(got) != 2 || !strings.HasPrefix(got[0], "systemctl stop") || !strings.HasPrefix(got[1], "systemctl stop") {
		t.Errorf("who leaves: %v", got)
	}
	if _, err := os.Stat(filepath.Join(g.Dir, anna)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("their folder: %v", err)
	}
	if got := about(ran, ben); len(got) != 3 || !strings.Contains(got[2], "-role pair") {
		t.Errorf("a new role starts again: %v", got)
	}

	// Nobody is left.
	if err := g.apply(t.Context(), agentapi.Collab{}); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(g.Dir); err != nil || len(left) != 0 || g.shares(1, now) || g.relay != nil {
		t.Errorf("left %v, %v", left, err)
	}
}

func TestAGuestWhoCannotBeStoppedIsNotForgotten(t *testing.T) {
	g, ran, fails := guestsIn(t)
	one := agentapi.Collab{Server: "http://collab:8100", Token: "o", People: []agentapi.CollabPerson{{ID: ben, Role: agentapi.CollabPair, Terminal: true}}}
	if err := g.apply(t.Context(), one); err != nil {
		t.Fatal(err)
	}
	none := agentapi.Collab{}
	*fails = "systemctl stop iglu-guest-terminal-" + ben
	if err := g.apply(t.Context(), none); err == nil || g.Hash() == agentapi.CollabHash(none) {
		t.Fatalf("applied with %s still in: %v", ben, err)
	}
	*fails, *ran = "", nil
	if err := g.apply(t.Context(), none); err != nil || len(about(ran, ben)) != 2 || g.Hash() != agentapi.CollabHash(none) {
		t.Errorf("the next try: %v, %v", err, *ran)
	}
}

// Someone who could not start must not hide those who did, and a new relay
// takes along the editors that go through it.
func TestGuestsWhoAreInAreNotForgotten(t *testing.T) {
	g, ran, fails := guestsIn(t)
	req := agentapi.Collab{Server: "http://collab:8100", Token: "o", People: []agentapi.CollabPerson{
		{ID: anna, Role: agentapi.CollabPair, Editor: true, Token: "a"}, {ID: ben, Role: agentapi.CollabPair, Terminal: true}, {ID: cara, Role: agentapi.CollabSupport, Editor: true}}}
	*fails = "--unit=iglu-guest-terminal-" + ben
	if err := g.apply(t.Context(), req); err == nil || g.Hash() == "" {
		t.Fatalf("with Anna in: %v, hash %q, which says that nobody is", err, g.Hash())
	}
	*fails = ""
	if err := g.apply(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	*ran, req.Token = nil, "o2"
	if err := g.apply(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if got := about(ran, anna); len(got) != 3 || !strings.Contains(got[2], "guest-editor") {
		t.Errorf("Anna's editor has no way out: %v", got)
	}
	if got := append(about(ran, ben), about(ran, cara)...); got != nil {
		t.Errorf("a terminal and support staff's editor need none, but: %v", got)
	}

	// The owner's port is taken: it is tried again.
	g.relay.close()
	busy, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(agentapi.CollabPort)))
	if err != nil {
		t.Fatal(err)
	}
	req.Token = "o3"
	if err := g.apply(t.Context(), req); err == nil || g.Hash() == agentapi.CollabHash(req) {
		t.Errorf("applied without the owner's port: %v", err)
	}
	_ = busy.Close()
	if err := g.apply(t.Context(), req); err != nil || g.relay == nil || len(g.relay.on) != 2 {
		t.Errorf("the next try: %v", err)
	}
}

func TestWhatASessionMayNotHold(t *testing.T) {
	p := agentapi.CollabPerson{ID: anna, Role: agentapi.CollabPair}
	with := func(change func(*agentapi.CollabPerson)) agentapi.Collab {
		q := p
		change(&q)
		return agentapi.Collab{People: []agentapi.CollabPerson{q}}
	}
	if err := checkCollab(agentapi.Collab{Server: "https://collab.firm.internal", People: []agentapi.CollabPerson{p}}); err != nil {
		t.Error(err)
	}
	for what, req := range map[string]agentapi.Collab{
		"another scheme":        {Server: "file:///etc/passwd"},
		"a password":            {Server: "https://a:b@collab"}, //nolint:gosec // G101: not a password
		"a bad token":           {Token: "a\r\nb"},
		"a path as a person":    with(func(q *agentapi.CollabPerson) { q.ID = "../../etc" }),
		"an unknown role":       with(func(q *agentapi.CollabPerson) { q.Role = "owner" }),
		"a watcher's terminal":  with(func(q *agentapi.CollabPerson) { q.Role, q.Terminal = agentapi.CollabWatch, true }),
		"someone twice":         {People: []agentapi.CollabPerson{p, p}},
		"more people than fit":  {People: make([]agentapi.CollabPerson, agentapi.MaxCollabPeople+1)},
		"a bad token of theirs": with(func(q *agentapi.CollabPerson) { q.Token = "a b" }),
	} {
		if checkCollab(req) == nil {
			t.Errorf("%s is taken", what)
		}
	}
}

// collabServer is the part of the collaboration server that the relay talks
// to, behind a proxy that only does CONNECT. seen has each request's token.
func collabServer(t *testing.T) (relay *collabRelay, seen *[]string) {
	t.Helper()
	seen = new([]string)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.URL.Path+" "+r.Header.Get("X-Oct-Jwt"))
		switch {
		case r.URL.Path == "/api/session/create":
			answer(w, map[string]any{"roomId": "Room1", "roomToken": "owners-room"})
		case r.URL.Path == "/api/session/join/Room1":
			answer(w, map[string]any{"pollToken": "poll1"})
		case r.Header.Get("Upgrade") != "":
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			_, _ = io.Copy(io.Discard, conn)
		case r.URL.Path == "/api/session/poll/poll1":
			answer(w, map[string]any{"roomId": "Room1", "roomToken": "guests-room", "host": map[string]any{"name": "Owner"}})
		default:
			answer(w, map[string]any{"path": r.URL.Path})
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	proxy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	go func() {
		for {
			in, err := proxy.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = in.Close() }()
				br := bufio.NewReader(in)
				req, err := http.ReadRequest(br)
				if err != nil || req.Method != http.MethodConnect || req.Host != "collab.firm.internal:8100" {
					_, _ = fmt.Fprint(in, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
					return
				}
				out, err := net.Dial("tcp", server.Listener.Addr().String())
				if err != nil {
					return
				}
				defer func() { _ = out.Close() }()
				_, _ = fmt.Fprint(in, "HTTP/1.1 200 OK\r\n\r\n")
				go func() {
					_, _ = io.Copy(out, br)
					_ = out.(*net.TCPConn).CloseWrite() // as the egress proxy does
				}()
				_, _ = io.Copy(in, out)
			}()
		}
	}()
	file := filepath.Join(t.TempDir(), "proxy.env")
	if err := os.WriteFile(file, []byte("https_proxy=http://"+proxy.Addr().String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	relay, err = newCollabRelay("http://collab.firm.internal:8100", file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(relay.close)
	return relay, seen
}

func TestTheRelaySaysWhoIsWhoAndKeepsTheTokens(t *testing.T) {
	relay, seen := collabServer(t)
	owner, guest := relay.handler("signed-owner", true), relay.handler("signed-anna", false)
	ask := func(h http.Handler, method, path, token string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("X-Oct-Jwt", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
	if code, _ := ask(guest, "POST", "/api/session/create", "iglu"); code != http.StatusForbidden {
		t.Errorf("a guest shares the igloo: %d", code)
	}
	if code, _ := ask(guest, "POST", "/api/session/join/iglu", "iglu"); code != http.StatusNotFound {
		t.Errorf("a guest joins before the owner is there: %d", code)
	}
	if code, _ := ask(guest, "GET", "/api/anything/else", "iglu"); code != http.StatusNotFound || len(*seen) != 0 {
		t.Errorf("another path: %d, the server saw %v", code, *seen)
	}
	if code, body := ask(owner, "POST", "/api/login/poll/iglu", ""); code != http.StatusOK || body["loginToken"] != "iglu" {
		t.Errorf("the sign-in: %d %v", code, body)
	}
	code, room := ask(owner, "POST", "/api/session/create", "iglu")
	if code != http.StatusOK || room["roomId"] != "iglu" || room["roomToken"] == "owners-room" || (*seen)[0] != "/api/session/create signed-owner" {
		t.Errorf("the owner's room: %d %v, the server saw %v", code, room, *seen)
	}
	if code, _ := ask(guest, "GET", "/iglu/room", ""); code != http.StatusNotFound {
		t.Errorf("a room whose owner is not in it is open: %d", code)
	}
	*seen = (*seen)[:1]
	leave := ownerConnects(t, owner)
	if code, _ := ask(guest, "GET", "/iglu/room", ""); code != http.StatusNoContent {
		t.Errorf("the owner's room is not open: %d", code)
	}
	*seen = (*seen)[:1]
	// Whatever room a guest names, it is the owner's; and whatever token.
	if code, _ := ask(guest, "POST", "/api/session/join/Room2", "signed-owner"); code != http.StatusOK || (*seen)[1] != "/api/session/join/Room1 signed-anna" {
		t.Errorf("joining: %d, the server saw %v", code, *seen)
	}
	_, mine := ask(guest, "POST", "/api/session/poll/poll1", "iglu")
	stand, _ := mine["roomToken"].(string)
	if stand == "" || stand == "guests-room" || stand == room["roomToken"] {
		t.Errorf("a guest gets %v", mine)
	}
	ask(guest, "GET", "/socket.io/", stand)
	if last := (*seen)[len(*seen)-1]; last != "/socket.io/ guests-room" {
		t.Errorf("the connection is made as %q", last)
	}
	// It is worth nothing on another port: theirs changes with their role.
	ask(relay.handler("signed-ben", false), "GET", "/socket.io/", stand)
	if last := (*seen)[len(*seen)-1]; last != "/socket.io/ signed-ben" {
		t.Errorf("somebody else's connection is made as %q", last)
	}
	if code, _ := ask(owner, "POST", "/api/session/join/Room1", "iglu"); code != http.StatusNotFound {
		t.Errorf("the owner joins their own room: %d", code)
	}
	leave()
	for i := 0; ; i++ {
		code, _ := ask(guest, "POST", "/api/session/join/iglu", "iglu")
		if code == http.StatusNotFound {
			break
		}
		if i == 100 {
			t.Fatalf("a guest joins after the owner left: %d", code)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ownerConnects opens a WebSocket as the owner's editor does.
func ownerConnects(t *testing.T, owner http.Handler) (leave func()) {
	t.Helper()
	at := httptest.NewServer(owner)
	conn, err := net.Dial("tcp", at.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET /socket.io/ HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), nil) //nolint:bodyclose // a 101 has none
	if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("the owner's connection: %v %v", res, err)
	}
	t.Cleanup(at.Close)
	return func() { _ = conn.Close() }
}

func TestAPersonsPortClosesWithWhatIsOpen(t *testing.T) {
	relay, _ := collabServer(t)
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()
	if err := relay.serve(port, "signed-anna", false); err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = fmt.Fprint(conn, "GET /api/meta HTTP/1.1\r\nHost: x\r\n\r\n")
	in := bufio.NewReader(conn)
	if res, err := http.ReadResponse(in, nil); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("%v %v", res, err)
	} else if _, err := io.Copy(io.Discard, res.Body); errors.Join(err, res.Body.Close()) != nil {
		t.Fatal(err)
	}
	relay.drop(port)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := in.ReadByte(); !errors.Is(err, io.EOF) && !strings.Contains(err.Error(), "reset") {
		t.Errorf("the connection is still open: %v", err)
	}
	if _, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port)); err == nil {
		t.Error("the port is still open")
	}

	// A new token closes the port and opens it again at once, sometimes
	// before the server has begun to accept.
	for range 200 {
		if err := relay.serve(port, "signed-anna", false); err != nil {
			t.Fatal(err)
		}
		relay.drop(port)
	}
}

func TestWhoTypedACommand(t *testing.T) {
	proc := t.TempDir()
	device, ok := deviceOf("/dev/null") // any device will do for a terminal
	if !ok {
		t.Skip("no /dev/null")
	}
	add := func(pid int, tty uint64, group string) {
		dir := filepath.Join(proc, strconv.Itoa(pid))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{"stat": fmt.Sprintf("%d (a (b) c) S 1 1 1 %d 0", pid, tty), "cgroup": "0::" + group + "\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	add(10, device+1, "/system.slice/iglu-guest-terminal-"+ben+".service")
	if got := typedBy(proc, "/dev/null"); got != "" {
		t.Errorf("nobody has that terminal: %q", got)
	}
	add(11, device, "/system.slice/iglu-guest-terminal-"+anna+".service")
	if got := typedBy(proc, "/dev/null"); got != anna {
		t.Errorf("typed by %q", got)
	}
	for _, tty := range []string{"", "not a tty", "/dev/../etc/passwd", "/dev/pts/99999"} {
		if got := typedBy(proc, tty); got != "" {
			t.Errorf("%q is %q's", tty, got)
		}
	}
	if err := os.WriteFile(filepath.Join(proc, "11", "cgroup"), []byte("0::/system.slice/code-server@dev.service\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := typedBy(proc, "/dev/null"); got != "" {
		t.Errorf("the owner's own terminal is %q's", got)
	}
}

func TestThePartsOfASessionInOneRequest(t *testing.T) {
	g, _, _ := guestsIn(t)
	s := &Server{Guests: g}
	post := func(body string) int {
		w := httptest.NewRecorder()
		s.setCollab(w, httptest.NewRequest(http.MethodPost, "/collab", strings.NewReader(body)))
		return w.Code
	}
	for body, want := range map[string]int{
		`{"people":[]}`:              http.StatusNoContent,
		`{"people":[{"id":"root"}]}`: http.StatusBadRequest,
		`{"peeple":[]}`:              http.StatusBadRequest,
		`[`:                          http.StatusBadRequest,
	} {
		if got := post(body); got != want {
			t.Errorf("%s = %d", body, got)
		}
	}
	w := httptest.NewRecorder()
	s.collabConnect(w, httptest.NewRequest(http.MethodPost, "/collab/connect?person="+anna+"&app=vscode", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("someone who is not in: %d %s", w.Code, w.Body)
	}
}
